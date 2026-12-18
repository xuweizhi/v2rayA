package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

// The file barrier lets the test issue Stop and Cancel independently while
// the real plugin helper is still blocked, without a sleep-based ordering.
func pluginFixture(t *testing.T, body string, auto bool) (string, int64) {
	t.Helper()
	env := conf.GetEnvironmentConfig()
	old := *env
	t.Cleanup(func() { *env = old })
	resetJobTests(t)
	dir := t.TempDir()
	plugin := filepath.Join(dir, "manager")
	env.Lite, env.PluginManager = true, plugin
	env.V2rayBin, env.CoreStartupTimeout = os.Getenv("V2RAYA_NETNS_TEST_CORE"), 5
	env.Config, env.V2rayConfigDirectory, env.V2rayAssetsDirectory = dir, t.TempDir(), os.Getenv("XRAY_LOCATION_ASSET")
	mustSave(t, os.WriteFile(plugin, []byte(`#!/bin/sh
if test -f "$0.$1"; then
    touch "$0.entered"
    n=0
    while test -f "$0.$1"; do
        n=$((n+1)); test "$n" -lt 800 || exit 1
        sleep 0.01
    done
fi
case "$1" in
    --stage=parse) echo 'adapter;127.0.0.1;31001;local' ;;
    --stage=configuration) echo '{"protocol":"socks","settings":{"servers":[{"address":"127.0.0.1","port":31001}]}}' ;;
    --stage=run) exec sleep 60 ;;
esac
`), 0700))
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, body) }))
	t.Cleanup(provider.Close)
	settings := configure.NewSetting()
	settings.AutoBackup, settings.RulePortMode = false, configure.RoutingAMode
	mustSave(t, configure.SetSetting(settings))
	route := "default: proxy"
	mustSave(t, configure.SetRoutingA(&route))
	mustSave(t, configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
	original, err := serverObj.NewFromLink("http", "http://127.0.0.1:18181#active")
	mustSave(t, err)
	mustSave(t, configure.AppendSubscriptions([]*configure.SubscriptionRaw{{
		Address: provider.URL + "/source", AutoSelect: auto,
		Extra:   configure.SubscriptionExtra{DownloadStrategy: "onlyDirect"},
		Servers: []configure.ServerRaw{{ServerObj: original}},
	}}))
	return plugin, configure.GetSubscription(0).DatabaseID
}

func waitPlugin(t *testing.T, plugin string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(plugin + ".entered"); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("plugin did not reach barrier")
}

func stopWhilePluginBlocked(t *testing.T) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- StopV2ray() }()
	select {
	case err := <-done:
		mustSave(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("stop waited for plugin")
	}
}

func TestSubscriptionPluginBeforePublication(t *testing.T) {
	for _, stage := range []string{"parse", "configuration"} {
		t.Run(stage, func(t *testing.T) {
			plugin, id := pluginFixture(t, "demo://local", true)
			hold := plugin + ".--stage=" + stage
			mustSave(t, os.WriteFile(hold, nil, 0600))
			defer os.Remove(hold)
			round := BeginScheduledRound()
			run, err := beginSubscriptionRun(t.Context())
			mustSave(t, err)
			done := make(chan error, 1)
			go func() {
				defer run.finish()
				_, err := run.refresh(refreshOptions{round: round, scheduled: true, sourceID: id})
				done <- err
			}()
			waitPlugin(t, plugin)
			stopWhilePluginBlocked(t)
			run.cancel()
			select {
			case err = <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled refresh: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("plugin ignored subscription cancellation")
			}
			if sub := configure.GetSubscription(0); sub.Servers[0].ServerObj.GetPort() != 18181 || sub.Extra.LastUpdateTime != 0 {
				t.Fatal("cancelled refresh committed downloaded nodes")
			}
		})
	}
}

func TestSubscriptionPluginWithRealCore(t *testing.T) {
	if os.Getenv("V2RAYA_NETNS_TEST_CORE") == "" {
		t.Skip("requires disposable network, mount and PID namespaces")
	}
	plugin, id := pluginFixture(t, "http://127.0.0.1:18182#active", false)
	mustSave(t, configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, ID: 1, Outbound: "proxy"}))
	mustSave(t, v2ray.UpdateV2RayConfig())
	defer func() {
		p := v2ray.ProcessManager.Process()
		v2ray.ProcessManager.Stop(true)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mustSave(t, p.WaitUntilExit(ctx))
	}()
	adapter, err := serverObj.NewFromLink("demo", "demo://local")
	mustSave(t, err)
	mustSave(t, configure.AppendServers([]*configure.ServerRaw{{ServerObj: adapter}}))
	mustSave(t, configure.AddOutbound("other"))
	mustSave(t, ReplaceOutboundConnections("other", []configure.Which{{ID: 1, TYPE: configure.ServerType}}))
	hold := plugin + ".--stage=configuration"
	mustSave(t, os.WriteFile(hold, nil, 0600))
	defer os.Remove(hold)
	job, err := StartSubscriptionUpdate("owner", SubscriptionUpdateRequest{RequestKey: "plugin-cancel", SubscriptionIDs: []int64{id}})
	mustSave(t, err)
	waitPlugin(t, plugin)
	p := v2ray.ProcessManager.Process()
	stopWhilePluginBlocked(t)
	done := make(chan error, 1)
	go func() { _, err := CancelSubscriptionUpdate("owner", job.JobID); done <- err }()
	select {
	case err = <-done:
		mustSave(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("cancel waited for plugin")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	mustSave(t, p.WaitUntilExit(ctx))
	if got := awaitUpdate(t, job.JobID); got.State != "cancelled" || v2ray.ProcessManager.Running() || configure.GetSubscription(0).Servers[0].ServerObj.GetPort() != 18181 {
		t.Fatalf("unexpected state after stop and cancel: %+v", got)
	}
}

func TestStoredPluginSelectionHonorsManualStop(t *testing.T) {
	plugin, _ := pluginFixture(t, "demo://local", true)
	node, err := serverObj.NewFromLink("demo", "demo://local")
	mustSave(t, err)
	sub := configure.GetSubscription(0)
	sub.Servers = []configure.ServerRaw{{ServerObj: node}}
	mustSave(t, configure.SetSubscription(0, sub))
	hold := plugin + ".--stage=configuration"
	mustSave(t, os.WriteFile(hold, nil, 0600))
	defer os.Remove(hold)
	done := make(chan error, 1)
	go func() { done <- SelectServersFromSubscription(0, false) }()
	waitPlugin(t, plugin)
	stopWhilePluginBlocked(t)
	mustSave(t, os.Remove(hold))
	select {
	case err := <-done:
		if !errors.Is(err, errSourceChanged) || configure.GetConnectedServersByOutbound("proxy").Len() != 0 {
			t.Fatalf("a stale automatic selection survived Stop: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("selection did not finish")
	}
}
