package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/iptables"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

// Opt-in only. The harness bind-mounts a disposable directory over /etc
// inside private mount and network namespaces, and brings up loopback.
func TestResolverPolicyWithMainCore(t *testing.T) {
	bin, mode := os.Getenv("V2RAYA_NETNS_TEST_CORE"), os.Getenv("V2RAYA_NETNS_TEST_MODE")
	tmp := os.Getenv("V2RAYA_TEST_PRIVATE_ETC")
	if bin == "" || tmp == "" || mode != "redirect" && mode != "tproxy" {
		t.Skip("requires a disposable /etc and network namespace")
	}
	etc, err := os.Stat("/etc")
	isolated, testErr := os.Stat(tmp)
	if err != nil || testErr != nil || !os.SameFile(etc, isolated) || !filepath.IsAbs(tmp) || filepath.Clean(tmp) == "/etc" {
		t.Fatal("fixture is not mounted over /etc")
	}
	resetJobTests(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.V2rayBin, env.Lite, env.CoreStartupTimeout = bin, false, 5
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const path = "/etc/resolv.conf"
	original, err := os.ReadFile(path)
	check(err)
	defer func() { check(os.WriteFile(path, original, 0644)) }()
	check(os.Remove(path))
	missing := func() {
		t.Helper()
		for _, suffix := range []string{"", ".v2raya.json", ".v2raya.lock"} {
			if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected resolv.conf%s: %v", suffix, err)
			}
		}
	}
	s := configure.NewSetting()
	s.Transparent, s.RulePortMode = configure.TransparentClose, configure.RoutingAMode
	s.TransparentType = configure.TransparentType(mode)
	s.DnsListenAddr, s.PortSharing = "127.0.0.1:52353", false
	s.PreserveResolvConf = true
	check(configure.SetSetting(s))
	route := "default: proxy"
	check(configure.SetRoutingA(&route))

	node, err := serverObj.NewFromLink("http", "http://127.0.0.1:17900")
	check(err)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, node.ExportToURL())
	}))
	defer src.Close()
	check(Import(src.URL+"/subscription", nil, ""))
	missing()
	check(UpdateSubscription(0, false))
	missing()
	check(configure.AddConnect(configure.Which{TYPE: configure.SubscriptionServerType, Sub: 0, ID: 1, Outbound: "proxy"}))
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	check(err)
	ready := make(chan struct{})
	up := &dns.Server{PacketConn: udp, Net: "udp", NotifyStartedFunc: func() { close(ready) }, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		a := new(dns.Msg).SetReply(r)
		for _, q := range r.Question {
			if q.Qtype == dns.TypeA {
				a.Answer = append(a.Answer, &dns.A{Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 30}, A: net.IPv4(192, 0, 2, 91)})
			}
		}
		_ = w.WriteMsg(a)
	})}
	go up.ActivateAndServe()
	<-ready
	defer up.Shutdown()
	check(configure.SetDnsRules([]configure.DnsRule{{Server: udp.LocalAddr().String(), Outbound: "direct"}}))
	stop := func() {
		p := v2ray.ProcessManager.Process()
		v2ray.ProcessManager.Stop(true)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if p != nil {
			check(p.WaitUntilExit(ctx))
		}
	}
	check(v2ray.UpdateV2RayConfig())
	defer stop()
	missing()
	s = GetSetting()
	s.Transparent = configure.TransparentFollowRule
	check(UpdateSetting(s))
	missing()
	query := func(name string) {
		t.Helper()
		for _, network := range []string{"udp", "tcp"} {
			q := new(dns.Msg).SetQuestion(name+"-"+network+".example.com.", dns.TypeA)
			a, _, err := (&dns.Client{Net: network, Timeout: 3 * time.Second}).Exchange(q, "127.0.0.42:53")
			if err != nil || len(a.Answer) != 1 || a.Answer[0].(*dns.A).A.String() != "192.0.2.91" {
				t.Fatalf("%s %s port 53: %v %v", name, network, a, err)
			}
		}
	}
	query("preserved")
	check(os.WriteFile(path, original, 0644))
	toggle := func(preserve bool, want string) {
		t.Helper()
		before := v2ray.ProcessManager.Process()
		_, err := PatchSetting(fmt.Appendf(nil, `{"preserveResolvConf":%t}`, preserve))
		check(err)
		if before == nil || v2ray.ProcessManager.Process() != before || v2ray.SystemResolverStatus() != want {
			t.Fatalf("core replaced or unexpected resolver state: %s, want %s", v2ray.SystemResolverStatus(), want)
		}
	}
	toggle(false, "managed")
	query("managed")
	toggle(true, "released")
	if b, err := os.ReadFile(path); err != nil || string(b) != string(original) {
		t.Fatalf("failed to release original resolver: %v", err)
	}
	const replacement = "nameserver 127.0.0.39\n"
	check(os.WriteFile(path, []byte(replacement), 0644))
	time.Sleep(6200 * time.Millisecond)
	query("after-release")
	if peer := os.Getenv("V2RAYA_TEST_DNS_PEER"); peer != "" {
		testResolverNetworkScope(t, peer)
	}
	s = GetSetting()
	s.PortSharing = false
	s.DnsListenAddr = "127.2.0.17:53"
	check(UpdateSetting(s))
	query("explicit")
	toggle(false, "managed")
	toggle(true, "released")
	stop()
	if os.Getenv("V2RAYA_TEST_RESOLVER_FAULTS") == "1" {
		// Require a private mount namespace in addition to checking the
		// disposable /etc inode before touching the mount flags.
		ns, err := os.Stat("/proc/self/ns/mnt")
		check(err)
		host, err := os.Stat("/proc/1/ns/mnt")
		check(err)
		if os.SameFile(ns, host) {
			t.Fatal("mount namespace is shared")
		}
		readOnly := func(enable bool) {
			t.Helper()
			flags := uintptr(syscall.MS_BIND | syscall.MS_REMOUNT)
			if enable {
				flags |= syscall.MS_RDONLY
			}
			check(syscall.Mount("", "/etc", "", flags, ""))
		}
		readOnly(true)
		defer readOnly(false)
		if err := os.WriteFile("/etc/readonly-test", nil, 0600); !errors.Is(err, syscall.EROFS) {
			t.Fatal("writable /etc in read-only fixture")
		}
		check(Import(src.URL+"/read-only", nil, ""))
		check(UpdateSubscription(0, false))
		check(v2ray.UpdateV2RayConfig())
		query("read-only")
		check(v2ray.UpdateV2RayConfig())
		query("read-only-reload")
		stop()
		readOnly(false)
		check(v2ray.UpdateV2RayConfig())
		toggle(false, "managed")
		live := v2ray.ProcessManager.Process()
		// Keep the writable lock descriptor on its existing mount. Make
		// just the managed inode read-only, as on a read-only file bind.
		check(syscall.Mount(path, path, "", syscall.MS_BIND, ""))
		bound := true
		defer func() {
			if bound {
				_ = syscall.Unmount(path, syscall.MNT_DETACH)
			}
		}()
		check(syscall.Mount("", path, "", syscall.MS_BIND|syscall.MS_REMOUNT|syscall.MS_RDONLY, ""))
		_, err = PatchSetting([]byte(`{"preserveResolvConf":true}`))
		if !errors.Is(err, v2ray.ErrResolverRecovery) || GetSetting().PreserveResolvConf || v2ray.SystemResolverStatus() != "recoveryFailed" || v2ray.ProcessManager.Process() != live {
			t.Fatalf("read-only release: %v %s", err, v2ray.SystemResolverStatus())
		}
		if _, err = os.Stat(path + ".v2raya.json"); err != nil {
			t.Fatal("lost retry snapshot", err)
		}
		query("release-failed")
		check(syscall.Unmount(path, 0))
		bound = false
		toggle(true, "released")
		stop()

		// With a conflict, do not claim to own 127.2.0.17 or redirect
		// system resolution to a different process.
		blocker, err := net.Listen("tcp4", "127.2.0.17:53")
		check(err)
		defer blocker.Close()
		time.Sleep(3100 * time.Millisecond) // port-availability cache
		s = GetSetting()
		s.DnsListenAddr = "127.0.0.1:52353"
		check(UpdateSetting(s))
		check(v2ray.UpdateV2RayConfig())
		toggle(false, "listenerUnavailable")
		query("port-taken")
		toggle(true, "idle")
		stop()
	}
	if os.Getenv("V2RAYA_TEST_DNS_PEER") != "" {
		checkResolverRulesRemoved(t)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != replacement {
		t.Fatal("external update lost")
	}
}

// In the peer fixture, a direct DNS request gets .92 from the host interface.
// Only a request intercepted by the real proxy can get .91. This distinguishes
// bypass from both interception and a dropped or timed-out query.
func testResolverNetworkScope(t *testing.T, peer string) {
	t.Helper()
	if nft := iptables.IsNft(); nft != (os.Getenv("V2RAYA_NFTABLES_SUPPORT") == "on") {
		t.Fatalf("unexpected firewall backend nft=%t", nft)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const v4, v6 = "198.51.100.1", "2001:db8:806::1"
	handler := dns.HandlerFunc(func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg).SetReply(req)
		for _, q := range req.Question {
			m.Answer = append(m.Answer, &dns.A{Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 1}, A: net.IPv4(192, 0, 2, 92)})
		}
		_ = w.WriteMsg(m)
	})
	for _, ip := range []string{v4, v6} {
		for _, network := range []string{"udp", "tcp"} {
			ready := make(chan struct{})
			srv := &dns.Server{Net: network, Handler: handler, NotifyStartedFunc: func() { close(ready) }}
			var err error
			if network == "tcp" {
				srv.Listener, err = net.Listen(network, net.JoinHostPort(ip, "53"))
			} else {
				srv.PacketConn, err = net.ListenPacket(network, net.JoinHostPort(ip, "53"))
			}
			check(err)
			go srv.ActivateAndServe()
			<-ready
			defer srv.Shutdown()
		}
	}
	for _, tc := range []struct {
		label, listen, exclude, forward string
		share                           bool
	}{
		{"private", "0.0.0.0:52353", "", "", false},
		{"loopback", "127.0.0.1:52353", "", "", true},
		{"shared", "0.0.0.0:52353", "", v4, true},
		{"excluded", "0.0.0.0:52353", "lan806", "", true},
		{"ipv6", "[::]:52353", "", v6, true},
	} {
		s := GetSetting()
		s.PortSharing = tc.share
		s.DnsListenAddr = tc.listen
		s.TproxyExcludedInterfaces = tc.exclude
		check(UpdateSetting(s))
		for _, ip := range []string{v4, v6} {
			for _, network := range []string{"udp", "tcp"} {
				name := "peer-" + tc.label + "-" + network + ".example.com."
				target := "192.0.2.92"
				if ip == tc.forward {
					target = "192.0.2.91"
				}
				proto := "+notcp"
				if network == "tcp" {
					proto = "+tcp"
				}
				out, err := exec.Command("nsenter", "-t", peer, "-n", "dig", "+time=2", "+tries=1", "+short", proto, "@"+ip, name, "A").CombinedOutput()
				if err != nil || strings.TrimSpace(string(out)) != target {
					t.Fatalf("peer %s %s %s: got %s (%v), want %s", tc.label, ip, network, out, err, target)
				}
				if ip != tc.forward {
					continue
				}
				for _, mark := range []int{0, 0x80} {
					dialer := &net.Dialer{Timeout: 2 * time.Second, Control: func(_, _ string, raw syscall.RawConn) error {
						var sockErr error
						if err := raw.Control(func(fd uintptr) { sockErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, mark) }); err != nil {
							return err
						}
						return sockErr
					}}
					expected := "192.0.2.91"
					if mark != 0 {
						expected = "192.0.2.92"
					}
					answer, _, err := (&dns.Client{Net: network, Dialer: dialer, Timeout: 2 * time.Second}).Exchange(new(dns.Msg).SetQuestion("host-"+name, dns.TypeA), net.JoinHostPort(ip, "53"))
					if err != nil || len(answer.Answer) != 1 || !strings.HasSuffix(answer.Answer[0].String(), expected) {
						t.Fatalf("local %s %s mark=%d got %v (%v), want %s", ip, network, mark, answer, err, expected)
					}
				}
			}
		}
		t.Logf("DNS scope %s nft=%t ok", tc.label, iptables.IsNft())
	}
}

func checkResolverRulesRemoved(t *testing.T) {
	t.Helper()
	for _, args := range [][]string{{"nft", "list", "tables"}, {"iptables", "-t", "nat", "-S"}, {"ip6tables", "-t", "nat", "-S"}} {
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		if err != nil || strings.Contains(strings.ToLower(string(out)), "v2raya_dns") {
			t.Errorf("residual DNS rules (%v): %s %v", args, out, err)
		}
	}
}
