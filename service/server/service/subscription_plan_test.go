package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

// The same planning code is used for initial selection and for replacing
// a running child. Neither may interpret a broken record as an empty group.
func TestSubscriptionPlanRejectsUnreadableInputs(t *testing.T) {
	for _, key := range []string{"outbound.proxy:setting", "outbound.proxy:connectedServers", "system:activeOutbound", "system:setting", "system:ports", "system:customInbounds", "system:dnsRules", "system:routingA", "system:domainsExcluded", "system:tproxyWhiteIpGroups"} {
		t.Run(key, func(t *testing.T) {
			resetReviewDB(t)
			sub := &configure.SubscriptionRaw{Address: "https://provider.invalid", AutoSelect: true, Servers: []configure.ServerRaw{reviewNode(t, "before")}}
			if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{sub}); err != nil {
				t.Fatal(err)
			}
			if _, err := db.GetDB().Exec("INSERT OR REPLACE INTO system_config(key,value) VALUES (?,?)", key, "{"); err != nil {
				t.Fatal(err)
			}
			if key == "system:setting" {
				if _, err := PatchSetting([]byte(`{"novice":true}`)); err == nil {
					t.Fatal("overwrote unreadable settings")
				}
			}
			next := subscriptionFetchResult{infos: []serverObj.ServerObj{reviewNode(t, "after").ServerObj}}
			sources, err := configure.ReadSubscriptions()
			if err != nil {
				t.Fatal(err)
			}
			var out refreshOutcome
			membershipMu.Lock()
			err = commitSubscription(0, sources, next, refreshOptions{scheduled: true}, &out)
			membershipMu.Unlock()
			if err == nil || out.FailedAt == "preflight" || configure.GetSubscription(0).Servers[0].ServerObj.GetName() != "before" || v2ray.ProcessManager.Running() {
				t.Fatalf("bad record published or preflight attempted: %v, %+v", err, out.Publication)
			}
		})
	}
}

func TestSubscriptionUpdateErrorDoesNotExposeDetails(t *testing.T) {
	const marker = "DO-NOT-EXPOSE"
	for _, cause := range []error{
		errors.New("https://provider.invalid/?token=" + marker),
		fmt.Errorf("%s: %w", marker, context.Canceled),
		fmt.Errorf("%s: %w", marker, errSourceChanged),
		fmt.Errorf("%s: %w", marker, subscriptionHTTPError(404)),
		errors.Join(errSourcePublish, &publicationError{status: v2ray.Publication{FailedAt: "preflight", DataState: "unchanged", CoreState: "unchanged"}, cause: errors.New(marker)}),
	} {
		for _, editing := range []bool{true, false} {
			got := SubscriptionUpdateError(cause, editing)
			if got == nil || strings.Contains(got.Error(), marker) || strings.Contains(refreshReason(cause), marker) {
				t.Fatal("private details exposed")
			}
			if errors.Is(cause, errSourcePublish) && !strings.Contains(got.Error(), "preflight") {
				t.Fatal("lost safe failure stage")
			}
		}
	}
}

func TestSubscriptionCandidateIsolationAndOrder(t *testing.T) {
	resetReviewDB(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s := configure.NewSetting()
	s.AutoBackup = false
	s.RulePortMode = configure.RoutingAMode
	check(configure.SetSetting(s))
	route := "default: proxy"
	check(configure.SetRoutingA(&route))
	check(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
	first, second := reviewNode(t, "first"), reviewNode(t, "second")
	second.ServerObj.SetName("first")
	check(configure.AppendServers([]*configure.ServerRaw{&second}))
	check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: "https://provider.invalid", Servers: []configure.ServerRaw{first}}}))
	check(configure.AddOutbound("backup"))
	check(configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, ID: 1, Sub: 0, Outbound: "proxy"}))
	check(configure.AddConnect(configure.Which{TYPE: configure.ServerType, ID: 1, Outbound: "backup"}))
	snapshot, err := configure.ReadNodeSnapshot()
	check(err)
	ordered, active, err := configure.ReadCoreMembers(nil)
	check(err)
	if active != "proxy" || ordered.Len() != 2 || ordered.Get()[1].Outbound != "backup" {
		t.Fatalf("wrong group order")
	}
	before, err := json.Marshal(snapshot)
	check(err)
	selection, err := v2ray.ReadCoreSelection(ordered, snapshot, active)
	check(err)
	tmpl, err := selection.Template()
	check(err)
	defer tmpl.Close()
	after, err := json.Marshal(snapshot)
	check(err)
	if string(before) != string(after) || snapshot.Servers[0].ServerObj.GetName() != "first" || selection.MatchesRunning(tmpl) {
		t.Fatal("unsafe cross-group rename or mutated rows")
	}
	repeated, err := v2ray.ReadCoreSelection(ordered, snapshot, active)
	check(err)
	if !selection.SameInput(repeated) {
		t.Fatal("candidate no longer has its original input")
	}
	snapshot.Subscriptions[0].Servers[0].ServerObj.SetName("new")
	renamed, err := v2ray.ReadCoreSelection(ordered, snapshot, active)
	check(err)
	if selection.SameInput(renamed) || renamed.MatchesRunning(tmpl) {
		t.Fatal("candidate with ambiguous old labels reused")
	}
}

// Position zero in newIDs means an intentional removal. An out-of-range
// reference or an unreadable fallback member must not take the same path.
func TestSubscriptionPlanPreservesInvalidSelections(t *testing.T) {
	for _, mode := range []string{"automatic", "dynamic-fallback"} {
		t.Run(mode, func(t *testing.T) {
			resetReviewDB(t)
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			sub := &configure.SubscriptionRaw{Address: "https://provider.invalid", AutoSelect: true, Servers: []configure.ServerRaw{reviewNode(t, "before")}}
			check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{sub}))
			sources, err := configure.ReadSubscriptions()
			check(err)
			saved := configure.Which{TYPE: configure.SubscriptionServerType, ID: 99, Outbound: "proxy"}
			if mode == "dynamic-fallback" {
				group := configure.GetOutboundSetting("proxy")
				group.MemberRule = &configure.OutboundMemberRule{SubscriptionIDs: []int64{sources[0].DatabaseID}, Mode: "keyword", Pattern: "no-match"}
				check(configure.SetOutboundSetting("proxy", group))
				saved.TYPE = configure.ServerType
			}
			check(configure.AddConnect(saved))
			next := subscriptionFetchResult{infos: []serverObj.ServerObj{reviewNode(t, "after").ServerObj}}
			plan := new(subscriptionPlan)
			if err = planSubscription(0, sources, next, refreshOptions{scheduled: true}, plan); err == nil {
				t.Fatal("refresh treated an invalid reference as removal")
			}
			prev := configure.GetSubscription(0)
			if err = planSubscriptionEdit(0, prev, *prev, []int{0, 1}, true, plan); err == nil {
				t.Fatal("edit treated an invalid reference as removal")
			}
			members := configure.GetConnectedServersByOutbound("proxy").Get()
			if len(members) != 1 || !members[0].EqualTo(saved) || configure.GetSubscription(0).Servers[0].ServerObj.GetName() != "before" {
				t.Fatal("preparing a failed candidate modified the saved selection")
			}
		})
	}
}
