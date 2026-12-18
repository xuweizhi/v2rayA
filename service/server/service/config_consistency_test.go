package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/touch"
)

func mustSave(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func resetConfigDB(t *testing.T) {
	resetReviewDB(t)
	cfg := configure.NewSetting()
	cfg.AutoBackup = false
	mustSave(t, configure.SetSetting(cfg))
}

func TestUnavailableNodeKeepsDatabasePosition(t *testing.T) {
	resetConfigDB(t)
	orig := conf.GetEnvironmentConfig().PluginManager
	conf.GetEnvironmentConfig().PluginManager = ""
	t.Cleanup(func() { conf.GetEnvironmentConfig().PluginManager = orig })
	x, a, b := reviewNode(t, "unavailable"), reviewNode(t, "alpha"), reviewNode(t, "beta")
	mustSave(t, configure.AppendServers([]*configure.ServerRaw{&x, &a, &b}))
	_, err := db.GetDB().Exec("UPDATE servers SET config_json=json_set(config_json,'$.serverObj.protocol','missing-plugin') WHERE type='server' AND sort=0")
	mustSave(t, err)
	screen := touch.GenerateTouch()
	if len(screen.Servers) != 3 || !screen.Servers[0].Disabled || screen.Servers[2].Name != "beta" || screen.Servers[2].ID != 3 {
		t.Fatalf("node positions changed: %+v", screen.Servers)
	}
	target := configure.Which{TYPE: configure.ServerType, ID: screen.Servers[2].ID}
	replacement := reviewNode(t, "edited")
	_, err = ImportProfile(ImportRequest{URL: replacement.ServerObj.ExportToURL(), Which: &target, CheckRevision: screen.Revision})
	mustSave(t, err)
	if got := configure.GetServers(); got[1].ServerObj.GetName() != "alpha" || got[2].ServerObj.GetName() != "edited" {
		t.Fatal("edited the wrong row")
	}
	if err := DeleteWhichAtRevision([]*configure.Which{&target}, screen.Revision); !errors.Is(err, ErrPreviewChanged) {
		t.Fatalf("accepted stale revision: %v", err)
	}
	mustSave(t, DeleteWhichAtRevision([]*configure.Which{&target}, touch.GenerateTouch().Revision))
	var names string
	mustSave(t, db.GetDB().QueryRow("SELECT group_concat(json_extract(config_json,'$.serverObj.ps')) FROM (SELECT * FROM servers ORDER BY sort)").Scan(&names))
	if names != "unavailable,alpha" {
		t.Fatalf("deleted the wrong row: %s", names)
	}
}

func TestRefreshReservesMatchedRowsAcrossPasses(t *testing.T) {
	resetConfigDB(t)
	a, b := reviewNode(t, "alpha"), reviewNode(t, "beta")
	mustSave(t, configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: "https://local.invalid", Servers: []configure.ServerRaw{a, b}}}))
	for id := 1; id <= 2; id++ {
		mustSave(t, configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, ID: id, Outbound: "proxy"}))
	}
	mustSave(t, configure.AddOutbound("second"))
	mustSave(t, configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, ID: 1, Outbound: "second"}))
	fresh := reviewNode(t, "alpha")
	fresh.ServerObj.SetName("beta")
	subs, err := configure.ReadSubscriptions()
	mustSave(t, err)
	mustSave(t, commitSubscription(0, subs, subscriptionFetchResult{infos: []serverObj.ServerObj{fresh.ServerObj}}, refreshOptions{}, &refreshOutcome{}))
	members := configure.GetConnectedServersByOutbound("proxy").Get()
	// With disconnect disabled the unmatched endpoint remains as a local
	// retained node. It must never alias the newly matched first row.
	if len(members) != 2 || members[0].ID != 1 || members[1].ID != 2 {
		t.Fatal("endpoint and name match claimed the same row")
	}
	rows := configure.GetSubscription(0).Servers
	if len(rows) != 2 || !rows[1].Retained || rows[1].ServerObj.GetHostname() != "beta.example" {
		t.Fatal("unmatched selected node was not retained")
	}
	if second := configure.GetConnectedServersByOutbound("second").Get(); len(second) != 1 || second[0].ID != 1 {
		t.Fatal("the same source node may be used by more than one group")
	}
}

func TestSubscriptionEditRecomputesAutomaticMembership(t *testing.T) {
	resetConfigDB(t)
	a, b := reviewNode(t, "hk-one"), reviewNode(t, "other")
	mustSave(t, configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: "https://local.invalid", Servers: []configure.ServerRaw{a, b}}}))
	s := configure.DefaultOutboundSetting()
	s.MemberRule = &configure.OutboundMemberRule{Mode: "keyword", Pattern: "hk", SubscriptionIDs: []int64{configure.GetSubscription(0).DatabaseID}}
	mustSave(t, ApplyOutboundSetting("proxy", s))
	if configure.GetConnectedServersByOutbound("proxy").Len() != 1 {
		t.Fatal("bad setup")
	}
	fresh := reviewNode(t, "hk-two")
	_, err := ImportProfile(ImportRequest{URL: fresh.ServerObj.ExportToURL(), CheckRevision: touch.GenerateTouch().Revision, Which: &configure.Which{TYPE: configure.SubscriptionServerType, ID: 2}})
	mustSave(t, err)
	p, err := PreviewOutboundMembers("proxy", *s.MemberRule)
	mustSave(t, err)
	if n := configure.GetConnectedServersByOutbound("proxy").Len(); n != 2 || n != p.Matched {
		t.Fatalf("same rule: matched=%d stored=%d", p.Matched, n)
	}
}

func TestSettingsDoNotRestoreDeletedRules(t *testing.T) {
	resetConfigDB(t)
	for _, input := range []string{"null", "[]", "true", ""} {
		if _, err := PatchSetting([]byte(input)); err == nil {
			t.Fatalf("invalid patch %q accepted", input)
		}
	}
	enabled := true
	state, err := UpdateRoutingRules([]configure.RoutingRuleItem{{Enabled: &enabled, Domain: []string{"full:demo.test"}, Outbound: "direct"}}, GetRoutingRules().Revision)
	mustSave(t, err)
	earlier := GetSetting()
	_, err = UpdateRoutingRules([]configure.RoutingRuleItem{}, state.Revision)
	mustSave(t, err)
	if len(GetRoutingRules().Rules) != 0 {
		t.Fatal("fixture did not remove rule")
	}
	earlier.WebdavUrl = "https://dav.example.invalid/review/"
	if err := UpdateSetting(earlier); !errors.Is(err, ErrRoutingRulesChanged) {
		t.Fatalf("stale PUT returned %v", err)
	}
	_, err = PatchSetting([]byte(`{"webdavUrl":"https://dav.example.invalid/review/"}`))
	mustSave(t, err)
	if got := GetSetting(); len(got.RoutingRules) != 0 || got.WebdavUrl != earlier.WebdavUrl {
		t.Fatal("WebDAV change not applied independently")
	}
}

func TestMissingPortsAndExplicitlyDisabledPorts(t *testing.T) {
	resetConfigDB(t)
	if !reflect.DeepEqual(GetPorts(), configure.New().Ports) {
		t.Fatalf("missing ports did not use the defaults: %+v", GetPorts())
	}
	mustSave(t, configure.SetPorts(&configure.Ports{}))
	if !reflect.DeepEqual(GetPorts(), configure.Ports{}) {
		t.Fatalf("disabled ports were re-enabled: %+v", GetPorts())
	}
	for _, value := range []string{"null", "corrupt"} {
		_, err := db.GetDB().Exec("UPDATE system_config SET value=? WHERE key='system:ports'", value)
		mustSave(t, err)
		if !reflect.DeepEqual(GetPorts(), configure.Ports{}) {
			t.Fatalf("invalid ports %q re-enabled listeners", value)
		}
	}
}

func TestConcurrentNoticeAcknowledgements(t *testing.T) {
	resetConfigDB(t)
	const n = 16
	gate := make(chan struct{})
	done := make(chan error, n)
	for i := 0; i < n; i++ {
		go func(index int) {
			<-gate
			done <- MarkNoticesRead([]string{fmt.Sprintf("test-%d", index)})
		}(i)
	}
	close(gate)
	for i := 0; i < n; i++ {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if ids := GetReadNotices(); len(ids) != n {
		t.Errorf("%d read confirmations succeeded but only %d stored", n, len(ids))
	}
}

func TestCanceledSubscriptionImportDoesNotAppend(t *testing.T) {
	resetConfigDB(t)
	waiting := make(chan struct{})
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(waiting)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(5 * time.Second):
			t.Error("provider did not receive request cancellation")
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := ImportProfileContext(ctx, ImportRequest{URL: server.URL})
		done <- err
	}()
	select {
	case <-waiting:
	case err := <-done:
		t.Fatalf("import ended before provider responded: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not receive request")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("import after cancel: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("download did not stop")
	}
	if len(configure.GetSubscriptions()) != 0 {
		t.Fatal("canceled subscription persisted")
	}
	err := commitImport(ctx, func() error { t.Fatal("canceled import started a write"); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRemovedTransportsSkippedBeforeImport(t *testing.T) {
	resetConfigDB(t)
	const link = "vless://00000000-0000-0000-0000-000000000001@demo.example:443?type="
	for _, network := range []string{"h2", "h3", "http", "quic"} {
		if _, err := ImportProfile(ImportRequest{URL: link + network}); err == nil || !strings.Contains(err.Error(), "removed") {
			t.Errorf("accepted %s, err = %v", network, err)
		}
	}
	for _, protocol := range []string{"trojan", "vless", "vmess"} {
		raw := fmt.Sprintf("proxies:\n  - {name: test, type: %s, server: demo.example, port: 443, password: secret, uuid: abc, network: h2}\n", protocol)
		if _, err := ImportProfile(ImportRequest{URL: raw}); err == nil || !strings.Contains(err.Error(), "removed") {
			t.Errorf("accepted %s over H2, err = %v", protocol, err)
		}
	}
	result, err := ImportProfile(ImportRequest{URL: link + "tcp&headerType=http&alpn=h2\n" + link + "h2"})
	mustSave(t, err)
	if result.Imported != 1 || result.Skipped != 1 || len(configure.GetServers()) != 1 || !strings.Contains(result.Reasons[0], "node 2") {
		t.Fatalf("unexpected report: %+v", result)
	}
}

func TestSubscriptionSnapshotPreservesUnavailableRows(t *testing.T) {
	resetConfigDB(t)
	t.Setenv("V2RAYA_PLUGIN_MANAGER", "")
	env := conf.GetEnvironmentConfig()
	old := env.PluginManager
	env.PluginManager = ""
	t.Cleanup(func() { env.PluginManager = old })
	a, b := reviewNode(t, "one"), reviewNode(t, "two")
	mustSave(t, configure.AppendSubscriptions([]*configure.SubscriptionRaw{
		{Address: "https://a.invalid", Remarks: "first", Servers: []configure.ServerRaw{a, b}},
		{Address: "https://b.invalid", Remarks: "second", Servers: []configure.ServerRaw{a}},
	}))
	_, err := db.GetDB().Exec("UPDATE servers SET config_json=json_set(config_json,'$.serverObj.protocol','missing-plugin') WHERE type='subscription_server' AND sort=0 AND sub_id=(SELECT id FROM subscriptions WHERE sort=0)")
	mustSave(t, err)
	screen := touch.GenerateTouch()
	if len(screen.Subscriptions) != 2 {
		t.Fatal("missing subscription")
	}
	first := screen.Subscriptions[0]
	if len(first.Servers) != 2 || first.Remarks != "first" || first.SourceID == 0 || !first.Servers[0].Disabled || first.Servers[1].ID != 2 || first.Servers[1].Name != "two" {
		t.Fatalf("wrong displayed positions %+v", first)
	}
	snapshot, err := checkedNodeSnapshot(screen.Revision)
	mustSave(t, err)
	w := configure.Which{TYPE: configure.SubscriptionServerType, Sub: 0, ID: 1}
	if _, err := snapshot.Locate(&w); err == nil {
		t.Fatal("unavailable node selected")
	}
	w.ID = 2
	got, err := snapshot.Locate(&w)
	mustSave(t, err)
	if got.ServerObj.GetName() != "two" {
		t.Fatal("wrong subscription member")
	}
	if err := configure.SetSubscription(0, &snapshot.Subscriptions[0]); err == nil {
		t.Fatal("placeholder would overwrite the original record")
	}
	if _, err := configure.ReadSubscriptions(); err == nil {
		t.Fatal("writer accepted a partial subscription")
	}
	mustSave(t, DeleteWhichAtRevision([]*configure.Which{{TYPE: configure.SubscriptionType, ID: 2}}, screen.Revision))
	if got := configure.GetSubscriptions(); len(got) != 1 || got[0].DatabaseID != first.SourceID {
		t.Fatal("wrong subscription removed")
	}
}

func TestSubscriptionRemapProtectsOtherAccounts(t *testing.T) {
	account := func(user, name string) serverObj.ServerObj {
		return &serverObj.HTTP{Protocol: "http", Server: "edge.example", Port: 443, Username: user, Password: "test", Name: name}
	}
	for _, tc := range []struct {
		name       string
		next       []serverObj.ServerObj
		disconnect bool
		wantID     int
		wantUser   string
		retained   bool
	}{
		{"swap labels and order", []serverObj.ServerObj{account("B", "red"), account("A", "blue")}, false, 2, "A", false},
		{"unselected account survives", []serverObj.ServerObj{account("B", "red")}, false, 2, "A", true},
		{"disconnect missing", []serverObj.ServerObj{account("B", "red")}, true, 0, "", false},
		{"credential rotation", []serverObj.ServerObj{account("B", "blue"), account("C", "red")}, false, 2, "C", false},
		{"ambiguous replacement", []serverObj.ServerObj{account("C", "red"), account("D", "red")}, false, 3, "A", true},
		{"surviving account duplicated", []serverObj.ServerObj{account("B", "red"), account("B", "blue")}, false, 3, "A", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetConfigDB(t)
			mustSave(t, configure.AppendSubscriptions([]*configure.SubscriptionRaw{{
				Address: "https://provider.invalid", Servers: []configure.ServerRaw{{ServerObj: account("A", "red")}, {ServerObj: account("B", "blue")}},
			}}))
			mustSave(t, configure.AddOutbound("second"))
			groups := []string{"proxy", "second"}
			for _, group := range groups {
				mustSave(t, configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, ID: 1, Outbound: group}))
			}
			sources, err := configure.ReadSubscriptions()
			mustSave(t, err)
			out := new(refreshOutcome)
			membershipMu.Lock()
			err = commitSubscription(0, sources, subscriptionFetchResult{infos: tc.next}, refreshOptions{disconnect: tc.disconnect}, out)
			membershipMu.Unlock()
			mustSave(t, err)
			rows := configure.GetSubscription(0).Servers
			if tc.retained != (out.delta.Retained == 1) || len(rows) != len(tc.next)+out.delta.Retained {
				t.Fatalf("rows=%d retained=%d", len(rows), out.delta.Retained)
			}
			for _, group := range groups {
				current := configure.GetConnectedServersByOutbound(group).Get()
				if tc.wantID == 0 {
					if len(current) != 0 {
						t.Fatal("missing account unexpectedly replaced")
					}
					continue
				}
				if len(current) != 1 || current[0].ID != tc.wantID {
					t.Fatalf("wrong member in %s: %v", group, current)
				}
				node := rows[current[0].ID-1]
				if node.Retained != tc.retained || node.ServerObj.(*serverObj.HTTP).Username != tc.wantUser {
					t.Fatalf("wrong account or retention flag in %s", group)
				}
			}
		})
	}
}

func TestSubscriptionRetainedAccountReturnsRenamed(t *testing.T) {
	resetConfigDB(t)
	a := &serverObj.HTTP{Protocol: "http", Server: "edge.example", Port: 443, Username: "A", Name: "old"}
	b := &serverObj.HTTP{Protocol: "http", Server: "edge.example", Port: 443, Username: "B", Name: "old"}
	mustSave(t, configure.AppendSubscriptions([]*configure.SubscriptionRaw{{
		Address: "https://provider.invalid", Servers: []configure.ServerRaw{{ServerObj: b}, {ServerObj: a, Retained: true}},
	}}))
	mustSave(t, configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, ID: 2, Outbound: "proxy"}))
	sources, err := configure.ReadSubscriptions()
	mustSave(t, err)
	a.SetName("new")
	out := new(refreshOutcome)
	membershipMu.Lock()
	err = commitSubscription(0, sources, subscriptionFetchResult{infos: []serverObj.ServerObj{a, b}}, refreshOptions{}, out)
	membershipMu.Unlock()
	mustSave(t, err)
	members := configure.GetConnectedServersByOutbound("proxy").Get()
	if out.delta.Retained != 0 || out.delta.Added != 1 || len(members) != 1 || members[0].ID != 1 {
		t.Fatalf("did not reconnect returned account, added=%d retained=%d members=%v", out.delta.Added, out.delta.Retained, members)
	}
}
