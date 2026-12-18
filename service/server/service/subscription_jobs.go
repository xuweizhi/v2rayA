package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

const jobLifetime = 30 * time.Minute
const jobLimit = 10

var (
	errJobMissing  = errors.New("job_not_found")
	errJobBusy     = errors.New("busy")
	errKeyConflict = errors.New("request_key_conflict")
)

type SubscriptionUpdateRequest struct {
	SubscriptionIDs []int64 `json:"subscriptionIDs"`
	ProbeMode       string  `json:"probeMode"`
	RequestKey      string  `json:"requestKey"`
}
type SourceUpdate struct {
	v2ray.Publication
	Probe    ProbeProgress `json:"probe"`
	SourceID int64         `json:"sourceID"`
	State    string        `json:"state"`
	Reason   string        `json:"reason,omitempty"`
	SubscriptionDelta
}
type SubscriptionUpdateStatus struct {
	Probe       ProbeProgress  `json:"probe"`
	CanRetry    bool           `json:"canRetry"`
	JobID       string         `json:"jobID"`
	State       string         `json:"state"`
	Sources     []SourceUpdate `json:"sources"`
	ReloadCount int            `json:"reloadCount"`
	ProbeMode   string         `json:"probeMode"`
	StartedAt   int64          `json:"startedAt"`
	FinishedAt  int64          `json:"finishedAt,omitempty"`
}

type subscriptionJob struct {
	probeURL string
	pending  []probeRef
	owner    string
	request  SubscriptionUpdateRequest
	status   SubscriptionUpdateStatus
	expires  time.Time
	run      *subscriptionRun
	done     chan struct{}
}

// The mutex protects the registry and mutable progress. Neither DB access,
// network operations nor waiting for another goroutine may hold it.
var updates struct {
	sync.Mutex
	active  *subscriptionJob
	history []*subscriptionJob
}

func (j *subscriptionJob) snapshot() SubscriptionUpdateStatus {
	s := j.status
	s.Sources = slices.Clone(s.Sources)
	return s
}

func pruneJobsLocked() {
	now := time.Now()
	updates.history = slices.DeleteFunc(updates.history, func(j *subscriptionJob) bool { return !j.expires.After(now) })
	if len(updates.history) > jobLimit {
		updates.history = slices.Delete(updates.history, jobLimit, len(updates.history))
	}
}

func jobsLocked(owner string) []*subscriptionJob {
	pruneJobsLocked()
	var jobs []*subscriptionJob
	if j := updates.active; j != nil && j.owner == owner {
		jobs = append(jobs, j)
	}
	for _, j := range updates.history {
		if j.owner == owner {
			jobs = append(jobs, j)
		}
	}
	return jobs
}
func findJobLocked(owner, id string) *subscriptionJob {
	for _, j := range jobsLocked(owner) {
		if j.status.JobID == id {
			return j
		}
	}
	return nil
}

func SubscriptionUpdates(owner string) []SubscriptionUpdateStatus {
	updates.Lock()
	defer updates.Unlock()
	statuses := []SubscriptionUpdateStatus{}
	for _, j := range jobsLocked(owner) {
		statuses = append(statuses, j.snapshot())
	}
	return statuses
}

func SubscriptionUpdate(owner, id string) (SubscriptionUpdateStatus, error) {
	updates.Lock()
	defer updates.Unlock()
	if j := findJobLocked(owner, id); j != nil {
		return j.snapshot(), nil
	}
	return SubscriptionUpdateStatus{}, errJobMissing
}

func CancelSubscriptionUpdate(owner, id string) (SubscriptionUpdateStatus, error) {
	updates.Lock()
	j := findJobLocked(owner, id)
	if j == nil {
		updates.Unlock()
		return SubscriptionUpdateStatus{}, errJobMissing
	}
	if j == updates.active {
		j.status.State = "cancelling"
		j.run.cancel()
		done := j.done
		updates.Unlock()
		<-done
		updates.Lock()
	}
	defer updates.Unlock()
	return j.snapshot(), nil
}

func checkUpdateRequestLocked(owner string, req SubscriptionUpdateRequest) (*subscriptionJob, error) {
	for _, j := range jobsLocked(owner) {
		if req.RequestKey != j.request.RequestKey {
			continue
		}
		if req.ProbeMode != j.request.ProbeMode || !slices.Equal(req.SubscriptionIDs, j.request.SubscriptionIDs) {
			return nil, errKeyConflict
		}
		return j, nil
	}
	if updates.active != nil {
		return nil, errJobBusy
	}
	return nil, nil
}

func updateInputs(ids []int64) ([]refreshOptions, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	subs, err := configure.ReadSubscriptions()
	if err != nil {
		return nil, err
	}
	positions, err := selectedSources(ids, subs)
	if err != nil {
		return nil, err
	}
	setting, err := readSetting()
	if err != nil {
		return nil, err
	}
	inputs := make([]refreshOptions, len(ids))
	for i, id := range ids {
		rev, err := subscriptionRevision(&subs[positions[id]], setting)
		if err != nil {
			return nil, err
		}
		inputs[i] = refreshOptions{sourceID: id, index: -1, expected: rev}
	}
	return inputs, nil
}

func StartSubscriptionUpdate(owner string, req SubscriptionUpdateRequest) (status SubscriptionUpdateStatus, err error) {
	return startSubscriptionUpdate(owner, req, HttpTestURL)
}

func startSubscriptionUpdate(owner string, req SubscriptionUpdateRequest, probeURL string) (status SubscriptionUpdateStatus, err error) {
	if req.ProbeMode == "" {
		req.ProbeMode = "none"
	}
	if (req.ProbeMode != "none" && req.ProbeMode != "changed") || strings.TrimSpace(req.RequestKey) == "" || len(req.RequestKey) > 128 || len(req.SubscriptionIDs) == 0 {
		return status, errors.New("invalid update request")
	}
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(req.SubscriptionIDs))
	for _, id := range req.SubscriptionIDs {
		if id <= 0 {
			return status, errors.New("invalid subscription ID")
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	req.SubscriptionIDs = ids
	updates.Lock()
	existing, err := checkUpdateRequestLocked(owner, req)
	if existing != nil {
		status = existing.snapshot()
	}
	updates.Unlock()
	if err != nil || existing != nil {
		return status, err
	}

	// A batch outlives the initiating HTTP request. The service owns it.
	run, err := beginSubscriptionRun(context.Background())
	if err != nil {
		return status, err
	}
	inputs, err := updateInputs(ids)
	if err != nil {
		run.finish()
		return status, err
	}
	updates.Lock()
	defer updates.Unlock()
	existing, err = checkUpdateRequestLocked(owner, req)
	if err != nil || existing != nil || run.ctx.Err() != nil {
		run.finish()
		if existing != nil {
			return existing.snapshot(), nil
		}
		if err == nil {
			err = run.ctx.Err()
		}
		return status, err
	}
	status = SubscriptionUpdateStatus{JobID: uuid.NewString(), State: "queued", StartedAt: time.Now().Unix(), ProbeMode: req.ProbeMode}
	for _, id := range ids {
		status.Sources = append(status.Sources, SourceUpdate{SourceID: id, State: "queued"})
	}
	j := &subscriptionJob{probeURL: probeURL, owner: owner, request: req, status: status, run: run, done: make(chan struct{})}
	updates.active = j
	go j.execute(inputs)
	return j.snapshot(), nil
}

func (j *subscriptionJob) execute(inputs []refreshOptions) {
	defer j.complete()
	for i, input := range inputs {
		updates.Lock()
		if j.run.ctx.Err() != nil {
			updates.Unlock()
			return
		}
		j.status.State = "updating"
		j.status.Sources[i].State = "updating"
		jobID := j.status.JobID
		updates.Unlock()
		outcome, err := j.run.refresh(input)
		if outcome.FailedAt != "" {
			// Only server-generated identifiers and the bounded publication
			// status are safe to correlate with the history returned to the UI.
			log.Warn("Subscription update job=%s source=%d stage=%s data=%s core=%s",
				jobID, input.sourceID, outcome.FailedAt, outcome.DataState, outcome.CoreState)
		}
		updates.Lock()
		source := &j.status.Sources[i]
		source.Publication = outcome.Publication
		if err == nil {
			source.State = "succeeded"
			source.SubscriptionDelta = outcome.delta
			if j.request.ProbeMode == "changed" {
				j.pending = append(j.pending, source.candidates...)
				source.Probe.Planned = len(source.candidates)
				j.status.Probe.Planned += source.Probe.Planned
			}
			source.candidates = nil
			if outcome.reloaded {
				j.status.ReloadCount++
			}
		} else if j.run.ctx.Err() != nil && !errors.Is(err, errSourcePublish) {
			source.State = "cancelled"
		} else {
			source.State = "failed"
			source.Reason = refreshReason(err)
		}
		updates.Unlock()
		if outcome.FailedAt == "rollback" || outcome.FailedAt == "stop" {
			return
		}
	}
	j.probeChanges()
}

func (j *subscriptionJob) complete() {
	updates.Lock()
	defer updates.Unlock()
	successes, failures := 0, 0
	for i, s := range j.status.Sources {
		switch s.State {
		case "succeeded":
			successes++
		case "failed":
			failures++
		case "updating", "queued":
			j.status.Sources[i].State = "cancelled"
		}
	}
	switch {
	case failures > 0 && successes == 0:
		j.status.State = "failed"
	case failures > 0:
		j.status.State = "partial"
	case j.run.ctx.Err() != nil:
		j.status.State = "cancelled"
	case successes == 0:
		j.status.State = "failed"
	case successes != len(j.status.Sources) || j.status.Probe.Saved < j.status.Probe.Planned || j.status.Probe.Failed != 0:
		j.status.State = "partial"
	default:
		j.status.State = "succeeded"
	}
	j.status.CanRetry = len(j.pending) > 0
	now := time.Now()
	j.status.FinishedAt = now.Unix()
	j.expires = now.Add(jobLifetime)
	updates.active = nil
	updates.history = append([]*subscriptionJob{j}, updates.history...)
	pruneJobsLocked()
	time.AfterFunc(jobLifetime, func() { updates.Lock(); pruneJobsLocked(); updates.Unlock() })
	j.run.finish()
	j.run = nil
	close(j.done)
}
