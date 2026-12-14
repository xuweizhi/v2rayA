package service

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"golang.org/x/net/proxy"
)

// Run in an isolated Linux network and mount namespace. Each local HTTP
// proxy returns its own name over CONNECT so the exit is observable.
func TestRoutingRulesWithMainCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" {
		t.Skip("set V2RAYA_NETNS_TEST_CORE in an isolated network namespace")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.V2rayBin = bin
	mode := os.Getenv("V2RAYA_NETNS_TEST_MODE")
	env.Lite = mode == ""
	env.CoreStartupTimeout = 5
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")

	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, group := range []string{"proxy", "tv"} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodConnect {
				http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
				return
			}
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(8 * time.Second))
			fmt.Fprint(rw, "HTTP/1.1 200 Connection established\r\n\r\n")
			if rw.Flush() != nil {
				return
			}
			request, err := http.ReadRequest(rw.Reader)
			if err != nil {
				return
			}
			defer request.Body.Close()
			fmt.Fprintf(rw, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(group), group)
			_ = rw.Flush()
		}))
		defer upstream.Close()
		node, err := serverObj.NewFromLink("http", upstream.URL)
		check(err)
		check(configure.AppendServers([]*configure.ServerRaw{{ServerObj: node}}))
		if i != 0 {
			check(configure.AddOutbound(group))
		}
		check(configure.AddConnect(configure.Which{TYPE: configure.ServerType, ID: i + 1, Outbound: group}))
	}
	var reservations []net.Listener
	freePort := func() int {
		t.Helper()
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		check(err)
		reservations = append(reservations, l)
		return l.Addr().(*net.TCPAddr).Port
	}
	ports := configure.Ports{Socks5: freePort(), HttpWithPac: freePort(), Vmess: freePort()}
	for _, l := range reservations {
		check(l.Close())
	}
	check(configure.SetPorts(&ports))
	setting := configure.NewSetting()
	setting.InboundSniffing = configure.InboundSniffingDisable
	setting.RulePortMode = configure.RoutingAMode
	if mode != "" {
		setting.Transparent = configure.TransparentFollowRule
		setting.TransparentType = configure.TransparentType(mode)
	}
	setting.RoutingRules = []configure.RoutingRuleItem{{Outbound: "block", Network: "tcp"}}
	check(configure.SetSetting(setting))
	routingA := "default: proxy"
	check(configure.SetRoutingA(&routingA))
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

	target := "http://localhost:18080/test"
	route := func(source string, viaHTTP bool, want string) {
		t.Helper()
		dialer := &net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(source)}, Timeout: 4 * time.Second}
		tr := &http.Transport{DisableKeepAlives: true}
		if viaHTTP {
			tr.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(ports.HttpWithPac))})
			tr.DialContext = dialer.DialContext
		} else {
			d, err := proxy.SOCKS5("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(ports.Socks5)), nil, dialer)
			check(err)
			tr.DialContext = d.(proxy.ContextDialer).DialContext
		}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr, Timeout: 6 * time.Second}
		resp, err := client.Get(target)
		check(err)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		check(err)
		if string(body) != want {
			t.Fatalf("%s, http=%t: expected %q, got %d %q", source, viaHTTP, want, resp.StatusCode, body)
		}
	}
	route("127.0.0.2", true, "proxy")
	previous := GetRoutingRules()
	enabled := true
	rules := append(previous.Rules, configure.RoutingRuleItem{
		Outbound: "tv", Source: []string{"127.0.0.2"}, Domain: []string{"full:localhost"}, InboundTag: []string{"rule-http"},
	})
	rules = append(rules,
		configure.RoutingRuleItem{Outbound: "tv", IP: []string{"2001:db8::123/128"}},
		configure.RoutingRuleItem{Outbound: "block", Enabled: &enabled, Network: "udp"},
		configure.RoutingRuleItem{Outbound: "proxy", Domain: []string{"domain:localhost"}},
	)
	state, err := UpdateRoutingRules(rules, previous.Revision)
	check(err)
	route("127.0.0.2", true, "tv")
	route("127.0.0.3", true, "proxy")
	route("127.0.0.2", false, "proxy")
	target = "http://[2001:db8::123]:18080/test"
	route("127.0.0.3", false, "tv")
	target = "http://localhost:18080/test"
	detected, err := DetectRule("2001:db8::f", "53", "udp", "socks", "127.0.0.3")
	check(err)
	if detected.Outbound != "block" {
		t.Fatalf("UDP-only rule: %+v", detected)
	}
	udpIP := net.IPv4(127, 0, 0, 9)
	udpSink, err := net.ListenUDP("udp4", &net.UDPAddr{IP: udpIP})
	check(err)
	defer udpSink.Close()
	udpReachesSink := func() bool {
		t.Helper()
		control, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(ports.Socks5)), time.Second)
		check(err)
		defer control.Close()
		check(control.SetDeadline(time.Now().Add(3 * time.Second)))
		// Negotiate unauthenticated SOCKS5, then request an IPv4 UDP relay.
		_, err = control.Write([]byte{5, 1, 0})
		check(err)
		var method [2]byte
		_, err = io.ReadFull(control, method[:])
		check(err)
		if method != [2]byte{5, 0} {
			t.Fatalf("SOCKS authentication: %v", method)
		}
		_, err = control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0})
		check(err)
		var relay [10]byte
		_, err = io.ReadFull(control, relay[:])
		check(err)
		if relay[0] != 5 || relay[1] != 0 || relay[3] != 1 {
			t.Fatalf("SOCKS UDP relay: %v", relay)
		}
		client, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IP(relay[4:8]), Port: int(binary.BigEndian.Uint16(relay[8:]))})
		check(err)
		defer client.Close()
		// SOCKS5 UDP encapsulation for a single IPv4 datagram.
		packet := append([]byte{0, 0, 0, 1}, udpIP.To4()...)
		packet = binary.BigEndian.AppendUint16(packet, uint16(udpSink.LocalAddr().(*net.UDPAddr).Port))
		_, err = client.Write(append(packet, "routing-check"...))
		check(err)
		check(udpSink.SetReadDeadline(time.Now().Add(time.Second)))
		var payload [64]byte
		n, _, err := udpSink.ReadFromUDP(payload[:])
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return false
		}
		check(err)
		return string(payload[:n]) == "routing-check"
	}
	if udpReachesSink() {
		t.Fatal("UDP-only block forwarded a SOCKS datagram")
	}
	for _, r := range v2ray.ProcessManager.GetRunningTemplate().Routing.Rules {
		if len(r.Source) == 0 {
			continue
		}
		for _, in := range r.InboundTag {
			if in != "rule-http" && !strings.HasPrefix(in, "rule-http_ipv") {
				t.Fatalf("explicit inbound inherited by %s", in)
			}
		}
	}
	bad := append([]configure.RoutingRuleItem(nil), rules...)
	bad[1].Domain = []string{"ext:routing-test-missing.dat:sample"}
	if _, err = UpdateRoutingRules(bad, state.Revision); err == nil {
		t.Fatal("missing asset accepted by running core")
	}
	if got := GetRoutingRules(); got.Revision != state.Revision {
		t.Fatalf("failed update changed persisted rules: %+v", got)
	}
	route("127.0.0.2", true, "tv")
	rules[1], rules[4] = rules[4], rules[1]
	rules[3].Outbound = "direct"
	_, err = UpdateRoutingRules(rules, state.Revision)
	check(err)
	route("127.0.0.2", true, "proxy")
	if !udpReachesSink() {
		t.Fatal("UDP-only direct did not forward the SOCKS datagram")
	}
}
