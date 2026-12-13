package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"golang.org/x/net/dns/dnsmessage"
)

func TestDNSAnswerOwnership(t *testing.T) {
	query := buildDNSQuery(UDPTestDomain, 0x0100)
	var answer dnsmessage.Message
	if err := answer.Unpack(probeAnswer(t, query)); err != nil {
		t.Fatal(err)
	}
	alias := dnsmessage.MustNewName("other.example.")
	answer.Answers[0].Header.Name = alias
	raw, err := answer.Pack()
	if err != nil || validateDNSProbe(query, raw) == nil {
		t.Fatal("unrelated A answer accepted")
	}
	answer.Answers = append(answer.Answers, dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{Name: answer.Questions[0].Name, Type: dnsmessage.TypeCNAME, Class: dnsmessage.ClassINET},
		Body:   &dnsmessage.CNAMEResource{CNAME: alias},
	})
	raw, err = answer.Pack()
	if err != nil || validateDNSProbe(query, raw) != nil {
		t.Error("valid alias rejected")
	}
	answer.Truncated = true
	raw, err = answer.Pack()
	if err != nil || validateDNSProbe(query, raw) == nil {
		t.Fatal("truncated DNS accepted")
	}
	if dnsTransport("udp://127.0.0.1", true) != "TCP" || dnsTransport("udp://127.0.0.1", false) != "UDP" {
		t.Fatal("wrong DNS transport")
	}
}

var udpFixtureTarget = netip.MustParseAddrPort("192.0.2.53:53")

// A fake upstream SOCKS5 proxy records what actually reached the selected node.
// Its destination is unroutable. Only this fixture can return a valid answer.
func udpFixture(t *testing.T, mode string, observed chan<- struct{}) int {
	t.Helper()
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		tcp.Close()
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { tcp.Close(); udp.Close(); <-done })
	go func() {
		defer close(done)
		conn, err := tcp.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(6 * time.Second))
		buf := make([]byte, 1500)
		if _, err = io.ReadFull(conn, buf[:2]); err != nil || buf[0] != 5 {
			return
		}
		if _, err = io.ReadFull(conn, buf[:int(buf[1])]); err != nil {
			return
		}
		if _, err = conn.Write([]byte{5, 0}); err != nil {
			return
		}
		if _, err = io.ReadFull(conn, buf[:10]); err != nil || buf[1] != 3 {
			return
		}
		relay := binary.BigEndian.AppendUint16([]byte{5, 0, 0, 1, 127, 0, 0, 1}, uint16(udp.LocalAddr().(*net.UDPAddr).Port))
		if _, err = conn.Write(relay); err != nil {
			return
		}
		n, addr, err := udp.ReadFrom(buf)
		if err != nil {
			return
		}
		if n < 11 || !bytes.Equal(buf[:10], []byte{0, 0, 0, 1, 192, 0, 2, 53, 0, 53}) {
			t.Error("unexpected destination")
			return
		}
		var msg dnsmessage.Message
		if msg.Unpack(buf[10:n]) != nil || len(msg.Questions) != 1 || msg.Questions[0].Name.String() != UDPTestDomain+"." {
			t.Error("unexpected query")
			return
		}
		close(observed)
		if mode != "drop" {
			body := probeAnswer(t, buf[10:n])
			if mode == "wrongID" {
				body[0] ^= 1
			}
			if mode == "wrongTarget" {
				buf[7]++
			}
			if _, err = udp.WriteTo(append(buf[:10], body...), addr); err != nil {
				t.Error(err)
			}
		}
		// Keep the TCP association alive until the client is done.
		io.Copy(io.Discard, conn)
	}()
	return tcp.Addr().(*net.TCPAddr).Port
}

func TestUDPResponseChecks(t *testing.T) {
	if _, err := TestUDPLatency(context.Background(), make([]*configure.Which, 33), ""); err == nil {
		t.Fatal("accepted unbounded request")
	}
	for _, mode := range []string{"valid", "wrongID", "wrongTarget"} {
		t.Run(mode, func(t *testing.T) {
			seen := make(chan struct{})
			port := udpFixture(t, mode, seen)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, err := probeSOCKSUDP(ctx, strconv.Itoa(port), udpFixtureTarget)
			if mode == "valid" && err != nil || mode != "valid" && !errors.Is(err, errInvalidDatagram) {
				t.Fatalf("unexpected result %v", err)
			}
		})
	}
}

func TestUDPLatencyWithRealCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_TEST_CORE")
	if bin == "" {
		t.Skip("requires the matching core")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite, env.CoreStartupTimeout, env.V2rayBin, env.V2rayAssetsDirectory = true, 5, bin, t.TempDir()
	if v2ray.ProcessManager.Running() {
		t.Fatal("expected stopped main core")
	}
	for i, tc := range []struct{ mode, want string }{{"valid", "passed"}, {"drop", "timeout"}, {"wrongID", "invalid"}, {"cancel", "cancelled"}, {"valid", "passed"}} {
		t.Run(tc.mode, func(t *testing.T) {
			seen := make(chan struct{})
			mode := tc.mode
			if mode == "cancel" {
				mode = "drop"
			}
			port := udpFixture(t, mode, seen)
			node := &serverObj.SOCKS{Server: "127.0.0.1", Port: port, Protocol: "socks5"}
			httpNode := &serverObj.HTTP{Server: "127.0.0.1", Port: port, Protocol: "http"}
			if err := configure.AppendServers([]*configure.ServerRaw{{ServerObj: node, Latency: "21ms"}, {ServerObj: httpNode}}); err != nil {
				t.Fatal(err)
			}
			which := []*configure.Which{{TYPE: configure.ServerType, ID: 2*i + 1}, {TYPE: configure.ServerType, ID: 2*i + 2}}
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			if tc.mode == "cancel" {
				go func() {
					select {
					case <-seen:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			report, err := testUDPBatch(ctx, which, "", udpFixtureTarget, time.Second)
			select {
			case <-seen:
			default:
				t.Fatalf("did not reach selected node: %+v, %v", report, err)
			}
			if tc.mode == "cancel" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel: %v", err)
				}
			} else if err != nil || len(report.Items) != 2 || report.Items[0].State != tc.want || report.Items[1].State != "unsupported" {
				t.Fatalf("got %+v %v", report, err)
			}
			if configure.GetServers()[i*2].Latency != "21ms" {
				t.Error("UDP overwrote HTTP result")
			}
		})
	}
}

func TestProbePortReleaseWithRealCore(t *testing.T) {
	bin := os.Getenv("V2RAYA_TEST_CORE")
	if bin == "" {
		t.Skip("requires the matching core")
	}
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	env.Lite, env.CoreStartupTimeout, env.V2rayBin, env.V2rayAssetsDirectory = true, 5, bin, t.TempDir()
	seen := make(chan struct{})
	node := &serverObj.SOCKS{Server: "127.0.0.1", Port: udpFixture(t, "valid", seen), Protocol: "socks5"}
	nodes := []v2ray.ProbeNode{{Node: node, UDP: true}}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	err := v2ray.RunProbeBatch(ctx, configure.NewSetting(), nodes, func(ctx context.Context, p v2ray.ProbeNode) {
		if _, err := probeSOCKSUDP(ctx, p.Port, udpFixtureTarget); err != nil {
			t.Error(err)
		}
	})
	if err != nil || nodes[0].Error != "" || nodes[0].Port == "" {
		t.Fatalf("probe %v: %s", err, nodes[0].Error)
	}
	address := "127.0.0.1:" + nodes[0].Port
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	socket, err := net.ListenPacket("udp4", address)
	if err != nil {
		t.Fatal(err)
	}
	socket.Close()
}
