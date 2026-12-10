package resolv

import (
	"context"
	"math/rand"
	"net"
	"strings"
	"time"
)

var defaultResolver *net.Resolver
var systemResolver *net.Resolver

var dnsServers = []struct {
	addr    string
	network string
}{
	{"119.29.29.29:53", "udp"}, //dnspod
	{"119.29.29.29:53", "tcp"},
	{"223.6.6.6:53", "tcp"}, //alidns
	{"223.6.6.6:53", "udp"},
	{"180.76.76.76:53", "udp"},   //baidudns
	{"208.67.222.222:53", "tcp"}, //opendns
	{"208.67.222.222:53", "udp"},
}

func init() {
	dialer := net.Dialer{Timeout: 1000 * time.Millisecond}
	fallbackDialer := net.Dialer{
		Timeout: 1000 * time.Millisecond,
		Control: fallbackSocketControl,
	}
	defaultResolver = &net.Resolver{
		PreferGo:     true,
		StrictErrors: false,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			server := dnsServers[rand.Intn(len(dnsServers))]
			address = server.addr
			network = server.network
			return fallbackDialer.DialContext(ctx, network, address)
		},
	}
	systemResolver = &net.Resolver{
		PreferGo:     true,
		StrictErrors: false,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, address)
		},
	}
}

func isLocalhostName(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

func isPoisonedAnswer(host string, addrs []string) bool {
	if isLocalhostName(host) {
		return false
	}
	for _, addr := range addrs {
		if ip := net.ParseIP(addr); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
			return true
		}
	}
	return false
}

func LookupHost(host string) (addrs []string, err error) {
	return LookupHostContext(context.Background(), host)
}

func LookupHostContext(parent context.Context, host string) (addrs []string, err error) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	addrs, err = systemResolver.LookupHost(ctx, host)
	lookupAgain := len(addrs) == 0 || err != nil || isPoisonedAnswer(host, addrs)
	if lookupAgain {
		ctx, cancel := context.WithTimeout(parent, 3*time.Second)
		defer cancel()
		return defaultResolver.LookupHost(ctx, host)
	}
	return addrs, err
}
