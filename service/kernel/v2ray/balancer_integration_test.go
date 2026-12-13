package v2ray

import (
	"bytes"
	"context"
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

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"golang.org/x/net/proxy"
)

// Check the production template, using two loopback SOCKS5 relays and a local HTTP destination.
func TestOutboundStrategiesWithRealCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_TEST_CORE")
	if bin == "" {
		t.Skip("set V2RAYA_TEST_CORE for core integration")
	}
	params := conf.GetEnvironmentConfig()
	saved := *params
	defer func() { *params = saved }()
	params.Lite = true
	params.V2rayBin = bin
	params.V2rayAssetsDirectory = t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(configure.InitDefaultOutbound())
	must(configure.SetPorts(&configure.Ports{}))
	rule := "default: proxy"
	must(configure.SetRoutingA(&rule))
	must(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
	for _, scenario := range []string{"roundRobin", "random", "roundRobin-rejecting-member"} {
		t.Run(scenario, func(t *testing.T) {
			kind, _, rejecting := strings.Cut(scenario, "-")
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			first, countA := chainTestSOCKS(t)
			var second string
			var countB *atomic.Int32
			if !rejecting {
				second, countB = chainTestSOCKS(t)
			} else {
				// A real listener responding with "no acceptable SOCKS authentication method".
				l, err := net.Listen("tcp4", "127.0.0.1:0")
				check(err)
				second = l.Addr().String()
				countB = &atomic.Int32{}
				defer l.Close()
				go func() {
					for {
						conn, e := l.Accept()
						if e != nil {
							return
						}
						_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
						var header [3]byte
						if _, e = io.ReadFull(conn, header[:]); e == nil {
							countB.Add(1)
							_, _ = conn.Write([]byte{5, 255})
						}
						conn.Close()
					}
				}()
			}
			var nodes []serverInfo
			for i, addr := range []string{first, second} {
				n, err := serverObj.NewFromLink("socks5", "socks5://"+addr+fmt.Sprintf("#local%d", i))
				check(err)
				nodes = append(nodes, serverInfo{Info: n, OutboundName: "proxy"})
			}
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }))
			defer target.Close()
			out := configure.DefaultOutboundSetting()
			out.Type = configure.ObservatoryType(kind)
			out.ProbeURL = target.URL
			check(configure.SetOutboundSetting("proxy", out))
			dns, err := net.ListenPacket("udp4", "127.0.0.1:0")
			check(err)
			defer dns.Close()
			setting := configure.NewSetting()
			setting.DnsListenAddr = dns.LocalAddr().String()
			setting.RulePortMode = configure.RoutingAMode
			setting.Transparent = configure.TransparentClose
			setting.PortSharing = false
			tmpl, err := NewTemplate(nodes, setting)
			check(err)
			defer tmpl.Close()
			if len(tmpl.Routing.Balancers) != 1 || !strings.EqualFold(tmpl.Routing.Balancers[0].Strategy.Type, kind) {
				t.Fatalf("unexpected balancers: %+v", tmpl.Routing.Balancers)
			}
			for _, in := range tmpl.Inbounds {
				if !net.ParseIP(in.Listen).IsLoopback() {
					t.Fatalf("non-loopback inbound %q", in.Listen)
				}
			}
			dir := t.TempDir()
			config := filepath.Join(dir, "config.json")
			parts := filepath.Join(dir, "parts")
			check(os.Mkdir(parts, 0700))
			check(os.WriteFile(config, tmpl.ToConfigBytes(), 0600))
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "run", "--config="+config, "--confdir="+parts)
			cmd.Dir = dir
			cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "XRAY_LOCATION_ASSET=" + params.V2rayAssetsDirectory}
			var logs bytes.Buffer
			cmd.Stdout = &logs
			cmd.Stderr = &logs
			dns.Close()
			check(cmd.Start())
			defer func() {
				cancel()
				_ = cmd.Wait()
				if t.Failed() {
					t.Log(logs.String())
				}
			}()
			address := fmt.Sprintf("127.0.0.1:%d", tmpl.ProbePorts["proxy"])
			for i := 0; i < 150; i++ {
				conn, e := net.DialTimeout("tcp", address, 20*time.Millisecond)
				if e == nil {
					conn.Close()
					break
				}
				if i == 149 {
					t.Fatal("group SOCKS listener not ready")
				}
				time.Sleep(20 * time.Millisecond)
			}
			d, err := proxy.SOCKS5("tcp", address, nil, &net.Dialer{Timeout: 2 * time.Second})
			check(err)
			tr := &http.Transport{DialContext: d.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
			defer tr.CloseIdleConnections()
			client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
			sequence := ""
			n := 24
			if rejecting {
				n = 6
			}
			for i := 0; i < n; i++ {
				a, b := countA.Load(), countB.Load()
				resp, err := client.Get(target.URL)
				if err != nil && rejecting && countB.Load() > b && countA.Load() == a {
					sequence += "X"
					continue
				}
				check(err)
				payload, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				check(err)
				if string(payload) != "ok" {
					t.Fatal("unexpected HTTP response")
				}
				switch {
				case countA.Load() == a+1 && countB.Load() == b:
					sequence += "A"
				case countB.Load() == b+1 && countA.Load() == a:
					sequence += "B"
				default:
					t.Fatal("request did not pass through exactly one relay")
				}
			}
			if rejecting {
				t.Logf("roundRobin with one rejecting SOCKS relay, %d connections -> %s (A=success, X=failure)", n, sequence)
				if sequence != "AXAXAX" && sequence != "XAXAXA" {
					t.Errorf("behavior changed, review results")
				}
				return
			}
			t.Logf("NewTemplate + local core, %s, %d fresh connections -> %s (A=%d B=%d)", kind, n, sequence, countA.Load(), countB.Load())
			if kind == "roundRobin" && sequence != strings.Repeat("AB", 12) && sequence != strings.Repeat("BA", 12) {
				t.Fatal("not alternating")
			}
			if kind == "random" && (countA.Load() == 0 || countB.Load() == 0) {
				t.Log("one relay was not chosen, rerun to distinguish chance from a regression")
			}
		})
	}
}
