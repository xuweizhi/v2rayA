package service

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"golang.org/x/net/proxy"
)

// The test runner routes one synthetic destination to the generated transparent
// inbound inside its own network namespace. Redirect and TProxy launch only
// the core. The optional TinyTun mode uses a disposable TUN interface.
func TestTransparentSniffingWithCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" || os.Getenv("V2RAYA_TEST_REDIRECT") != "1" {
		t.Skip("requires an isolated redirect for 192.0.2.150:18080")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite = os.Getenv("V2RAYA_NETNS_TEST_MODE") == "lite"
	ipv6 := os.Getenv("V2RAYA_TEST_IPV6") == "1"
	if ipv6 {
		env.IPV6Support = "on"
	}
	env.V2rayBin = bin
	env.V2rayConfigDirectory = t.TempDir()
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Use httptest's local wildcard certificate to verify a real SNI handshake
	// over the intercepted tunnel. Both peers use only this test trust root.
	fixture := httptest.NewTLSServer(nil)
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	cert := filepath.Join(t.TempDir(), "roots.pem")
	must(os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.Certificate().Raw}), 0600))
	serverTLS := fixture.TLS.Clone()
	fixture.Close()
	for i, tag := range []string{"proxy", "by-domain"} {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Return the CONNECT metadata on this very tunnel. There is no
			// shared event queue from which a later case could read a retry.
			tunnel, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer tunnel.Close()
			_ = tunnel.SetDeadline(time.Now().Add(3 * time.Second))
			_, _ = fmt.Fprint(rw, "HTTP/1.1 200 Connection Established\r\n\r\n")
			if rw.Flush() != nil {
				return
			}
			first, err := rw.Peek(1)
			if err != nil {
				return
			}
			if first[0] == 0x16 {
				// The hijacked reader may already contain part of the ClientHello.
				stream := tls.Server(&bufferedSniffConn{Conn: tunnel, reader: rw.Reader}, serverTLS)
				if stream.Handshake() != nil {
					return
				}
				rw = bufio.NewReadWriter(bufio.NewReader(stream), bufio.NewWriter(stream))
			}
			inner, err := http.ReadRequest(rw.Reader)
			if err != nil {
				return
			}
			defer inner.Body.Close()
			if inner.Method != "GET" || inner.Host != "web.example.com" {
				return
			}
			body := tag + " " + r.Method + " " + r.Host
			_, _ = fmt.Fprintf(rw, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
			_ = rw.Flush()
		}))
		defer up.Close()
		node, err := serverObj.NewFromLink("http", up.URL+"#"+tag)
		must(err)
		must(configure.AppendServers([]*configure.ServerRaw{{ServerObj: node}}))
		if i > 0 {
			must(configure.AddOutbound(tag))
		}
		must(configure.AddConnect(configure.Which{TYPE: configure.ServerType, ID: i + 1, Outbound: tag}))
	}
	must(configure.SetPorts(&configure.Ports{Socks5: 20170, Http: 20171}))
	route := "default: proxy"
	must(configure.SetRoutingA(&route))
	must(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
	s := configure.NewSetting()
	s.PortSharing = os.Getenv("V2RAYA_TEST_SHARING") == "1"
	s.Transparent = configure.TransparentProxy
	s.TransparentType = configure.TransparentType(os.Getenv("V2RAYA_NETNS_TEST_MODE"))
	tags := []string{"transparent"}
	var clients []string
	switch s.TransparentType {
	case "lite", "off", configure.TransparentSystemProxy:
		clients = []string{"socks", "http", "custom"}
		if s.TransparentType == configure.TransparentSystemProxy {
			clients = append(clients, "transparent-socks", "transparent")
		} else {
			if !env.Lite {
				s.Transparent = configure.TransparentClose
			}
			s.TransparentType = configure.TransparentRedirect
		}
		must(configure.SetCustomInbounds([]configure.CustomInbound{{Tag: "custom", Protocol: "http", Port: 19109}}))
		tags = clients
	case configure.TransparentRedirect, configure.TransparentTproxy:
		clients = []string{"intercepted"}
	case configure.TransparentTun:
		if env.TinyTunBin = os.Getenv("V2RAYA_NETNS_TEST_TINYTUN"); env.TinyTunBin == "" || !v2ray.IsTinyTunEnabled() {
			t.Skip("requires a TinyTun build and binary in a disposable namespace")
		}
		s.PreserveResolvConf, s.TunAutoRoute = true, true
		// An independent upstream should still use the physical route
		// when the loopback SOCKS connection is no longer device-bound.
		node, err := serverObj.NewFromLink("http", "http://198.51.100.77:12000#bypass")
		must(err)
		must(configure.AppendServers([]*configure.ServerRaw{{ServerObj: node}}))
		must(configure.AddOutbound("bypass"))
		must(configure.AddConnect(configure.Which{TYPE: configure.ServerType, ID: 3, Outbound: "bypass"}))
	default:
		t.Fatal("invalid test mode")
	}
	s.RulePortMode = configure.RoutingAMode
	s.RoutingRules = []configure.RoutingRuleItem{{Domain: []string{"full:web.example.com"}, InboundTag: tags, Outbound: "by-domain"}, {InboundTag: tags, Outbound: "proxy"}}
	for _, tc := range []struct {
		label    string
		mode     configure.InboundSniffing
		global   bool
		choice   configure.TransparentRouteMode
		excluded string
		expected string
	}{
		{"off", configure.InboundSniffingDisable, false, configure.TransparentRouteInherit, "", "proxy CONNECT 192.0.2.150:18080"},
		{"off-route", configure.InboundSniffingDisable, false, configure.TransparentRouteOnly, "", "proxy CONNECT 192.0.2.150:18080"},
		{"off-override", configure.InboundSniffingDisable, true, configure.TransparentRouteOverride, "", "proxy CONNECT 192.0.2.150:18080"},
		{"inherit", configure.InboundSniffingHttpTLS, false, configure.TransparentRouteInherit, "", "by-domain CONNECT web.example.com:18080"},
		{"inherit-route", configure.InboundSniffingHttpTLS, true, configure.TransparentRouteInherit, "", "by-domain CONNECT 192.0.2.150:18080"},
		{"override", configure.InboundSniffingHttpTLS, true, configure.TransparentRouteOverride, "", "by-domain CONNECT web.example.com:18080"},
		{"route-only", configure.InboundSniffingHttpTLS, false, configure.TransparentRouteOnly, "", "by-domain CONNECT 192.0.2.150:18080"},
		{"excluded", configure.InboundSniffingHttpTLS, false, configure.TransparentRouteOverride, "web.example.com", "proxy CONNECT 192.0.2.150:18080"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			s.InboundSniffing, s.RouteOnly, s.TransparentRouteOnly = tc.mode, tc.global, tc.choice
			if err := configure.SetDomainsExcluded(tc.excluded); err != nil {
				t.Fatal(err)
			}
			if err := configure.SetSetting(s); err != nil {
				t.Fatal(err)
			}
			destination := "192.0.2.150:18080"
			if s.TransparentType == configure.TransparentTun {
				// TinyTun forwards its configured allow-list of destination ports.
				tc.expected = strings.Replace(tc.expected, ":18080", ":443", 1)
				startSniffTun(t)
				// TinyTun excludes the service and core executables. Exercise the
				// interface from an independent client, with the same local CA.
				for _, scheme := range []string{"http", "https"} {
					out, err := exec.Command("curl", "--noproxy", "*", "--http1.1", "--max-time", "5", "--cacert", cert, "--resolve", "web.example.com:443:192.0.2.150", "-H", "Host: web.example.com", "-fsS", scheme+"://web.example.com:443/").CombinedOutput()
					if err != nil || string(out) != tc.expected {
						t.Fatalf("TinyTun %s got %s, want %s: %v", scheme, out, tc.expected, err)
					}
					t.Logf("TinyTun %s: %s", scheme, out)
				}
				return
			}
			startSniffCore(t, bin)
			if ipv6 {
				destination = "[2001:db8:5::150]:18080"
				tc.expected = strings.Replace(tc.expected, "192.0.2.150:18080", destination, 1)
			}
			for _, client := range clients {
				want := tc.expected
				if client != "intercepted" && strings.HasPrefix(want, "by-domain ") {
					want = "by-domain CONNECT web.example.com:18080"
					if tc.global {
						want = "by-domain CONNECT " + destination
					}
				}
				t.Run(client, func(t *testing.T) {
					for _, useTLS := range []bool{false, true} {
						c, err := dialSniffTest(client, destination)
						if err != nil {
							t.Fatal(err)
						}
						defer c.Close()
						_ = c.SetDeadline(time.Now().Add(2 * time.Second))
						if useTLS {
							c = tls.Client(c, &tls.Config{ServerName: "web.example.com", RootCAs: roots})
						}
						if _, err := fmt.Fprint(c, "GET / HTTP/1.1\r\nHost: web.example.com\r\nConnection: close\r\n\r\n"); err != nil {
							t.Fatal(err)
						}
						response, err := http.ReadResponse(bufio.NewReader(c), nil)
						if err != nil {
							t.Fatal(err)
						}
						defer response.Body.Close()
						data, err := io.ReadAll(response.Body)
						if err != nil {
							t.Fatal(err)
						}
						got := string(data)
						t.Logf("%s %s TLS=%v: %s", s.TransparentType, tc.label, useTLS, got)
						if got != want {
							t.Errorf("want %s, got %s", want, got)
						}
					}
				})
			}
		})
	}
}

// Send the same IP target through explicit proxies, without configuring
// the host OS system proxy. The nested request supplies the sniffed name.
func dialSniffTest(client, target string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 3 * time.Second}
	if client == "intercepted" {
		return d.Dial("tcp", target)
	}
	addr := map[string]string{
		"socks": "127.0.0.1:20170", "http": "127.0.0.1:20171", "custom": "127.0.0.1:19109",
		"transparent-socks": "127.0.0.1:52306", "transparent": "127.0.0.1:52345",
	}[client]
	if strings.HasSuffix(client, "socks") {
		socks, err := proxy.SOCKS5("tcp", addr, nil, d)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return socks.(proxy.ContextDialer).DialContext(ctx, "tcp", target)
	}
	c, err := d.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		c.Close()
		return nil, err
	}
	response, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: "CONNECT"})
	if err != nil {
		c.Close()
		return nil, err
	}
	if response.StatusCode != 200 {
		c.Close()
		return nil, fmt.Errorf("%s CONNECT %s", client, response.Status)
	}
	return c, nil
}

type bufferedSniffConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedSniffConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

func startSniffCore(t *testing.T, bin string) {
	t.Helper()
	tmpl, err := v2ray.NewTemplateFromConnectedServers(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tmpl.Close() })
	startFixtureCore(t, bin, tmpl.ToConfigBytes())
}

func startFixtureCore(t *testing.T, bin string, content []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, "run", "--config="+path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	scan := bufio.NewScanner(stdout)
	var lines []string
	ready := false
	for scan.Scan() {
		lines = append(lines, scan.Text())
		if strings.Contains(scan.Text(), "v2raya_core: ready") {
			ready = true
			break
		}
	}
	if !ready {
		t.Fatalf("not ready %q", lines)
	}
}

func startSniffTun(t *testing.T) {
	t.Helper()
	if err := v2ray.UpdateV2RayConfig(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p := v2ray.ProcessManager.Process()
		v2ray.ProcessManager.Stop(true)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := p.WaitUntilExit(ctx); err != nil {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		route, err := exec.Command("ip", "route", "get", "192.0.2.150").Output()
		if err == nil && strings.Contains(string(route), "dev tun0") {
			upstream, err := exec.Command("ip", "route", "get", "198.51.100.77").Output()
			if err != nil || !strings.Contains(string(upstream), "dev lab0") {
				t.Fatalf("upstream route after TinyTun startup: %s, %v", upstream, err)
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("TinyTun did not install the test route")
}
