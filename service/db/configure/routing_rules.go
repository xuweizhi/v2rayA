package configure

import (
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Network-only rules in old settings were silently skipped by the template.
// Only start applying them after an explicit enable from the rule editor.
func (r RoutingRuleItem) Active() bool {
	if r.Enabled != nil && !*r.Enabled {
		return false
	}
	if len(r.Source)+len(r.InboundTag)+len(r.Domain)+len(r.IP) != 0 || r.Port != "" {
		return true
	}
	return r.Network != "" && r.Enabled != nil
}

func validRoutingAddress(s string) bool {
	if ip, err := netip.ParseAddr(s); err == nil {
		return ip.Zone() == ""
	}
	_, err := netip.ParsePrefix(s)
	return err == nil
}

func validRoutingPort(port string) bool {
	if port == "" {
		return true
	}
	for _, term := range strings.Split(port, ",") {
		first, last, interval := strings.Cut(strings.TrimSpace(term), "-")
		lo, err := strconv.ParseUint(first, 10, 16)
		if err != nil {
			return false
		}
		if interval {
			hi, err := strconv.ParseUint(last, 10, 16)
			if err != nil || hi < lo {
				return false
			}
		}
	}
	return true
}

func validGeoSiteCode(value string) bool {
	code, _, _ := strings.Cut(value, "@")
	return code != "" && !strings.HasSuffix(value, "@") && !strings.Contains(value, "@@")
}

func validRoutingIP(value string) bool {
	value = strings.TrimLeft(value, "!")
	prefix, argument, _ := strings.Cut(value, ":")
	switch prefix {
	case "geoip":
		return strings.TrimLeft(argument, "!") != ""
	case "ext", "ext-ip":
		file, code, _ := strings.Cut(argument, ":")
		return file != "" && strings.TrimLeft(code, "!") != ""
	}
	return validRoutingAddress(value)
}

func validRoutingDomain(value string) bool {
	if value == "" || strings.TrimSpace(value) != value || strings.ContainsAny(value, "\r\n") {
		return false
	}
	prefix, argument, hasPrefix := strings.Cut(value, ":")
	if !hasPrefix {
		return true
	}
	switch prefix {
	case "regexp":
		_, err := regexp.Compile(argument)
		return argument != "" && err == nil
	case "dotless":
		_, err := regexp.Compile(argument)
		return err == nil && !strings.Contains(argument, ".")
	case "full", "domain", "keyword":
		return argument != ""
	case "geosite":
		return validGeoSiteCode(argument)
	case "ext", "ext-domain", "ext-site":
		file, code, _ := strings.Cut(argument, ":")
		return file != "" && validGeoSiteCode(code)
	}
	// A bare value is a substring expression in Xray.
	return true
}

// ValidateRoutingRules validates editor input independently of running core state.
func ValidateRoutingRules(rules []RoutingRuleItem) error {
	validTag := func(tag string) bool {
		return tag != "" && strings.TrimSpace(tag) == tag && strings.IndexFunc(tag, unicode.IsControl) == -1
	}
	for i, rule := range rules {
		invalid := func(field, value string) error {
			return fmt.Errorf("routing rule %d: invalid %s %q", i+1, field, value)
		}
		if !validTag(rule.Outbound) {
			return invalid("outbound", rule.Outbound)
		}
		if len(rule.Domain)+len(rule.IP)+len(rule.Source)+len(rule.InboundTag) == 0 && rule.Port == "" && rule.Network == "" {
			return fmt.Errorf("routing rule %d: at least one match condition is required", i+1)
		}
		if !validRoutingPort(rule.Port) {
			return invalid("port", rule.Port)
		}
		if rule.Network != "" {
			for _, network := range strings.Split(rule.Network, ",") {
				if !strings.EqualFold(network, "tcp") && !strings.EqualFold(network, "udp") {
					return invalid("network", rule.Network)
				}
			}
		}
		for _, field := range []struct {
			name   string
			values []string
			valid  func(string) bool
		}{
			{"domain", rule.Domain, validRoutingDomain},
			{"ip", rule.IP, validRoutingIP},
			{"source", rule.Source, validRoutingAddress},
			{"inboundTag", rule.InboundTag, validTag},
		} {
			for _, value := range field.values {
				if !field.valid(value) {
					return invalid(field.name, value)
				}
			}
		}
	}
	return nil
}
