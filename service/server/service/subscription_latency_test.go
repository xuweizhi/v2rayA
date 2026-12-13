package service

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/v2rayA/v2rayA/conf"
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
