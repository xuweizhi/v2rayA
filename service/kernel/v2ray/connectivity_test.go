package v2ray

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

func connectivityTemplate(count int) *Template {
	t := &Template{
		Setting:       &configure.Setting{Transparent: configure.TransparentProxy, TransparentType: configure.TransparentTun},
		serverInfoMap: make(map[string]*serverInfo),
	}
	for i := 1; i <= count; i++ {
		tag := fmt.Sprintf("node-%d", i)
		t.OutboundTags = append(t.OutboundTags, tag)
		t.serverInfoMap[tag] = &serverInfo{Info: &serverObj.V2Ray{Add: tag + ".invalid", Port: "443"}}
	}
	return t
}

// Fake time makes the one-second dial and five-second round deadlines exact.
func TestConnectivityReachesSixthNodeAndReusesSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tmpl := connectivityTemplate(6)
		tags := slices.Clone(tmpl.OutboundTags)
		probe := newConnectivityProbe(tmpl)
		var attempts, active, canceled atomic.Int32
		probe.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			attempts.Add(1)
			if active.Add(1) > connectivityParallelism {
				t.Error("too many simultaneous dials")
			}
			defer active.Add(-1)
			if address == "node-6.invalid:443" {
				time.Sleep(50 * time.Millisecond)
				a, b := net.Pipe()
				b.Close()
				return a, nil
			}
			select {
			case <-ctx.Done():
				canceled.Add(1)
				return nil, ctx.Err()
			case <-time.After(time.Second):
				return nil, context.DeadlineExceeded
			}
		}
		start := time.Now()
		if result := probe.checkTargets(t.Context()); result != connectivityOnline {
			t.Fatalf("did not reach the healthy sixth node: %v", result)
		}
		if elapsed := time.Since(start); elapsed >= 2*time.Second || canceled.Load() == 0 || active.Load() != 0 {
			t.Fatalf("slow dials still running: elapsed=%v canceled=%d active=%d", elapsed, canceled.Load(), active.Load())
		}
		attempts.Store(0)
		if probe.checkTargets(t.Context()) != connectivityOnline || attempts.Load() != 1 {
			t.Fatal("did not prefer the last working node")
		}
		if !slices.Equal(tags, tmpl.OutboundTags) || newConnectivityProbe(tmpl).targets[0].address != "node-1.invalid:443" {
			t.Fatal("probe changed the running template or another monitor's order")
		}
		// If the previous winner goes down, the original first node is still eligible.
		probe.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			if address == "node-1.invalid:443" {
				return nil, fmt.Errorf("connection reset: %w", syscall.ECONNREFUSED)
			}
			return nil, context.DeadlineExceeded
		}
		if probe.checkTargets(t.Context()) != connectivityOnline {
			t.Fatal("did not fail over after the last working node became unreachable")
		}
	})
}

func TestConnectivityResumesIncompleteRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		probe := newConnectivityProbe(connectivityTemplate(25))
		var first atomic.Int32
		probe.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			switch address {
			case "node-1.invalid:443":
				first.Add(1)
			case "node-25.invalid:443":
				return nil, syscall.ECONNREFUSED
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Second):
				return nil, context.DeadlineExceeded
			}
		}
		start := time.Now()
		if probe.checkTargets(t.Context()) != connectivityPending || time.Since(start) != connectivityCheckTimeout {
			t.Fatal("a partial round must respect its budget and remain inconclusive")
		}
		if probe.checkTargets(t.Context()) != connectivityOnline || first.Load() != 1 {
			t.Fatal("the next round repeated the failed prefix or missed the last node")
		}
		probe.dial = func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("unreachable")
		}
		if probe.checkTargets(t.Context()) != connectivityOffline {
			t.Fatal("a complete failure must still detect a real outage")
		}
	})
}

func TestConnectivityLocalOnlyAndSharedUDPTargets(t *testing.T) {
	tmpl := connectivityTemplate(0)
	for _, host := range []string{"", "localhost", "127.0.0.2", "0.0.0.0", "::1", "::"} {
		tmpl.OutboundTags = append(tmpl.OutboundTags, host)
		tmpl.serverInfoMap[host] = &serverInfo{Info: &serverObj.V2Ray{Add: host, Port: "443"}}
	}
	tmpl.OutboundTags = append(tmpl.OutboundTags, "missing", "empty")
	tmpl.serverInfoMap["empty"] = &serverInfo{}
	probe := newConnectivityProbe(tmpl)
	if len(probe.targets) != 0 || probe.checkTargets(t.Context()) != connectivityOnline {
		t.Fatal("local-only configuration was treated as unreachable")
	}
	tmpl.OutboundTags = append(tmpl.OutboundTags, "tcp", "udp")
	tmpl.serverInfoMap["tcp"] = &serverInfo{Info: &serverObj.V2Ray{Add: "2001:db8::1", Port: "443"}}
	tmpl.serverInfoMap["udp"] = &serverInfo{Info: &serverObj.Hysteria2{Server: "2001:db8::1", Port: 443}}
	probe = newConnectivityProbe(tmpl)
	if len(probe.targets) != 1 || probe.targets[0].address != "[2001:db8::1]:443" {
		t.Fatalf("unexpected targets: %v", probe.targets)
	}
	var calls []string
	probe.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		calls = append(calls, network)
		if network == "udp" {
			a, b := net.Pipe()
			b.Close()
			return a, nil
		}
		return nil, context.DeadlineExceeded
	}
	if probe.checkTargets(t.Context()) != connectivityOnline || !slices.Equal(calls, []string{"tcp", "udp"}) {
		t.Fatalf("lost the UDP fallback for a shared endpoint: %v", calls)
	}
}

func TestConnectivityOnlyChangesRulesAfterConclusiveChecks(t *testing.T) {
	isolatedNodeDB(t)
	write, clean, pause := writeTransparentProxyRulesFn, deleteTransparentProxyRulesFn, deleteTransparentProxyRulesKeepSystemProxyFn
	t.Cleanup(func() {
		writeTransparentProxyRulesFn, deleteTransparentProxyRulesFn, deleteTransparentProxyRulesKeepSystemProxyFn = write, clean, pause
	})
	var pauses, resumes int
	writeTransparentProxyRulesFn = func(*Template) error { resumes++; return nil }
	deleteTransparentProxyRulesFn = func() {}
	deleteTransparentProxyRulesKeepSystemProxyFn = func() { pauses++ }

	proc := &Process{template: connectivityTemplate(2)}
	m := &CoreProcessManager{p: proc, startGen: 1}
	for _, tc := range []struct {
		result          connectivityResult
		paused          bool
		pauses, resumes int
	}{
		{connectivityPending, false, 0, 0},
		{connectivityOffline, true, 1, 0},
		{connectivityPending, true, 1, 0},
		{connectivityOffline, true, 1, 0},
		{connectivityOnline, false, 1, 1},
		{connectivityOnline, false, 1, 1},
	} {
		check := func(context.Context) connectivityResult { return tc.result }
		stop, result := m.syncConnectivityStateForGen(t.Context(), 1, proc, check)
		if stop || result != tc.result || m.NetworkPaused() != tc.paused || pauses != tc.pauses || resumes != tc.resumes {
			t.Fatalf("after %+v: stop=%v result=%v paused=%v pauses=%d resumes=%d", tc, stop, result, m.NetworkPaused(), pauses, resumes)
		}
	}
}

func TestConnectivityStopCancelsDials(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		probe := newConnectivityProbe(connectivityTemplate(12))
		var active, calls atomic.Int32
		probe.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			calls.Add(1)
			active.Add(1)
			defer active.Add(-1)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		m := &CoreProcessManager{connectivityStop: cancel}
		done := make(chan connectivityResult, 1)
		go func() { done <- probe.checkTargets(ctx) }()
		synctest.Wait()
		if active.Load() != connectivityParallelism {
			t.Fatalf("unexpected dial concurrency: %d", active.Load())
		}
		start := time.Now()
		m.mu.Lock()
		m.stopConnectivityMonitorLocked()
		m.mu.Unlock()
		if <-done != connectivityPending || active.Load() != 0 || calls.Load() != connectivityParallelism || time.Since(start) != 0 {
			t.Fatal("stopping the monitor did not cancel and drain all dials immediately")
		}
	})
}
