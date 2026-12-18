package service

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

func resetJobTests(t *testing.T) {
	t.Helper()
	resetReviewDB(t)
	updates.Lock()
	updates.history = nil
	updates.Unlock()
	t.Cleanup(func() {
		StopSubscriptionUpdates()
		resumeSubscriptionUpdates()
		updates.Lock()
		updates.history = nil
		updates.Unlock()
	})
}
func awaitUpdate(t *testing.T, id string) SubscriptionUpdateStatus {
	t.Helper()
	updates.Lock()
	job := findJobLocked("owner", id)
	updates.Unlock()
	if job == nil {
		t.Fatal("missing job")
	}
	select {
	case <-job.done:
	case <-time.After(20 * time.Second):
		t.Fatal("job did not finish")
	}
	status, err := SubscriptionUpdate("owner", id)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func TestUpdateJobPartialAndIdempotent(t *testing.T) {
	resetJobTests(t)
	old := reviewNode(t, "old")
	old.ServerObj.SetName("stable")
	renamed := reviewNode(t, "same")
	renamed.ServerObj.SetName("before")
	changed := reviewNode(t, "changed")
	changed.ServerObj.SetName("stable")
	next := reviewNode(t, "same")
	next.ServerObj.SetName("after")
	added := reviewNode(t, "new")
	a := strings.Join([]string{changed.ServerObj.ExportToURL(), next.ServerObj.ExportToURL(), added.ServerObj.ExportToURL()}, "\n")
	b := reviewNode(t, "unchanged")
	c := "#announce: updated\n" + b.ServerObj.ExportToURL()
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		switch r.URL.Path {
		case "/a":
			_, _ = io.WriteString(w, a)
		case "/b":
			http.Error(w, "confidential", 503)
		case "/c":
			_, _ = io.WriteString(w, c)
		}
	}))
	defer srv.Close()
	var inputs []*configure.SubscriptionRaw
	for i, k := range []string{"a", "b", "c"} {
		sub := &configure.SubscriptionRaw{Address: srv.URL + "/" + k + "?token=secret", AutoSelect: true, Servers: []configure.ServerRaw{b},
			Extra: configure.SubscriptionExtra{UpdateIntervalHour: 72, LastUpdateTime: time.Now().Unix()}}
		if i == 0 {
			sub.Servers = []configure.ServerRaw{old, renamed}
		}
		inputs = append(inputs, sub)
	}
	if err := configure.AppendSubscriptions(inputs); err != nil {
		t.Fatal(err)
	}
	subs := configure.GetSubscriptions()
	req := SubscriptionUpdateRequest{SubscriptionIDs: []int64{subs[0].DatabaseID, subs[1].DatabaseID, subs[0].DatabaseID, subs[2].DatabaseID}, RequestKey: "first"}
	job, err := StartSubscriptionUpdate("owner", req)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "queued" || len(job.Sources) != 3 {
		t.Fatalf("initial: %+v", job)
	}
	job = awaitUpdate(t, job.JobID)
	if job.State != "partial" || job.ReloadCount != 0 || job.Sources[0].Added != 1 || job.Sources[0].Changed != 1 || job.Sources[1].Reason != "HTTP 503" || job.Sources[2].Added != 0 || job.Sources[2].Changed != 0 {
		t.Fatalf("wrong summary: %+v", job)
	}
	if configure.GetSubscription(2).Extra.Announce != "updated" || configure.GetSubscription(1).Servers[0].ServerObj.GetName() != "unchanged" || configure.GetConnectedServers().Len() != 0 || v2ray.ProcessManager.Running() {
		t.Fatal("changed failed source or invoked auto-selection")
	}
	same, err := StartSubscriptionUpdate("owner", req)
	if err != nil || same.JobID != job.JobID || count.Load() != 3 {
		t.Fatal("redelivered request ran twice")
	}
	req.SubscriptionIDs = req.SubscriptionIDs[:1]
	if _, err = StartSubscriptionUpdate("owner", req); !errors.Is(err, errKeyConflict) {
		t.Fatal(err)
	}
	if _, err = SubscriptionUpdate("other", job.JobID); !errors.Is(err, errJobMissing) || len(SubscriptionUpdates("other")) != 0 {
		t.Fatal("cross-account status")
	}
	if _, err = CancelSubscriptionUpdate("other", job.JobID); !errors.Is(err, errJobMissing) {
		t.Fatal(err)
	}
	body, _ := json.Marshal(job)
	for _, value := range []string{"confidential", "secret", "token", "http:", "00000000", "unchanged", "stable"} {
		if strings.Contains(string(body), value) {
			t.Fatalf("data leaked in summary: %s", body)
		}
	}
}

func TestUpdateJobCancelAndShutdown(t *testing.T) {
	for _, mode := range []string{"cancel", "shutdown", "mixed"} {
		t.Run(mode, func(t *testing.T) {
			resetJobTests(t)
			started := make(chan struct{})
			cancelled := make(chan struct{})
			node := reviewNode(t, "ok").ServerObj.ExportToURL()
			var after atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/block":
					close(started)
					select {
					case <-r.Context().Done():
						close(cancelled)
					case <-time.After(5 * time.Second):
					}
				case "/failed":
					http.Error(w, "private", 503)
				case "/after":
					after.Add(1)
				default:
					_, _ = io.WriteString(w, node)
				}
			}))
			t.Cleanup(srv.Close)
			parts := []string{"/before", "/block", "/after"}
			if mode == "mixed" {
				parts = []string{"/before", "/failed", "/block"}
			}
			for _, part := range parts {
				if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: srv.URL + part, Extra: configure.SubscriptionExtra{DownloadStrategy: "preferDirect"}}}); err != nil {
					t.Fatal(err)
				}
			}
			subs := configure.GetSubscriptions()
			req := SubscriptionUpdateRequest{SubscriptionIDs: []int64{subs[0].DatabaseID, subs[1].DatabaseID, subs[2].DatabaseID}, RequestKey: "cancel"}
			job, err := StartSubscriptionUpdate("owner", req)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("no download")
			}
			if jobs := SubscriptionUpdates("owner"); len(jobs) != 1 || jobs[0].State != "updating" || jobs[0].Sources[0].State != "succeeded" {
				t.Fatal(jobs)
			}
			again, err := StartSubscriptionUpdate("owner", req)
			if err != nil || again.JobID != job.JobID {
				t.Fatal("duplicate request started another job")
			}
			req.RequestKey = "next"
			if _, err = StartSubscriptionUpdate("owner", req); !errors.Is(err, errJobBusy) {
				t.Fatal(err)
			}
			blocked := 1
			if mode == "mixed" {
				blocked = 2
			}
			if err = UpdateScheduledSubscription(blocked, subs[blocked].DatabaseID); !errors.Is(err, errSourceBusy) {
				t.Fatal(err)
			}
			if mode == "shutdown" {
				StopSubscriptionUpdates()
				if _, err = StartSubscriptionUpdate("owner", req); err == nil {
					t.Fatal("accepted work after shutdown")
				}
			} else {
				if _, err = CancelSubscriptionUpdate("owner", job.JobID); err != nil {
					t.Fatal(err)
				}
			}
			final, err := CancelSubscriptionUpdate("owner", job.JobID)
			want := "cancelled"
			if mode == "mixed" {
				want = "partial"
				if final.Sources[1].State != "failed" || final.Sources[1].Reason != "HTTP 503" {
					t.Fatal("cancellation hid failure")
				}
			}
			if err != nil || final.State != want || final.Sources[2].State != "cancelled" || after.Load() != 0 || len(configure.GetSubscription(0).Servers) != 1 {
				t.Fatalf("%+v %v", final, err)
			}
			select {
			case <-cancelled:
			case <-time.After(time.Second):
				t.Fatal("HTTP request still active")
			}
		})
	}
}

func TestUpdateJobSourceIdentity(t *testing.T) {
	resetJobTests(t)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	line := reviewNode(t, "replaced").ServerObj.ExportToURL()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/b" {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}
		_, _ = io.WriteString(w, line)
	}))
	defer srv.Close()
	for _, k := range []string{"a", "b", "c", "d"} {
		if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: srv.URL + "/" + k, Servers: []configure.ServerRaw{reviewNode(t, k)}}}); err != nil {
			t.Fatal(err)
		}
	}
	subs := configure.GetSubscriptions()
	j, err := StartSubscriptionUpdate("owner", SubscriptionUpdateRequest{SubscriptionIDs: []int64{subs[1].DatabaseID, subs[2].DatabaseID, subs[3].DatabaseID}, RequestKey: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no download")
	}
	err = WithMembershipLock(func() error {
		if err := configure.RemoveSubscriptions([]int{0}); err != nil {
			return err
		}
		sub := configure.GetSubscription(1)
		sub.Extra.UserAgent = "changed"
		if err := configure.SetSubscription(1, sub); err != nil {
			return err
		}
		return configure.RemoveSubscriptions([]int{2})
	})
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	final := awaitUpdate(t, j.JobID)
	if final.State != "partial" || final.Sources[0].State != "succeeded" || final.Sources[1].Reason != "changed" || final.Sources[2].Reason != "changed" || calls.Load() != 1 {
		t.Fatalf("%+v %d", final, calls.Load())
	}
	if configure.GetSubscription(0).Servers[0].ServerObj.GetName() != "replaced" || configure.GetSubscription(1).Servers[0].ServerObj.GetName() != "c" {
		t.Fatal("positional write")
	}
}
