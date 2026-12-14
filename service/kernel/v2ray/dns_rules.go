package v2ray

import (
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/miekg/dns"
	"github.com/v2rayA/v2rayA/db/configure"
)

type dnsPattern struct {
	kind, value string
}

// Match the core's tag@attr@!attr grammar even while it is stopped.
func validGeositeTag(tag string) bool {
	for i, part := range strings.Split(tag, "@") {
		if i > 0 {
			part = strings.TrimPrefix(part, "!")
		}
		if strings.TrimSpace(part) == "" {
			return false
		}
	}
	return true
}

// Both DNS generators consume line-delimited patterns. Commas can be part
// of the expression, e.g. regexp:^a{1,3}[.]example$.
func parseDNSPatterns(text string) ([]dnsPattern, error) {
	var patterns []dnsPattern
	for i, row := range strings.Split(text, "\n") {
		row = strings.TrimSpace(row)
		if row == "" {
			continue
		}
		kind, value, found := strings.Cut(row, ":")
		if !found {
			kind, value = "full", row
		}
		value = strings.TrimSpace(value)
		switch kind {
		case "domain", "suffix", "full":
			if kind == "domain" {
				kind = "suffix"
			}
			value = strings.TrimSuffix(strings.ToLower(value), ".")
			if strings.ContainsAny(value, " \t,:") {
				return nil, fmt.Errorf("line %d: invalid %s domain", i+1, kind)
			}
		case "keyword":
			value = strings.ToLower(value)
		case "regexp":
			if _, err := regexp.Compile(value); err != nil {
				return nil, fmt.Errorf("line %d: invalid regexp: %w", i+1, err)
			}
			if _, err := regexp.Compile("(?i:" + value + ")"); err != nil {
				return nil, fmt.Errorf("line %d: invalid case-insensitive regexp: %w", i+1, err)
			}
		case "geosite":
			if !validGeositeTag(value) {
				return nil, fmt.Errorf("line %d: invalid geosite tag", i+1)
			}
		case "ext":
			file, tag, ok := strings.Cut(value, ":")
			if !ok || !filepath.IsLocal(file) || file == "." || strings.TrimSpace(file) == "" || strings.ContainsAny(file, "/\\") || !validGeositeTag(tag) {
				return nil, fmt.Errorf("line %d: invalid external geosite matcher", i+1)
			}
		default:
			return nil, fmt.Errorf("line %d: unknown DNS domain matcher %q", i+1, kind)
		}
		if value == "" {
			return nil, fmt.Errorf("line %d: empty %s matcher", i+1, kind)
		}
		patterns = append(patterns, dnsPattern{kind, value})
	}
	if text != "" && len(patterns) == 0 {
		return nil, fmt.Errorf("empty DNS domain matcher")
	}
	return patterns, nil
}

type parsedDNSRule struct {
	configure.DnsRule
	patterns                   []dnsPattern
	ips, clientIPs, queryTypes []string
	protocol, address, host    string
}

// Parse and validate before persisting even when the core is stopped. This
// step performs no resolution, listener probes or configuration writes.
func parseDNSRule(rule configure.DnsRule) (parsedDNSRule, error) {
	r := parsedDNSRule{DnsRule: rule}
	var err error
	if r.patterns, err = parseDNSPatterns(rule.Domain); err != nil {
		return r, err
	}
	for _, field := range []struct {
		name, value string
		dest        *[]string
	}{{"IP", rule.IP, &r.ips}, {"client IP", rule.ClientIP, &r.clientIPs}} {
		if field.value == "" {
			continue
		}
		for _, addr := range strings.Split(field.value, ",") {
			addr = strings.TrimSpace(addr)
			if net.ParseIP(addr) == nil {
				if _, _, err := net.ParseCIDR(addr); err != nil {
					return r, fmt.Errorf("invalid %s address or CIDR %q", field.name, addr)
				}
			}
			*field.dest = append(*field.dest, addr)
		}
	}
	// Accept the same names and decimal codes as core/dns.StringToQType.
	// Never discard a malformed filter and silently turn a reject into a default.
	if rule.QueryType != "" && strings.TrimSpace(rule.QueryType) != "*" {
		for _, name := range strings.Split(rule.QueryType, ",") {
			qt := strings.ToUpper(strings.TrimSpace(name))
			if _, ok := dns.StringToType[qt]; !ok {
				if _, err := strconv.ParseUint(strings.TrimPrefix(qt, "TYPE"), 10, 16); err != nil {
					return r, fmt.Errorf("invalid DNS query type %q", name)
				}
			}
			r.queryTypes = append(r.queryTypes, qt)
		}
	}
	if rule.Outbound == "block" {
		r.Action = "reject"
	}
	switch r.Action {
	case "reject":
		return r, nil
	case "bypass":
		r.Outbound = "direct"
	case "route":
	default:
		return r, fmt.Errorf("invalid DNS action %q", r.Action)
	}
	upstream := r.Upstream
	if upstream == "localhost" {
		upstream = "127.0.0.1"
	}
	r.protocol, r.address, r.host, err = parseDNSUpstream(upstream)
	if err == nil && r.protocol == "quic" && r.Outbound != "direct" {
		err = fmt.Errorf("DNS-over-QUIC requires a direct upstream")
	}
	return r, err
}

func ValidateDNSRules(rules []configure.DnsRule, setting *configure.Setting) error {
	for i, rule := range configure.MigrateDnsRules(rules) {
		if _, err := parseDNSRule(rule); err != nil {
			return fmt.Errorf("DNS rule %d (%s): %w", i+1, rule.RuleID, err)
		}
	}
	if setting != nil && setting.Transparent != configure.TransparentClose && setting.TransparentType == configure.TransparentTun {
		return validateTinyTunDNSRules(rules)
	}
	return nil
}
