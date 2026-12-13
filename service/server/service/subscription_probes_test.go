package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

func TestChangedProbeRetryRejectsStaleNodes(t *testing.T) {
	resetJobTests(t)
	node := reviewNode(t, "fresh")
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, node.ServerObj.ExportToURL())
	}))
	defer srv.Close()
	if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: srv.URL}}); err != nil {
		t.Fatal(err)
	}
	_, finish, err := beginProbeRun(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	j, err := StartSubscriptionUpdate("owner", SubscriptionUpdateRequest{SubscriptionIDs: []int64{configure.GetSubscription(0).DatabaseID}, ProbeMode: "changed", RequestKey: "busy"})
	if err != nil {
		finish()
		t.Fatal(err)
	}
	j = awaitUpdate(t, j.JobID)
	finish()
	if !j.CanRetry || j.State != "partial" || j.Probe.Planned != 1 || j.Probe.Reason != "probe_busy" || j.Sources[0].State != "succeeded" {
		t.Fatal(j)
	}
	sub := configure.GetSubscription(0)
	sub.Servers[0] = reviewNode(t, "different")
	if err = configure.SetSubscription(0, sub); err != nil {
		t.Fatal(err)
	}
	if _, err = RetrySubscriptionProbes("other", j.JobID); !errors.Is(err, errJobMissing) {
		t.Fatal(err)
	}
	if _, err = RetrySubscriptionProbes("owner", j.JobID); err != nil {
		t.Fatal(err)
	}
	j = awaitUpdate(t, j.JobID)
	if j.Probe.Skipped != 1 || j.Probe.Completed != 0 || j.CanRetry || j.Probe.Saved != 0 || requests.Load() != 1 {
		t.Fatal(j)
	}
	if _, err = RetrySubscriptionProbes("owner", j.JobID); err == nil {
		t.Fatal("retried completed probes")
	}
}

func TestChangedProbesWithRealCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_TEST_CORE")
	if bin == "" {
		t.Skip("set V2RAYA_TEST_CORE for the isolated core test")
	}
	resetJobTests(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite = true
	env.CoreStartupTimeout = 4
	env.V2rayBin = bin
	env.V2rayAssetsDirectory = t.TempDir()
	var downloads, probes atomic.Int32
	var stall atomic.Bool
	blocked := make(chan struct{}, 1)
	relay := func(name string) configure.ServerRaw {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodConnect {
				t.Error("not CONNECT")
				return
			}
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			_, _ = io.WriteString(rw, "HTTP/1.1 200 OK\r\n\r\n")
			_ = rw.Flush()
			req, err := http.ReadRequest(rw.Reader)
			if err != nil {
				return
			}
			defer req.Body.Close()
			probes.Add(1)
			if stall.Load() && name == "added" {
				select {
				case blocked <- struct{}{}:
				default:
				}
				_, _ = io.Copy(io.Discard, conn)
				return
			}
			_, _ = io.WriteString(rw, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
			_ = rw.Flush()
		}))
		t.Cleanup(s.Close)
		n, err := serverObj.NewFromLink("http", s.URL+"#"+name)
		if err != nil {
			t.Fatal(err)
		}
		return configure.ServerRaw{ServerObj: n}
	}
	changed, added, renamed := relay("stable"), relay("added"), relay("renamed")
	newProxy := changed.ServerObj.(*serverObj.HTTP)
	newProxy.Username, newProxy.Password = "fixture", "new-password"
	previous := *newProxy
	previous.Password = "old-password"
	oldChange := configure.ServerRaw{ServerObj: &previous, Latency: "91ms"}
	oldName := configure.ServerRaw{ServerObj: &serverObj.HTTP{Name: "before", Server: renamed.ServerObj.GetHostname(), Port: renamed.ServerObj.GetPort(), Protocol: "http"}, Latency: "15ms"}
	body := strings.Join([]string{changed.ServerObj.ExportToURL(), added.ServerObj.ExportToURL(), renamed.ServerObj.ExportToURL()}, "\n")
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { downloads.Add(1); _, _ = io.WriteString(w, body) }))
	defer src.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: src.URL, Servers: []configure.ServerRaw{oldName, oldChange}}}))
	req := SubscriptionUpdateRequest{SubscriptionIDs: []int64{configure.GetSubscription(0).DatabaseID}, RequestKey: "probe", ProbeMode: "changed"}
	stall.Store(true)
	j, err := startSubscriptionUpdate("owner", req, "http://192.0.2.1:8800/test")
	check(err)
	select {
	case <-blocked:
	case <-time.After(7 * time.Second):
		status, _ := SubscriptionUpdate("owner", j.JobID)
		t.Fatalf("did not reach probe: %+v", status)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		status, err := SubscriptionUpdate("owner", j.JobID)
		check(err)
		if status.Probe.Completed == 1 && status.Probe.Saved == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	j, err = CancelSubscriptionUpdate("owner", j.JobID)
	check(err)
	if j.State != "cancelled" || !j.CanRetry || j.Probe.Planned != 2 || j.Probe.Completed != 1 || j.Probe.Saved != 0 {
		t.Fatalf("%+v", j)
	}
	servers := configure.GetSubscription(0).Servers
	if servers[0].Latency != "" || servers[1].Latency != "" || servers[2].Latency != "15ms" {
		t.Fatal("partial write")
	}
	stall.Store(false)
	_, err = RetrySubscriptionProbes("owner", j.JobID)
	check(err)
	if _, err = RetrySubscriptionProbes("owner", j.JobID); err == nil {
		t.Fatal("duplicate retry")
	}
	j = awaitUpdate(t, j.JobID)
	if j.State != "succeeded" || j.Probe.Planned != 2 || j.Probe.Completed != 2 || j.Probe.Saved != 2 || j.Probe.Succeeded != 2 || j.CanRetry || j.Sources[0].Changed != 1 || j.Sources[0].Added != 1 || downloads.Load() != 1 || probes.Load() != 4 {
		t.Fatalf("%+v / downloads=%d / probes=%d", j, downloads.Load(), probes.Load())
	}
	servers = configure.GetSubscription(0).Servers
	if servers[0].LatencyMeta == nil || servers[1].LatencyMeta == nil || servers[2].Latency != "15ms" {
		t.Fatal("wrong targets")
	}
	req.RequestKey = "unchanged"
	j, err = startSubscriptionUpdate("owner", req, "http://192.0.2.1:8800/test")
	check(err)
	j = awaitUpdate(t, j.JobID)
	if j.Probe.Planned != 0 || j.State != "succeeded" || probes.Load() != 4 {
		t.Fatal(j)
	}

	t.Run("partial batch keeps failed source and updates announcement", func(t *testing.T) {
		stable := relay("unchanged")
		stable.Latency = "21ms"
		others := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/b" {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Announce", "updated")
			_, _ = io.WriteString(w, stable.ServerObj.ExportToURL())
		}))
		defer others.Close()
		// Rewind A to the same credentials, names and latencies as before
		// the first round. B fails and C changes only its announcement.
		before := configure.GetSubscription(0)
		before.Servers = []configure.ServerRaw{oldName, oldChange}
		if err := configure.SetSubscription(0, before); err != nil {
			t.Fatal(err)
		}
		if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{
			{Address: others.URL + "/b", Servers: []configure.ServerRaw{stable}},
			{Address: others.URL + "/c", Servers: []configure.ServerRaw{stable}},
		}); err != nil {
			t.Fatal(err)
		}
		req := SubscriptionUpdateRequest{RequestKey: "partial", ProbeMode: "changed"}
		for _, sub := range configure.GetSubscriptions() {
			req.SubscriptionIDs = append(req.SubscriptionIDs, sub.DatabaseID)
		}
		count := probes.Load()
		job, err := startSubscriptionUpdate("owner", req, "http://192.0.2.1:8800/test")
		if err != nil {
			t.Fatal(err)
		}
		job = awaitUpdate(t, job.JobID)
		if len(job.Sources) != 3 || job.State != "partial" || job.ReloadCount != 0 || job.CanRetry ||
			job.Probe.Planned != 2 || job.Probe.Succeeded != 2 || job.Probe.Saved != 2 || probes.Load()-count != 2 {
			t.Fatalf("unexpected batch results: %+v", job)
		}
		a, b, c := job.Sources[0], job.Sources[1], job.Sources[2]
		if a.State != "succeeded" || a.Changed != 1 || a.Added != 1 || a.Probe.Saved != 2 ||
			b.State != "failed" || b.Reason != "HTTP 503" || b.Probe.Planned != 0 ||
			c.State != "succeeded" || c.Probe.Planned != 0 || c.Changed != 0 || c.Added != 0 {
			t.Fatalf("unexpected source results: %+v", job.Sources)
		}
		all := configure.GetSubscriptions()
		if all[0].Servers[2].Latency != "15ms" || all[0].Servers[2].ServerObj.GetName() != "renamed" ||
			all[1].Servers[0].Latency != "21ms" || all[1].Servers[0].ServerObj.GetName() != "unchanged" ||
			all[2].Extra.Announce != "updated" || all[2].Servers[0].Latency != "21ms" {
			t.Fatal("unexpected published measurements or announcement")
		}
	})
}

func TestProbeBudgetRejectsConcurrentRun(t *testing.T) {
	_, end, err := beginProbeRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	if _, _, err = TestHttpLatencyContext(t.Context(), nil, time.Second, 1, false, ""); !errors.Is(err, errProbeBusy) {
		t.Fatal(err)
	}
}
