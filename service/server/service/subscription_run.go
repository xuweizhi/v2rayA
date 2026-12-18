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
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

var (
	errSourceBusy    = errors.New("subscription update busy")
	errSourceChanged = errors.New("subscription inputs changed, retry the refresh")
	errSourcePublish = errors.New("subscription publication failed")
)

// All entry points share shutdown and per-source exclusion. No lifecycle
// lock is held during downloads or the core configuration test.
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
	ctx        context.Context
	round      *ScheduledRound
	index      int
	sourceID   int64
	scheduled  bool
	disconnect bool
	expected   [32]byte
}

type refreshOutcome struct {
	v2ray.Publication
	delta    SubscriptionDelta
	reloaded bool
}

func currentSubscriptionRevision(source *configure.SubscriptionRaw) ([32]byte, error) {
	s, err := readSetting()
	if err != nil {
		return [32]byte{}, err
	}
	return subscriptionRevision(source, s)
}

func subscriptionRevision(source *configure.SubscriptionRaw, setting *configure.Setting) ([32]byte, error) {
	mac := common.NewPreviewRevision("subscription-input")
	enc := json.NewEncoder(mac)
	var sum [32]byte
	if err := enc.Encode([]any{source.DatabaseID, source.Address, source.AutoSelect, source.DecryptPassword, source.Extra, setting.ProxyModeWhenSubscribe}); err != nil {
		return sum, err
	}
	for _, node := range source.Servers {
		node.ClearMeasurement()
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

// Each tick takes one snapshot, before any worker waits for a download slot.
// Access to these counters and round.failed is protected by membershipMu.
var manualStopSeq, proxySelectionSeq uint64

type ScheduledRound struct {
	stop, selection uint64
	failed          bool
}

func BeginScheduledRound() *ScheduledRound {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	return &ScheduledRound{stop: manualStopSeq, selection: proxySelectionSeq}
}

func (opt refreshOptions) allowStart() bool {
	return opt.round == nil || opt.round.stop == manualStopSeq
}

func (opt refreshOptions) allowSelection() bool {
	return opt.round == nil || opt.round.selection == proxySelectionSeq
}

func UpdateScheduledSubscription(index int, sourceID int64) error {
	return BeginScheduledRound().Update(index, sourceID)
}

func (round *ScheduledRound) Update(index int, sourceID int64) error {
	if sourceID <= 0 {
		return errors.New("missing scheduled subscription ID")
	}
	run, err := beginSubscriptionRun(context.Background())
	if err != nil {
		return err
	}
	defer run.finish()
	_, err = run.refresh(refreshOptions{index: index, sourceID: sourceID, scheduled: true, round: round})
	return err
}

func (r *subscriptionRun) snapshot(opt refreshOptions) (*configure.SubscriptionRaw, [32]byte, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	var empty [32]byte
	if err := r.ctx.Err(); err != nil {
		return nil, empty, err
	}
	if opt.round != nil && opt.round.failed {
		return nil, empty, errSourceChanged
	}
	index := opt.index
	if index < 0 || opt.scheduled {
		if err := db.GetDB().QueryRowContext(r.ctx, "SELECT sort FROM subscriptions WHERE id=?", opt.sourceID).Scan(&index); err != nil {
			return nil, empty, errSourceChanged
		}
	}
	source := configure.GetSubscription(index)
	if source == nil || source.DatabaseID <= 0 || opt.sourceID != 0 && source.DatabaseID != opt.sourceID {
		return nil, empty, errSourceChanged
	}
	rev, err := currentSubscriptionRevision(source)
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

// Check external helpers on the detached download. The caller re-reads the
// source revision, scheduling policy and group members before publishing.
func (r *subscriptionRun) checkSelectionPlugins(opt refreshOptions, source *configure.SubscriptionRaw, result *subscriptionFetchResult) error {
	if !opt.scheduled || !source.AutoSelect {
		return nil
	}
	var validate func(serverObj.ServerObj) error
	for _, obj := range result.infos {
		plugin, ok := obj.(*serverObj.Plugin)
		if !ok || !enabledNode(&configure.ServerRaw{ServerObj: plugin}, &source.Extra) {
			continue
		}
		if validate == nil {
			membershipMu.Lock()
			allowed := opt.allowSelection() && (opt.round == nil || !opt.round.failed)
			proxy, err := configure.ReadOutboundSetting(configure.DefaultOutboundName)
			membershipMu.Unlock()
			if err != nil || !allowed || proxy.MemberRule != nil {
				return err
			}
			validate = v2ray.NewOutboundValidator(r.ctx, configure.GetSettingNotNil())
			result.pluginChecks = make(map[*serverObj.Plugin]error)
		}
		err := validate(plugin)
		if serverObj.PluginInterrupted(err) {
			return err
		}
		result.pluginChecks[plugin] = err
	}
	return nil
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
	v2ray.EnsureSystemResolver()
	result, err := resolveSubscriptionContext(r.ctx, source.Address, c, source.DecryptPassword, extra)
	if err != nil {
		return out, fmt.Errorf("failed to resolve subscription: %w", err)
	}
	if err = r.checkSelectionPlugins(opt, source, &result); err != nil {
		return out, err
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
	current, err := currentSubscriptionRevision(&subscriptions[index])
	if err != nil {
		return out, err
	}
	if before != current {
		return out, errSourceChanged
	}
	if err := r.ctx.Err(); err != nil {
		return out, err
	}
	opt.ctx = r.ctx
	if err = commitSubscription(index, subscriptions, result, opt, &out); err != nil {
		if opt.round != nil && (out.FailedAt == "rollback" || out.FailedAt == "stop") {
			opt.round.failed = true
		}
		if errors.Is(err, errSourceChanged) || (r.ctx.Err() != nil && out.FailedAt == "") {
			return out, err
		}
		if out.FailedAt == "" {
			old := v2ray.ProcessManager.RuntimeSnapshot()
			out.Publication = v2ray.Publication{FailedAt: "build", DataState: "unchanged", CoreState: v2ray.ProcessManager.StateSince(old)}
			err = &publicationError{out.Publication, err}
		}
		return out, fmt.Errorf("%w: %w", errSourcePublish, err)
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

// SubscriptionUpdateError is safe for the single-source API and scheduler
// logs. Never stringify wrapped transport, database, filter or child errors.
func SubscriptionUpdateError(err error, editing bool) error {
	if err == nil {
		return nil
	}
	var publication *publicationError
	var status subscriptionHTTPError
	switch {
	case errors.As(err, &publication):
		return errors.New(publication.Error())
	case errors.Is(err, ErrPreviewChanged):
		return ErrPreviewChanged
	case errors.Is(err, errSourceBusy):
		return errSourceBusy
	case errors.Is(err, errSourceChanged):
		return errSourceChanged
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, errSourcePublish):
		return errSourcePublish
	case errors.As(err, &status):
		return fmt.Errorf("subscription download failed (HTTP %d)", status)
	case editing:
		return errors.New("could not save subscription, check the address, filters and DNS settings")
	case refreshReason(err) == "timeout":
		return errors.New("subscription download timed out")
	default:
		return errors.New("could not download or parse subscription")
	}
}
