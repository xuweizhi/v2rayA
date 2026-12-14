package v2ray

import (
	"strings"
	"testing"

	statspb "github.com/v2fly/v2ray-core/v5/app/stats/command"
	"github.com/v2rayA/v2rayA/db/configure"
)

func TestCustomAPIPrefixCountsTowardsTraffic(t *testing.T) {
	got := sumInboundTraffic([]*statspb.Stat{
		{Name: "inbound>>>api-in_ipv4>>>traffic>>>uplink", Value: 500},
		{Name: "inbound>>>api-internal_ipv4>>>traffic>>>uplink", Value: 100}})
	if got.Uplink != 100 {
		t.Fatalf("counted %d bytes from custom inbound api-internal, want 100", got.Uplink)
	}
}

func TestCancelSubscriptionIsIdempotent(t *testing.T) {
	feed := NewSubscriptions(2)
	feed.RegisterProduct("traffic")
	box := feed.SubscribeMessage("traffic")
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("repeated cancel caused %v", p)
		}
	}()
	box.Cancel()
	box.Cancel()
	box.Cancel()
}

func TestDNSMatcherErrorsIncludeLineAndNeverBecomeCatchAll(t *testing.T) {
	setting := configure.NewSetting()
	for _, bad := range []string{
		"domain:", "suffix: ", "regexp:", "full:", "keyword:", "geosite:", "regexp:[", "full:.",
		"geosite:cn@!", "geosite:cn@ @cn", "ext:test.dat:@cn", "ext:test.dat:cn@!", "ext:../test.dat:cn",
	} {
		t.Run(bad, func(t *testing.T) {
			rules := []configure.DnsRule{{Action: "reject", Domains: "ok.test\n" + bad}}
			err := ValidateDNSRules(rules, setting)
			if err == nil || !strings.Contains(err.Error(), "line 2") {
				t.Fatalf("validation error = %v", err)
			}
			tmpl := &Template{Setting: setting}
			if err := tmpl.generateDnsModuleConfigWithRules(nil, rules); err == nil {
				t.Error("invalid matcher survived template generation")
			}
		})
	}
	for _, rule := range []configure.DnsRule{{ClientIP: "1.2.3.4/55", Action: "reject"}, {IP: "bad", Action: "reject"}, {Server: "udp://broken:80000"}} {
		if err := ValidateDNSRules([]configure.DnsRule{rule}, setting); err == nil {
			t.Errorf("accepted %+v", rule)
		}
	}
	if err := ValidateDNSRules([]configure.DnsRule{{Action: "reject", Domain: ""}}, setting); err != nil {
		t.Fatalf("intentional catch-all rejected: %v", err)
	}
}

func TestDNSQueryTypeFilterValidation(t *testing.T) {
	for _, invalid := range []string{"typo", " , ", "A,", "A,*", "TYPE65536", "-1"} {
		rules := []configure.DnsRule{{QueryType: invalid, Action: "reject"}}
		if err := ValidateDNSRules(rules, nil); err == nil {
			t.Errorf("accepted invalid query type %q", invalid)
		}
	}
	for _, valid := range []string{"", "*", " * ", "a, AAAA,HTTPS", "TYPE65280, 99"} {
		rule, err := parseDNSRule(configure.DnsRule{QueryType: valid, Action: "reject"})
		if err != nil {
			t.Errorf("valid query type %q: %v", valid, err)
		}
		if valid == "a, AAAA,HTTPS" && strings.Join(rule.queryTypes, ",") != "A,AAAA,HTTPS" {
			t.Errorf("query types = %v", rule.queryTypes)
		}
	}
}

func TestDNSRuleGeositeTagsAndResolverPorts(t *testing.T) {
	if _, err := parseDNSPatterns("geosite:google@cn@!ads\next:custom.dat:site@!cn\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := parseDNSPatterns(" \n\t "); err == nil {
		t.Fatal("whitespace became an unconditional rule")
	}
	for _, bad := range []string{
		"https://example.org:0/dns-query", "https://[::1]:99999", "https://resolver:/path",
		"udp://host:+10", "tcp://[broken", "dns\tname", "tls://host:65536",
	} {
		if _, _, _, err := parseDNSUpstream(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
