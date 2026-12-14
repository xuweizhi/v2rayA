package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/v2rayA/v2raya-core/dns"
	"github.com/xtls/xray-core/common/cmdarg"
	"github.com/xtls/xray-core/common/geodata"
	"github.com/xtls/xray-core/common/net/cnc"
	"github.com/xtls/xray-core/common/platform"
	"github.com/xtls/xray-core/transport/pipe"
	"google.golang.org/protobuf/proto"
)

func writeTestGeositeDat(t *testing.T, sites []*geodata.GeoSite) string {
	t.Helper()
	var buf bytes.Buffer
	for _, site := range sites {
		body, err := proto.Marshal(site)
		if err != nil {
			t.Fatalf("marshal geosite: %v", err)
		}
		buf.WriteByte(0x0a)
		var lenBuf [binary.MaxVarintLen64]byte
		n := binary.PutUvarint(lenBuf[:], uint64(len(body)))
		buf.Write(lenBuf[:n])
		buf.Write(body)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "geosite.dat")
	if err := os.WriteFile(path, buf.Bytes(), 0644); err != nil {
		t.Fatalf("write geosite.dat: %v", err)
	}
	return dir
}

func TestGeositeAttrFilteringAndAllDomainTypes(t *testing.T) {
	assetDir := writeTestGeositeDat(t, []*geodata.GeoSite{
		{
			Code: "GOOGLE",
			Domain: []*geodata.Domain{
				{
					Type:  geodata.Domain_Domain,
					Value: "google.cn",
					Attribute: []*geodata.Domain_Attribute{
						{Key: "CN", TypedValue: &geodata.Domain_Attribute_BoolValue{BoolValue: true}},
					},
				},
				{
					Type:  geodata.Domain_Full,
					Value: "dl.google.com",
					Attribute: []*geodata.Domain_Attribute{
						{Key: "cn", TypedValue: &geodata.Domain_Attribute_BoolValue{BoolValue: true}},
						{Key: "dl", TypedValue: &geodata.Domain_Attribute_BoolValue{BoolValue: true}},
					},
				},
				{
					Type:  geodata.Domain_Regex,
					Value: `^mtalk[0-9]*\.google\.com$`,
					Attribute: []*geodata.Domain_Attribute{
						{Key: "cn", TypedValue: &geodata.Domain_Attribute_BoolValue{BoolValue: true}},
					},
				},
				{
					Type:  geodata.Domain_Substr,
					Value: "googleapis",
					Attribute: []*geodata.Domain_Attribute{
						{Key: "cn", TypedValue: &geodata.Domain_Attribute_BoolValue{BoolValue: true}},
					},
				},
				{
					Type:  geodata.Domain_Domain,
					Value: "google.com",
				},
			},
		},
	})

	t.Setenv("XRAY_LOCATION_ASSET", assetDir)
	geositePath := filepath.Join(assetDir, "geosite.dat")

	// Case-insensitive tag + @attr filtering.
	cnDomains, err := loadGeositeTag(geositePath, "google@cn")
	if err != nil {
		t.Fatalf("loadGeositeTag google@cn: %v", err)
	}
	if len(cnDomains) != 4 {
		t.Fatalf("google@cn returned %d domains, want 4", len(cnDomains))
	}

	// Multiple @attr AND filtering.
	cnDlDomains, err := loadGeositeTag(geositePath, "GOOGLE@CN@DL")
	if err != nil {
		t.Fatalf("loadGeositeTag GOOGLE@CN@DL: %v", err)
	}
	if len(cnDlDomains) != 1 || cnDlDomains[0].Value != "dl.google.com" {
		t.Fatalf("GOOGLE@CN@DL unexpected result: %+v", cnDlDomains)
	}

	// Negated @!attr filtering.
	nonCnDomains, err := loadGeositeTag(geositePath, "google@!cn")
	if err != nil {
		t.Fatalf("loadGeositeTag google@!cn: %v", err)
	}
	if len(nonCnDomains) != 1 || nonCnDomains[0].Value != "google.com" {
		t.Fatalf("google@!cn unexpected result: %+v", nonCnDomains)
	}

	// Missing tag returns error on BOTH first and cached second lookup.
	if _, err := loadGeositeTag(geositePath, "missing"); err == nil {
		t.Fatal("expected error for missing tag")
	}
	if _, err := loadGeositeTag(geositePath, "missing"); err == nil {
		t.Fatal("expected error for cached missing tag")
	}

	// Integration with dns.BuildMatchers / Router: Regex and Substr must match accurately.
	rule := &dns.DnsRule{ID: "g-cn", Domain: []string{"geosite:google@cn"}, Upstream: "cn"}
	matchers, err := dns.BuildMatchers(rule, geositeResolver)
	if err != nil {
		t.Fatalf("BuildMatchers: %v", err)
	}
	cases := []struct {
		name string
		want bool
	}{
		{"www.google.cn", true},
		{"dl.google.com", true},
		{"sub.dl.google.com", false},   // Full match only
		{"mtalk4.google.com", true},    // Regex match
		{"fonts.googleapis.com", true}, // Substr/keyword match
		{"www.google.com", false},      // Filtered out by @cn
	}
	for _, tc := range cases {
		if got := dns.MatchAll(matchers, &dns.DnsQuery{Name: tc.name, QType: dns.TypeA}); got != tc.want {
			t.Errorf("MatchAll(google@cn, %q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDeadlineConnAbortsStalledXrayCNCConnection(t *testing.T) {
	// 1. SetReadDeadline must interrupt a blocked Read on xray's cnc.Connection.
	r1, w1 := pipe.New()
	r2, w2 := pipe.New()
	defer w1.Close()
	defer r2.Interrupt()
	raw := cnc.NewConnection(cnc.ConnectionInputMulti(w2), cnc.ConnectionOutputMulti(r1))
	conn := newDeadlineConn(context.Background(), raw)
	defer conn.Close()

	if err := conn.SetReadDeadline(time.Now().Add(80 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	start := time.Now()
	buf := make([]byte, 16)
	_, err := conn.Read(buf)
	if err == nil {
		t.Fatal("expected deadline error from stalled cnc.Connection")
	}
	var netErr net.Error
	if !errors.Is(err, os.ErrDeadlineExceeded) && (!errors.As(err, &netErr) || !netErr.Timeout()) {
		t.Errorf("expected timeout/deadline error, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Read did not abort promptly on deadline: took %v", elapsed)
	}

	// 2. Context cancellation must also abort a blocked Read.
	r3, w3 := pipe.New()
	r4, w4 := pipe.New()
	defer w3.Close()
	defer r4.Interrupt()
	ctx, cancel := context.WithCancel(context.Background())
	raw2 := cnc.NewConnection(cnc.ConnectionInputMulti(w4), cnc.ConnectionOutputMulti(r3))
	conn2 := newDeadlineConn(ctx, raw2)
	defer conn2.Close()

	go func() {
		time.Sleep(60 * time.Millisecond)
		cancel()
	}()
	start = time.Now()
	_, err = conn2.Read(buf)
	if err == nil {
		t.Fatal("expected error after context cancellation")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Read did not abort promptly on ctx cancel: took %v", elapsed)
	}
}

func TestDNSAndRoutingHonorAssetOverrides(t *testing.T) {
	dir := writeTestGeositeDat(t, []*geodata.GeoSite{{
		Code: "DEMO", Domain: []*geodata.Domain{{Type: geodata.Domain_Full, Value: "custom.invalid"}},
	}})
	t.Setenv(platform.AssetLocation, "")
	if err := os.Unsetenv(platform.AssetLocation); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XRAY_LOCATION_ASSET", "")
	t.Setenv("V2RAY_LOCATION_ASSET", dir)
	if domains, _ := geositeResolver("demo"); len(domains) != 1 || domains[0] != "custom.invalid" {
		t.Fatalf("legacy override: %v", domains)
	}
	empty := t.TempDir()
	t.Setenv("XRAY_LOCATION_ASSET", empty)
	if got := platform.GetAssetLocation("geosite.dat"); got != filepath.Join(empty, "geosite.dat") {
		t.Fatalf("unexpected asset fallback %q", got)
	}
	if domains, suffixes := geositeResolver("demo"); len(domains)+len(suffixes) != 0 {
		t.Fatal("DNS fell back to an unrelated asset directory")
	}
}

func TestRunConfigReadsDNSFromStdinAndFiles(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	orig := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = orig }()
	if _, err := w.WriteString(`{"dns_module":{"rules":[{"domain_regex":["["]}]}}`); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	_, cfg, err := loadRunConfig(cmdarg.Arg{"stdin:"}, "auto")
	if err != nil || cfg == nil {
		t.Fatalf("missing extension from stdin: %v", err)
	}
	if err := cfg.ValidateRules(geositeResolver); err == nil || !strings.Contains(err.Error(), "invalid domain regex") {
		t.Fatalf("invalid stdin regex was accepted: %v", err)
	}
	dir := t.TempDir()
	files := cmdarg.Arg{}
	for i, raw := range []string{`{"dns_module":{"cache":{"size":-4}}}`, `{"dns_module":null}`} {
		name := filepath.Join(dir, []string{"a.jsonc", "b.json"}[i])
		if err := os.WriteFile(name, []byte("// JSON comment\n"+raw), 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, name)
		_, cfg, err = loadRunConfig(files, "auto")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && (cfg == nil || cfg.ValidateRules(geositeResolver) == nil) {
			t.Fatal("negative cache size silently defaulted")
		}
		if i == 1 && cfg != nil {
			t.Fatal("later null did not clear the DNS module")
		}
	}
}

func TestDNSChecksExternalGeositeAssets(t *testing.T) {
	dir := writeTestGeositeDat(t, []*geodata.GeoSite{{Code: "DEMO", Domain: []*geodata.Domain{{Type: geodata.Domain_Full, Value: "private.invalid"}}}})
	t.Setenv("XRAY_LOCATION_ASSET", dir)
	if err := os.Rename(filepath.Join(dir, "geosite.dat"), filepath.Join(dir, "local.dat")); err != nil {
		t.Fatal(err)
	}
	if _, err := parseDNSModuleConfig([]byte(`{"rules":[{"domain":["geosite:demo"]}]}`)); err == nil || !strings.Contains(err.Error(), "geosite.dat") {
		t.Fatalf("missing geosite.dat: %v", err)
	}
	cfg, err := parseDNSModuleConfig([]byte(`{"rules":[{"domain":["ext:local.dat:demo"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	matchers, err := dns.BuildMatchers(&dns.DnsRule{Domain: cfg.Rules[0].Domain}, geositeResolver)
	if err != nil || !dns.MatchAll(matchers, &dns.DnsQuery{Name: "private.invalid"}) || dns.MatchAll(matchers, &dns.DnsQuery{Name: "other.invalid"}) {
		t.Fatalf("external tag did not match: %v", err)
	}
}
