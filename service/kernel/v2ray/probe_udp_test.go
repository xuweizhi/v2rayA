package v2ray

import (
	"errors"
	"net"
	"strconv"
	"testing"
)

func TestReserveProbePort(t *testing.T) {
	// Simulate another service already holding the first UDP port.
	var first string
	port, sockets, err := reserveProbePort(true, func(network, address string) (net.PacketConn, error) {
		if first == "" {
			first = address
			return nil, errors.New("UDP port in use")
		}
		return net.ListenPacket(network, address)
	})
	if err != nil || len(sockets) != 2 {
		t.Fatalf("pair: %v", err)
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if address != first {
		listener, err := net.Listen("tcp4", first)
		if err != nil {
			t.Fatalf("stale TCP reservation: %v", err)
		}
		listener.Close()
	}
	if listener, err := net.Listen("tcp4", address); err == nil {
		listener.Close()
		t.Error("missing TCP reservation")
	}
	if socket, err := net.ListenPacket("udp4", address); err == nil {
		socket.Close()
		t.Error("missing UDP reservation")
	}
	for _, s := range sockets {
		s.Close()
	}
	stream, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	stream.Close()
	packet, err := net.ListenPacket("udp4", address)
	if err != nil {
		t.Fatal(err)
	}
	packet.Close()

	_, onlyTCP, err := reserveProbePort(false, nil)
	if err != nil || len(onlyTCP) != 1 {
		t.Fatalf("HTTP pair: %v", err)
	}
	onlyTCP[0].Close()
}
