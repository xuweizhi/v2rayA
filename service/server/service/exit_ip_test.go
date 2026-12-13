package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

func TestExitIPParsing(t *testing.T) {
	for _, tc := range []struct{ body, ip, region string }{
		{"192.0.2.8\n", "192.0.2.8", ""},
		{`{"ip":"2001:db8:0::8","region":" Region "}`, "2001:db8::8", "Region"},
		{`{"ip":"192.0.2.8","region":false}`, "192.0.2.8", ""},
		{`{"ip":"192.0.2.8","region":"x\ny"}`, "192.0.2.8", ""},
	} {
		got, err := decodeExitIP([]byte(tc.body))
		if err != nil || got.IP != tc.ip || got.Region != tc.region {
			t.Errorf("%+v %v", got, err)
		}
	}
	for _, body := range []string{"127.0.0.1:80", "", "fe80::2%eth0", "<b>192.0.2.3</b>", `{"ip":"garbage"}`, `{"ip":1}`} {
		if _, err := decodeExitIP([]byte(body)); !errors.Is(err, errExitResponse) {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestExitIPRequiresExplicitProxy(t *testing.T) {
	env := conf.GetEnvironmentConfig()
	old := env.ExitIPURL
	defer func() { env.ExitIPURL = old }()
	for _, bad := range []string{"off", "http://example.com", "https://user:pass@example.com", "https://example.com/?apiKey=example", "https://example.com/#key", "https:///path"} {
		env.ExitIPURL = bad
		if ExitIPTarget() != "" {
			t.Errorf("accepted %s", bad)
		}
	}
	env.ExitIPURL = "https://example.com/ip"
	for _, bad := range []ExitIPRequest{{}, {Outbound: "direct"}, {Which: &configure.Which{}, Outbound: "proxy"}} {
		if _, err := QueryExitIP(t.Context(), bad); !errors.Is(err, errExitChoice) {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, err := QueryExitIP(t.Context(), ExitIPRequest{Outbound: "proxy"}); !errors.Is(err, errExitUnavailable) {
		t.Fatal(err)
	}
}

func exitTLS(s *httptest.Server) *tls.Config {
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	return &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
}

func TestExitIPLimitedHTTPS(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Proxy-Authorization") != "" {
			t.Error("forwarded credentials")
		}
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/", http.StatusFound)
		case "/slow":
			<-r.Context().Done()
		case "/large":
			w.(http.Flusher).Flush()
			io.WriteString(w, "192.0.2.2"+strings.Repeat(" ", maxExitResponse))
		case "/html":
			io.WriteString(w, "<html>")
		default:
			io.WriteString(w, "192.0.2.2")
		}
	}))
	defer s.Close()
	tlsConfig := exitTLS(s)
	if requests.Load() != 0 {
		t.Fatal("unsolicited request")
	}
	directFixture := (&net.Dialer{}).DialContext
	if _, err := fetchExitIP(t.Context(), s.URL, tlsConfig, nil); err == nil || requests.Load() != 0 {
		t.Fatal("attempted direct fallback")
	}
	for _, path := range []string{"/redirect", "/large", "/html"} {
		if _, err := fetchExitIP(t.Context(), s.URL+path, tlsConfig, directFixture); !errors.Is(err, errExitResponse) {
			t.Fatalf("path %s: %v", path, err)
		}
	}
	if requests.Load() != 3 {
		t.Fatal("redirect followed")
	}
	if _, err := fetchExitIP(t.Context(), s.URL, &tls.Config{}, directFixture); !errors.Is(err, errExitConnection) {
		t.Error("accepted untrusted certificate")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if _, err := fetchExitIP(ctx, s.URL+"/slow", tlsConfig, directFixture); !errors.Is(err, errExitTimeout) {
		t.Fatal(err)
	}
}

// This test relay only forwards to two explicitly selected loopback targets.
// The endpoint varies by last hop, so even a plausible direct answer fails.
func exitRelay(t *testing.T, endpoint, redirect, preTarget string) (*serverObj.HTTP, *atomic.Int32) {
	t.Helper()
	count := new(atomic.Int32)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			t.Error("expected CONNECT")
			return
		}
		target := r.Host
		if target == endpoint {
			target = redirect
		} else if target != preTarget || target == "" {
			t.Errorf("unexpected target %s", target)
			return
		}
		outgoing, err := net.DialTimeout("tcp", target, 2*time.Second)
		if err != nil {
			t.Error(err)
			return
		}
		defer outgoing.Close()
		client, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer client.Close()
		count.Add(1)
		client.SetDeadline(time.Now().Add(10 * time.Second))
		outgoing.SetDeadline(time.Now().Add(10 * time.Second))
		io.WriteString(buf, "HTTP/1.1 200 OK\r\n\r\n")
		buf.Flush()
		go func() { io.Copy(outgoing, buf.Reader); outgoing.Close() }()
		io.Copy(client, outgoing)
	}))
	t.Cleanup(s.Close)
	return &serverObj.HTTP{Server: "127.0.0.1", Port: s.Listener.Addr().(*net.TCPAddr).Port, Protocol: "http"}, count
}

func TestExitIPWithRealCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" {
		t.Skip("requires a matching core in a disposable network namespace")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite, env.CoreStartupTimeout, env.V2rayBin, env.V2rayAssetsDirectory = true, 5, bin, os.Getenv("XRAY_LOCATION_ASSET")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	entered := make(chan struct{}, 1)
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/wait" {
			entered <- struct{}{}
			<-r.Context().Done()
			return
		}
		io.WriteString(w, "192.0.2.12")
	}))
	defer endpoint.Close()
	alternate := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"ip":"2001:db8::abc","region":"fixture"}`)
	}))
	defer alternate.Close()
	tlsConfig := exitTLS(endpoint)
	tlsConfig.RootCAs.AddCert(alternate.Certificate())
	env.ExitIPURL = endpoint.URL
	origin := endpoint.Listener.Addr().String()
	last, b := exitRelay(t, origin, alternate.Listener.Addr().String(), "")
	first, a := exitRelay(t, origin, origin, net.JoinHostPort(last.Server, strconv.Itoa(last.Port)))
	check(configure.AppendServers([]*configure.ServerRaw{{ServerObj: first}, {ServerObj: last}}))
	which := &configure.Which{TYPE: configure.ServerType, ID: 2}
	lookup := func(req ExitIPRequest) ExitIPResult {
		t.Helper()
		result, err := queryExitIP(t.Context(), req, tlsConfig)
		check(err)
		if result.MeasuredAt.IsZero() {
			t.Fatal("missing check time")
		}
		return result
	}
	if ExitIPTarget() != endpoint.URL || calls.Load() != 0 {
		t.Fatal("unexpected background check")
	}
	got := lookup(ExitIPRequest{Which: which})
	if got.IP != "2001:db8::abc" || got.Path != "node #2" || b.Load() != 1 || a.Load() != 0 {
		t.Fatalf("standalone %+v, %d %d", got, a.Load(), b.Load())
	}

	setting := configure.NewSetting()
	setting.DnsListenAddr = "127.0.0.1:52354"
	check(configure.SetSetting(setting))
	check(configure.AddOutbound("chain"))
	check(configure.AddOutbound("rotate"))
	check(configure.AddOutbound("empty"))
	check(configure.SetOutboundSetting("chain", configure.OutboundSetting{PreProxy: "proxy", Type: configure.Random}))
	check(configure.SetOutboundSetting("rotate", configure.OutboundSetting{Type: configure.RoundRobin}))
	for _, item := range []configure.Which{{TYPE: configure.ServerType, ID: 1, Outbound: "proxy"}, {TYPE: configure.ServerType, ID: 2, Outbound: "chain"}, {TYPE: configure.ServerType, ID: 1, Outbound: "rotate"}, {TYPE: configure.ServerType, ID: 2, Outbound: "rotate"}} {
		check(configure.AddConnect(item))
	}
	check(v2ray.UpdateV2RayConfig())
	defer v2ray.ProcessManager.Stop(true)
	if _, err := queryExitIP(t.Context(), ExitIPRequest{Outbound: "empty"}, tlsConfig); !errors.Is(err, errExitUnavailable) {
		t.Fatalf("unconnected: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("unsolicited query or direct fallback")
	}
	got = lookup(ExitIPRequest{Outbound: "proxy"})
	if got.IP != "192.0.2.12" || got.Path != "proxy" || a.Load() != 1 || b.Load() != 1 {
		t.Fatalf("group %+v, %d %d", got, a.Load(), b.Load())
	}
	got = lookup(ExitIPRequest{Outbound: "chain"})
	if got.IP != "2001:db8::abc" || got.Path != "chain via proxy" || got.Region != "fixture" || a.Load() != 2 || b.Load() != 2 {
		t.Fatalf("chain %+v, %d %d", got, a.Load(), b.Load())
	}
	got = lookup(ExitIPRequest{Outbound: "rotate"})
	if !got.SingleConnection || a.Load()+b.Load() != 5 {
		t.Fatalf("rotating %+v, %d %d", got, a.Load(), b.Load())
	}
	env.ExitIPURL += "/wait"
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	go func() { _, err := queryExitIP(ctx, ExitIPRequest{Outbound: "proxy"}, tlsConfig); done <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("missing in-flight request")
	}
	check(v2ray.UpdateV2RayConfig())
	if err := <-done; !errors.Is(err, errExitChanged) {
		t.Fatalf("restart did not invalidate result: %v", err)
	}
	v2ray.ProcessManager.Stop(true)
	if _, err := queryExitIP(t.Context(), ExitIPRequest{Outbound: "proxy"}, tlsConfig); !errors.Is(err, errExitUnavailable) {
		t.Fatal("queried stopped proxy")
	}
}
