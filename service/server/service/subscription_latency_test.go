package service

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/touch"
)

func TestRefreshInheritsLatencyByConnection(t *testing.T) {
	params := conf.GetEnvironmentConfig()
	oldLite := params.Lite
	t.Cleanup(func() { params.Lite = oldLite })
	params.Lite = true
	for _, tc := range []struct {
		name               string
		oldNodes, newNodes []string
		want               string
	}{
		{"same name - distinct endpoints", []string{"a/HK", "b/HK"}, []string{"a/HK", "b/HK"}, "a.example=21ms b.example=92ms"},
		{"same endpoint - renamed", []string{"a/HK"}, []string{"a/HK-01"}, "a.example=21ms"},
		{"same name - replaced endpoint", []string{"a/HK"}, []string{"c/HK"}, "c.example="},
		{"distinct names - reordered", []string{"a/HK", "b/JP"}, []string{"b/JP", "a/HK"}, "b.example=92ms a.example=21ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetReviewDB(t)
			makeNode := func(spec string) configure.ServerRaw {
				endpoint, name, _ := strings.Cut(spec, "/")
				node := reviewNode(t, endpoint)
				node.ServerObj.SetName(name)
				return node
			}
			var next []string
			for _, spec := range tc.newNodes {
				next = append(next, makeNode(spec).ServerObj.ExportToURL())
			}
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, strings.Join(next, "\n"))
			}))
			defer h.Close()
			sub := &configure.SubscriptionRaw{Address: h.URL}
			for i, spec := range tc.oldNodes {
				node := makeNode(spec)
				node.Latency = []string{"21ms", "92ms"}[i]
				sub.Servers = append(sub.Servers, node)
			}
			if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{sub}); err != nil {
				t.Fatal(err)
			}
			if err := UpdateSubscription(0, false); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, sr := range configure.GetSubscription(0).Servers {
				got = append(got, fmt.Sprintf("%s=%s", sr.ServerObj.GetHostname(), sr.Latency))
			}
			actual := strings.Join(got, " ")
			t.Logf("old=%v new=%v stored=%q", tc.oldNodes, tc.newNodes, actual)
			if actual != tc.want {
				t.Errorf("got %q, want %q", actual, tc.want)
			}
		})
	}
}

func TestSubscriptionDeltaAndIdentity(t *testing.T) {
	old := reviewNode(t, "node")
	old.Latency = "13ms"
	old.LatencyMeta = &configure.LatencyMeta{Kind: "http", MeasuredAt: 123}
	before := configure.SubscriptionRaw{DatabaseID: 17, Servers: []configure.ServerRaw{old}}
	changed := reviewNode(t, "node")
	changed.ServerObj.(*serverObj.V2Ray).ID = "00000000-0000-4000-8000-000000000059"
	unchanged := reviewNode(t, "node")
	disabled := reviewNode(t, "disabled")
	disabled.Disabled = true
	for _, tc := range []struct {
		name                            string
		fresh                           []configure.ServerRaw
		extra                           configure.SubscriptionExtra
		wantLatency                     string
		changed, added, skipped, probes int
	}{
		{"same", []configure.ServerRaw{unchanged}, configure.SubscriptionExtra{}, "13ms", 0, 0, 0, 0},
		{"key rotation", []configure.ServerRaw{changed, disabled}, configure.SubscriptionExtra{}, "", 1, 1, 1, 1},
		{"duplicate", []configure.ServerRaw{unchanged, unchanged}, configure.SubscriptionExtra{}, "", 0, 0, 2, 0},
		{"effective DNS changed", []configure.ServerRaw{unchanged}, configure.SubscriptionExtra{ProviderNodeDNS: []string{"udp://127.0.0.1:53"}, PreferNodeDNS: true}, "", 1, 0, 0, 1},
		{"unused DNS changed", []configure.ServerRaw{unchanged}, configure.SubscriptionExtra{ProviderNodeDNS: []string{"udp://127.0.0.1:53"}}, "13ms", 0, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := reconcileMeasurements(&before, tc.fresh, tc.extra, configure.NewSetting())
			if err != nil {
				t.Fatal(err)
			}
			if d.Added != tc.added || d.Changed != tc.changed || d.Skipped != tc.skipped || d.Removed != 0 || len(d.candidates) != tc.probes || tc.fresh[0].Latency != tc.wantLatency || (tc.fresh[0].LatencyMeta != nil) != (tc.wantLatency != "") {
				t.Errorf("added %d changed %d removed %d skipped %d probes %d latency %q", d.Added, d.Changed, d.Removed, d.Skipped, len(d.candidates), tc.fresh[0].Latency)
			}
		})
	}
	if old.ServerObj.GetName() != "node" {
		t.Error("identity calculation changed original object")
	}
	var prior [32]byte
	for i, name := range []string{"first", "renamed"} {
		obj, err := serverObj.NewFromLink("anytls", "anytls://placeholder@node.example:443#"+name)
		if err != nil {
			t.Fatal(err)
		}
		digest, err := connectionDigest(obj)
		if err != nil || (i != 0 && digest != prior) || obj.GetName() != name {
			t.Fatal("stored URL fragments affected node identity")
		}
		prior = digest
	}
}

func TestV2RayDefaultsMatchOnlyEquivalentConnections(t *testing.T) {
	const link = "vless://11111111-1111-4111-a111-111111111111@demo.example:443?type=tcp"
	parse := func(raw string) *serverObj.V2Ray {
		t.Helper()
		v, err := serverObj.ParseVlessURL(raw + "#Alpha")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	implicit, explicit := parse(link), parse(link+"&encryption=none")
	vmess := &serverObj.V2Ray{Protocol: "vmess", Net: "grpc", Add: "demo.example", Port: "443", ID: implicit.ID}
	expanded := *vmess
	expanded.Aid, expanded.Security, expanded.Path, expanded.TLS = "0", "auto", "GunService", "none"
	for _, tc := range []struct {
		name  string
		a, b  *serverObj.V2Ray
		equal bool
	}{
		{"omitted", explicit, implicit, true},
		{"specified", implicit, explicit, true},
		{"grpc", vmess, &expanded, true},
		{"encryption changed", implicit, parse(link + "&encryption=mlkem768x25519plus.native.0rtt.test"), false},
		{"transport changed", implicit, parse(strings.Replace(link, "tcp", "ws", 1)), false},
		{"credentials changed", implicit, parse(strings.Replace(link, "11111111-", "21111111-", 1)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beforeA, beforeB := *tc.a, *tc.b
			cfg := configure.NewSetting()
			a, err := offlineOutbound(tc.a, cfg)
			if err != nil {
				t.Fatal(err)
			}
			b, err := offlineOutbound(tc.b, cfg)
			if err != nil || reflect.DeepEqual(a.CoreOutbound, b.CoreOutbound) != tc.equal {
				t.Fatalf("unexpected effective outbound comparison: %v", err)
			}
			old := &configure.SubscriptionRaw{DatabaseID: 7, Servers: []configure.ServerRaw{{ServerObj: tc.a, Latency: "21ms"}}}
			fresh := []configure.ServerRaw{{ServerObj: tc.b}}
			d, err := reconcileMeasurements(old, fresh, old.Extra, cfg)
			if err != nil || (fresh[0].Latency == "21ms") != tc.equal || (len(d.candidates) == 0) != tc.equal || (d.Changed == 0) != tc.equal {
				t.Fatalf("changed=%d planned=%d latency=%q err=%v", d.Changed, len(d.candidates), fresh[0].Latency, err)
			}
			if *tc.a != beforeA || *tc.b != beforeB {
				t.Fatal("normalization mutated a node")
			}
		})
	}
}

func TestManualDNSChangeSchedulesOnlyUnmeasuredNodes(t *testing.T) {
	resetJobTests(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a, b := reviewNode(t, "first"), reviewNode(t, "second")
	a.Latency, b.Latency = "21ms", "92ms"
	// The provider returns the same endpoints in reverse order.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, b.ServerObj.ExportToURL())
		fmt.Fprintln(w, a.ServerObj.ExportToURL())
	}))
	defer srv.Close()
	check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: srv.URL, Servers: []configure.ServerRaw{a, b}}}))
	edit := touch.GenerateTouch().Subscriptions[0]
	edit.Extra.NodeDNS = []string{"udp://127.0.0.1:5553"}
	check(ModifySubscriptionRemark(edit))
	if first := configure.GetSubscription(0).Servers[0]; first.DNSChanged || first.Latency != "21ms" {
		t.Fatal("inactive DNS settings invalidated a measurement")
	}
	edit.Extra.PreferNodeDNS = true
	_, err := db.GetDB().Exec(`CREATE TRIGGER reject_dns_edit BEFORE UPDATE ON servers
	    WHEN NEW.sort=1 BEGIN SELECT RAISE(ABORT,'injected failure'); END`)
	check(err)
	editErr := ModifySubscriptionRemark(edit)
	_, err = db.GetDB().Exec("DROP TRIGGER reject_dns_edit")
	check(err)
	before := configure.GetSubscription(0)
	if editErr == nil || before.Extra.PreferNodeDNS || before.Servers[0].Latency != "21ms" || before.Servers[0].DNSChanged {
		t.Fatal("failed edit left a changed DNS policy, latency or pending probe")
	}
	check(ModifySubscriptionRemark(edit))
	for _, n := range configure.GetSubscription(0).Servers {
		if n.Latency != "" || !n.DNSChanged {
			t.Fatal("effective DNS edit did not invalidate a node")
		}
	}
	rev := touch.GenerateTouch().Revision
	targets, _, _, err := snapshotSelectedNodes(t.Context(), []*configure.Which{{TYPE: configure.SubscriptionServerType, ID: 1}}, rev, true)
	check(err)
	if len(targets) != 1 {
		t.Fatal("expected one manual measurement")
	}
	targets[0].which.Latency = "44ms"
	_, err = saveProbeResults(t.Context(), targets)
	check(err)
	if touch.GenerateTouch().Revision != rev {
		t.Fatal("saving a measurement changed the list revision")
	}
	// Occupy the probe slot to inspect the plan without making a network probe.
	_, finish, err := beginProbeRun(t.Context())
	check(err)
	defer finish()
	job, err := StartSubscriptionUpdate("owner", SubscriptionUpdateRequest{SubscriptionIDs: []int64{edit.SourceID}, RequestKey: "dns-edit", ProbeMode: "changed"})
	check(err)
	got := awaitUpdate(t, job.JobID)
	if got.Probe.Planned != 1 || !got.Sources[0].DNSChanged || got.Sources[0].Changed != 1 || got.Probe.Reason != "probe_busy" {
		t.Fatalf("unexpected retest plan: %+v", got)
	}
	sub := configure.GetSubscription(0)
	if sub.Servers[0].Latency != "" || sub.Servers[1].Latency != "44ms" || sub.Servers[0].DNSChanged || sub.Servers[1].DNSChanged {
		t.Fatal("retained an obsolete marker or lost the fresh manual measurement")
	}
}

func TestHTTPResultMetadata(t *testing.T) {
	resetReviewDB(t)
	obj, err := serverObj.NewFromLink("trojan", "trojan://placeholder@node.example:443#A")
	if err != nil {
		t.Fatal(err)
	}
	sub := &configure.SubscriptionRaw{Address: "https://test.example", Servers: []configure.ServerRaw{{ServerObj: obj}}}
	if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{sub}); err != nil {
		t.Fatal(err)
	}
	cfg := configure.GetSettingNotNil()
	which := []*configure.Which{{TYPE: configure.SubscriptionServerType, ID: 1, Sub: 0}}
	targets, _, err := snapshotLatencyTargets(t.Context(), which, cfg)
	if err != nil || len(targets) != 1 {
		t.Fatal(err)
	}
	targets[0].which.Latency = "9ms"
	targets[0].customTarget = true
	if _, err := saveProbeResults(t.Context(), targets); err != nil {
		t.Fatal(err)
	}
	current := configure.GetSubscription(0)
	m := current.Servers[0].LatencyMeta
	if m == nil || m.Kind != "http" || m.MeasuredAt == 0 || !m.CustomTarget {
		t.Fatal("missing metadata")
	}
	cfg.TrojanBackend = "v2ray"
	if err := configure.SetSetting(cfg); err != nil {
		t.Fatal(err)
	}
	if touch.GenerateTouch().Subscriptions[0].Servers[0].PingLatency != "" {
		t.Fatal("stale latency visible after backend change")
	}
	fresh := []configure.ServerRaw{{ServerObj: obj}}
	change, err := reconcileMeasurements(current, fresh, current.Extra, cfg)
	if err != nil || change.Changed != 1 || fresh[0].Latency != "" {
		t.Fatal("backend change did not invalidate latency")
	}
}

func TestChangingBackendClearsLegacyLatency(t *testing.T) {
	resetReviewDB(t)
	before := configure.GetSettingNotNil()
	next := *before
	next.SsBackend = "v2ray"
	if next.SsBackend == before.SsBackend {
		next.SsBackend = "daeuniverse"
	}
	ss := &serverObj.Shadowsocks{Name: "inherited", Server: "a.invalid", Port: 443, Cipher: "aes-128-gcm", Protocol: "shadowsocks", Password: "fixture"}
	pinned := *ss
	pinned.Name, pinned.Backend, pinned.Port = "explicit", "v2ray", 444
	fresh := []configure.ServerRaw{{ServerObj: ss}, {ServerObj: &pinned}}
	old := []configure.ServerRaw{{ServerObj: ss, Latency: "21ms"}, {ServerObj: &pinned, Latency: "92ms"}}
	if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: "https://a.invalid", Servers: old}}); err != nil {
		t.Fatal(err)
	}
	if err := configure.AppendServers([]*configure.ServerRaw{{ServerObj: ss, Latency: "41ms", LatencyMeta: &configure.LatencyMeta{Kind: "http", Backend: before.SsBackend}}}); err != nil {
		t.Fatal(err)
	}
	if err := persistAndApplySettingLocked(&next, before); err != nil {
		t.Fatal(err)
	}
	current := configure.GetSubscription(0)
	if current.Servers[0].Latency != "" || current.Servers[1].Latency != "92ms" || configure.GetServers()[0].Latency != "" || configure.GetServers()[0].LatencyMeta != nil {
		t.Fatal("inherited backend kept its obsolete measurement or explicit backend was cleared")
	}
	d, err := reconcileMeasurements(current, fresh, current.Extra, &next)
	if err != nil || d.BackendChanged != 1 || len(d.candidates) != 1 || fresh[1].Latency != "92ms" {
		t.Fatal("changed backend did not schedule exactly the affected node")
	}
	if err := persistAndApplySettingLocked(before, &next); err != nil {
		t.Fatal(err)
	}
	if touch.GenerateTouch().Servers[0].PingLatency != "" {
		t.Fatal("switching back resurrected stale HTTP latency")
	}
}

func TestBackendRollbackAndManualRemeasurement(t *testing.T) {
	resetReviewDB(t)
	before := configure.GetSettingNotNil()
	next := *before
	next.TrojanBackend = "v2ray"
	if before.TrojanBackend == "v2ray" {
		next.TrojanBackend = "daeuniverse"
	}
	obj, err := serverObj.NewFromLink("trojan", "trojan://placeholder@node.example:443#name")
	if err != nil {
		t.Fatal(err)
	}
	old := configure.ServerRaw{ServerObj: obj, Latency: "30ms", LatencyMeta: &configure.LatencyMeta{Kind: "http", Backend: before.TrojanBackend, MeasuredAt: 123}}
	if err = configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: "https://a.invalid", Servers: []configure.ServerRaw{old}}}); err != nil {
		t.Fatal(err)
	}
	undo, err := configure.PublishSetting(&next, before)
	if err != nil {
		t.Fatal(err)
	}
	if err = undo(); err != nil {
		t.Fatal(err)
	}
	restored := configure.GetSubscription(0).Servers[0]
	if restored.Latency != "30ms" || restored.LatencyMeta == nil || restored.LatencyMeta.MeasuredAt != 123 || restored.BackendChanged || configure.GetSettingNotNil().TrojanBackend != before.TrojanBackend {
		t.Fatal("incomplete backend rollback")
	}
	if err = persistAndApplySettingLocked(&next, before); err != nil {
		t.Fatal(err)
	}
	targets, _, err := snapshotLatencyTargets(t.Context(), []*configure.Which{{TYPE: configure.SubscriptionServerType, ID: 1}}, &next)
	if err != nil || len(targets) != 1 {
		t.Fatal(err)
	}
	targets[0].which.Latency = "44ms"
	if _, err = saveProbeResults(t.Context(), targets); err != nil {
		t.Fatal(err)
	}
	sub := configure.GetSubscription(0)
	fresh := []configure.ServerRaw{{ServerObj: obj}}
	delta, err := reconcileMeasurements(sub, fresh, sub.Extra, &next)
	if err != nil || len(delta.candidates) != 0 || fresh[0].Latency != "44ms" || sub.Servers[0].BackendChanged {
		t.Fatal("manual retest left a pending backend change")
	}
}
