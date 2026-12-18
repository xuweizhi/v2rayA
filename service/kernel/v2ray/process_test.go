package v2ray

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/db/configure"
)

func TestProcessCloseMarksExpectedStopBeforeCancel(t *testing.T) {
	process := &Process{template: &Template{}}
	process.procCancel = func() {
		if !process.expectedStop.Load() {
			t.Fatal("expected stop must be recorded before canceling the core")
		}
	}

	if err := process.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if !process.expectedStop.Load() {
		t.Fatal("Close() did not record the expected stop")
	}
}

func TestRecoveryProbeCannotResumeStoppedGeneration(t *testing.T) {
	isolatedNodeDB(t)
	origWrite, origDelete := writeTransparentProxyRulesFn, deleteTransparentProxyRulesFn
	defer func() {
		writeTransparentProxyRulesFn, deleteTransparentProxyRulesFn = origWrite, origDelete
	}()
	started, release := make(chan struct{}), make(chan struct{})
	probe := func(context.Context) connectivityResult { close(started); <-release; return connectivityOnline }
	var writes atomic.Int32
	writeTransparentProxyRulesFn = func(*Template) error { writes.Add(1); return nil }
	deleteTransparentProxyRulesFn = func() {}
	tmpl := &Template{Setting: &configure.Setting{Transparent: configure.TransparentProxy, TransparentType: configure.TransparentTun}}
	p := &Process{template: tmpl}
	m := &CoreProcessManager{p: p, startGen: 1, networkPaused: true}
	done := make(chan bool, 1)
	go func() { stop, _ := m.syncConnectivityStateForGen(t.Context(), 1, p, probe); done <- stop }()
	<-started
	m.Stop(true)
	close(release)
	select {
	case stop := <-done:
		if !stop || writes.Load() != 0 || m.ServiceRunning() {
			t.Fatal("a completed probe resumed stale transparent rules")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("recovery remained blocked after stop")
	}
}
