package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

// Run with a real core in an isolated network and mount namespace.
func TestSettingReloadWithMainCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" {
		t.Skip("set V2RAYA_NETNS_TEST_CORE in an isolated network namespace")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	mode := os.Getenv("V2RAYA_NETNS_TEST_MODE")
	env.V2rayBin, env.Lite = bin, mode == ""
	env.CoreStartupTimeout = 5
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	node, err := serverObj.NewFromLink("http", "http://127.0.0.1:17900")
	check(err)
	check(configure.AppendServers([]*configure.ServerRaw{{ServerObj: node}}))
	check(configure.AddConnect(configure.Which{TYPE: configure.ServerType, ID: 1, Outbound: "proxy"}))
	s := configure.NewSetting()
	s.RulePortMode = configure.RoutingAMode
	if mode != "" {
		s.Transparent, s.TransparentType = configure.TransparentFollowRule, configure.TransparentType(mode)
	}
	check(configure.SetSetting(s))
	route := "default: proxy"
	check(configure.SetRoutingA(&route))
	check(v2ray.UpdateV2RayConfig())
	defer func() {
		p := v2ray.ProcessManager.Process()
		v2ray.ProcessManager.Stop(true)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if p != nil {
			check(p.WaitUntilExit(ctx))
		}
	}()
	apply := func(s *configure.Setting, wantReload bool) {
		t.Helper()
		before := v2ray.ProcessManager.Process()
		check(UpdateSetting(s))
		if after := v2ray.ProcessManager.Process(); after == nil || (after != before) != wantReload {
			t.Fatalf("expected reload=%t, process %p -> %p", wantReload, before, after)
		}
		if v2ray.ProcessManager.GetRunningTemplate().HasPendingRuleChanges() {
			t.Fatal("successful save left pending rules")
		}
	}
	apply(GetSetting(), false)
	prefs := GetSetting()
	prefs.Novice = !prefs.Novice
	prefs.SubscriptionAutoUpdateMode = configure.AutoUpdateAtIntervals
	prefs.SubscriptionAutoUpdateIntervalHour = 13
	apply(prefs, false)
	if got := GetSetting(); got.Novice != prefs.Novice || got.SubscriptionAutoUpdateIntervalHour != 13 {
		t.Fatal("preferences were not saved")
	}
	route = "default: direct"
	check(configure.SetRoutingA(&route))
	apply(GetSetting(), true)
	check(configure.SetDomainsExcluded("example.org"))
	apply(GetSetting(), true)
	check(configure.SetDomainsExcluded("example.org\n"))
	apply(GetSetting(), false)
	check(configure.SetTproxyWhiteIpGroups(nil, []string{"192.0.2.0/24"}))
	apply(GetSetting(), mode == "redirect" || mode == "tproxy")
	apply(GetSetting(), false)
	network := GetSetting()
	network.RouteOnly = !network.RouteOnly
	apply(network, true)

	// Exercise a real log level change while the previous core has a log writer.
	defer log.SetLogLevel(env.LogLevel)
	network.LogLevel = "warning"
	apply(network, true)
	if log.GetLevel() != log.ParseLevel(network.LogLevel) {
		t.Fatal("log level change did not take effect")
	}
}
