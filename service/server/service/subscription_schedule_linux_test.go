package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

// The scheduler takes one intent snapshot before dispatching to its two
// download slots. The last source starts downloading only after Stop.
func TestScheduledRoundWithMainCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" {
		t.Skip("requires disposable network and mount namespaces")
	}
	resetJobTests(t)
	env := conf.GetEnvironmentConfig()
	previous := *env
	defer func() { *env = previous }()
	env.Lite, env.V2rayBin, env.CoreStartupTimeout = true, bin, 5
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	started := make(chan struct{}, 3)
	release := make(chan struct{})
	open := sync.OnceFunc(func() { close(release) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		default:
			started <- struct{}{}
			select {
			case <-r.Context().Done():
				return
			case <-release:
			}
		}
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		fmt.Fprintf(w, "http://127.0.0.1:%d#node-%d", 18131+id, id)
	}))
	defer server.Close()
	defer open()
	node, err := serverObj.NewFromLink("http", "http://127.0.0.1:18130#manual")
	must(err)
	must(configure.AppendServers([]*configure.ServerRaw{{ServerObj: node}}))
	manual := configure.Which{TYPE: configure.ServerType, ID: 1, Outbound: "proxy"}
	must(configure.AddConnect(manual))
	for i := range 3 {
		must(configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: fmt.Sprintf("%s/%d", server.URL, i), AutoSelect: true, Extra: configure.SubscriptionExtra{DownloadStrategy: "onlyDirect"}}}))
	}
	s := configure.NewSetting()
	s.RulePortMode = configure.RoutingAMode
	s.AutoBackup = false
	must(configure.SetSetting(s))
	route := "default: proxy"
	must(configure.SetRoutingA(&route))
	must(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
	must(v2ray.UpdateV2RayConfig())
	stop := func() {
		t.Helper()
		old := v2ray.ProcessManager.Process()
		must(StopV2ray())
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		must(old.WaitUntilExit(ctx))
	}
	defer stop()
	subs := configure.GetSubscriptions()
	round := BeginScheduledRound()
	done := make(chan error, 2)
	for i := range 2 {
		go func() { done <- round.Update(i, subs[i].DatabaseID) }()
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("download blocked by membership lock")
		}
	}
	stop()
	stop() // repeated stop, including while the child is retiring
	open()
	for range 2 {
		must(<-done)
	}
	must(round.Update(2, subs[2].DatabaseID))
	if v2ray.ProcessManager.Running() {
		t.Fatal("queued source undid manual stop")
	}
	for _, source := range configure.GetSubscriptions() {
		if len(source.Servers) != 1 || source.Extra.LastUpdateTime == 0 {
			t.Fatal("manual stop discarded a provider update")
		}
	}
	// A later round may start an explicitly auto-selected subscription.
	must(BeginScheduledRound().Update(1, subs[1].DatabaseID))
	if !v2ray.ProcessManager.Running() {
		t.Fatal("manual stop leaked into the next round")
	}

	round = BeginScheduledRound()
	must(ReplaceOutboundConnections("proxy", []configure.Which{manual}))
	user := v2ray.ProcessManager.Process()
	must(round.Update(0, subs[0].DatabaseID))
	members := configure.GetConnectedServers().Get()
	if len(members) != 1 || members[0].TYPE != configure.ServerType || v2ray.ProcessManager.Process() != user {
		t.Fatal("automatic selection replaced a manual group edit")
	}
	round = BeginScheduledRound()
	must(ReplaceOutboundConnections("proxy", nil))
	must(round.Update(1, subs[1].DatabaseID))
	if v2ray.ProcessManager.Running() || configure.GetConnectedServers().Len() != 0 {
		t.Fatal("automatic selection repopulated a manually cleared group")
	}

	// Revoke the last member through the publication path. This is a stop,
	// not a replacement, and it must wait for the old listener to go away.
	must(BeginScheduledRound().Update(0, subs[0].DatabaseID))
	old := v2ray.ProcessManager.Process()
	if old == nil {
		t.Fatal("automatic start failed")
	}
	other, err := serverObj.NewFromLink("http", "http://127.0.0.1:18139#unrelated")
	must(err)
	out := &refreshOutcome{}
	membershipMu.Lock()
	err = commitSubscription(0, configure.GetSubscriptions(), subscriptionFetchResult{infos: []serverObj.ServerObj{other}}, refreshOptions{disconnect: true, ctx: t.Context()}, out)
	membershipMu.Unlock()
	must(err)
	if out.Action != "stop" || out.CoreState != "stopped" || out.DataState != "committed" || out.reloaded || configure.GetConnectedServers().Len() != 0 || v2ray.ProcessManager.Running() {
		t.Fatalf("final revoke: %+v", out)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	must(old.WaitUntilExit(ctx))

	// Removing the selected source clears proxy just like a manual group
	// edit. A queued worker still finds its reindexed source by database ID.
	must(BeginScheduledRound().Update(0, subs[0].DatabaseID))
	round = BeginScheduledRound()
	must(DeleteWhich([]*configure.Which{{TYPE: configure.SubscriptionType, ID: 1}}))
	must(round.Update(1, subs[1].DatabaseID))
	if v2ray.ProcessManager.Running() || configure.GetConnectedServers().Len() != 0 {
		t.Fatal("same round restarted proxy after deleting its last member")
	}
	must(BeginScheduledRound().Update(0, subs[1].DatabaseID))
	if !v2ray.ProcessManager.Running() {
		t.Fatal("deletion suppressed a later round")
	}
}
