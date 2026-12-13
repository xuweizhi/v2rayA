package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/common/httpClient"
	"github.com/v2rayA/v2rayA/common/resolv"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
)

var (
	errSourceBusy    = errors.New("subscription update busy")
	errSourceChanged = errors.New("subscription changed during download; retry the refresh")
	errSourcePublish = errors.New("subscription publication failed")
)

// All entry points share shutdown and per-source exclusion. No lifecycle
// lock is held during network access or a database transaction.
type subscriptionRun struct {
	ctx    context.Context
	cancel context.CancelFunc
}

var subscriptionRuns = struct {
	sync.Mutex
	closing bool
	workers sync.WaitGroup
	runs    map[*subscriptionRun]bool
	sources map[int64]bool
}{runs: map[*subscriptionRun]bool{}, sources: map[int64]bool{}}

func beginSubscriptionRun(parent context.Context) (*subscriptionRun, error) {
	subscriptionRuns.Lock()
	defer subscriptionRuns.Unlock()
	if subscriptionRuns.closing {
		return nil, errors.New("subscription service stopping")
	}
	ctx, cancel := context.WithCancel(parent)
	run := &subscriptionRun{ctx, cancel}
	subscriptionRuns.workers.Add(1)
	subscriptionRuns.runs[run] = true
	return run, nil
}

func (r *subscriptionRun) finish() {
	r.cancel()
	subscriptionRuns.Lock()
	delete(subscriptionRuns.runs, r)
	subscriptionRuns.Unlock()
	subscriptionRuns.workers.Done()
}

func StopSubscriptionUpdates() {
	subscriptionRuns.Lock()
	subscriptionRuns.closing = true
	for run := range subscriptionRuns.runs {
		run.cancel()
	}
	subscriptionRuns.Unlock()
	subscriptionRuns.workers.Wait()
}

func resumeSubscriptionUpdates() {
	subscriptionRuns.Lock()
	subscriptionRuns.closing = false
	subscriptionRuns.Unlock()
}

type refreshOptions struct {
	index      int
	sourceID   int64
	scheduled  bool
	disconnect bool
	expected   [32]byte
}

type refreshOutcome struct {
	delta    SubscriptionDelta
	reloaded bool
}

func subscriptionRevision(source *configure.SubscriptionRaw, setting *configure.Setting) ([32]byte, error) {
	mac := common.NewPreviewRevision("subscription-input")
	enc := json.NewEncoder(mac)
	var sum [32]byte
	if err := enc.Encode([]any{source.DatabaseID, source.Address, source.DecryptPassword, source.Extra, setting.ProxyModeWhenSubscribe}); err != nil {
		return sum, err
	}
	for _, node := range source.Servers {
		node.Latency, node.LatencyMeta, node.BackendChanged = "", nil, false
		if err := enc.Encode(node); err != nil {
			return sum, err
		}
	}
	mac.Sum(sum[:0])
	return sum, nil
}

func UpdateSubscription(index int, disconnectIfNecessary bool) error {
	return UpdateSubscriptionContext(context.Background(), index, 0, disconnectIfNecessary)
}

func UpdateSubscriptionContext(ctx context.Context, index int, sourceID int64, disconnect bool) error {
	run, err := beginSubscriptionRun(ctx)
	if err != nil {
		return err
	}
	defer run.finish()
	_, err = run.refresh(refreshOptions{index: index, sourceID: sourceID, disconnect: disconnect})
	return err
}

func UpdateScheduledSubscription(index int, sourceID int64) error {
	if sourceID <= 0 {
		return errors.New("missing scheduled subscription ID")
	}
	run, err := beginSubscriptionRun(context.Background())
	if err != nil {
		return err
	}
	defer run.finish()
	_, err = run.refresh(refreshOptions{index: index, sourceID: sourceID, scheduled: true})
	return err
}

func (r *subscriptionRun) snapshot(opt refreshOptions) (*configure.SubscriptionRaw, [32]byte, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	var empty [32]byte
	if err := r.ctx.Err(); err != nil {
		return nil, empty, err
	}
	index := opt.index
	if index < 0 {
		if err := db.GetDB().QueryRowContext(r.ctx, "SELECT sort FROM subscriptions WHERE id=?", opt.sourceID).Scan(&index); err != nil {
			return nil, empty, errSourceChanged
		}
	}
	source := configure.GetSubscription(index)
	if source == nil || source.DatabaseID <= 0 || opt.sourceID != 0 && source.DatabaseID != opt.sourceID {
		return nil, empty, errSourceChanged
	}
	rev, err := subscriptionRevision(source, configure.GetSettingNotNil())
	if err != nil {
		return nil, empty, err
	}
	if opt.expected != empty && rev != opt.expected {
		return nil, empty, errSourceChanged
	}
	subscriptionRuns.Lock()
	defer subscriptionRuns.Unlock()
	if subscriptionRuns.sources[source.DatabaseID] {
		return nil, empty, errSourceBusy
	}
	subscriptionRuns.sources[source.DatabaseID] = true
	return source, rev, nil
}

func (r *subscriptionRun) refresh(opt refreshOptions) (out refreshOutcome, err error) {
	source, before, err := r.snapshot(opt)
	if err != nil {
		return out, err
	}
	defer func() {
		subscriptionRuns.Lock()
		delete(subscriptionRuns.sources, source.DatabaseID)
		subscriptionRuns.Unlock()
	}()
	extra := source.Extra
	if opt.scheduled && extra.UpdateIntervalHour > 0 && extra.LastUpdateTime > 0 && time.Now().Unix()-extra.LastUpdateTime < int64(extra.UpdateIntervalHour)*3600 {
		return out, nil
	}
	c := httpClient.GetHttpClientAutomatically()
	resolv.CheckResolvConf()
	result, err := resolveSubscriptionContext(r.ctx, source.Address, c, source.DecryptPassword, extra)
	if err != nil {
		return out, fmt.Errorf("failed to resolve subscription: %w", err)
	}

	membershipMu.Lock()
	defer membershipMu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return out, err
	}
	subscriptions, err := configure.ReadSubscriptions()
	if err != nil {
		return out, err
	}
	index := slices.IndexFunc(subscriptions, func(s configure.SubscriptionRaw) bool { return s.DatabaseID == source.DatabaseID })
	if index < 0 {
		return out, errSourceChanged
	}
	current, err := subscriptionRevision(&subscriptions[index], configure.GetSettingNotNil())
	if err != nil {
		return out, err
	}
	if before != current {
		return out, errSourceChanged
	}
	if err := r.ctx.Err(); err != nil {
		return out, err
	}
	// Once publication begins cancellation must wait for commit or rollback.
	if err = commitSubscription(index, subscriptions, result, opt, &out); err != nil {
		return refreshOutcome{}, fmt.Errorf("%w: %w", errSourcePublish, err)
	}
	return out, nil
}

// Only a bounded reason is safe to expose in job summaries. Transport,
// parser and database errors can include user-controlled content.
func refreshReason(err error) string {
	var status subscriptionHTTPError
	var network net.Error
	switch {
	case errors.Is(err, errSourceBusy):
		return "busy"
	case errors.Is(err, errSourceChanged):
		return "changed"
	case errors.Is(err, errSourcePublish):
		return "publish_failed"
	case errors.As(err, &status):
		return fmt.Sprintf("HTTP %d", status)
	case errors.As(err, &network) && network.Timeout():
		return "timeout"
	default:
		return "download_failed"
	}
}
