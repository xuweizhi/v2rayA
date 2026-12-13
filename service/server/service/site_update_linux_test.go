package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/v2fly/v2ray-core/v5/app/router/routercommon"
	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"golang.org/x/net/proxy"
	"google.golang.org/protobuf/proto"
)

// Local CONNECT echo, private asset directory and loopback-only dynamic ports.
func TestRuleRecoveryWithRealCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" {
		t.Skip("run with V2RAYA_NETNS_TEST_CORE inside a disposable network namespace")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	saved := *env
	defer func() { *env = saved }()
	env.Lite = true
	env.V2rayAssetsDirectory = t.TempDir()
	env.V2rayConfigDirectory = t.TempDir()
	env.V2rayBin = bin
	env.CoreStartupTimeout = 5
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	rules := func(code, domain string) []byte {
		data, err := proto.Marshal(&routercommon.GeoSiteList{Entry: []*routercommon.GeoSite{{CountryCode: code, Domain: []*routercommon.Domain{{Type: routercommon.Domain_RootDomain, Value: domain}}}}})
		check(err)
		return data
	}
	old, next := rules("GFW", "first.example"), rules("GFW", "second.example")
	invalid := rules("OTHER", "second.example")
	site := filepath.Join(env.V2rayAssetsDirectory, asset.SiteFile)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/old":
			_, _ = w.Write(old)
		case "/invalid":
			_, _ = w.Write(invalid)
		default:
			_, _ = w.Write(next)
		}
	}))
	defer server.Close()
	update := func(name string) error {
		_, err := UpdateGFWList(context.Background(), server.URL+"/"+name)
		return err
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			return
		}
		c, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(20 * time.Second))
		_, _ = fmt.Fprint(rw, "HTTP/1.1 200 OK\r\n\r\n")
		_ = rw.Flush()
		_, _ = io.Copy(c, c)
	}))
	defer upstream.Close()
	node, err := serverObj.NewFromLink("http", upstream.URL)
	check(err)
	check(configure.AppendServers([]*configure.ServerRaw{{ServerObj: node}}))
	check(configure.AddConnect(configure.Which{TYPE: configure.ServerType, ID: 1, Outbound: "proxy"}))
	free := func() int {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		check(err)
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	port := free()
	check(configure.SetPorts(&configure.Ports{Socks5: port}))
	setting := configure.NewSetting()
	setting.Transparent = configure.TransparentClose
	setting.PortSharing = false
	setting.DnsListenAddr = fmt.Sprintf("127.0.0.1:%d", free())
	setting.RulePortMode = configure.RoutingAMode
	setting.InboundSniffing = configure.InboundSniffingDisable
	setting.ProxyModeWhenSubscribe = ""
	check(configure.SetSetting(setting))
	route := "default: proxy"
	check(configure.SetRoutingA(&route))
	check(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
	check(update("old"))
	if v2ray.ProcessManager.Running() {
		t.Fatal("started a stopped service")
	}
	check(v2ray.UpdateV2RayConfig())
	defer func() {
		p := v2ray.ProcessManager.Process()
		v2ray.ProcessManager.Stop(true)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := p.WaitUntilExit(ctx); err != nil {
			t.Error(err)
		}
	}()
	current := v2ray.ProcessManager.Process()
	check(update("old"))
	if v2ray.ProcessManager.Process() != current {
		t.Fatal("restarted for an unused resource")
	}
	setting.RoutingRules = []configure.RoutingRuleItem{{Outbound: "block", Domain: []string{"ext:LoyalsoldierSite.dat:gfw"}}}
	check(configure.SetSetting(setting))
	check(v2ray.UpdateV2RayConfig())
	current = v2ray.ProcessManager.Process()
	connect := func() net.Conn {
		t.Helper()
		dial, err := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", port), nil, &net.Dialer{Timeout: time.Second})
		check(err)
		conn, err := dial.Dial("tcp", "192.0.2.150:18080")
		check(err)
		return conn
	}
	verify := func(c net.Conn) {
		t.Helper()
		check(c.SetDeadline(time.Now().Add(3 * time.Second)))
		_, err := c.Write([]byte("ping"))
		check(err)
		var pong [4]byte
		_, err = io.ReadFull(c, pong[:])
		check(err)
		if string(pong[:]) != "ping" {
			t.Fatal("wrong exit")
		}
	}
	c := connect()
	defer c.Close()
	verify(c)
	if err := update("invalid"); err == nil || !strings.Contains(err.Error(), "gfw") {
		t.Fatal(err)
	}
	bad := filepath.Join(env.V2rayConfigDirectory, "bad.json")
	check(os.WriteFile(bad, []byte("{"), 0600))
	if err := update("next"); err == nil || !strings.Contains(err.Error(), "preflight") {
		t.Fatal(err)
	}
	check(os.Remove(bad))
	if v2ray.ProcessManager.Process() != current {
		t.Fatal("preflight stopped the running core")
	}
	verify(c)
	_ = c.Close()
	hook := filepath.Join(t.TempDir(), "hook")
	// Inject a bad DNS listener *after* the core preflight. Only the next
	// actual launch is affected, so rollback can start the old configuration.
	check(os.WriteFile(hook, []byte(`#!/bin/sh
if [ "$1" = "--stage=pre-start" ] && [ ! -e "$0.used" ]; then
  touch "$0.used"
  sed -i 's/"listen_addr":"[^"]*"/"listen_addr":"invalid"/' "${2#--v2raya-confdir=}/config.json"
fi
`), 0700))
	env.CoreHook = hook
	if err := update("next"); err == nil || !strings.Contains(err.Error(), "previous state restored") {
		t.Fatalf("failed to recover: %v", err)
	}
	env.CoreHook = ""
	checkFile := func(want []byte) {
		t.Helper()
		b, err := os.ReadFile(site)
		check(err)
		if !bytes.Equal(b, want) || asset.HasPendingSite() || !v2ray.ProcessManager.Running() {
			t.Fatal("inconsistent state")
		}
	}
	checkFile(old)
	c = connect()
	verify(c)
	_ = c.Close()
	check(update("next"))
	checkFile(next)
	c = connect()
	verify(c)
	_ = c.Close()

	// Each of these is the only reference in the effective configuration.
	// A missing category must preserve the process. A valid update must reload it.
	hosts := filepath.Join(env.V2rayConfigDirectory, "hosts.json")
	for _, mode := range []string{"ext-site", "dns-hosts"} {
		t.Log("checking sole rule dependency", mode)
		setting.RoutingRules = nil
		if mode == "ext-site" {
			setting.RoutingRules = []configure.RoutingRuleItem{{Outbound: "block", Domain: []string{"ext-site:LoyalsoldierSite.dat:gfw"}}}
		} else {
			check(os.WriteFile(hosts, []byte(`{"dns":{"hosts":{"ext:LoyalsoldierSite.dat:gfw":"192.0.2.1"}}}`), 0600))
		}
		check(configure.SetSetting(setting))
		check(v2ray.UpdateV2RayConfig())
		before := v2ray.ProcessManager.Process()
		if err := update("invalid"); err == nil || before != v2ray.ProcessManager.Process() {
			t.Fatalf("accepted missing category or restarted: %v", err)
		}
		checkFile(next)
		check(update("old"))
		checkFile(old)
		if before == v2ray.ProcessManager.Process() {
			t.Fatal("valid update did not reload the affected core")
		}
		check(update("next"))
		checkFile(next)
	}
	check(os.Remove(hosts))
	const rulesText = "default: proxy\ndomain(ext:'LoyalsoldierSite.dat:gfw')->block"
	for _, mode := range []string{"global", "custom-inbound"} {
		t.Log("checking stopped RoutingA dependency", mode)
		v2ray.ProcessManager.Stop(true)
		route = rulesText
		if mode == "custom-inbound" {
			route = "default: proxy"
			check(configure.SetCustomInbounds([]configure.CustomInbound{{
				Tag: "private-proxy", Port: free(), Protocol: "socks", Outbound: "proxy",
				OutboundType: "routingA", RoutingARules: rulesText,
			}}))
		}
		check(configure.SetRoutingA(&route))
		before, err := os.Stat(site)
		check(err)
		if err := update("invalid"); err == nil || !strings.Contains(err.Error(), "gfw") {
			t.Fatalf("stopped update should reject missing category: %v", err)
		}
		after, err := os.Stat(site)
		check(err)
		if v2ray.ProcessManager.Running() || !before.ModTime().Equal(after.ModTime()) || !os.SameFile(before, after) {
			t.Fatal("stopped validation changed the file or launched a core")
		}
		check(v2ray.UpdateV2RayConfig())
		checkFile(next)
	}
}
