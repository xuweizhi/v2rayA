package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/touch"
)

func TestRegionAliasRetentionAndDiagnosticSelection(t *testing.T) {
	resetJobTests(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	old, fresh := reviewNode(t, "one"), reviewNode(t, "one")
	old.ServerObj.SetName("HK-01")
	fresh.ServerObj.SetName("JP-01")
	old.Latency = "21ms"
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, fresh.ServerObj.ExportToURL())
	}))
	defer provider.Close()
	check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: provider.URL, Servers: []configure.ServerRaw{old}}}))
	initial := touch.GenerateTouch()
	ids := []int64{initial.Subscriptions[0].SourceID}
	req := RegionRequest{SubscriptionIDs: ids, Regions: []string{"HK"}}
	p, err := PreviewRegionGroups(req)
	check(err)
	req.Revision = p.Revision
	groups, err := CreateRegionGroups(req)
	check(err)
	if len(groups.Created) != 1 {
		t.Fatal("missing HK group")
	}
	for _, key := range []string{"renamed", "unchanged"} {
		job, err := StartSubscriptionUpdate("owner", SubscriptionUpdateRequest{SubscriptionIDs: ids, ProbeMode: "changed", RequestKey: key})
		check(err)
		got := awaitUpdate(t, job.JobID)
		s := got.Sources[0]
		if got.State != "succeeded" || s.Added != 0 || s.Changed != 0 || s.Removed != 0 || s.Retained != 1 || s.Probe.Planned != 0 {
			t.Fatalf("%s: unexpected source delta %+v", key, s)
		}
	}
	view := touch.GenerateTouch()
	nodes := view.Subscriptions[0].Servers
	if len(nodes) != 2 || nodes[0].Retained || nodes[0].Name != "JP-01" || nodes[0].PingLatency != "21ms" || !nodes[1].Retained || nodes[1].Name != "HK-01" {
		t.Fatalf("wrong provider and retained rows: %+v", nodes)
	}
	members := configure.GetConnectedServersByOutbound(groups.Created[0]).Get()
	if len(members) != 1 || members[0].ID != 2 {
		t.Fatal("original group was redirected to the renamed node")
	}
	which := []*configure.Which{{ID: 1, TYPE: configure.SubscriptionServerType}}
	if _, _, _, err := snapshotDiagnostics(t.Context(), which, initial.Revision); !errors.Is(err, ErrPreviewChanged) {
		t.Fatal("stale selection was accepted")
	}
	targets, _, skipped, err := snapshotDiagnostics(t.Context(), which, view.Revision)
	check(err)
	if skipped != 0 || len(targets) != 1 || targets[0].node.GetName() != "JP-01" {
		t.Fatal("could not select the provider row for read-only diagnostics")
	}
	targets, _, skipped, err = snapshotSelectedNodes(t.Context(), which, view.Revision, true)
	check(err)
	if skipped != 1 || len(targets) != 0 {
		t.Fatal("ambiguous write-back target was allowed")
	}
}

func TestRegionAliasDiagnosticsWithRealCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" {
		t.Skip("requires the matching core in a disposable network namespace")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite, env.CoreStartupTimeout, env.V2rayBin, env.V2rayAssetsDirectory = true, 5, bin, os.Getenv("XRAY_LOCATION_ASSET")
	seen := make(chan struct{})
	udp := serverObj.SOCKS{Name: "JP-01", Server: "127.0.0.1", Port: udpFixture(t, "valid", seen), Protocol: "socks5"}
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "192.0.2.12")
	}))
	defer endpoint.Close()
	env.ExitIPURL = endpoint.URL
	addr := endpoint.Listener.Addr().String()
	relay, calls := exitRelay(t, addr, addr, "")
	relay.Name = "JP-02"
	oldUDP, oldRelay := udp, *relay
	oldUDP.Name, oldRelay.Name = "HK-01", "HK-02"
	if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{{
		Address: "https://provider.example",
		Servers: []configure.ServerRaw{
			{ServerObj: &udp, Latency: "21ms"}, {ServerObj: relay, Latency: "22ms"},
			{ServerObj: &oldUDP, Retained: true}, {ServerObj: &oldRelay, Retained: true},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	view := touch.GenerateTouch()
	which := []*configure.Which{{TYPE: configure.SubscriptionServerType, ID: 1}}
	report, err := testUDPBatch(t.Context(), which, view.Revision, udpFixtureTarget, 2*time.Second)
	if err != nil || report.Skipped != 0 || len(report.Items) != 1 || report.Items[0].State != "passed" {
		t.Fatalf("provider UDP result %+v: %v", report, err)
	}
	select {
	case <-seen:
	default:
		t.Fatal("UDP query did not reach the test relay")
	}
	req := ExitIPRequest{Which: &configure.Which{TYPE: configure.SubscriptionServerType, ID: 2}, Revision: view.Revision}
	got, err := queryExitIP(t.Context(), req, exitTLS(endpoint))
	if err != nil || calls.Load() != 1 || got.IP != "192.0.2.12" || got.Path != "subscription #1 / node #2" {
		t.Fatalf("provider exit %+v via %d relay calls: %v", got, calls.Load(), err)
	}
	if !slices.Equal(view.Subscriptions[0].Servers, touch.GenerateTouch().Subscriptions[0].Servers) {
		t.Fatal("read-only diagnostics changed provider or retained rows")
	}
}

func regionSources(t *testing.T) RegionRequest {
	t.Helper()
	resetReviewDB(t)
	add := func(host string, names ...string) {
		sub := configure.SubscriptionRaw{Address: "https://" + host + ".example/?secret=test"}
		for i, name := range names {
			n := reviewNode(t, fmt.Sprintf("%s%d", host, i))
			n.ServerObj.SetName(name)
			n.Retained = name == "hk-retained"
			n.Disabled = name == "hk-disabled"
			sub.Servers = append(sub.Servers, n)
		}
		if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{&sub}); err != nil {
			t.Fatal(err)
		}
	}
	add("first", "香港01", "HK 02", "🇭🇰-03", "Hong Kong 4", "HK 到期信息", "印度尼西亚", "hk-retained", "hk-disabled", "other")
	add("second", "HK → JP", "JP01", "Mumbai India", "Indonesia 3")
	add("ignored", "HK-other")
	view := touch.GenerateTouch()
	return RegionRequest{SubscriptionIDs: []int64{view.Subscriptions[0].SourceID, view.Subscriptions[1].SourceID}, Prefix: "Demo-"}
}

func TestRegionPreviewAndCreation(t *testing.T) {
	req := regionSources(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(configure.AddOutbound("demo-jp"))
	must(configure.AddOutbound("zzz"))
	must(configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, Sub: 0, ID: 1, Outbound: "zzz"}))
	preview, err := PreviewRegionGroups(req)
	must(err)
	raw, err := json.Marshal(preview)
	must(err)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "00000000") || strings.Contains(string(raw), ".example") {
		t.Fatal("private fields in preview")
	}
	if len(preview.Regions) != 17 || preview.Excluded.Count != 3 || preview.Unmatched.Count != 1 || preview.Multiple.Count != 1 || outboundExists("Demo-HK") {
		t.Fatalf("unexpected preview: %s", raw)
	}
	for _, r := range preview.Regions {
		want := map[string]int{"HK": 5, "JP": 2, "ID": 2, "IN": 1}[r.Code]
		if r.Matched != want || r.Conflict != (r.Code == "JP") {
			t.Errorf("region %s = %d (%v), want %d", r.Code, r.Matched, r.Examples, want)
		}
	}
	req.Revision = preview.Revision
	req.Regions = []string{"HK", "JP", "IN", "FR"}
	result, err := CreateRegionGroups(req)
	must(err)
	if !slices.Equal(result.Created, []string{"Demo-HK", "Demo-IN"}) || len(result.Skipped) != 2 || ActiveOutbound() != "zzz" || configure.GetConnectedServersByOutbound("Demo-HK").Len() != 5 || configure.GetOutboundSetting("demo-jp").MemberRule != nil {
		t.Fatalf("changed user groups or active exit: %+v / %s", result, ActiveOutbound())
	}
	if _, err = CreateRegionGroups(req); !errors.Is(err, ErrPreviewChanged) {
		t.Fatalf("duplicate creation: %v", err)
	}
	setting := configure.GetOutboundSetting("Demo-HK")
	rule := setting.MemberRule
	if rule == nil || rule.ExcludePattern == nil || !slices.Equal(rule.SubscriptionIDs, req.SubscriptionIDs) {
		t.Fatal("missing dynamic rule")
	}
	rule.ExcludePattern = nil
	must(ApplyOutboundSetting("Demo-HK", setting))
	if configure.GetConnectedServersByOutbound("Demo-HK").Len() != 5 {
		t.Fatal("legacy client silently removed exclusion")
	}
	empty := ""
	rule.ExcludePattern = &empty
	must(ApplyOutboundSetting("Demo-HK", setting))
	if configure.GetConnectedServersByOutbound("Demo-HK").Len() != 6 {
		t.Fatal("explicit clearing ignored")
	}
}

func TestRegionPreviewChanged(t *testing.T) {
	for _, op := range []string{"sourceDeleted", "nodeEdited", "groupAdded"} {
		t.Run(op, func(t *testing.T) {
			req := regionSources(t)
			p, err := PreviewRegionGroups(req)
			if err != nil {
				t.Fatal(err)
			}
			req.Revision = p.Revision
			req.Regions = []string{"HK", "ID"}
			switch op {
			case "sourceDeleted":
				err = configure.RemoveSubscriptions([]int{0})
			case "nodeEdited":
				sub := configure.GetSubscription(0)
				sub.Servers[0] = reviewNode(t, "edited")
				sub.Servers[0].ServerObj.SetName("香港01")
				err = configure.SetSubscription(0, sub)
			case "groupAdded":
				err = configure.AddOutbound("DEMO-hk")
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = CreateRegionGroups(req); !errors.Is(err, ErrPreviewChanged) || outboundExists("Demo-ID") {
				t.Fatalf("mutated a stale preview: %v", err)
			}
		})
	}
}

func TestRegionBatchRollback(t *testing.T) {
	for _, op := range []string{"db", "reload", "success"} {
		t.Run(op, func(t *testing.T) {
			req := regionSources(t)
			p, err := PreviewRegionGroups(req)
			if err != nil {
				t.Fatal(err)
			}
			req.Revision = p.Revision
			req.Regions = []string{"HK", "ID"}
			if op == "db" {
				_, err = db.GetDB().Exec(`CREATE TRIGGER fail_region BEFORE INSERT ON outbound_names WHEN NEW.name='Demo-ID' BEGIN SELECT RAISE(ABORT,'db test'); END`)
				if err != nil {
					t.Fatal(err)
				}
				defer db.GetDB().Exec("DROP TRIGGER fail_region")
			}
			calls := 0
			_, err = createRegions(req, func() error {
				calls++
				if op == "reload" && calls == 1 {
					return errors.New("bad generation")
				}
				return nil
			})
			if op == "success" {
				if err != nil || calls != 1 || configure.GetActiveOutbound() != "proxy" {
					t.Fatalf("created batch: %v / %d", err, calls)
				}
				return
			}
			if err == nil || calls != map[string]int{"db": 0, "reload": 2}[op] {
				t.Fatalf("unexpected recovery: %v / %d", err, calls)
			}
			var orphan int
			if err := db.GetDB().QueryRow("SELECT count(*) FROM system_config WHERE key LIKE 'outbound.Demo-%'").Scan(&orphan); err != nil {
				t.Fatal(err)
			}
			if len(configure.GetOutbounds()) != 1 || orphan != 0 || configure.GetPreferredOutbound() != "" {
				t.Fatal("partial groups or settings left behind")
			}
		})
	}
}
