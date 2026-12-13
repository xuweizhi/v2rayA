package v2ray

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
)

func TestSitePreviewChecksOnlyDomainFields(t *testing.T) {
	for _, tc := range []struct {
		name, fragment string
		used           bool
	}{
		{"ext-site", `{"routing":{"rules":[{"domain":["ext-site:LoyalsoldierSite.dat:GFW@ads"]}]}}`, true},
		{"csv", `{"routing":{"rules":[{"domains":"example.org,ext-domain:LoyalsoldierSite.dat:gfw"}]}}`, true},
		{"hosts", `{"DNS":{"Hosts":{"ext:LoyalsoldierSite.dat:gfw":"192.0.2.1"}}}`, true},
		{"dns-server", `{"dns":{"servers":["localhost",{"domains":["ext:LoyalsoldierSite.dat:gfw"]}]}}`, true},
		{"dns-outbound", `{"outbounds":[{"protocol":"dns","settings":{"rules":[{"domain":"ext:LoyalsoldierSite.dat:gfw"}]}}]}`, true},
		{"sniffing", `{"inbounds":[{"sniffing":{"domainsExcluded":["ext-site:LoyalsoldierSite.dat:gfw"]}}]}`, true},
		{"unrelated", `{"dns":{"hosts":{"example.org":"ext:LoyalsoldierSite.dat:gfw"}},"outbounds":[{"tag":"ext-site:LoyalsoldierSite.dat:gfw","settings":{"password":"ext:LoyalsoldierSite.dat:gfw"}}]}`, false},
		{"other-file", `{"routing":{"rules":[{"domain":["ext:another.dat:gfw"]}]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var doc map[string]any
			if err := json.Unmarshal([]byte(tc.fragment), &doc); err != nil {
				t.Fatal(err)
			}
			v := &sitePreview{candidate: &asset.SiteCandidate{Codes: map[string]bool{}}}
			if err := v.checkFragment(doc); (err != nil) != tc.used || v.referenced != tc.used {
				t.Fatalf("referenced=%v, missing-category error=%v", v.referenced, err)
			}
			v.candidate.Codes["gfw"] = true
			v.referenced = false
			if err := v.checkFragment(doc); err != nil || v.referenced != tc.used {
				t.Fatalf("referenced=%v, valid-category error=%v", v.referenced, err)
			}
		})
	}
}

func TestSitePreviewChecksActiveCategories(t *testing.T) {
	v := &sitePreview{candidate: &asset.SiteCandidate{Codes: map[string]bool{"gfw": true}}}
	s := configure.NewSetting()
	s.Transparent = configure.TransparentClose
	s.RulePortMode = configure.GfwlistMode
	if err := v.checkStopped(s); err == nil || !strings.Contains(err.Error(), "greatfire") {
		t.Fatal(err)
	}
	s.RulePortMode = configure.WhitelistMode
	if err := v.checkStopped(s); err == nil || !strings.Contains(err.Error(), "geolocation-!cn") {
		t.Fatal(err)
	}
	s.RulePortMode = configure.RoutingAMode
	enabled := false
	s.RoutingRules = []configure.RoutingRuleItem{{Domain: []string{"ext:LoyalsoldierSite.dat:other"}, Enabled: &enabled}}
	if err := v.checkStopped(s); err != nil {
		t.Fatal(err)
	}
	enabled = true
	if err := v.checkStopped(s); err == nil {
		t.Fatal("skipped active rule")
	}
	s.RoutingRules[0].Domain = []string{"ext:LoyalsoldierSite.dat:GFW@ads"}
	if err := v.checkStopped(s); err != nil {
		t.Fatal(err)
	}
}

func TestStoppedSitePreviewRespectsRoutingAModeAndCustomInbounds(t *testing.T) {
	oldRoute, oldInbounds, oldExcluded := configure.GetRoutingA(), configure.GetCustomInbounds(), configure.GetDomainsExcluded()
	t.Cleanup(func() {
		_ = configure.SetRoutingA(&oldRoute)
		_ = configure.SetCustomInbounds(oldInbounds)
		_ = configure.SetDomainsExcluded(oldExcluded)
	})
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	v := &sitePreview{candidate: &asset.SiteCandidate{Codes: map[string]bool{"gfw": true}}}
	missing := func(s *configure.Setting) {
		t.Helper()
		if err := v.checkStopped(s); err == nil || !strings.Contains(err.Error(), "missing rule category") {
			t.Fatalf("expected a missing category, got %v", err)
		}
	}
	s := configure.NewSetting()
	s.Transparent, s.RulePortMode = configure.TransparentClose, configure.CustomMode
	s.InboundSniffing = configure.InboundSniffingDisable
	t.Setenv("SITE_CATEGORY_TEST", "other")
	text := "default: proxy\ndomain(ext:'LoyalsoldierSite.dat:$$SITE_CATEGORY_TEST$$')->block"
	check(configure.SetRoutingA(&text))
	check(configure.SetCustomInbounds(nil))
	check(v.checkStopped(s)) // dormant global rule
	s.RulePortMode = configure.RoutingAMode
	missing(s)
	t.Setenv("SITE_CATEGORY_TEST", "GFW@ads")
	check(v.checkStopped(s))
	text = "default: proxy\n# domain(ext:'LoyalsoldierSite.dat:other')->block"
	check(configure.SetRoutingA(&text))
	check(v.checkStopped(s))
	s.RulePortMode = configure.CustomMode
	ci := configure.CustomInbound{Tag: "custom", Protocol: "socks", OutboundType: "routingA",
		RoutingARules: "default: proxy\ndomains('ext-site:LoyalsoldierSite.dat:other')->block"}
	check(configure.SetCustomInbounds([]configure.CustomInbound{ci}))
	check(v.checkStopped(s)) // port zero
	ci.Port = 18080
	check(configure.SetCustomInbounds([]configure.CustomInbound{ci}))
	missing(s)
	ci.OutboundType = "direct"
	check(configure.SetCustomInbounds([]configure.CustomInbound{ci}))
	check(configure.SetDomainsExcluded("example.org\next-domain:LoyalsoldierSite.dat:other"))
	check(v.checkStopped(s))
	s.InboundSniffing = configure.InboundSniffingHttpTLS
	missing(s)
}

func TestSitePreflightPrivateAndCancellable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test helper")
	}
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	dir := t.TempDir()
	env.V2rayBin = filepath.Join(dir, "core")
	env.V2rayAssetsDirectory = dir
	env.V2rayConfigDirectory = t.TempDir()
	t.Setenv("xray.location.asset", "wrong")
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "old.dat"), "other")
	write(filepath.Join(dir, asset.SiteFile), "live")
	write(filepath.Join(env.V2rayConfigDirectory, "a.jsonc"), `{"routing":{"rules":[{"domain":["ext:LoyalsoldierSite.dat:test"]}]}}`)
	write(filepath.Join(dir, "new"), "staged")
	v := &sitePreview{candidate: &asset.SiteCandidate{Path: filepath.Join(dir, "new"), Codes: map[string]bool{"test": true}}, dependencies: map[string]string{}}
	tmpl := &Template{preview: v}
	write(env.V2rayBin, `#!/bin/sh
set -eu
test "$1" = run
test "$4" = -test
test -f "${2#--config=}"
test -d "${3#--confdir=}"
test "$(cat "$XRAY_LOCATION_ASSET/LoyalsoldierSite.dat")" = staged
test "$(cat "$XRAY_LOCATION_ASSET/old.dat")" = other
test "$(cat LoyalsoldierSite.dat)" = live
echo "$XRAY_LOCATION_ASSET" > captured
`)
	if err := v.test(context.Background(), tmpl); err != nil {
		t.Fatal(err)
	}
	path, err := os.ReadFile(filepath.Join(dir, "captured"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(strings.TrimSpace(string(path))); !os.IsNotExist(err) || os.Getenv("XRAY_LOCATION_ASSET") != dir {
		t.Fatal("leaked staging directory or environment")
	}
	write(env.V2rayBin, "#!/bin/sh\nexec sleep 15\n")
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if err := v.test(ctx, tmpl); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
