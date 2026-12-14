package dns

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func policyResolver(t *testing.T, answer string) string {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	handler := dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		a := new(dns.Msg).SetReply(r)
		a.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 120}, A: net.ParseIP(answer)}}
		_ = w.WriteMsg(a)
	})
	ready := make(chan struct{})
	srv := &dns.Server{PacketConn: conn, Net: "udp", Handler: handler, NotifyStartedFunc: func() { close(ready) }}
	go srv.ActivateAndServe()
	<-ready
	t.Cleanup(func() { _ = srv.Shutdown() })
	return conn.LocalAddr().String()
}

func policyAnswerIP(t *testing.T, r *DnsResponse) string {
	t.Helper()
	if r == nil || len(r.Answer) != 1 {
		t.Fatalf("expected exactly one A record, got %+v", r)
	}
	a, ok := r.Answer[0].(*dns.A)
	if !ok {
		t.Fatalf("unexpected response: %v", r.Answer)
	}
	ip := a.A.String()
	expect := map[string]string{"primary": "192.0.2.1", "secondary": "198.51.100.1"}
	if ip != expect[r.UpstreamID] {
		t.Fatalf("unexpected answer %s from %s", ip, r.UpstreamID)
	}
	return ip
}

func TestCacheRechecksResponsePolicyForEveryClient(t *testing.T) {
	cfg := DefaultDnsModuleConfig()
	cfg.Upstreams = []UpstreamConfig{
		{ID: "primary", Addr: policyResolver(t, "192.0.2.1")}, {ID: "secondary", Addr: policyResolver(t, "198.51.100.1")}}
	cfg.DefaultUpstream = "secondary"
	cfg.Rules = []RuleConfig{
		{ID: "special", ClientIP: []string{"192.168.0.12"}, Domain: []string{"local.test"}, IP: []string{"198.51.100.0/24"}, Upstream: "primary"},
		{ID: "reject", ClientIP: []string{"192.168.0.13"}, IP: []string{"192.0.2.0/24"}, Action: "reject"},
		{ID: "general", Domain: []string{"local.test"}, Upstream: "primary"}}
	m := NewDnsModule(cfg)
	if err := m.prepare(); err != nil {
		t.Fatal(err)
	}
	defer m.cancel()
	lookup := func(ip string) *DnsResponse {
		t.Helper()
		r, err := m.handler.HandleQueryWithTimeout(&DnsQuery{Name: "local.test", QType: TypeA, ClientIP: net.ParseIP(ip)}, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		policyAnswerIP(t, r)
		if !r.Query.ClientIP.Equal(net.ParseIP(ip)) {
			t.Fatal("cache returned another client's query")
		}
		return r
	}
	special := "192.168.0.12"
	normal := "192.168.0.11"
	if r := lookup(special); r.UpstreamID != "secondary" {
		t.Fatal("cold path failed")
	}
	m.cache.Clear()
	if r := lookup(normal); r.UpstreamID != "primary" {
		t.Fatal("cold path failed")
	}
	blocked, err := m.handler.HandleQueryWithTimeout(&DnsQuery{Name: "local.test", QType: TypeA, ClientIP: net.ParseIP("192.168.0.13")}, time.Second)
	if err != nil || blocked.Rcode != dns.RcodeRefused {
		t.Fatalf("cache hit bypassed response rejection: %+v, %v", blocked, err)
	}
	if r := lookup(special); r.UpstreamID != "secondary" {
		t.Errorf("cache hit changed the effective DNS rule")
	}
	m.cache.Clear()
	if r := lookup(special); r.UpstreamID != "secondary" {
		t.Fatal("cold path failed")
	}
	if r := lookup(normal); r.UpstreamID != "primary" {
		t.Errorf("cached fallback also affected general rule")
	}
}

func TestPrefetchPreservesExpectedIPFallback(t *testing.T) {
	cfg := DefaultDnsModuleConfig()
	cfg.Cache.Prefetch = true
	cfg.Cache.PrefetchThreshold = 30
	cfg.Upstreams = []UpstreamConfig{{ID: "primary", Addr: policyResolver(t, "192.0.2.1")}, {ID: "secondary", Addr: policyResolver(t, "198.51.100.1")}}
	cfg.DefaultUpstream = "secondary"
	cfg.Rules = []RuleConfig{{ID: "special", Domain: []string{"local.test"}, IP: []string{"198.51.100.0/24"}, Upstream: "primary"}}
	m := NewDnsModule(cfg)
	if err := m.prepare(); err != nil {
		t.Fatal(err)
	}
	defer m.cancel()
	q := &DnsQuery{Name: "local.test", QType: TypeA}
	first, err := m.handler.HandleQueryWithTimeout(q, time.Second)
	if err != nil || first.UpstreamID != "secondary" {
		t.Fatal("cold path failed", err)
	}
	for _, e := range m.cache.entries {
		e.Value.(*CacheEntry).ExpiresAt = time.Now().Add(15 * time.Second)
	}
	if hit, err := m.handler.HandleQueryWithTimeout(q, time.Second); err != nil || !hit.Cached || hit.UpstreamID != "secondary" {
		t.Fatal("no cached answer", err)
	}
	m.wg.Wait()
	if m.cache.Stats().PrefetchCnt == 0 {
		t.Fatal("prefetch did not start")
	}
	next, err := m.handler.HandleQueryWithTimeout(q, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("A record before and after prefetch: %s -> %s", policyAnswerIP(t, first), policyAnswerIP(t, next))
	if next.UpstreamID != first.UpstreamID {
		t.Errorf("same DNS query changed from %s to %s immediately after prefetch", first.UpstreamID, next.UpstreamID)
	}
}

func TestCacheSeparatesResolverTransports(t *testing.T) {
	q := &DnsQuery{Name: "local.test", QType: TypeA}
	a := &UpstreamInstance{ID: "udp", Addr: "127.0.0.1:30553", Protocol: "udp"}
	b := &UpstreamInstance{ID: a.ID, Addr: a.Addr, Protocol: "tcp"}
	if buildCacheKey(q, a) == buildCacheKey(q, b) {
		t.Error("two different transports share the same DNS cache key")
	}
}

func TestExpiredLookupUpdatesCacheSize(t *testing.T) {
	cache := NewDnsCache(newTestCacheConfig())
	key := newTestCacheKey("local.test", TypeA)
	cache.Set(key, newTestDNSResponse("local.test", TypeA, dns.RcodeSuccess, 60), 60)
	cache.entries[key].Value.(*CacheEntry).ExpiresAt = time.Now().Add(-time.Second)
	if _, ok := cache.Get(key); ok {
		t.Fatal("expected expired entry")
	}
	if n := cache.Stats().Size; n != cache.Len() {
		t.Errorf("stats still show %d, actual count is %d", n, cache.Len())
	}
}

func BenchmarkIndexedDomainMiss(b *testing.B) {
	for _, n := range []int{1000, 10000, 50000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			suffixes := make([]string, n)
			for i := range suffixes {
				suffixes[i] = fmt.Sprintf("domain-%d.example.org", i)
			}
			router, err := NewRouter([]*DnsRule{{DomainSuffix: suffixes, Upstream: "local"}}, nil, "other")
			if err != nil {
				b.Fatal(err)
			}
			q := &DnsQuery{Name: "no-match.example.net", QType: TypeA}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				router.Route(q)
			}
		})
	}
}

// Build an unindexed reference using the same pattern syntax.
func appendDomainPattern(out *[]RuleMatcher, pattern string, suffix, skipInvalid bool) error {
	group := domainIndex{other: *out}
	err := group.appendPattern(pattern, suffix, skipInvalid)
	*out = group.other
	return err
}

func TestDomainIndexAgreesWithLinearScan(t *testing.T) {
	var suffixes = []string{".strict.example", ".only.example", "suffix.example", "another.example", "."}
	for i := 0; i < 500; i++ {
		suffixes = append(suffixes, fmt.Sprintf("n-%d.unit.test", i))
	}
	patterns := []string{"exact.example", "full:strict.example", "keyword:foo", "regexp:^b[a-z]+[.]sample$", "domain:alpha.test"}
	r := &DnsRule{Domain: patterns, DomainSuffix: suffixes}
	compiled, err := BuildMatchers(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	var reference []RuleMatcher
	for _, pattern := range patterns {
		if err = appendDomainPattern(&reference, pattern, false, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, pattern := range suffixes {
		if err = appendDomainPattern(&reference, pattern, true, false); err != nil {
			t.Fatal(err)
		}
	}
	linear := &OrMatcher{Matchers: reference}
	examples := []string{".", "EXACT.example", "sub.exact.example", "a.foo", "bar.sample", "strict.example", "z.strict.example", "no-match.test", "alpha.test", "x.alpha.test", "a.strict.EXAMPLE.", "n-2.unit.test.demo"}
	for _, n := range suffixes {
		examples = append(examples, n, "www."+n+".", "www"+n, strings.ToUpper(n))
	}
	for _, n := range examples {
		q := &DnsQuery{Name: n, QType: TypeA}
		if MatchAll(compiled, q) != linear.Match(q) {
			t.Fatalf("different result for %q", n)
		}
	}
	t.Logf("%d names agree with linear reference", len(examples))
}

func TestDomainIndexExpandsLargeGeoSite(t *testing.T) {
	suffixes := make([]string, domainIndexThreshold)
	for i := range suffixes {
		suffixes[i] = fmt.Sprintf("n%d.site", i)
	}
	resolve := func(tag string) ([]string, []string) {
		if tag != "demo" {
			t.Fatalf("tag %q", tag)
		}
		return []string{"full:one.local", "keyword:hello", "domain:.only.test"}, suffixes
	}
	rule := &DnsRule{Domain: []string{"first.local", "geosite:demo"}, QueryType: []QueryType{TypeAAAA}}
	group, err := BuildMatchers(rule, resolve)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := group[0].(*domainIndex); !ok {
		t.Fatal("expanded GeoSite group was not indexed")
	}
	for name, matches := range map[string]bool{
		"www.n1.site.": true, "n1.site": true, "badn1.site": false,
		"one.local": true, "two.one.local": false, "www.hello.test": true,
		"first.local": true, "only.test": false, "www.only.test": true,
	} {
		if MatchAll(group, &DnsQuery{Name: name, QType: TypeAAAA}) != matches || MatchAll(group, &DnsQuery{Name: name, QType: TypeA}) {
			t.Errorf("incorrect result for %q", name)
		}
	}
}
