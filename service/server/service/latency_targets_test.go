package service

import (
	"context"
	"testing"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

func TestLatencyResultsFollowRefreshedMembership(t *testing.T) {
	resetReviewDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	a, b, c, dup := reviewNode(t, "alpha"), reviewNode(t, "bravo"), reviewNode(t, "charlie"), reviewNode(t, "duplicate")
	b.Latency = "old"
	must(configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: "https://provider.example", Servers: []configure.ServerRaw{a, b, c, dup, dup}}}))
	which := []*configure.Which{}
	for _, id := range []int{1, 2, 3, 4, 5, 6, 3} {
		which = append(which, &configure.Which{TYPE: configure.SubscriptionServerType, ID: id})
	}
	targets, skipped, err := snapshotLatencyTargets(ctx, which, configure.GetSettingNotNil())
	must(err)
	if len(targets) != 3 || skipped != 3 {
		t.Fatalf("snapshot got %d targets, skipped %d", len(targets), skipped)
	}
	for _, target := range targets {
		if target.which.ID > 3 {
			t.Fatal("ambiguous target measured")
		}
	}
	targets[0].which.Latency = "11ms"
	targets[1].which.Latency = "22ms"
	targets[2].which.Latency = "33ms"
	current := configure.GetSubscription(0)
	c.Fav = true
	c.Disabled = true
	c.ServerObj.SetName("renamed")
	b.ServerObj.(*serverObj.V2Ray).ID = "00000000-0000-0000-0000-000000000009"
	current.Servers = []configure.ServerRaw{c, b, dup}
	must(configure.SetSubscription(0, current))
	got, err := saveProbeResults(ctx, targets)
	must(err)
	if len(got) != 1 || got[0].ID != 1 || got[0].Latency != "33ms" {
		t.Fatalf("unexpected remapped results %+v", got)
	}
	current = configure.GetSubscription(0)
	if !current.Servers[0].Fav || !current.Servers[0].Disabled || current.Servers[0].Latency != "33ms" || current.Servers[1].Latency != "old" || current.Servers[2].Latency != "" {
		t.Fatal("incorrect fields after concurrent edits")
	}
	targets, _, err = snapshotLatencyTargets(ctx, which[:1], configure.GetSettingNotNil())
	must(err)
	current.Extra.PreferNodeDNS = true
	current.Extra.NodeDNS = []string{"udp://127.0.0.1:53"}
	must(configure.SetSubscription(0, current))
	got, err = saveProbeResults(ctx, targets)
	must(err)
	if len(got) != 0 {
		t.Fatal("wrote a result after subscription DNS changed")
	}
}

func TestLatencyResultsCheckStandaloneIdentityAndBackend(t *testing.T) {
	resetReviewDB(t)
	node, err := serverObj.NewFromLink("trojan", "trojan://demo@node.example:443")
	if err != nil {
		t.Fatal(err)
	}
	first := reviewNode(t, "delete")
	if err := configure.AppendServers([]*configure.ServerRaw{&first, {ServerObj: node}}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	which := []*configure.Which{{TYPE: configure.ServerType, ID: 2}}
	targets, _, err := snapshotLatencyTargets(ctx, which, configure.GetSettingNotNil())
	if err != nil {
		t.Fatal(err)
	}
	targets[0].which.Latency = "10ms"
	if err := configure.RemoveServers([]int{0}); err != nil {
		t.Fatal(err)
	}
	got, err := saveProbeResults(ctx, targets)
	if err != nil || len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("standalone remapping %v %v", got, err)
	}
	settings := configure.GetSettingNotNil()
	settings.TrojanBackend = "v2ray"
	if err := configure.SetSetting(settings); err != nil {
		t.Fatal(err)
	}
	got, err = saveProbeResults(ctx, targets)
	if err != nil || len(got) != 0 {
		t.Fatalf("backend change %v %v", got, err)
	}
}
