package service

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/proxy"
)

// The real main core starts DNS listeners, so opt in inside a disposable netns.
func TestIndependentLatencyCore(t *testing.T) {
	binary := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if binary == "" {
		t.Skip("set V2RAYA_NETNS_TEST_CORE in an isolated network namespace")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	t.Cleanup(func() { *env = old })
	env.V2rayBin = binary
	env.CoreStartupTimeout = 5
	mode := os.Getenv("V2RAYA_NETNS_TEST_MODE")
	env.Lite = mode == ""
	probeTmp := t.TempDir()
	t.Setenv("TMPDIR", probeTmp)
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(db.TrafficHistory.Start(db.GetDB()))
	defer db.TrafficHistory.Stop()
	check(db.TrafficHistory.SetEnabled(true))
	observed := func() (window db.TrafficWindow, ms int64) {
		window, err := db.TrafficHistory.Window(time.Now(), 24)
		check(err)
		for _, b := range window.Buckets {
			ms += b.ObservedMs
		}
		return
	}

	tcpPort := func() int {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		check(err)
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	settings := configure.NewSetting()
	if mode != "" {
		settings.TransparentType = configure.TransparentType(mode)
		settings.Transparent = configure.TransparentProxy
	}
	settings.DnsListenAddr = "127.0.0.1:52353"
	check(configure.SetSetting(settings))
	upstreamPort := tcpPort()
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	check(err)
	wgEndpoint := udp.LocalAddr().String()
	wgPort := udp.LocalAddr().(*net.UDPAddr).Port
	check(udp.Close())
	curve := ecdh.X25519()
	serverKey, err := curve.GenerateKey(rand.Reader)
	check(err)
	clientKey, err := curve.GenerateKey(rand.Reader)
	check(err)
	key := base64.StdEncoding.EncodeToString
	upstream := map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"inbounds": []any{
			map[string]any{"listen": "127.0.0.1", "port": upstreamPort, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": true}},
			map[string]any{"listen": "127.0.0.1", "port": wgPort, "protocol": "wireguard", "settings": map[string]any{"secretKey": key(serverKey.Bytes()), "address": []string{"10.92.0.1/32"}, "peers": []any{map[string]any{"publicKey": key(clientKey.PublicKey().Bytes()), "allowedIPs": []string{"10.92.0.2/32"}}}}},
		},
		"outbounds": []any{map[string]any{"protocol": "freedom", "settings": map[string]any{"redirect": "127.0.0.1:0", "finalRules": []any{map[string]any{"action": "allow", "ip": []string{"127.0.0.1/32"}}}}}},
	}
	data, err := json.Marshal(upstream)
	check(err)
	filename := filepath.Join(t.TempDir(), "upstream.json")
	check(os.WriteFile(filename, data, 0600))
	proc := exec.Command(binary, "run", "-c", filename)
	var output bytes.Buffer
	proc.Stdout, proc.Stderr = &output, &output
	check(proc.Start())
	t.Cleanup(func() {
		_ = proc.Process.Kill()
		_ = proc.Wait()
		if t.Failed() {
			t.Log(output.String())
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, e := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", upstreamPort), 100*time.Millisecond)
		if e == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upstream failed to start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	share := fmt.Sprintf("socks5://127.0.0.1:%d", upstreamPort)
	_, err = ImportProfile(ImportRequest{URL: share})
	check(err)
	wg := fmt.Sprintf("[Interface]\nPrivateKey=%s\nAddress=10.92.0.2/32\n[Peer]\nEndpoint=%s\nPublicKey=%s\nAllowedIPs=10.92.0.1/32\n", key(clientKey.Bytes()), wgEndpoint, key(serverKey.PublicKey().Bytes()))
	_, err = ImportProfile(ImportRequest{URL: wg, Content: true})
	check(err)
	nodes := []*configure.Which{{TYPE: configure.ServerType, ID: 1}, {TYPE: configure.ServerType, ID: 2}}
	entered := make(chan struct{}, 1)
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/wait" {
			entered <- struct{}{}
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer destination.Close()
	measure := func() {
		t.Helper()
		got, err := TestHttpLatency(nodes, 5*time.Second, 4, false, strings.Replace(destination.URL, "127.0.0.1", "10.92.0.1", 1))
		check(err)
		if len(got) != 2 {
			t.Fatalf("measured %d nodes", len(got))
		}
		for _, w := range got {
			if !strings.HasSuffix(w.Latency, "ms") {
				t.Fatalf("node %d returned %s", w.ID, w.Latency)
			}
		}
	}
	// Main config fragments may define production listeners and hooks.
	// A deliberately invalid one must never be loaded by a probe.
	{
		fragment := t.TempDir()
		check(os.WriteFile(filepath.Join(fragment, "broken.json"), []byte("{"), 0600))
		t.Setenv("XRAY_LOCATION_CONFDIR", fragment)
		measure()
		t.Setenv("XRAY_LOCATION_CONFDIR", "")
	}
	// The endpoint exists only on this subscription's DNS server.
	resolver, err := net.ListenPacket("udp4", "127.0.0.1:0")
	check(err)
	dnsDone := make(chan struct{})
	go func() {
		defer close(dnsDone)
		buf := make([]byte, 1500)
		for {
			n, addr, err := resolver.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil || len(m.Questions) != 1 {
				continue
			}
			q := m.Questions[0]
			m.Response = true
			if q.Name.String() == "latency-node.invalid." && q.Type == dnsmessage.TypeA {
				m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class, TTL: 5}, Body: &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}}}}
			}
			response, e := m.Pack()
			if e == nil {
				_, _ = resolver.WriteTo(response, addr)
			}
		}
	}()
	defer func() { resolver.Close(); <-dnsDone }()
	subNode, err := serverObj.NewFromLink("socks5", strings.Replace(share, "127.0.0.1", "latency-node.invalid", 1))
	check(err)
	sub := configure.SubscriptionRaw{Address: "https://provider.invalid", Extra: configure.SubscriptionExtra{PreferNodeDNS: true, NodeDNS: []string{"udp://" + resolver.LocalAddr().String()}}, Servers: []configure.ServerRaw{{ServerObj: subNode}}}
	check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{&sub}))
	subWhich := []*configure.Which{{TYPE: configure.SubscriptionServerType, ID: 1}}
	got, err := TestHttpLatency(subWhich, 3*time.Second, 1, false, destination.URL)
	check(err)
	if len(got) != 1 || !strings.HasSuffix(got[0].Latency, "ms") {
		t.Fatalf("subscription DNS probe: %+v", got)
	}
	// Observe the TLS ClientHello at a node whose endpoint only the
	// subscription resolver can resolve. Pinning the IP must preserve SNI.
	seenSNI := make(chan string, 1)
	tlsPeer := httptest.NewUnstartedServer(http.NotFoundHandler())
	tlsPeer.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		select {
		case seenSNI <- hello.ServerName:
		default:
		}
		return nil, errors.New("finished observing ClientHello")
	}}
	tlsPeer.StartTLS()
	defer tlsPeer.Close()
	tlsNode, err := serverObj.NewFromLink("anytls", fmt.Sprintf("anytls://demo@latency-node.invalid:%d?sni=front.latency.invalid", tlsPeer.Listener.Addr().(*net.TCPAddr).Port))
	check(err)
	check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: "https://tls.invalid", Extra: sub.Extra, Servers: []configure.ServerRaw{{ServerObj: tlsNode}}}}))
	_, err = TestHttpLatency([]*configure.Which{{TYPE: configure.SubscriptionServerType, Sub: 1, ID: 1}}, 2*time.Second, 1, false, destination.URL)
	check(err)
	select {
	case name := <-seenSNI:
		if name != "front.latency.invalid" {
			t.Fatalf("subscription DNS changed TLS SNI to %q", name)
		}
	default:
		t.Fatal("TLS node did not receive a ClientHello")
	}
	// A bad core-level configuration in the same batch must not cost the
	// healthy node its measurement.
	bad := &serverObj.WireGuard{Protocol: "wireguard", Server: "127.0.0.1", Port: wgPort, PrivateKey: "malformed", PublicKey: key(serverKey.PublicKey().Bytes())}
	check(configure.AppendServers([]*configure.ServerRaw{{ServerObj: bad}}))
	mixed := []*configure.Which{nodes[0], {TYPE: configure.ServerType, ID: 3}}
	got, err = TestHttpLatency(mixed, 2*time.Second, 2, false, destination.URL)
	check(err)
	if len(got) != 2 || !strings.HasSuffix(got[0].Latency, "ms") || !strings.Contains(got[1].Latency, "rejected") {
		t.Fatal("invalid outbound affected another node")
	}
	// Start a local stand-in for the external plugin manager and check that
	// both the core and the plugin have exited when the request completes.
	pluginDir := t.TempDir()
	pidFile := filepath.Join(pluginDir, "plugin.pid")
	pluginScript := fmt.Sprintf(`#!/bin/sh
case "$1" in
--stage=configuration)
    echo '{"protocol":"socks","settings":{"servers":[{"address":"127.0.0.1","port":%d}]}}'
    ;;
--stage=run)
    echo $$ > "$PROBE_TEST_PLUGIN_PID"
    exec sleep 30
    ;;
esac
`, upstreamPort)
	t.Setenv("PROBE_TEST_PLUGIN_PID", pidFile)
	env.PluginManager = filepath.Join(pluginDir, "manager")
	check(os.WriteFile(env.PluginManager, []byte(pluginScript), 0700))
	plugin := &serverObj.Plugin{Protocol: serverObj.PluginManagerScheme, Link: "example://test", Host: "127.0.0.1", Port: "1080"}
	check(configure.AppendServers([]*configure.ServerRaw{{ServerObj: plugin}}))
	pluginWhich := []*configure.Which{{TYPE: configure.ServerType, ID: 4}}
	got, err = TestHttpLatency(pluginWhich, 2*time.Second, 1, false, destination.URL)
	check(err)
	if len(got) != 1 || !strings.HasSuffix(got[0].Latency, "ms") {
		t.Fatal("plugin probe failed")
	}
	pidBytes, err := os.ReadFile(pidFile)
	check(err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	check(err)
	if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		t.Fatal("probe plugin still running")
	}
	env.PluginManager = filepath.Join(pluginDir, "missing")
	got, err = TestHttpLatency(pluginWhich, 2*time.Second, 1, false, destination.URL)
	check(err)
	if len(got) != 1 || got[0].Latency != "invalid or unsupported probe outbound" {
		t.Fatal("missing plugin was not reported")
	}
	env.PluginManager = old.PluginManager
	if v2ray.ProcessManager.Running() {
		t.Fatal("test started the main proxy")
	}
	if window, ms := observed(); ms != 0 || window.UploadBytes != 0 || window.DownloadBytes != 0 {
		t.Fatalf("standalone latency process contributed history: %+v", window)
	}

	port := tcpPort()
	check(configure.SetPorts(&configure.Ports{Socks5: port}))
	mainNode := *nodes[0]
	mainNode.Outbound = "proxy"
	check(configure.AddConnect(mainNode))
	check(v2ray.UpdateV2RayConfig())
	defer v2ray.ProcessManager.Stop(true)
	running := v2ray.ProcessManager.Process()
	networkState := func() string {
		if mode == "" {
			return ""
		}
		var state strings.Builder
		for _, argv := range [][]string{{"ip", "rule", "show"}, {"ip", "route", "show", "table", "all"}, {"nft", "-s", "list", "ruleset"}} {
			data, err := exec.Command(argv[0], argv[1:]...).Output()
			check(err)
			state.Write(data)
		}
		return state.String()
	}
	originalNetwork := networkState()
	ping, err := Ping(subWhich, time.Second)
	check(err)
	if len(ping) != 1 || !strings.HasSuffix(ping[0].Latency, "ms") {
		t.Fatal("TCP probe failed")
	}

	saved, err := os.ReadFile(asset.GetV2rayConfigPath())
	check(err)
	echo, err := net.Listen("tcp4", "127.0.0.1:0")
	check(err)
	defer echo.Close()
	go func() {
		c, e := echo.Accept()
		if e == nil {
			defer c.Close()
			_, _ = io.Copy(c, c)
		}
	}()
	dialer, err := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", port), nil, &net.Dialer{Timeout: 5 * time.Second})
	check(err)
	conn, err := dialer.Dial("tcp", echo.Addr().String())
	check(err)
	defer conn.Close()
	echoByte := func(seq byte) {
		t.Helper()
		check(conn.SetDeadline(time.Now().Add(2 * time.Second)))
		_, e := conn.Write([]byte{seq})
		check(e)
		var r [1]byte
		_, e = io.ReadFull(conn, r[:])
		check(e)
		if r[0] != seq {
			t.Fatal("echo mismatch")
		}
	}
	echoByte(1)
	// Let the production sampler see its first full interval, then send one
	// more request. No Web/API feed clients are connected during this test.
	deadline = time.Now().Add(7 * time.Second)
	for {
		_, ms := observed()
		if ms > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("main core did not start its history sampler")
		}
		time.Sleep(50 * time.Millisecond)
	}
	echoByte(1)
	for {
		window, _ := observed()
		if window.UploadBytes > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("main traffic missing from hourly history")
		}
		time.Sleep(50 * time.Millisecond)
	}

	measure()
	echoByte(2)
	before := configure.GetServers()[0].Latency
	// This node supports TCP. Drop one UDP request, then reply to a fresh
	// association while a connection through the production core stays up.
	udpPeer, err := net.ListenPacket("udp4", "127.0.0.1:0")
	check(err)
	peerDone := make(chan struct{})
	defer func() { udpPeer.Close(); <-peerDone }()
	go func() {
		defer close(peerDone)
		buf := make([]byte, 1500)
		for i := 0; i < 2; i++ {
			n, addr, err := udpPeer.ReadFrom(buf)
			if err != nil {
				return
			}
			if i == 1 {
				_, _ = udpPeer.WriteTo(probeAnswer(t, buf[:n]), addr)
			}
		}
	}()
	// Only the fixture proxy redirects this reserved target to our DNS peer.
	goal := netip.AddrPortFrom(udpFixtureTarget.Addr(), uint16(udpPeer.LocalAddr().(*net.UDPAddr).Port))
	for _, want := range []string{"timeout", "passed"} {
		report, e := testUDPBatch(context.Background(), nodes[:1], "", goal, 800*time.Millisecond)
		check(e)
		if len(report.Items) != 1 || report.Items[0].State != want {
			t.Fatalf("expected UDP %s, got %+v", want, report)
		}
		echoByte(2)
	}
	if configure.GetServers()[0].Latency != before {
		t.Fatal("UDP altered the HTTP measurement")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, _, e := TestHttpLatencyContext(ctx, nodes[:1], 8*time.Second, 1, false, destination.URL+"/wait")
		finished <- e
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("probe never reached target")
	}
	echoByte(3)
	if _, e := TestUDPLatency(ctx, nodes[:1], ""); !errors.Is(e, errProbeBusy) {
		t.Fatal("overlapping UDP probe accepted")
	}
	if _, e := TestHttpLatency(nodes[:1], time.Second, 1, false, destination.URL); e == nil {
		t.Fatal("overlapping probe accepted")
	}
	cancel()
	select {
	case e := <-finished:
		if !errors.Is(e, context.Canceled) {
			t.Fatalf("cancel: %v", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not exit after cancellation")
	}
	echoByte(4)
	if configure.GetServers()[0].Latency != before {
		t.Fatal("cancelled request changed saved latency")
	}
	env.V2rayBin = filepath.Join(t.TempDir(), "missing")
	_, err = TestHttpLatency(nodes[:1], time.Second, 1, false, destination.URL)
	env.V2rayBin = binary
	if err == nil {
		t.Fatal("missing core unexpectedly started")
	}
	echoByte(5)
	// Hold the HTTP request open across a subscription reorder. The service
	// must allow edits and return the new position for the original node.
	releaseRequest := make(chan struct{})
	batchStarted := make(chan struct{})
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(batchStarted)
		<-releaseRequest
		w.WriteHeader(204)
	}))
	result := make(chan error, 1)
	go func() {
		rows, skipped, e := TestHttpLatencyContext(context.Background(), subWhich, 5*time.Second, 1, false, blocked.URL)
		if e == nil && (len(rows) != 1 || rows[0].ID != 2 || skipped != 0 || !strings.HasSuffix(rows[0].Latency, "ms")) {
			e = errors.New("latency did not follow reordered subscription")
		}
		result <- e
	}()
	select {
	case <-batchStarted:
		sub := configure.GetSubscription(0)
		sub.Servers = append([]configure.ServerRaw{reviewNode(t, "another")}, sub.Servers...)
		membershipMu.Lock()
		err = configure.SetSubscription(0, sub)
		membershipMu.Unlock()
	case <-time.After(4 * time.Second):
		err = errors.New("probe did not use the subscription resolver")
	}
	close(releaseRequest)
	probeErr := <-result
	blocked.Close()
	check(err)
	check(probeErr)
	echoByte(6)
	dirs, err := filepath.Glob(filepath.Join(probeTmp, "v2raya-probe-*"))
	check(err)
	if len(dirs) != 0 {
		t.Fatal("temporary probe directory still exists")
	}
	if networkState() != originalNetwork {
		t.Fatal("latency test changed firewall or routes")
	}
	if running != v2ray.ProcessManager.Process() {
		t.Fatal("main process changed")
	}
	after, err := os.ReadFile(asset.GetV2rayConfigPath())
	check(err)
	if !bytes.Equal(saved, after) {
		t.Fatal("production configuration overwritten")
	}
}
