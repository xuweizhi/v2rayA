package service

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

// Receive the real SOCKS5 UDP datagram and decode the destination header.
// No payload is forwarded outside the disposable network.
func udpTestExit(t *testing.T, tag string, initial []byte, seen chan<- string) string {
	t.Helper()
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcp.Close() })
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udp.Close() })
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				var buf [4]byte
				if _, err := io.ReadFull(c, buf[:3]); err != nil || buf[0] != 5 || buf[2] != 0 {
					return
				}
				if _, err := c.Write([]byte{5, 0}); err != nil {
					return
				}
				if _, err := io.ReadFull(c, buf[:]); err != nil || buf[1] != 3 {
					return
				}
				length := 4
				switch buf[3] {
				case 3:
					if _, err := io.ReadFull(c, buf[:1]); err != nil {
						return
					}
					length = int(buf[0])
				case 4:
					length = 16
				}
				if _, err := io.CopyN(io.Discard, c, int64(length+2)); err != nil {
					return
				}
				reply := binary.BigEndian.AppendUint16([]byte{5, 0, 0, 1, 127, 0, 0, 1}, uint16(udp.LocalAddr().(*net.UDPAddr).Port))
				if _, err := c.Write(reply); err != nil {
					return
				}
				_, _ = io.Copy(io.Discard, c)
			}()
		}
	}()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, _, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 10 || !bytes.Equal(buf[:3], []byte{0, 0, 0}) {
				continue
			}
			offset := 8
			var target string
			switch buf[3] {
			case 1:
				target = net.IP(buf[4:8]).String()
			case 3:
				offset = 5 + int(buf[4])
				if n < offset+2 {
					continue
				}
				target = string(buf[5:offset])
			default:
				continue
			}
			if !bytes.Equal(initial, buf[offset+2:n]) {
				continue
			}
			select {
			case seen <- fmt.Sprintf("%s %s:%d", tag, target, binary.BigEndian.Uint16(buf[offset:])):
			default:
			}
		}
	}()
	return "socks5://" + tcp.Addr().String() + "#" + tag
}

// Generate V2RAYA_TEST_QUIC_INITIAL with testdata/quic_initial.go in the
// core module. Only TProxy captures non-DNS UDP in the Linux firewall.
func TestTransparentQUICWithCore(t *testing.T) {
	bin, packet := os.Getenv("V2RAYA_NETNS_TEST_CORE"), os.Getenv("V2RAYA_TEST_QUIC_INITIAL")
	if bin == "" || packet == "" || os.Getenv("V2RAYA_TEST_REDIRECT") != "1" || os.Getenv("V2RAYA_NETNS_TEST_MODE") != "tproxy" {
		t.Skip("requires an isolated TProxy UDP route and QUIC v1 fixture")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite, env.V2rayBin = false, bin
	env.V2rayConfigDirectory = t.TempDir()
	env.V2rayAssetsDirectory = os.Getenv("XRAY_LOCATION_ASSET")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	initial, err := os.ReadFile(packet)
	must(err)
	if len(initial) < 1200 || initial[0]&0xf0 != 0xc0 {
		t.Fatal("expected QUIC Initial")
	}
	seen := make(chan string, 8)
	for i, tag := range []string{"proxy", "by-domain"} {
		node, err := serverObj.NewFromLink("socks5", udpTestExit(t, tag, initial, seen))
		must(err)
		must(configure.AppendServers([]*configure.ServerRaw{{ServerObj: node}}))
		if i > 0 {
			must(configure.AddOutbound(tag))
		}
		must(configure.AddConnect(configure.Which{TYPE: configure.ServerType, ID: i + 1, Outbound: tag}))
	}
	must(configure.SetPorts(&configure.Ports{Socks5: 20170}))
	route := "default: proxy"
	must(configure.SetRoutingA(&route))
	must(configure.SetDnsRules([]configure.DnsRule{{Server: "127.0.0.1", Outbound: "direct"}}))
	s := configure.NewSetting()
	s.Transparent, s.TransparentType = configure.TransparentProxy, configure.TransparentTproxy
	s.RulePortMode = configure.RoutingAMode
	s.PortSharing = false
	s.RoutingRules = []configure.RoutingRuleItem{
		{Domain: []string{"full:web.example.com"}, InboundTag: []string{"transparent"}, Outbound: "by-domain"},
		{InboundTag: []string{"transparent"}, Outbound: "proxy"},
	}
	for _, tc := range []struct {
		name           string
		protocols      configure.InboundSniffing
		mode           configure.TransparentRouteMode
		excluded, want string
	}{
		{"disabled", configure.InboundSniffingDisable, configure.TransparentRouteOverride, "", "proxy 192.0.2.150:18080"},
		{"tcp-only", configure.InboundSniffingHttpTLS, configure.TransparentRouteOverride, "", "proxy 192.0.2.150:18080"},
		{"route-only", configure.InboundSniffingHttpTlsQuic, configure.TransparentRouteOnly, "", "by-domain 192.0.2.150:18080"},
		{"override", configure.InboundSniffingHttpTlsQuic, configure.TransparentRouteOverride, "", "by-domain web.example.com:18080"},
		{"excluded", configure.InboundSniffingHttpTlsQuic, configure.TransparentRouteOverride, "web.example.com", "proxy 192.0.2.150:18080"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.InboundSniffing, s.TransparentRouteOnly = tc.protocols, tc.mode
			if err := configure.SetDomainsExcluded(tc.excluded); err != nil {
				t.Fatal(err)
			}
			if err := configure.SetSetting(s); err != nil {
				t.Fatal(err)
			}
			startSniffCore(t, bin)
			c, err := net.DialTimeout("udp4", "192.0.2.150:18080", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if _, err = c.Write(initial); err != nil {
				t.Fatal(err)
			}
			select {
			case result := <-seen:
				t.Logf("UDP: %s", result)
				if result != tc.want {
					t.Fatalf("want %s, got %s", tc.want, result)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("missing UDP Initial")
			}
		})
	}
}
