package service

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"golang.org/x/net/proxy"
)

// The destination is reachable only through the second core's redirect.
// An old TCP transport, a stale WebSocket path or direct routing cannot pass.
func TestSubscriptionTransportWithMainCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" {
		t.Skip("requires disposable network and mount namespaces")
	}
	resetJobTests(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite, env.V2rayBin, env.CoreStartupTimeout = true, bin, 5
	env.Config, env.V2rayConfigDirectory = t.TempDir(), t.TempDir()
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var listeners []net.Listener
	port := func() int {
		t.Helper()
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		check(err)
		listeners = append(listeners, l)
		return l.Addr().(*net.TCPAddr).Port
	}
	websocket, shadowsocks, socks := port(), port(), port()
	var link atomic.Value
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, link.Load().(string))
	}))
	defer provider.Close()
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.URL.Path)
	}))
	defer destination.Close()
	for _, l := range listeners {
		check(l.Close())
	}
	const user = "00000000-0000-4000-8000-000000000001"
	// The upstream denies private destinations by default. Permit only
	// this test server's loopback socket in the isolated namespace.
	upstream := fmt.Sprintf(`{
		"inbounds":[
			{"listen":"127.0.0.1","port":%d,"protocol":"vless",
			 "settings":{"decryption":"none","clients":[{"id":"%s"}]},
			 "streamSettings":{"network":"ws","wsSettings":{"path":"/relay"}}},
			{"listen":"127.0.0.1","port":%d,"protocol":"shadowsocks",
			 "settings":{"method":"aes-128-gcm","password":"test-fixture","network":"tcp"}}
		],
		"outbounds":[{"protocol":"freedom","settings":{"redirect":"%s","finalRules":[{"action":"allow","ip":["127.0.0.1/32"],"port":%d}]}}]
	}`, websocket, user, shadowsocks, strings.TrimPrefix(destination.URL, "http://"), destination.Listener.Addr().(*net.TCPAddr).Port)
	startFixtureCore(t, bin, []byte(upstream))
	vless := fmt.Sprintf("vless://%s@127.0.0.1:%d?encryption=none&type=", user, websocket)
	link.Store(vless + "tcp#stable")
	s := configure.NewSetting()
	s.AutoBackup, s.RulePortMode, s.InboundSniffing = false, configure.RoutingAMode, configure.InboundSniffingDisable
	check(configure.SetSetting(s))
	check(configure.SetPorts(&configure.Ports{Socks5: socks}))
	route := "default: proxy"
	check(configure.SetRoutingA(&route))
	check(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
	check(Import(provider.URL+"/source", nil, ""))
	check(configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, ID: 1, Outbound: "proxy"}))
	check(v2ray.UpdateV2RayConfig())
	defer func() {
		p := v2ray.ProcessManager.Process()
		v2ray.ProcessManager.Stop(true)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		check(p.WaitUntilExit(ctx))
	}()
	dialer, err := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", socks), nil, &net.Dialer{Timeout: 3 * time.Second})
	check(err)
	refresh := func(key, url, backend string) {
		t.Helper()
		link.Store(url)
		old := v2ray.ProcessManager.Process()
		status, err := StartSubscriptionUpdate("owner", SubscriptionUpdateRequest{RequestKey: key, SubscriptionIDs: []int64{configure.GetSubscription(0).DatabaseID}})
		check(err)
		j := awaitUpdate(t, status.JobID)
		if j.State != "succeeded" || j.ReloadCount != 1 || j.Sources[0].Action != "replace" || v2ray.ProcessManager.Process() == old {
			t.Fatalf("unexpected %s update: %+v", key, j)
		}
		current := configure.GetSubscription(0).Servers[0].ServerObj
		if current.GetName() != "stable" || v2ray.EffectiveBackend(current, s) != backend {
			t.Fatalf("stale label or backend after %s", key)
		}
		c, err := dialer.Dial("tcp", "192.0.2.150:18080")
		check(err)
		defer c.Close()
		check(c.SetDeadline(time.Now().Add(4 * time.Second)))
		_, err = fmt.Fprintf(c, "GET /%s HTTP/1.1\r\nHost: test.invalid\r\nConnection: close\r\n\r\n", key)
		check(err)
		resp, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: "GET"})
		check(err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		check(err)
		if string(body) != "/"+key {
			t.Fatalf("request did not reach the fixture after %s", key)
		}
	}
	refresh("transport", vless+"ws&path=%2Frelay#stable", "")
	ss := &serverObj.Shadowsocks{Protocol: "shadowsocks", Server: "127.0.0.1", Port: shadowsocks, Name: "stable", Cipher: "aes-128-gcm", Password: "test-fixture", Backend: "v2ray"}
	refresh("protocol", ss.ExportToURL(), ss.Backend)
	ss.Backend = "daeuniverse"
	refresh("backend", ss.ExportToURL(), ss.Backend)
}
