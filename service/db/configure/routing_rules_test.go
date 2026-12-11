package configure

import (
	"strings"
	"testing"
)

func TestVisualRoutingRuleCompatibility(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		rule RoutingRuleItem
		want bool
	}{
		{RoutingRuleItem{Outbound: "block", Network: "tcp"}, false},
		{RoutingRuleItem{Outbound: "block", Enabled: &yes, Network: "udp"}, true},
		{RoutingRuleItem{Outbound: "block", Enabled: &no, Domain: []string{"full:a.test"}}, false},
		{RoutingRuleItem{Outbound: "proxy", Source: []string{"fd00::/8"}}, true},
		{RoutingRuleItem{Outbound: "proxy", InboundTag: []string{"tv"}}, true},
		{RoutingRuleItem{Outbound: "proxy", IP: []string{"!geoip:cn", "ext-ip:custom.dat:code", "2001:db8::1"}}, true},
		{RoutingRuleItem{Outbound: "direct", Domain: []string{"regexp:^(a|b)[0-9]{2,3}$", "ext-site:mine.dat:tv", "dotless:"}, Port: "53,443,3000-4000"}, true},
	} {
		if err := ValidateRoutingRules([]RoutingRuleItem{tc.rule}); err != nil || tc.rule.Active() != tc.want {
			t.Fatalf("%+v: active %v, err %v", tc.rule, tc.rule.Active(), err)
		}
	}
	for _, tc := range []struct {
		field string
		rule  RoutingRuleItem
	}{
		{"condition", RoutingRuleItem{Outbound: "block"}},
		{"source", RoutingRuleItem{Outbound: "block", Source: []string{"host.test"}}},
		{"source", RoutingRuleItem{Outbound: "block", Source: []string{"fe80::1%eth0"}}},
		{"inboundTag", RoutingRuleItem{Outbound: "block", InboundTag: []string{" tv "}}},
		{"ip", RoutingRuleItem{Outbound: "block", IP: []string{"2001:db8::/150"}}},
		{"domain", RoutingRuleItem{Outbound: "block", Domain: []string{"regexp:["}}},
		{"domain", RoutingRuleItem{Outbound: "block", Domain: []string{"ext-site:example.dat:cn@@"}}},
		{"domain", RoutingRuleItem{Outbound: "block", Domain: []string{"geosite:@ads"}}},
		{"ip", RoutingRuleItem{Outbound: "block", IP: []string{"ext-ip:example.dat:!"}}},
		{"port", RoutingRuleItem{Outbound: "block", Port: "8443-443"}},
		{"network", RoutingRuleItem{Outbound: "block", Network: "t"}},
	} {
		err := ValidateRoutingRules([]RoutingRuleItem{{Outbound: "direct", Port: "443"}, tc.rule})
		if err == nil || !strings.Contains(err.Error(), "rule 2") || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("%+v: got %v", tc, err)
		}
	}
}
