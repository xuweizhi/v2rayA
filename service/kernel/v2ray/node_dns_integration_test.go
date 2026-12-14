package v2ray

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"golang.org/x/net/proxy"
)

func isolatedNodeDB(t *testing.T) *conf.Params {
	t.Helper()
	env := conf.GetEnvironmentConfig()
	orig := *env
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	env.Config = t.TempDir()
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
		*env = orig
	})
	env.PluginManager, env.CoreHook, env.TransparentHook = "", "", ""
	env.Lite = true
	env.V2rayAssetsDirectory = env.Config
	env.V2rayConfigDirectory = ""
	t.Setenv("XRAY_LOCATION_CONFDIR", "")
	return env
}

func isolatedDNSCore(t *testing.T) *conf.Params {
	t.Helper()
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" {
		t.Skip("set V2RAYA_NETNS_TEST_CORE in a disposable network namespace")
	}
	env := isolatedNodeDB(t)
	env.V2rayBin = bin
	env.CoreStartupTimeout = 5
	return env
}

func TestSubscriptionDNSWithMainCore(t *testing.T) {
	isolatedDNSCore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	nodeEndpoint, calls := chainTestSOCKS(t)
	_, nodePort, _ := net.SplitHostPort(nodeEndpoint)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ready") }))
	defer endpoint.Close()
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	check(err)
	resolver := udp.LocalAddr().String()
	var hits atomic.Int32
	const nodeName = "demo-node.unit.test"
	ready := make(chan struct{})
	srv := &dns.Server{PacketConn: udp, Net: "udp", NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		a := new(dns.Msg).SetReply(r)
		if len(r.Question) > 0 && r.Question[0].Name == nodeName+"." {
			hits.Add(1)
			if r.Question[0].Qtype == dns.TypeA {
				a.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.IPv4(127, 0, 0, 1)}}
			}
		}
		_ = w.WriteMsg(a)
	})}
	go srv.ActivateAndServe()
	<-ready
	defer srv.Shutdown()
	check(configure.InitDefaultOutbound())
	normal, err := net.Listen("tcp4", "127.0.0.1:0")
	check(err)
	normalPort := normal.Addr().(*net.TCPAddr).Port
	normal.Close()
	check(configure.SetPorts(&configure.Ports{Socks5: normalPort}))
	check(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1:33333", Outbound: "direct"}}))
	for _, host := range []string{"127.0.0.1", nodeName} {
		t.Run(host, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			node, err := serverObj.NewFromLink("socks5", "socks5://"+net.JoinHostPort(host, nodePort)+"#demo")
			check(err)
			reservation, err := net.Listen("tcp4", "127.0.0.1:0")
			check(err)
			listen := reservation.Addr().String()
			reservation.Close()
			s := configure.NewSetting()
			s.DnsListenAddr = listen
			s.RulePortMode = configure.CustomMode
			s.DnsCacheEnabled = false
			tmpl, err := NewTemplate([]serverInfo{{Info: node, OutboundName: "proxy", NodeDNS: []string{"udp://" + resolver}}}, s)
			check(err)
			defer tmpl.Close()
			nop := func() error { return nil }
			proc, err := NewProcess(tmpl, nop, nop, nil)
			check(err)
			defer func() {
				proc.Close()
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = proc.WaitUntilExit(ctx)
			}()
			if host == nodeName {
				q := new(dns.Msg).SetQuestion(nodeName+".", dns.TypeA)
				a, _, err := (&dns.Client{Timeout: time.Second}).Exchange(q, listen)
				check(err)
				if len(a.Answer) != 1 || a.Answer[0].(*dns.A).A.String() != "127.0.0.1" || hits.Load() == 0 {
					t.Fatal("node DNS rule itself is not working", a)
				}
				t.Logf("direct query to generated DNS listener resolves %s to loopback", host)
			}
			for _, port := range []int{normalPort, tmpl.ProbePorts["proxy"]} {
				hits.Store(0)
				before := calls.Load()
				addr := fmt.Sprintf("127.0.0.1:%d", port)
				dialer, err := proxy.SOCKS5("tcp", addr, nil, &net.Dialer{Timeout: time.Second})
				check(err)
				transport := &http.Transport{DialContext: dialer.(proxy.ContextDialer).DialContext}
				defer transport.CloseIdleConnections()
				resp, err := (&http.Client{Transport: transport, Timeout: 3 * time.Second}).Get(endpoint.URL)
				if err == nil {
					defer resp.Body.Close()
					_, err = io.ReadAll(resp.Body)
				}
				if err != nil || calls.Load() == before {
					t.Fatalf("port %d failed to dial %s: %v", port, host, err)
				}
				if (host == nodeName) != (hits.Load() > 0) {
					t.Fatalf("port %d host %s: %d private DNS queries", port, host, hits.Load())
				}
			}
		})
	}
}

func TestSavedSelectionWithUnavailableNode(t *testing.T) {
	isolatedNodeDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(configure.InitDefaultOutbound())
	for _, name := range []string{"unavailable", "alpha", "beta"} {
		obj, err := serverObj.NewFromLink("vless", "vless://00000000-0000-0000-0000-000000000001@"+name+".example:443#"+name)
		must(err)
		must(configure.AppendServers([]*configure.ServerRaw{{ServerObj: obj}}))
	}
	must(configure.AddConnect(configure.Which{TYPE: configure.ServerType, ID: 2, Outbound: "proxy"}))
	before, _, err := getConnectedServerObjs()
	must(err)
	if len(before) != 1 || before[0].GetName() != "alpha" {
		t.Fatal("test needs alpha selected")
	}
	_, err = db.GetDB().Exec("UPDATE servers SET config_json=json_set(config_json,'$.serverObj.protocol','missing-plugin') WHERE type='server' AND sort=0")
	must(err)
	after, _, err := getConnectedServerObjs()
	must(err)
	if len(after) != 1 || after[0].GetName() != "alpha" {
		t.Error("saved selection changed after an earlier row became unavailable")
	}
}

func TestDNSStartupWaitsForListener(t *testing.T) {
	env := isolatedDNSCore(t)
	if err := configure.SetPorts(&configure.Ports{}); err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var replied atomic.Bool
	ready := make(chan struct{})
	srv := &dns.Server{PacketConn: conn, Net: "udp", NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		time.Sleep(300 * time.Millisecond)
		a := new(dns.Msg).SetReply(r)
		a.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 120}, A: net.IPv4(127, 0, 0, 1)}}
		replied.Store(true)
		_ = w.WriteMsg(a)
	})}
	go srv.ActivateAndServe()
	<-ready
	defer srv.Shutdown()
	tmpl := &Template{Setting: configure.NewSetting(), Outbounds: []coreObj.OutboundObject{{Protocol: "freedom", Tag: "direct"}}}
	tmpl.Routing.DomainStrategy = "AsIs"
	if _, err := tmpl.SetAPI(nil); err != nil {
		t.Fatal(err)
	}
	defer tmpl.Close()
	file := filepath.Join(env.Config, "check.json")
	nop := func() error { return nil }
	for _, expr := range []string{"[", "^demo$"} {
		tmpl.DnsModuleConfig = json.RawMessage(fmt.Sprintf(`{"listener":{"listen_addr":"127.0.0.1:0","timeout":5},"bootstrap":["resolver.test"],"bootstrap_dns":[%q],"upstreams":[{"id":"local","addr":"resolver.test:53","protocol":"udp"}],"rules":[{"domain_regex":[%q],"upstream":"local"}]}`, conn.LocalAddr().String(), expr))
		if err := os.WriteFile(file, tmpl.ToConfigBytes(), 0600); err != nil {
			t.Fatal(err)
		}
		output, err := exec.Command(env.V2rayBin, "run", "-test", "-c", file).CombinedOutput()
		if replied.Load() {
			t.Fatal("offline validation sent bootstrap queries")
		}
		if expr == "[" {
			if err == nil || !strings.Contains(string(output), "invalid domain regex") {
				t.Fatalf("invalid regex passed validation: %s", output)
			}
			if proc, err := NewProcess(tmpl, nop, nop, nil); err == nil {
				proc.Close()
				t.Fatal("invalid DNS reported ready")
			}
			continue
		}
		if err != nil {
			t.Fatalf("validated config failed: %s", output)
		}
		proc, err := NewProcess(tmpl, nop, nop, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			proc.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := proc.WaitUntilExit(ctx); err != nil {
				t.Error(err)
			}
		}()
		if !replied.Load() {
			t.Fatal("core reported ready before DNS bootstrap finished")
		}
	}
}
