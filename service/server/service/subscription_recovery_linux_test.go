package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/touch"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

// The real core validates the generated file. A wrapper provides a barrier
// after validation, without exposing a mock clock or process hooks in production.
func TestSubscriptionRecoveryWithMainCore(t *testing.T) {
	real := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if real == "" {
		t.Skip("requires disposable network and mount namespaces")
	}
	resetJobTests(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	write := func(name, data string) { t.Helper(); check(os.WriteFile(path(name), []byte(data), 0700)) }
	remove := func(name string) {
		t.Helper()
		if err := os.Remove(path(name)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	wait := func(name string) {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(path(name)); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("barrier not reached: %s", name)
	}
	t.Setenv("TEST_MAIN_CORE", real)
	write("core", `#!/bin/sh
set -eu
case " $* " in
 *" -test "*)
   "$TEST_MAIN_CORE" "$@"
   main="${2#--config=}"
   test "$(stat -c %a "$main")" = 600
   cp "$main" "$0.checked"
   printf x >>"$0.checks"
   if test -e "$0.reject"; then echo "SECRET-MUST-NOT-LEAK" >&2; exit 23; fi
   touch "$0.waiting"
   while test -e "$0.block"; do sleep 0.01; done
   exit 0 ;;
esac
if test "$1" = run && test -e "$0.fail-start"; then rm "$0.fail-start"; exit 1; fi
if test "$1" = run && test -e "$0.no-dns"; then
  rm "$0.no-dns"
  # Start the real API without the expected DNS listener.
  sed 's/"dns_module"/"omitted_for_test"/' "${2#--config=}" > "$0.nodns.json"
  exec "$TEST_MAIN_CORE" run --config="$0.nodns.json"
fi
exec "$TEST_MAIN_CORE" "$@"
`)
	write("hook", `#!/bin/sh
if test "$1" = "--stage=pre-start"; then
  phase=hold
  if ! test -e "$0.once"; then phase=restarting; fi
  if test -e "$0.$phase"; then
    touch "$0.$phase.entered"
    n=0
    while test -e "$0.$phase"; do
      n=$((n+1))
      test "$n" -lt 1000 || exit 1
      sleep 0.01
    done
  fi
  if test -e "$0.always"; then exit 1; fi
  if test -e "$0.once"; then rm "$0.once"; exit 1; fi
fi
`)
	env := conf.GetEnvironmentConfig()
	previous := *env
	defer func() { *env = previous }()
	env.V2rayBin, env.CoreHook, env.Lite, env.CoreStartupTimeout = path("core"), path("hook"), true, 5
	env.V2rayConfigDirectory = t.TempDir()
	env.Config = t.TempDir()
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")
	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		fmt.Fprint(w, "http://127.0.0.1:18102#active\nhttp://127.0.0.1:18103#spare")
	}))
	defer server.Close()
	var rows []configure.ServerRaw
	for _, address := range []string{"http://127.0.0.1:18101#active", "http://127.0.0.1:18103#spare"} {
		node, err := serverObj.NewFromLink("http", address)
		check(err)
		rows = append(rows, configure.ServerRaw{ServerObj: node})
	}
	check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: server.URL + "?token=SECRET-MUST-NOT-LEAK", Servers: rows}}))
	id := configure.GetSubscription(0).DatabaseID
	check(configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, ID: 1, Outbound: "proxy"}))
	settings := configure.NewSetting()
	settings.RulePortMode = configure.RoutingAMode
	settings.AutoBackup = false
	check(configure.SetSetting(settings))
	route := "default: proxy"
	check(configure.SetRoutingA(&route))
	check(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
	check(v2ray.UpdateV2RayConfig())
	defer func() {
		remove("core.block")
		p := v2ray.ProcessManager.Process()
		v2ray.ProcessManager.Stop(true)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		check(p.WaitUntilExit(ctx))
	}()
	old := v2ray.ProcessManager.Process()
	begin := func(key string) string {
		t.Helper()
		remove("core.waiting")
		status, err := StartSubscriptionUpdate("owner", SubscriptionUpdateRequest{SubscriptionIDs: []int64{id}, RequestKey: key})
		check(err)
		return status.JobID
	}
	result := func(key, phase, data, core string) {
		t.Helper()
		job := awaitUpdate(t, begin(key))
		s := job.Sources[0]
		raw, err := json.Marshal(job)
		check(err)
		if job.State != "failed" || job.ReloadCount != 0 || s.FailedAt != phase || s.DataState != data || s.CoreState != core || bytes.Contains(raw, []byte("SECRET-MUST-NOT-LEAK")) {
			t.Fatalf("%s unexpected job: %+v", key, job)
		}
		if configure.GetSubscription(0).Servers[0].ServerObj.GetPort() != 18101 {
			t.Fatal("failed publication lost the previous node")
		}
	}

	write("core.reject", "")
	result("rejected", "preflight", "unchanged", "unchanged")
	remove("core.reject")
	write("core.block", "")
	cancelJob := begin("cancel")
	wait("core.waiting")
	_, err := CancelSubscriptionUpdate("owner", cancelJob)
	check(err)
	if j := awaitUpdate(t, cancelJob); j.State != "cancelled" || j.Sources[0].State != "cancelled" {
		t.Fatalf("unexpected cancel: %+v", j)
	}
	if v2ray.ProcessManager.Process() != old {
		t.Fatal("cancellation interrupted core")
	}
	fragmentJob := begin("fragment")
	wait("core.waiting")
	check(os.WriteFile(filepath.Join(env.V2rayConfigDirectory, "later.json"), []byte("{}"), 0600))
	remove("core.block")
	if j := awaitUpdate(t, fragmentJob); j.Sources[0].FailedAt != "preflight" || j.Sources[0].CoreState != "unchanged" {
		t.Fatalf("applied stale files: %+v", j)
	}
	_, err = db.GetDB().Exec(`CREATE TRIGGER reject_publication BEFORE UPDATE ON subscriptions BEGIN SELECT RAISE(ABORT, 'SECRET-MUST-NOT-LEAK'); END`)
	check(err)
	result("db", "commit", "unchanged", "unchanged")
	_, err = db.GetDB().Exec("DROP TRIGGER reject_publication")
	check(err)
	if v2ray.ProcessManager.Process() != old {
		t.Fatal("commit failure interrupted the core")
	}

	// A change to the source URL while the child runs invalidates its
	// response. Only that child is discarded, and no new download starts.
	write("core.block", "")
	stale := begin("source-changed")
	wait("core.waiting")
	raw := configure.GetSubscription(0)
	patch := touch.Subscription{ID: 1, SourceID: id, Address: server.URL + "/next", Extra: raw.Extra}
	check(ModifySubscriptionRemark(patch))
	remove("core.block")
	if j := awaitUpdate(t, stale); j.Sources[0].Reason != "changed" || j.ReloadCount != 0 || configure.GetSubscription(0).Address != patch.Address || v2ray.ProcessManager.Process() != old {
		t.Fatalf("outdated download published: %+v", j)
	}

	// User switches to an unaffected member during preflight. Only save the
	// new data, without restarting or undoing the user's new selection.
	write("core.block", "")
	switched := begin("switch")
	wait("core.waiting")
	selectMember := func(index int) {
		t.Helper()
		check(ReplaceOutboundConnections("proxy", []configure.Which{{TYPE: configure.SubscriptionServerType, ID: index, Sub: 0}}))
	}
	selectMember(2)
	spare := v2ray.ProcessManager.Process()
	remove("core.block")
	if j := awaitUpdate(t, switched); j.State != "succeeded" || j.Sources[0].Action != "save" || j.ReloadCount != 0 || v2ray.ProcessManager.Process() != spare || configure.GetConnectedServers().Get()[0].ID != 2 {
		t.Fatalf("lost manual switch: %+v", j)
	}
	// Restore the fixture while the spare is still selected.
	raw = configure.GetSubscription(0)
	raw.Servers = rows
	check(configure.SetSubscription(0, raw))
	selectMember(1)

	write("core.fail-start", "")
	result("early-exit", "start", "restored", "restored")
	write("core.no-dns", "")
	result("no-dns", "ready", "restored", "restored")
	write("hook.once", "")
	result("recovered", "start", "restored", "restored")
	if v2ray.ProcessManager.Process() == old || !v2ray.ProcessManager.Running() {
		t.Fatal("previous service not restarted")
	}
	// Hold activation after commit. A manual snapshot may be requested
	// synchronously by the hook itself. A timer already queued must wait.
	settings.AutoBackup = true
	check(configure.SetSetting(settings))
	defer automaticBackups.schedule(nil)
	defer remove("hook.hold")
	defer remove("hook.restarting")
	write("hook.once", "")
	write("hook.hold", "")
	write("hook.restarting", "")
	held := begin("backup-window")
	wait("hook.hold.entered")
	if configure.GetSubscription(0).Servers[0].ServerObj.GetPort() != 18102 {
		t.Fatal("candidate not visible at activation barrier")
	}
	if _, err := CreateBackup(); err == nil {
		t.Fatal("allowed a snapshot of an unconfirmed activation")
	}
	// Cancellation is immediate during preflight (above). After the write
	// has committed, it must instead wait for the full recovery result.
	updates.Lock()
	committed := findJobLocked("owner", held)
	if committed == nil || committed.run == nil {
		updates.Unlock()
		t.Fatal("expected an active committed job")
	}
	cancelRequested := committed.run.ctx.Done()
	updates.Unlock()
	cancelResult := make(chan error, 1)
	go func() {
		_, err := CancelSubscriptionUpdate("owner", held)
		cancelResult <- err
	}()
	select {
	case <-cancelRequested:
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation request blocked during activation")
	}
	AutoBackup()
	drained := make(chan struct{})
	go func() { FlushAutoBackup(); close(drained) }()
	select {
	case <-drained:
		t.Fatal("backup queue drained before publication settled")
	case <-time.After(100 * time.Millisecond):
	}
	remove("hook.hold")
	// Restoring the old database is sufficient. A slow restart of the
	// previous process must not keep an unrelated backup waiting.
	wait("hook.restarting.entered")
	select {
	case <-drained:
	case <-time.After(3 * time.Second):
		t.Fatal("backup queue waited for the previous process to restart")
	}
	select {
	case <-cancelResult:
		t.Fatal("cancel returned before recovery completed")
	default:
	}
	remove("hook.restarting")
	if got := awaitUpdate(t, held); got.State != "failed" || got.Sources[0].DataState != "restored" || got.Sources[0].CoreState != "restored" {
		t.Fatalf("failed to roll back held candidate: %+v", got)
	}
	check(<-cancelResult)
	backups, err := ListBackups()
	check(err)
	if len(backups) != 1 {
		t.Fatalf("expected one queued snapshot, got %d", len(backups))
	}
	file, err := BackupPath(backups[0].Name)
	check(err)
	snapshot, err := db.OpenStandalone("file:" + file + "?mode=ro&immutable=1")
	check(err)
	var savedPort int
	check(snapshot.QueryRow("SELECT json_extract(config_json,'$.serverObj.port') FROM servers WHERE sub_id=? AND sort=0", id).Scan(&savedPort))
	check(snapshot.Close())
	if savedPort != 18101 {
		t.Fatalf("snapshot retained rejected port %d", savedPort)
	}
	settings.AutoBackup = false
	check(configure.SetSetting(settings))
	automaticBackups.schedule(nil)
	write("hook.always", "")
	result("recovery-failed", "rollback", "restored", "stopped")
	remove("hook.always")
	check(v2ray.UpdateV2RayConfig())

	write("core.block", "")
	remove("core.checks")
	count := downloads.Load()
	measured := begin("measurement")
	wait("core.waiting")
	membershipMu.Lock()
	source := configure.GetSubscription(0)
	source.Servers[1].Latency = "19ms"
	source.Remarks = "retained remark"
	err = configure.SetSubscription(0, source)
	membershipMu.Unlock()
	check(err)
	remove("core.block")
	if j := awaitUpdate(t, measured); j.State != "succeeded" || j.ReloadCount != 1 {
		t.Fatalf("measurement invalidated publish: %+v", j)
	}
	if attempts, err := os.ReadFile(path("core.checks")); err != nil || string(attempts) != "x" || downloads.Load() != count+1 || configure.GetSubscription(0).Remarks != "retained remark" {
		t.Fatal("remarks or measurements triggered a new download, repeated validation, or lost update")
	}
	if got := configure.GetSubscription(0).Servers[1].Latency; got != "19ms" {
		t.Errorf("lost latest latency %q", got)
	}
	checked, err := os.ReadFile(path("core.checked"))
	check(err)
	applied, err := os.ReadFile(filepath.Join(env.Config, "config.json"))
	check(err)
	if !bytes.Equal(checked, applied) {
		t.Fatal("applied bytes did not match checked bytes")
	}

	resetOld := func() {
		t.Helper()
		raw := configure.GetSubscription(0)
		raw.Servers = rows
		check(configure.SetSubscription(0, raw))
		check(v2ray.UpdateV2RayConfig())
	}
	resetOld()
	write("core.block", "")
	remove("core.checks")
	count = downloads.Load()
	changed := begin("routing-updated")
	wait("core.waiting")
	membershipMu.Lock()
	route = "default: direct"
	err = configure.SetRoutingA(&route)
	membershipMu.Unlock()
	check(err)
	remove("core.block")
	if j := awaitUpdate(t, changed); j.State != "succeeded" || j.ReloadCount != 1 || v2ray.ProcessManager.GetRunningTemplate().HasPendingRuleChanges() {
		t.Fatalf("stale routing settings: %+v", j)
	}
	if checks, err := os.ReadFile(path("core.checks")); err != nil || string(checks) != "xx" || downloads.Load() != count+1 {
		t.Fatal("routing change should revalidate once with no repeated download")
	}

	resetOld()
	write("core.block", "")
	stopped := begin("stopped")
	wait("core.waiting")
	old = v2ray.ProcessManager.Process()
	check(StopV2ray())
	check(old.WaitUntilExit(t.Context()))
	remove("core.block")
	if j := awaitUpdate(t, stopped); j.State != "succeeded" || j.Sources[0].Action != "save" || j.Sources[0].CoreState != "stopped" || v2ray.ProcessManager.Running() {
		t.Fatalf("manual stop undone after preflight: %+v", j)
	}

	// A stop followed by a manual restart is a new generation even when
	// the user selected the same members. The first check no longer applies.
	resetOld()
	write("core.block", "")
	remove("core.checks")
	count = downloads.Load()
	restarted := begin("restarted")
	wait("core.waiting")
	check(StopV2ray())
	check(StartV2ray())
	newGeneration := v2ray.ProcessManager.Process()
	remove("core.block")
	if j := awaitUpdate(t, restarted); j.State != "succeeded" || j.ReloadCount != 1 || j.Sources[0].Action != "replace" || !v2ray.ProcessManager.Running() || v2ray.ProcessManager.Process() == newGeneration {
		t.Fatalf("manual restart ignored: %+v", j)
	}
	if checks, err := os.ReadFile(path("core.checks")); err != nil || string(checks) != "xx" || downloads.Load() != count+1 {
		t.Fatal("generation change should revalidate once without downloading again")
	}

	resetOld()
	write("core.block", "")
	shutdown := begin("shutdown")
	wait("core.waiting")
	old = v2ray.ProcessManager.Process()
	StopSubscriptionUpdates()
	resumeSubscriptionUpdates()
	remove("core.block")
	if j := awaitUpdate(t, shutdown); j.State != "cancelled" || v2ray.ProcessManager.Process() != old || configure.GetSubscription(0).Servers[0].ServerObj.GetPort() != 18101 {
		t.Fatalf("shutdown did not drain pending preflight: %+v", j)
	}

	// Once a replacement committed, refuse only the compensating UPDATE.
	// Never guess the previous route from uncertain data.
	resetOld()
	_, err = db.GetDB().Exec("CREATE TRIGGER reject_restore BEFORE UPDATE ON subscriptions WHEN EXISTS (SELECT 1 FROM servers WHERE sub_id=OLD.id AND config_json LIKE '%18102%') BEGIN SELECT RAISE(ABORT, 'SECRET-MUST-NOT-LEAK'); END")
	check(err)
	write("hook.once", "")
	j := awaitUpdate(t, begin("rollback-write"))
	encoded, err := json.Marshal(j)
	check(err)
	if j.State != "failed" || j.Sources[0].FailedAt != "rollback" || j.Sources[0].DataState != "unknown" || j.Sources[0].CoreState != "stopped" || v2ray.ProcessManager.Running() || strings.Contains(string(encoded), "SECRET-MUST-NOT-LEAK") {
		t.Fatalf("unconfirmed recovery: %+v", j)
	}
	_, err = db.GetDB().Exec("DROP TRIGGER reject_restore")
	check(err)
	if _, err := CreateBackup(); !errors.Is(err, errBackupUnconfirmed) {
		t.Fatalf("expected unconfirmed backup error, got %v", err)
	}
	if got := awaitUpdate(t, begin("refreshed-after-rollback")); got.State != "succeeded" {
		t.Fatalf("could not refresh after rollback fault: %+v", got)
	}
	_, err = CreateBackup()
	check(err)
}
