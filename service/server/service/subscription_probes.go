package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

type ProbeProgress struct {
	Planned   int    `json:"planned"`
	Completed int    `json:"completed"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
	Saved     int    `json:"saved"`
	Skipped   int    `json:"skipped"`
	Reason    string `json:"reason,omitempty"`
}

func RetrySubscriptionProbes(owner, id string) (SubscriptionUpdateStatus, error) {
	updates.Lock()
	defer updates.Unlock()
	var status SubscriptionUpdateStatus
	j := findJobLocked(owner, id)
	if j == nil {
		return status, errJobMissing
	}
	if updates.active != nil {
		return status, errJobBusy
	}
	if !j.status.CanRetry || len(j.pending) == 0 {
		return status, errors.New("no_pending_probes")
	}
	run, err := beginSubscriptionRun(context.Background())
	if err != nil {
		return status, err
	}
	updates.history = slices.DeleteFunc(updates.history, func(other *subscriptionJob) bool { return other == j })
	j.run, j.done = run, make(chan struct{})
	j.status.State = "probing"
	j.status.FinishedAt = 0
	j.status.CanRetry = false
	j.status.Probe = ProbeProgress{Planned: len(j.pending)}
	for i := range j.status.Sources {
		s := &j.status.Sources[i]
		s.Probe = ProbeProgress{Planned: s.Probe.Planned}
	}
	updates.active = j
	go func() { defer j.complete(); j.probeChanges() }()
	return j.snapshot(), nil
}

func (p *ProbeProgress) record(latency string) {
	p.Completed++
	if ms, ok := strings.CutSuffix(latency, "ms"); ok {
		if value, err := strconv.Atoi(ms); err == nil && value >= 0 {
			p.Succeeded++
			return
		}
	}
	p.Failed++
	switch latency {
	case "TIMEOUT":
		p.Reason = "probe_timeout"
	case "subscription DNS lookup failed":
		p.Reason = "probe_dns"
	default:
		p.Reason = "node_failed"
	}
}

func (j *subscriptionJob) probeFailure(reason string) {
	updates.Lock()
	defer updates.Unlock()
	j.status.Probe.Reason = reason
	for i := range j.status.Sources {
		p := &j.status.Sources[i].Probe
		if p.Planned > 0 {
			p.Reason = reason
		}
	}
}

// Keep retry identities only until the transaction succeeds. A busy probe
// slot or an interrupted round must never trigger a second provider download.
func (j *subscriptionJob) probeChanges() {
	updates.Lock()
	if len(j.pending) == 0 || j.run.ctx.Err() != nil {
		updates.Unlock()
		return
	}
	j.status.State = "probing"
	perSource := map[int64]*ProbeProgress{}
	for i := range j.status.Sources {
		s := &j.status.Sources[i]
		perSource[s.SourceID] = &s.Probe
	}
	updates.Unlock()
	ctx, finish, err := beginProbeRun(j.run.ctx)
	if err != nil {
		j.probeFailure("probe_busy")
		return
	}
	defer finish()
	targets, setting, err := snapshotProbeRefs(ctx, j.pending)
	if err != nil {
		j.probeFailure("probe_failed")
		return
	}
	if len(targets) > 0 {
		err = measureHTTP(ctx, targets, setting, 32, 8*time.Second, j.probeURL, func(target *latencyTarget) {
			updates.Lock()
			defer updates.Unlock()
			j.status.Probe.record(target.which.Latency)
			perSource[target.identity.subscription].record(target.which.Latency)
		})
		if err != nil {
			if ctx.Err() == nil {
				j.probeFailure("probe_failed")
			}
			return
		}
		if _, err = saveProbeResults(ctx, targets); err != nil {
			if ctx.Err() == nil {
				j.probeFailure("save_failed")
			}
			return
		}
	}
	updates.Lock()
	defer updates.Unlock()
	for _, t := range targets {
		if t.saved {
			j.status.Probe.Saved++
			perSource[t.identity.subscription].Saved++
		}
	}
	for _, p := range perSource {
		p.Skipped = p.Planned - p.Saved
		if p.Skipped > 0 {
			p.Reason = "probe_changed"
			j.status.Probe.Skipped += p.Skipped
			j.status.Probe.Reason = p.Reason
		}
	}
	j.pending = nil
}
