package v2ray

import (
	"context"
	"errors"
	"time"
)

// RuntimeSnapshot is comparable and captures a single point in the main
// core's lifecycle. A network pause still owns a running child.
type RuntimeSnapshot struct {
	process    *Process
	retiring   *Process
	generation uint64
	Paused     bool
}

func (m *CoreProcessManager) RuntimeSnapshot() RuntimeSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return RuntimeSnapshot{process: m.p, retiring: m.retiring, generation: m.startGen, Paused: m.networkPaused}
}

func (s RuntimeSnapshot) Running() bool { return s.process != nil }
func (s RuntimeSnapshot) Template() *Template {
	if s.process == nil {
		return nil
	}
	return s.process.template
}

func (s RuntimeSnapshot) exited() bool {
	if s.process == nil {
		return false
	}
	select {
	case <-s.process.done:
		return true
	default:
		return false
	}
}

func (m *CoreProcessManager) StateSince(old RuntimeSnapshot) string {
	now := m.RuntimeSnapshot()
	switch {
	case !now.Running():
		if now.retiring != nil && now.retiring.done != nil {
			select {
			case <-now.retiring.done:
			default:
				return "unknown"
			}
		}
		return "stopped"
	case now.exited():
		return "unknown"
	case now.Paused:
		return "paused"
	case old == now:
		return "unchanged"
	default:
		return "running"
	}
}

// The manager removes a failed child from m.p before the reaper confirms
// its exit. Do not report stopped while it could still own listeners.
func (m *CoreProcessManager) failedActivationState(old RuntimeSnapshot) string {
	if p := m.RuntimeSnapshot().retiring; p != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.WaitUntilExit(ctx)
	}
	return m.StateSince(old)
}

// Publication is a bounded status for API results. It never holds a raw core
// error, generated configuration, source URL or child output.
type Publication struct {
	Action    string `json:"action,omitempty"`
	FailedAt  string `json:"failedAt,omitempty"`
	DataState string `json:"dataState,omitempty"`
	CoreState string `json:"coreState,omitempty"`
}

func (m *CoreProcessManager) startPrepared(c *PreparedCore) (string, error) {
	t := c.template
	c.template = nil // startLocked or the launched process is now responsible for Close.
	if err := m.startLocked(t); err != nil {
		return "start", err
	}
	if err := waitSiteReady(m.Process()); err != nil {
		m.stop(true)
		return "ready", err
	}
	return "", nil
}

// Publish serializes the last generation check, a short database transaction,
// child replacement and any compensating transaction. The caller owns the
// membership lock. Neither callback may reacquire either lock.
func (m *CoreProcessManager) Publish(ctx context.Context, old RuntimeSnapshot, result *Publication, c *PreparedCore, commit, restore func() error) error {
	m.lifecycle.Lock()
	defer m.lifecycle.Unlock()
	result.DataState = "unchanged"
	result.CoreState = m.StateSince(old)
	if old != m.RuntimeSnapshot() || old.exited() {
		return ErrCoreInputsChanged
	}
	switch result.Action {
	case "replace", "start":
		if c == nil || c.template == nil || c.deps.bin == "" || old.Paused || (result.Action == "replace") != old.Running() {
			return ErrCoreInputsChanged
		}
		if err := c.deps.validate(); err != nil {
			result.FailedAt = "preflight"
			return err
		}
	case "stop":
		if !old.Running() {
			return ErrCoreInputsChanged
		}
	case "save":
	default:
		return errors.New("invalid publication action")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if old.exited() {
		return ErrCoreInputsChanged
	}
	if err := commit(); err != nil {
		result.FailedAt = "commit"
		result.CoreState = m.StateSince(old)
		return err
	}
	result.DataState = "committed"
	// Cancellation can no longer interrupt application or rollback.
	switch result.Action {
	case "save":
		result.CoreState = m.StateSince(old)
		return nil
	case "stop":
		stopped := m.stopCurrentLocked(true)
		wait, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := stopped.WaitUntilExit(wait); err != nil {
			result.FailedAt = "stop"
			result.CoreState = "unknown"
			return err // Never reactivate a revoked last route.
		}
		result.CoreState = "stopped"
		return nil
	}
	stage, err := m.startPrepared(c)
	result.CoreState = m.StateSince(old)
	if err == nil && result.CoreState == "running" {
		return nil
	}
	if err == nil {
		stage, err = "ready", errors.New("core exited during publication")
		m.stop(true)
	}
	result.FailedAt = stage
	if rollbackErr := restore(); rollbackErr != nil {
		result.FailedAt = "rollback"
		result.DataState = "unknown"
		result.CoreState = m.failedActivationState(old)
		return errors.Join(err, rollbackErr)
	}
	result.DataState = "restored"
	if !old.Running() || m.Process() == old.process {
		result.CoreState = m.failedActivationState(old)
		return err
	}
	// startLocked waits for the retiring child before replacing it.
	previous, rollbackErr := NewTemplateFromConnectedServers(nil)
	if rollbackErr == nil {
		rollbackErr = m.startSiteTemplate(previous)
	}
	result.CoreState = m.failedActivationState(old)
	if rollbackErr != nil || result.CoreState != "running" {
		result.FailedAt = "rollback"
		return errors.Join(err, rollbackErr)
	}
	result.CoreState = "restored"
	return err
}
