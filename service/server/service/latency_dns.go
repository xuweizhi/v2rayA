package service

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/v2rayA/v2rayA/common/resolv"
	"github.com/v2rayA/v2rayA/db/configure"
	"golang.org/x/net/dns/dnsmessage"
)

func latencyResolver(ctx context.Context, host string, servers []string, dialer *net.Dialer) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if len(servers) > 0 {
		return lookupProbeEndpoint(ctx, host, servers, dialer.DialContext)
	}
	if dialer.Resolver != nil {
		return dialer.Resolver.LookupHost(ctx, host)
	}
	return resolv.LookupHostContext(ctx, host)
}

// Only inject records for this exact endpoint or a CNAME reachable from it.
func lookupProbeEndpoint(ctx context.Context, host string, servers []string, dial dnsProbeDial) ([]string, error) {
	normalized, err := configure.NormalizeNodeDNS(servers)
	if err != nil {
		return nil, err
	}
	host = strings.TrimSuffix(host, ".")
	for _, server := range normalized {
		u, _ := url.Parse(server)
		attempt, cancel := context.WithTimeout(ctx, 2*time.Second)
		var ips []string
		for _, qtype := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
			query := buildDNSQuery(host, 0x0100)
			binary.BigEndian.PutUint16(query[len(query)-4:], uint16(qtype))
			body, err := exchangeDNSQuery(attempt, u, query, false, dial, &tls.Config{MinVersion: tls.VersionTLS12})
			if err != nil {
				continue
			}
			var msg dnsmessage.Message
			if msg.Unpack(body) != nil || msg.ID != binary.BigEndian.Uint16(query) || !msg.Response || msg.Truncated || msg.RCode != dnsmessage.RCodeSuccess || len(msg.Questions) != 1 {
				continue
			}
			question := msg.Questions[0]
			if question.Type != qtype || question.Class != dnsmessage.ClassINET || !strings.EqualFold(question.Name.String(), host+".") {
				continue
			}
			aliases := map[string]string{}
			for _, rr := range msg.Answers {
				if cname, ok := rr.Body.(*dnsmessage.CNAMEResource); ok && rr.Header.Class == dnsmessage.ClassINET {
					aliases[strings.ToLower(rr.Header.Name.String())] = strings.ToLower(cname.CNAME.String())
				}
			}
			name := strings.ToLower(host + ".")
			for i := 0; i < len(aliases); i++ {
				next, ok := aliases[name]
				if !ok {
					break
				}
				name = next
			}
			for _, rr := range msg.Answers {
				if rr.Header.Class != dnsmessage.ClassINET || rr.Header.Type != qtype || !strings.EqualFold(rr.Header.Name.String(), name) {
					continue
				}
				switch r := rr.Body.(type) {
				case *dnsmessage.AResource:
					ips = append(ips, net.IP(r.A[:]).String())
				case *dnsmessage.AAAAResource:
					ips = append(ips, net.IP(r.AAAA[:]).String())
				}
			}
		}
		cancel()
		if len(ips) > 0 {
			return ips, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, &net.DNSError{Name: host, Err: "subscription resolvers returned no address"}
}
