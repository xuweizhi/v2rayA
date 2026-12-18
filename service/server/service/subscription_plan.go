package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync"

	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

// The affected source and all positional references to its nodes are one
// publication unit. Only changed groups are written (and, if needed, restored).
type subscriptionPlan struct {
	index                                  int
	old, next                              *configure.SubscriptionRaw
	subscriptions                          []configure.SubscriptionRaw
	oldStates, nextStates                  map[string]any
	changed, dnsChanged, start, autoSelect bool
	delta                                  SubscriptionDelta
	connections                            *subscriptionConnections
	editsRemarks                           bool
	refreshed                              bool
}

// Caller holds membershipMu. Do not take the queue mutex or run AutoBackup
// inside this section. A timer may already be waiting for the read lock.
func (p *subscriptionPlan) publish(ctx context.Context, old v2ray.RuntimeSnapshot, result *v2ray.Publication, candidate *v2ray.PreparedCore) error {
	backupPublication.Lock()
	release := sync.OnceFunc(backupPublication.Unlock)
	defer release()
	id := strconv.FormatInt(p.old.DatabaseID, 10)
	activating := result.Action == "start" || result.Action == "replace"
	// Row-only edits can have no membership changes at all (nil maps).
	withMarker := func(members map[string]any, pending bool) map[string]any {
		state := map[string]any{activationBucket + ":" + id: pending}
		maps.Copy(state, members)
		return state
	}
	var previouslyPending bool
	commit := func() error {
		// Persist the marker in the candidate transaction. Failed compensation
		// or an unclean exit cannot make that candidate eligible for backup.
		state := p.nextStates
		if activating {
			if err := db.Get(activationBucket, id, &previouslyPending); err != nil && !errors.Is(err, db.ErrKeyNotFound) {
				return err
			}
			state = withMarker(state, true)
		}
		return db.SetSubscriptionAndState(p.index, p.next, state)
	}
	restore := func() error {
		err := db.SetSubscriptionAndState(p.index, p.old, withMarker(p.oldStates, previouslyPending))
		if err == nil {
			// The data is final even if starting the old process takes
			// time or fails. A queued snapshot can proceed immediately.
			release()
		}
		return err
	}
	err := v2ray.ProcessManager.Publish(ctx, old, result, candidate, commit, restore)
	if err == nil && (activating || p.refreshed) {
		if clearErr := db.Delete(activationBucket, id); clearErr != nil {
			// The commit is final. Keep backups blocked until a later refresh.
			log.Warn("could not confirm subscription for backup: %v", clearErr)
		}
	}
	return err
}

func commitSubscription(index int, subscriptions []configure.SubscriptionRaw, result subscriptionFetchResult, opt refreshOptions, out *refreshOutcome) error {
	ctx := opt.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	sourceID := subscriptions[index].DatabaseID
	return publishSubscriptionLocked(ctx, func(p *subscriptionPlan) error {
		if subscriptions == nil {
			var err error
			subscriptions, err = configure.ReadSubscriptions()
			if err != nil {
				return err
			}
			index = slices.IndexFunc(subscriptions, func(s configure.SubscriptionRaw) bool { return s.DatabaseID == sourceID })
			if index < 0 {
				return errSourceChanged
			}
		}
		if opt.round != nil && opt.round.failed {
			return errSourceChanged
		}
		err := planSubscription(index, subscriptions, result, opt, p)
		subscriptions = nil // A preflight releases membershipMu. Rebuild from fresh rows.
		return err
	}, out)
}

func refersTo(members []*configure.Which, index int) bool {
	return slices.ContainsFunc(members, func(w *configure.Which) bool {
		return w.TYPE == configure.SubscriptionServerType && w.Sub == index
	})
}

// Resolve the complete ordered candidate, including unchanged and non-default
// groups. A DNS-only change to an unused source affects measurements, not the
// running DNS module. An empty final selection is an explicit stop.
func (p *subscriptionPlan) action(old v2ray.RuntimeSnapshot) (string, *v2ray.CoreSelection, error) {
	if (!old.Running() && !p.start) || (old.Running() && !p.changed && !p.dnsChanged) {
		return "save", nil, nil
	}
	used := false
	simple := !p.autoSelect && !p.dnsChanged
	ordered, active, err := configure.ReadCoreMembers(func(group string, prev *configure.Whiches) *configure.Whiches {
		members := prev
		if v, ok := p.nextStates[memberKey(group)]; ok {
			members = v.(*configure.Whiches)
		}
		was, now := refersTo(prev.Get(), p.index), refersTo(members.Get(), p.index)
		if was || now {
			used = true
			if !was || !now || prev.Len() != 1 || members.Len() != 1 {
				simple = false
			}
		}
		return members
	})
	if err != nil {
		return "", nil, err
	}
	if old.Running() && !p.changed && !used {
		return "save", nil, nil
	}
	if ordered.Len() == 0 {
		if old.Running() {
			return "stop", nil, nil
		}
		return "save", nil, nil
	}
	snapshot := configure.NodeSnapshot{Subscriptions: p.subscriptions}
	if snapshot.Subscriptions == nil {
		var err error
		snapshot, err = configure.ReadNodeSnapshot()
		if err != nil {
			return "", nil, err
		}
	}
	if p.index < 0 || p.index >= len(snapshot.Subscriptions) || snapshot.Subscriptions[p.index].DatabaseID != p.old.DatabaseID {
		return "", nil, errSourceChanged
	}
	snapshot.Subscriptions[p.index] = *p.next
	sel, err := v2ray.ReadCoreSelection(ordered, snapshot, active)
	if err != nil {
		return "", nil, err
	}
	if !old.Running() {
		return "start", sel, nil
	}
	if simple && used && sel.MatchesRunning(old.Template()) && p.uniqueSelections(ordered) {
		return "save", nil, nil
	}
	if old.Paused {
		return "", nil, errSourceChanged
	}
	return "replace", sel, nil
}

// A shared endpoint, a retained row or ambiguous credentials can change which
// displayed node a probe refers to even when the selected position is stable.
func (p *subscriptionPlan) uniqueSelections(ordered *configure.Whiches) bool {
	if p.connections == nil {
		// An individual row edit has no provider-list delta.
		before, err := indexConnections(p.old.Servers)
		if err != nil {
			return false
		}
		after, err := indexConnections(p.next.Servers)
		if err != nil {
			return false
		}
		p.connections = &subscriptionConnections{before, after}
	}
	before, after := p.connections.before, p.connections.after
	for _, w := range ordered.Get() {
		if w.TYPE != configure.SubscriptionServerType || w.Sub != p.index {
			continue
		}
		if w.ID <= 0 || w.ID > len(after.keys) {
			return false
		}
		key := after.keys[w.ID-1]
		oldIndex, ok := before.unique[key]
		newIndex, found := after.unique[key]
		if !ok || !found || oldIndex < 0 || newIndex != w.ID-1 {
			return false
		}
		oldName := p.old.Servers[oldIndex].ServerObj.GetName()
		newName := p.next.Servers[newIndex].ServerObj.GetName()
		if oldName == "" || newName == "" || before.names[oldName] != oldIndex || after.names[newName] != newIndex {
			return false
		}
	}
	return true
}

type publicationError struct {
	status v2ray.Publication
	cause  error
}

func (e *publicationError) Unwrap() error { return e.cause }
func (e *publicationError) Error() string {
	p := e.status
	return "subscription update failed at " + p.FailedAt + " (data: " + p.DataState + ", core: " + p.CoreState + ")"
}

// External helpers run on private copies. The caller rebuilds the plan on
// every return, including when a helper rejected a now-obsolete input.
func subscriptionBuilder(ctx context.Context) v2ray.ConfigureNode {
	return func(obj serverObj.ServerObj, info serverObj.PriorInfo) (serverObj.Configuration, error) {
		if err := ctx.Err(); err != nil {
			return serverObj.Configuration{}, err
		}
		info.Context = ctx
		if _, external := obj.(*serverObj.Plugin); external {
			membershipMu.Unlock()
			defer membershipMu.Lock()
		}
		return obj.Configuration(info)
	}
}

func testSubscriptionUnlocked(ctx context.Context, c *v2ray.PreparedCore) error {
	membershipMu.Unlock()
	defer membershipMu.Lock()
	return c.Test(ctx)
}

func publishSubscriptionLocked(ctx context.Context, build func(*subscriptionPlan) error, out *refreshOutcome) error {
	m := &v2ray.ProcessManager
	var checked *v2ray.CoreSelection
	var process v2ray.RuntimeSnapshot
	var candidate *v2ray.PreparedCore
	var buildErr, testErr error
	defer func() { candidate.Close() }()
	var revision [32]byte
	var sourceID int64
	var remarks string
	var attempts int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := new(subscriptionPlan)
		if err := build(p); err != nil {
			return err
		}
		old := m.RuntimeSnapshot()
		out.Publication = v2ray.Publication{DataState: "unchanged", CoreState: m.StateSince(old)}
		fail := func(stage string, err error) error {
			out.FailedAt = stage
			return &publicationError{out.Publication, err}
		}
		if attempts != 0 {
			current, err := currentSubscriptionRevision(p.old)
			if err != nil {
				return fail("build", err)
			}
			// A refresh always carries forward the latest remarks. An editor
			// explicitly replaces them and must not overwrite a concurrent edit.
			if p.old.DatabaseID != sourceID || revision != current || p.editsRemarks && remarks != p.old.Remarks {
				return errSourceChanged
			}
		}
		action, selection, err := p.action(old)
		out.Action = action
		if err != nil {
			if errors.Is(err, errSourceChanged) {
				return err
			}
			return fail("build", err)
		}
		if selection != nil {
			if !selection.SameInput(checked) || old != process {
				if attempts >= 2 {
					return errSourceChanged
				}
				if attempts == 0 {
					sourceID, remarks = p.old.DatabaseID, p.old.Remarks
					revision, err = currentSubscriptionRevision(p.old)
					if err != nil {
						return fail("build", err)
					}
				}
				attempts++
				candidate.Close()
				candidate, buildErr = selection.PrepareWith(subscriptionBuilder(ctx))
				checked, process = selection, old
				if buildErr == nil {
					testErr = testSubscriptionUnlocked(ctx, candidate)
				}
				continue
			}
			if buildErr != nil {
				return fail("build", buildErr)
			}
			if testErr != nil {
				return fail("preflight", testErr)
			}
		}
		if err = p.publish(ctx, old, &out.Publication, candidate); err != nil {
			if errors.Is(err, v2ray.ErrCoreInputsChanged) && out.FailedAt == "" {
				return errSourceChanged
			}
			if out.FailedAt == "" {
				return err
			}
			return &publicationError{out.Publication, err}
		}
		out.reloaded = action == "replace"
		out.delta = p.delta
		AutoBackup()
		return nil
	}
}
