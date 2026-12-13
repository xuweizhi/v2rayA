package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

// The browser cannot redirect the test to an arbitrary UDP service.
const UDPTestResolver = "1.1.1.1:53"
const UDPTestDomain = "example.com"
const udpProbeTimeout = 5 * time.Second

type UDPResult struct {
	Which     configure.Which `json:"which"`
	State     string          `json:"state"`
	LatencyMS int64           `json:"latencyMs"`
}
type UDPReport struct {
	Target  string      `json:"target"`
	Domain  string      `json:"domain"`
	Items   []UDPResult `json:"items"`
	Skipped int         `json:"skipped"`
}

func TestUDPLatency(parent context.Context, which []*configure.Which, revision string) (UDPReport, error) {
	return testUDPBatch(parent, which, revision, netip.MustParseAddrPort(UDPTestResolver), udpProbeTimeout)
}
func testUDPBatch(parent context.Context, which []*configure.Which, revision string, target netip.AddrPort, timeout time.Duration) (report UDPReport, err error) {
	if len(which) == 0 || len(which) > 32 {
		return report, errors.New("select 1 to 32 nodes per UDP request")
	}
	parent, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	ctx, finish, err := beginProbeRun(parent)
	if err != nil {
		return report, err
	}
	defer finish()
	targets, setting, skipped, err := snapshotDiagnostics(ctx, which, revision)
	if err != nil {
		return report, err
	}
	report = UDPReport{Target: target.String(), Domain: UDPTestDomain, Items: make([]UDPResult, len(targets)), Skipped: skipped}
	err = runProbeTargets(ctx, targets, setting, 32, true, func(measureCtx context.Context, node v2ray.ProbeNode) {
		result := &report.Items[node.Index]
		result.Which = targets[node.Index].which
		if node.Error != "" {
			result.State = "failed"
			if node.Error == v2ray.ErrUnsupportedUDP.Error() {
				result.State = "unsupported"
			}
			return
		}
		ctx, cancel := context.WithTimeout(measureCtx, timeout)
		defer cancel()
		elapsed, err := probeSOCKSUDP(ctx, node.Port, target)
		var netErr net.Error
		switch {
		case ctx.Err() == context.Canceled:
			result.State = "cancelled"
		case errors.Is(err, errInvalidDatagram):
			result.State = "invalid"
		case errors.Is(err, v2ray.ErrUnsupportedUDP):
			result.State = "unsupported"
		case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout():
			result.State = "timeout"
		case err != nil:
			result.State = "failed"
		default:
			result.State = "passed"
			result.LatencyMS = elapsed.Milliseconds()
		}
	})
	return report, err
}

var errInvalidDatagram = errors.New("invalid SOCKS5 UDP response")

// The bundled core uses a loopback IPv4 SOCKS listener. UDP ASSOCIATE can
// return a different ephemeral relay port. Only talk to that local relay.
func associateUDP(control net.Conn) (netip.AddrPort, error) {
	var relay netip.AddrPort
	if _, err := control.Write([]byte{5, 1, 0}); err != nil {
		return relay, err
	}
	var method [2]byte
	if _, err := io.ReadFull(control, method[:]); err != nil {
		return relay, err
	}
	if method != [2]byte{5, 0} {
		return relay, errInvalidDatagram
	}
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return relay, err
	}
	var reply [10]byte
	if _, err := io.ReadFull(control, reply[:4]); err != nil {
		return relay, err
	}
	if reply[0] != 5 || reply[2] != 0 {
		return relay, errInvalidDatagram
	}
	if reply[1] == 7 {
		return relay, v2ray.ErrUnsupportedUDP
	}
	if reply[1] != 0 || reply[3] != 1 {
		return relay, errInvalidDatagram
	}
	if _, err := io.ReadFull(control, reply[4:]); err != nil {
		return relay, err
	}
	ip := netip.AddrFrom4([4]byte(reply[4:8]))
	port := binary.BigEndian.Uint16(reply[8:])
	if ip.IsUnspecified() {
		ip = netip.MustParseAddr("127.0.0.1")
	}
	if !ip.IsLoopback() || port == 0 {
		return relay, errInvalidDatagram
	}
	return netip.AddrPortFrom(ip, port), nil
}

// A single literal IPv4 destination is used for both the send and the
// response check. No local resolution or TCP DNS fallback is permitted.
func probeSOCKSUDP(ctx context.Context, port string, target netip.AddrPort) (time.Duration, error) {
	if !target.Addr().Is4() || target.Port() == 0 {
		return 0, errInvalidDatagram
	}
	control, err := (&net.Dialer{}).DialContext(ctx, "tcp4", "127.0.0.1:"+port)
	if err != nil {
		return 0, err
	}
	defer control.Close()
	defer context.AfterFunc(ctx, func() { _ = control.Close() })()
	deadline, _ := ctx.Deadline()
	if err = control.SetDeadline(deadline); err != nil {
		return 0, err
	}
	relay, err := associateUDP(control)
	if err != nil {
		return 0, err
	}
	socket, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(relay))
	if err != nil {
		return 0, err
	}
	defer socket.Close()
	defer context.AfterFunc(ctx, func() { _ = socket.Close() })()
	if err = socket.SetDeadline(deadline); err != nil {
		return 0, err
	}
	query := buildDNSQuery(UDPTestDomain, 0x0100)
	header := append([]byte{0, 0, 0, 1}, target.Addr().AsSlice()...)
	header = binary.BigEndian.AppendUint16(header, target.Port())
	start := time.Now()
	if _, err = socket.Write(append(header, query...)); err != nil {
		return 0, err
	}
	buf := make([]byte, 65535)
	n, err := socket.Read(buf)
	if err != nil {
		return 0, err
	}
	elapsed := time.Since(start)
	if n <= len(header) || !bytes.Equal(buf[:len(header)], header) || validateDNSProbe(query, buf[len(header):n]) != nil {
		return 0, errInvalidDatagram
	}
	return elapsed, ctx.Err()
}
