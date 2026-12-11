package service

import (
	"errors"
	"slices"
	"testing"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/kernel/ipforward"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

func TestRoutingRuleRevisionAndLegacySettings(t *testing.T) {
	resetReviewDB(t)
	initial := configure.NewSetting()
	initial.IpForward = ipforward.IsIpForwardOn()
	initial.RoutingRules = []configure.RoutingRuleItem{{Outbound: "block", Network: "tcp"}}
	if err := configure.SetSetting(initial); err != nil {
		t.Fatal(err)
	}
	initialState := GetRoutingRules()
	if initialState.Rules[0].Active() {
		t.Fatal("legacy network rule active on read")
	}
	rules := append(initialState.Rules, configure.RoutingRuleItem{Outbound: "direct", Source: []string{"192.0.2.1"}})
	state, err := UpdateRoutingRules(rules, initialState.Revision)
	if err != nil || len(state.Rules) != 2 {
		t.Fatalf("save rules: %v %+v", err, state)
	}
	if _, err = UpdateRoutingRules([]configure.RoutingRuleItem{}, initialState.Revision); !errors.Is(err, ErrRoutingRulesChanged) {
		t.Fatal("stale save", err)
	}
	legacy := GetSetting()
	legacy.RoutingRules = nil
	legacy.LogLevel = "warning"
	if err = UpdateSetting(legacy); err != nil {
		t.Fatal(err)
	}
	if state.Revision != GetRoutingRules().Revision || GetSetting().LogLevel != "warning" {
		t.Fatal("unrelated settings update lost rules or settings")
	}
	legacy.RoutingRules = []configure.RoutingRuleItem{{Outbound: "direct", Domain: []string{"full:example.test"}}}
	if err = UpdateSetting(legacy); !errors.Is(err, ErrRoutingRulesChanged) {
		t.Fatal("stale legacy editor", err)
	}
	first := append([]configure.RoutingRuleItem{}, rules...)
	first[0].Port = "443"
	second := append([]configure.RoutingRuleItem{}, rules...)
	second[0].Port = "80"
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, input := range [][]configure.RoutingRuleItem{first, second} {
		go func() { <-start; _, err := UpdateRoutingRules(input, state.Revision); done <- err }()
	}
	close(start)
	a, b := <-done, <-done
	if !(a == nil && errors.Is(b, ErrRoutingRulesChanged) || b == nil && errors.Is(a, ErrRoutingRulesChanged)) {
		t.Fatalf("concurrent editors: %v, %v", a, b)
	}
	if _, err = UpdateRoutingRules([]configure.RoutingRuleItem{}, GetRoutingRules().Revision); err != nil || len(GetRoutingRules().Rules) != 0 {
		t.Fatal("clear list", err)
	}
}

func TestRuleDetectionSourceAndCandidateOrder(t *testing.T) {
	tmpl := &v2ray.Template{LogicalInboundTags: map[string]string{"socks_ipv4": "socks", "socks_ipv6": "socks"}}
	tmpl.Routing.Rules = []coreObj.RoutingRule{
		{Source: []string{"2001:db8::/64"}, InboundTag: []string{"socks_ipv4", "socks_ipv6"}, Network: "udp", OutboundTag: "device"},
		{IP: []string{"geoip:cn"}, Network: "tcp", OutboundTag: "regional"},
		{OutboundTag: "direct"},
	}
	for _, tc := range []struct {
		src, in, network, want string
		uncertain              bool
	}{
		{"2001:db8::a", "socks", "udp", "device", false},
		{"2001:db8::a", "socks_ipv6", "udp", "device", false},
		{"192.0.2.8", "socks", "udp", "direct", false},
		{"", "socks", "udp", "direct", true},
		{"", "other", "udp", "direct", false},
		{"192.0.2.8", "socks", "tcp", "direct", true},
	} {
		got := detectRuleOnTemplate(tmpl, "192.0.2.10", "53", tc.network, tc.in, tc.src)
		if got.Outbound != tc.want || got.Uncertain != tc.uncertain {
			t.Errorf("%+v => %+v", tc, got)
		}
	}
	if _, err := DetectRule("example.test", "80", "tcp", "socks", "10.0.0.1/24"); err == nil {
		t.Fatal("accepted CIDR in sourceIP query")
	}
}

func TestRoutingMemberTagAliases(t *testing.T) {
	got := uniqueMemberGroups([]coreObj.OutboundObject{
		{Tag: "actual", Balancers: []string{"tv"}},
		{Tag: "shared", Balancers: []string{"tv", "desktop"}},
		{Tag: "internal"},
	})
	if len(got) != 1 || got["actual"] != "tv" {
		t.Fatal(got)
	}
}

func TestRoutingRuleSavedCustomInboundAndAlias(t *testing.T) {
	resetReviewDB(t)
	initial := configure.NewSetting()
	initial.IpForward = ipforward.IsIpForwardOn()
	if err := configure.SetSetting(initial); err != nil {
		t.Fatal(err)
	}
	if err := configure.SetCustomInbounds([]configure.CustomInbound{{Tag: "room", Protocol: "socks", Port: 20400}}); err != nil {
		t.Fatal(err)
	}
	state := GetRoutingRules()
	if !slices.Contains(state.Inbounds, "room") {
		t.Fatalf("configured inbound missing: %v", state.Inbounds)
	}
	rules := []configure.RoutingRuleItem{{Outbound: "direct", InboundTag: []string{"room"}}}
	if _, err := UpdateRoutingRules(rules, state.Revision); err != nil {
		t.Fatal(err)
	}
	if got := GetRoutingRules().Rules; len(got) != 1 || len(got[0].InboundTag) != 1 || got[0].InboundTag[0] != "room" {
		t.Fatal(got)
	}
	rules[0].InboundTag = []string{"api-in"}
	if _, err := UpdateRoutingRules(rules, GetRoutingRules().Revision); err == nil {
		t.Fatal("accepted an internal input")
	}
}
