// Run from the core module to reuse the same quic-go version as the proxy.
// Capture one fresh client Initial on loopback without any external traffic.
package main

import (
	"context"
	"crypto/tls"
	"net"
	"os"
	"time"

	quic "github.com/apernet/quic-go"
)

func main() {
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = listener.SetReadDeadline(time.Now().Add(3 * time.Second))
	go func() {
		_, _ = quic.DialAddr(ctx, listener.LocalAddr().String(),
			&tls.Config{ServerName: "web.example.com", NextProtos: []string{"h3"}, CurvePreferences: []tls.CurveID{tls.X25519}},
			&quic.Config{Versions: []quic.Version{quic.Version1}})
	}()
	packet := make([]byte, 2048)
	n, _, err := listener.ReadFrom(packet)
	if err != nil {
		panic(err)
	}
	if n < 1200 || packet[0]&0xf0 != 0xc0 {
		panic("missing QUIC v1 Initial")
	}
	if _, err := os.Stdout.Write(packet[:n]); err != nil {
		panic(err)
	}
}
