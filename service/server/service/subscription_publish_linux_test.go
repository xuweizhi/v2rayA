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
	"sync/atomic"
	"testing"
	"time"

	testdns "github.com/miekg/dns"
	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/touch"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"golang.org/x/net/proxy"
)

// Observe both the old tunnel and a second connection made after publication.
// All traffic stays within the disposable network namespace.
func TestSubscriptionPublicationWithMainCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if bin == "" {
		t.Skip("requires a disposable network and mount namespace")
	}
	resetJobTests(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite, env.V2rayBin, env.CoreStartupTimeout = true, bin, 5
	env.Config = t.TempDir()
	env.V2rayConfigDirectory = t.TempDir()
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var probes atomic.Int32
	upstream := func(marker string) *httptest.Server {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodConnect {
				http.Error(w, "CONNECT required", 405)
				return
			}
			c, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(90 * time.Second))
			_, _ = fmt.Fprint(rw, "HTTP/1.1 200 Connection established\r\n\r\n")
			if rw.Flush() != nil {
				return
			}
			if r.Host == "192.0.2.1:8800" {
				req, err := http.ReadRequest(rw.Reader)
				if err == nil {
					req.Body.Close()
					probes.Add(1)
					_, _ = io.WriteString(c, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
				}
				return
			}
			for {
				var b [4]byte
				if _, err := io.ReadFull(rw.Reader, b[:]); err != nil || string(b[:]) != "ping" {
					return
				}
				response := marker
				if r.Header.Get("Proxy-Authorization") == "Basic c21va2U6b25seQ==" {
					response = "auth"
				}
				if _, err := io.WriteString(c, response); err != nil {
					return
				}
			}
		}))
		t.Cleanup(up.Close)
		return up
	}
	a, b := upstream("old!"), upstream("new!")
	first, err := serverObj.NewFromLink("http", a.URL+"#active")
	check(err)
	second, err := serverObj.NewFromLink("http", b.URL+"#active")
	check(err)
	extra := reviewNode(t, "extra").ServerObj.ExportToURL()
	yaml := func(ip string) string {
		return "dns:\n  proxy-server-nameserver: [" + ip + "]\nproxies:\n  - {type: socks5, server: other.example, port: 1080, name: unused}\n"
	}
	var active, other atomic.Value
	var usage atomic.Int64
	active.Store(first.ExportToURL() + "\n" + extra)
	other.Store(yaml("127.0.0.2"))
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			io.WriteString(w, other.Load().(string))
			return
		}
		if n := usage.Load(); n > 0 {
			w.Header().Set("Subscription-Userinfo", fmt.Sprintf("download=%d; total=8192", n))
		}
		io.WriteString(w, active.Load().(string))
	}))
	defer src.Close()
	s := configure.NewSetting()
	s.AutoBackup = false
	check(configure.SetSetting(s))
	defer automaticBackups.schedule(nil)
	for _, k := range []string{"/active", "/other"} {
		check(configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: src.URL + k, Extra: configure.SubscriptionExtra{DownloadStrategy: "onlyDirect", PreferNodeDNS: k == "/other"}}}))
	}
	for i := range 2 {
		check(UpdateSubscription(i, false))
	}
	check(configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, Sub: 0, ID: 1, Outbound: "proxy"}))
	free := func() int {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		check(e)
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	port, dns := free(), free()
	for dns == port {
		dns = free()
	}
	check(configure.SetPorts(&configure.Ports{Socks5: port}))
	s.Transparent = configure.TransparentClose
	s.InboundSniffing = configure.InboundSniffingDisable
	s.RulePortMode = configure.RoutingAMode
	s.PortSharing = false
	s.DnsListenAddr = fmt.Sprintf("127.0.0.1:%d", dns)
	s.ProxyModeWhenSubscribe = ""
	check(configure.SetSetting(s))
	route := "default: proxy"
	check(configure.SetRoutingA(&route))
	check(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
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
	dial := func() net.Conn {
		d, err := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", port), nil, &net.Dialer{Timeout: 2 * time.Second})
		check(err)
		c, err := d.Dial("tcp", "192.0.2.150:18080")
		check(err)
		return c
	}
	probe := func(c net.Conn) string {
		if c.SetDeadline(time.Now().Add(3*time.Second)) != nil {
			return "closed"
		}
		if _, err := io.WriteString(c, "ping"); err != nil {
			return "closed"
		}
		var b [4]byte
		if _, err := io.ReadFull(c, b[:]); err != nil {
			return "closed"
		}
		return string(b[:])
	}
	seq := 0
	probeMode := "none"
	refresh := func(label string, index int, reloads int, expectOld, expectNew, expectState string) SourceUpdate {
		t.Helper()
		c := dial()
		defer c.Close()
		if got := probe(c); got != "old!" {
			t.Fatalf("before %s: %s", label, got)
		}
		p := v2ray.ProcessManager.Process()
		seq++
		req := SubscriptionUpdateRequest{SubscriptionIDs: []int64{configure.GetSubscription(index).DatabaseID}, RequestKey: fmt.Sprintf("case-%d", seq)}
		req.ProbeMode = probeMode
		j, err := startSubscriptionUpdate("owner", req, "http://192.0.2.1:8800/test")
		check(err)
		j = awaitUpdate(t, j.JobID)
		after := v2ray.ProcessManager.Process()
		current := probe(c)
		now := "stopped"
		if after != nil {
			n := dial()
			now = probe(n)
			_ = n.Close()
		}
		t.Logf("%s state=%s reason=%q changed=%d dnsChanged=%t reloadCount=%d sameProcess=%t existing=%s new=%s", label, j.State, j.Sources[0].Reason, j.Sources[0].Changed, j.Sources[0].DNSChanged, j.ReloadCount, p == after, current, now)
		if j.State != expectState || j.ReloadCount != reloads || current != expectOld || now != expectNew || (p == after) != (expectOld == "old!") {
			t.Errorf("unexpected result: %s", label)
		}
		return j.Sources[0]
	}
	refresh("unchanged-unused", 1, 0, "old!", "old!", "succeeded")
	measured := configure.GetSubscription(1)
	measured.Servers[0].Latency = "11ms"
	check(configure.SetSubscription(1, measured))
	other.Store(yaml("127.0.0.3"))
	refresh("DNS-only-unused", 1, 0, "old!", "old!", "succeeded")
	if got := strings.Join(configure.GetSubscription(1).Extra.EffectiveNodeDNS(), ","); got != "udp://127.0.0.3:53" {
		t.Fatal(got)
	}
	// Editing an unused source and refreshing it must both expire old
	// measurements. Its private resolver becomes active only on selection.
	unused := configure.GetSubscription(1)
	if unused.Servers[0].Latency != "" {
		t.Fatal("refresh retained stale DNS measurement")
	}
	unused.Servers[0].Latency = "12ms"
	check(configure.SetSubscription(1, unused))
	resolver := func(last byte) string {
		t.Helper()
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		check(err)
		ready := make(chan struct{})
		up := &testdns.Server{PacketConn: pc, Net: "udp", NotifyStartedFunc: func() { close(ready) }, Handler: testdns.HandlerFunc(func(w testdns.ResponseWriter, req *testdns.Msg) {
			reply := new(testdns.Msg).SetReply(req)
			for _, q := range req.Question {
				if q.Name == "other.example." && q.Qtype == testdns.TypeA {
					reply.Answer = append(reply.Answer, &testdns.A{Hdr: testdns.RR_Header{Name: q.Name, Rrtype: testdns.TypeA, Class: testdns.ClassINET, Ttl: 60}, A: net.IPv4(192, 0, 2, last)})
				}
			}
			_ = w.WriteMsg(reply)
		})}
		go up.ActivateAndServe()
		<-ready
		t.Cleanup(func() { _ = up.Shutdown() })
		return "udp://" + pc.LocalAddr().String()
	}
	editDNS := func(address string) {
		t.Helper()
		row := configure.GetSubscription(1)
		row.Extra.NodeDNS = []string{address}
		check(ModifySubscriptionRemark(touch.Subscription{ID: 2, SourceID: row.DatabaseID, Address: row.Address, Extra: row.Extra}))
	}
	lookup := func(want string) {
		t.Helper()
		answer, _, err := (&testdns.Client{Net: "tcp", Timeout: 3 * time.Second}).Exchange(new(testdns.Msg).SetQuestion("other.example.", testdns.TypeA), s.DnsListenAddr)
		check(err)
		if len(answer.Answer) != 1 || !strings.HasSuffix(answer.Answer[0].String(), want) {
			t.Fatalf("wanted %s, received %v", want, answer.Answer)
		}
	}
	held := dial()
	before := v2ray.ProcessManager.Process()
	editDNS(resolver(81))
	measured = configure.GetSubscription(1)
	if measured.Servers[0].Latency != "" || !measured.Servers[0].DNSChanged || before != v2ray.ProcessManager.Process() || probe(held) != "old!" {
		t.Fatal("unused DNS edit interrupted active traffic or retained stale results")
	}
	held.Close()
	selectSource := func(index int) {
		t.Helper()
		check(ReplaceOutboundConnections("proxy", []configure.Which{{TYPE: configure.SubscriptionServerType, Sub: index, ID: 1}}))
	}
	selectSource(1)
	lookup("192.0.2.81")
	before = v2ray.ProcessManager.Process()
	editDNS(resolver(82))
	if before == v2ray.ProcessManager.Process() {
		t.Fatal("selected DNS edit was not applied")
	}
	lookup("192.0.2.82")
	selectSource(0)
	active.Store("#announce: note\n" + first.ExportToURL() + "\n" + extra)
	refresh("announcement-only", 0, 0, "old!", "old!", "succeeded")
	usage.Store(4096)
	metadata := refresh("traffic-only", 0, 0, "old!", "old!", "succeeded")
	if metadata.Action != "save" || metadata.Changed != 0 || configure.GetSubscription(0).Extra.Download != 4096 {
		t.Fatal("usage-only change was not saved independently")
	}
	active.Store("#announce: note\n" + extra + "\n" + first.ExportToURL())
	refresh("active-reordered", 0, 0, "old!", "old!", "succeeded")
	if got := configure.GetConnectedServersByOutbound("proxy").Get()[0].ID; got != 2 {
		t.Fatalf("selected %d", got)
	}
	first.SetName("renamed")
	active.Store("#announce: note\n" + extra + "\n" + first.ExportToURL())
	refresh("active-renamed", 0, 0, "old!", "old!", "succeeded")
	second.SetName("renamed")
	active.Store("#announce: note\n" + extra + "\n" + second.ExportToURL())
	config := filepath.Join(env.Config, "config.json")
	original, err := os.ReadFile(config)
	check(err)
	bad := filepath.Join(env.V2rayConfigDirectory, "broken.json")
	check(os.WriteFile(bad, []byte("{"), 0600))
	s.AutoBackup = true
	check(configure.SetSetting(s))
	probeMode = "changed"
	failed := refresh("invalid-fragment", 0, 0, "old!", "old!", "failed")
	if failed.Action != "replace" || failed.FailedAt != "preflight" || failed.DataState != "unchanged" || failed.CoreState != "unchanged" || failed.Reason != "publish_failed" {
		t.Fatalf("inaccurate failure report: %+v", failed)
	}
	if configure.GetSubscription(0).Servers[1].ServerObj.ExportToURL() != first.ExportToURL() {
		t.Fatal("candidate was persisted")
	}
	after, err := os.ReadFile(config)
	check(err)
	if !bytes.Equal(original, after) {
		t.Error("preflight modified the live configuration")
	}
	FlushAutoBackup()
	backups, err := ListBackups()
	check(err)
	if len(backups) != 0 || failed.Probe.Planned != 0 || probes.Load() != 0 {
		t.Fatal("preflight failure triggered backup or retest")
	}
	check(os.Remove(bad))
	if !v2ray.ProcessManager.Running() {
		t.Fatal("preflight stopped the main core")
	}
	applied := refresh("changed-after-removing-fragment", 0, 1, "closed", "new!", "succeeded")
	if applied.Action != "replace" || applied.FailedAt != "" || applied.DataState != "committed" || applied.CoreState != "running" {
		t.Fatalf("inaccurate success report: %+v", applied)
	}
	FlushAutoBackup()
	backups, err = ListBackups()
	check(err)
	if len(backups) != 1 || applied.Probe.Planned != 1 || applied.Probe.Saved != 1 || probes.Load() != 1 {
		t.Fatalf("expected one backup and retest, got %d backups, %d requests and %+v", len(backups), probes.Load(), applied.Probe)
	}
	s.AutoBackup = false
	check(configure.SetSetting(s))

	// At the same list position and address, a credentials-only change
	// must arrive at the very next upstream CONNECT.
	auth := *second.(*serverObj.HTTP)
	auth.Username, auth.Password = "smoke", "only"
	active.Store(extra + "\n" + auth.ExportToURL())
	authJob, err := StartSubscriptionUpdate("owner", SubscriptionUpdateRequest{SubscriptionIDs: []int64{configure.GetSubscription(0).DatabaseID}, RequestKey: "auth"})
	check(err)
	authJob = awaitUpdate(t, authJob.JobID)
	current := dial()
	if authJob.ReloadCount != 1 || probe(current) != "auth" {
		t.Fatalf("credentials not delivered: %+v", authJob)
	}
	current.Close()

	// Swapping labels on two accounts sharing an endpoint must preserve
	// both the selected row's credentials and the running tunnel.
	sibling := auth
	sibling.Username, sibling.Name = "other", "sibling"
	active.Store(auth.ExportToURL() + "\n" + sibling.ExportToURL())
	check(UpdateSubscription(0, false))
	before = v2ray.ProcessManager.Process()
	auth.Name, sibling.Name = sibling.Name, auth.Name
	active.Store(sibling.ExportToURL() + "\n" + auth.ExportToURL())
	check(UpdateSubscription(0, false))
	current = dial()
	if probe(current) != "auth" || before != v2ray.ProcessManager.Process() {
		t.Fatal("swapped labels changed the selected account or restarted the core")
	}
	current.Close()
	auth.Name = second.GetName()
	active.Store(auth.ExportToURL())
	check(UpdateSubscription(0, false))

	// Each stop case now receives precisely the same one-node response.
	active.Store(second.ExportToURL())
	check(UpdateSubscription(0, false))
	// A manual stop between download and commit is different from the
	// service having already been stopped before the update began.
	for _, tc := range []struct{ scheduled, auto, expectRunning bool }{{false, true, false}, {true, false, false}, {true, true, false}} {
		started, release := make(chan struct{}, 1), make(chan struct{})
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
				_, _ = io.WriteString(w, second.ExportToURL())
			case <-r.Context().Done():
			case <-time.After(6 * time.Second):
			}
		}))
		sub := configure.GetSubscription(0)
		sub.Address, sub.AutoSelect = slow.URL, tc.auto
		sub.Extra.LastUpdateTime, sub.Extra.UpdateIntervalHour = 0, 0
		check(configure.SetSubscription(0, sub))
		p := v2ray.ProcessManager.Process()
		if p == nil {
			t.Fatal("missing original process")
		}
		done := make(chan error, 1)
		go func() {
			if tc.scheduled {
				done <- UpdateScheduledSubscription(0, sub.DatabaseID)
			} else {
				done <- UpdateSubscriptionContext(context.Background(), 0, sub.DatabaseID, false)
			}
		}()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			close(release)
			slow.Close()
			t.Fatal("download didn't start")
		}
		check(StopV2ray())
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		check(p.WaitUntilExit(ctx))
		cancel()
		if v2ray.ProcessManager.Running() {
			t.Fatal("manual stop did not finish")
		}
		close(release)
		err := <-done
		slow.Close()
		check(err)
		running := v2ray.ProcessManager.Running()
		t.Logf("user stopped during download scheduled=%t autoSelect=%t runningAfterRefresh=%t", tc.scheduled, tc.auto, running)
		if running != tc.expectRunning {
			t.Fatalf("unexpected running state %t", running)
		}
		if !running {
			check(v2ray.UpdateV2RayConfig())
		}
		c := dial()
		if probe(c) != "new!" {
			t.Fatal("failed to reach second exit after refresh")
		}
		c.Close()
	}
}
