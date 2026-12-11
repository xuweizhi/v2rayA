package service

import (
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

// RuleHit describes one routing rule evaluated against a query.
type RuleHit struct {
	Index      int      `json:"index"`
	Matched    bool     `json:"matched"`
	Outbound   string   `json:"outbound"`
	Domains    []string `json:"domains,omitempty"`
	IPs        []string `json:"ips,omitempty"`
	Port       string   `json:"port,omitempty"`
	Network    string   `json:"network,omitempty"`
	InboundTag []string `json:"inboundTag,omitempty"`
	Source     []string `json:"source,omitempty"`
	Uncertain  bool     `json:"uncertain,omitempty"`
	// AssetBased is true when the rule references geosite/geoip assets that
	// cannot be evaluated locally; the rule may match at runtime.
	AssetBased bool   `json:"assetBased,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// DetectRuleResult is the response of the rule-hit detector.
type DetectRuleResult struct {
	Domain    string    `json:"domain"`
	Port      string    `json:"port"`
	Network   string    `json:"network"`
	Inbound   string    `json:"inbound,omitempty"`
	SourceIP  string    `json:"sourceIP,omitempty"`
	Uncertain bool      `json:"uncertain,omitempty"`
	Matched   int       `json:"matched"` // index of the first matched rule, -1 if none
	Outbound  string    `json:"outbound,omitempty"`
	Rules     []RuleHit `json:"rules"`
	AssetNote string    `json:"assetNote,omitempty"`
}

// DetectRule evaluates the routing rules of the running template against the
// given query. A nil template (core not running) returns a descriptive error.
func DetectRule(domain, port, network, inbound, sourceIP string) (result DetectRuleResult, err error) {
	if sourceIP != "" && net.ParseIP(sourceIP) == nil {
		return result, fmt.Errorf("invalid sourceIP %q: expected a single IP address", sourceIP)
	}
	tmpl := v2ray.ProcessManager.GetRunningTemplate()
	if tmpl == nil {
		return result, fmt.Errorf("v2ray-core is not running")
	}
	result = detectRuleOnTemplate(tmpl, domain, port, network, inbound, sourceIP)
	return result, nil
}

// DetectRuleOnTemplate evaluates the routing rules of a template.
func DetectRuleOnTemplate(tmpl *v2ray.Template, domain, port, network, inbound string) DetectRuleResult {
	return detectRuleOnTemplate(tmpl, domain, port, network, inbound, "")
}

func detectRuleOnTemplate(tmpl *v2ray.Template, domain, port, network, inbound, sourceIP string) DetectRuleResult {
	result := DetectRuleResult{
		Domain:   domain,
		Port:     port,
		Network:  network,
		Inbound:  inbound,
		SourceIP: sourceIP,
		Matched:  -1,
	}
	// Resolve the domain lazily; only needed for IP rules.
	var ips []net.IP
	ipResolved := false
	resolveIPs := func() []net.IP {
		if ipResolved {
			return ips
		}
		ipResolved = true
		if domain != "" {
			if ip := net.ParseIP(domain); ip != nil {
				ips = []net.IP{ip}
				return ips
			}
			addrs, err := net.LookupIP(domain)
			if err == nil {
				ips = addrs
			}
		}
		return ips
	}
	inbounds := []string{inbound}
	if inbound != "" {
		for actual, logical := range tmpl.LogicalInboundTags {
			if logical == inbound {
				inbounds = append(inbounds, actual)
			}
		}
	}
	source := net.ParseIP(sourceIP)
	for i, rule := range tmpl.Routing.Rules {
		hit := RuleHit{
			Index: i, Outbound: firstNonEmpty(rule.OutboundTag, rule.BalancerTag),
			Domains: rule.Domain, IPs: rule.IP, Source: rule.Source, InboundTag: rule.InboundTag,
			Port: rule.Port, Network: rule.Network,
		}
		hit.Matched, hit.Uncertain, hit.AssetBased, hit.Reason = matchRuleConditions(rule, domain, port, network, inbounds, source, resolveIPs)
		if hit.AssetBased {
			result.AssetNote = "部分规则引用了 geosite/geoip 资源，无法在本地完全判定，实际结果以核心为准。"
		}
		result.Rules = append(result.Rules, hit)
		if result.Matched < 0 {
			if hit.Uncertain {
				result.Uncertain = true
			}
			if hit.Matched {
				result.Matched = i
				result.Outbound = hit.Outbound
			}
		}
	}
	return result
}

// A definite mismatch in any field rules out a match even when another
// field requires information absent from the query.
func matchRuleConditions(rule coreObj.RoutingRule, domain, port, network string, inbounds []string, source net.IP, resolveIPs func() []net.IP) (matched, uncertain, asset bool, reason string) {
	var missing []string
	if len(rule.InboundTag) > 0 {
		if inbounds[0] == "" {
			missing = append(missing, "inbound")
		} else if !slices.ContainsFunc(inbounds, func(in string) bool { return slices.Contains(rule.InboundTag, in) }) {
			return false, false, false, fmt.Sprintf("inboundTag %v 不匹配 %q", rule.InboundTag, inbounds[0])
		}
	}
	if rule.Network != "" {
		if network == "" {
			missing = append(missing, "network")
		} else if !slices.Contains(strings.Split(strings.ToLower(rule.Network), ","), strings.ToLower(network)) {
			return false, false, false, fmt.Sprintf("network %q 不匹配 %q", rule.Network, network)
		}
	}
	if rule.Port != "" {
		if port == "" {
			missing = append(missing, "port")
		} else if !portInRange(rule.Port, port) {
			return false, false, false, fmt.Sprintf("port %q 不匹配 %q", rule.Port, port)
		}
	}
	if len(rule.Source) > 0 {
		if source == nil {
			missing = append(missing, "sourceIP")
		} else if hit, unknown := matchIPEntries(rule.Source, []net.IP{source}); !hit {
			if !unknown {
				return false, false, false, fmt.Sprintf("source %s 不匹配 %v", source, rule.Source)
			}
			asset = true
		}
	}
	if len(rule.Domain) > 0 {
		if domain == "" {
			missing = append(missing, "domain")
		} else if net.ParseIP(domain) != nil {
			return false, false, false, "目标是 IP，无法匹配域名"
		} else if hit, unknown := matchDomainEntries(rule.Domain, domain); !hit {
			if !unknown {
				return false, false, false, fmt.Sprintf("域名 %q 不匹配 %v", domain, rule.Domain)
			}
			asset = true
		}
	}
	if len(rule.IP) > 0 {
		if ips := resolveIPs(); len(ips) == 0 {
			missing = append(missing, "destination IP")
		} else if hit, unknown := matchIPEntries(rule.IP, ips); !hit {
			if !unknown {
				return false, false, false, fmt.Sprintf("目标 IP %v 不匹配 %v", ips, rule.IP)
			}
			asset = true
		}
	}
	if len(rule.Protocol) > 0 || rule.SourcePort != "" || len(rule.User) > 0 {
		missing = append(missing, "protocol/sourcePort/user")
	}
	if asset {
		missing = append(missing, "geo/ext")
	}
	if len(missing) > 0 {
		return false, true, asset, "待实测：" + strings.Join(missing, ", ")
	}
	return true, false, false, "所有条件匹配"
}

func matchDomainEntries(entries []string, domain string) (matched, asset bool) {
	domain = strings.ToLower(domain)
	for _, e := range entries {
		kind, value, hasPrefix := strings.Cut(e, ":")
		if !hasPrefix {
			kind = "" // Bare expressions use the core substring matcher.
		}
		switch kind {
		case "full":
			matched = strings.EqualFold(domain, value)
		case "domain":
			d := strings.ToLower(value)
			matched = domain == d || strings.HasSuffix(domain, "."+d)
		case "keyword":
			matched = strings.Contains(domain, strings.ToLower(value))
		case "dotless":
			matched, _ = regexp.MatchString("^[^.]*"+value+"[^.]*$", domain)
		case "regexp":
			matched, _ = regexp.MatchString(value, domain)
		case "geosite", "ext", "ext-domain", "ext-site":
			asset = true
		default:
			matched = strings.Contains(domain, strings.ToLower(e))
		}
		if matched {
			return true, false
		}
	}
	return false, asset
}

func matchIPEntries(entries []string, ips []net.IP) (matched, asset bool) {
	// The core combines all negated inline CIDRs into a single set before
	// inverting it. An IP within any of them cannot satisfy that group.
	inExcluded := make([]bool, len(ips))
	hasExcluded := false
	for _, e := range entries {
		value := strings.TrimLeft(e, "!")
		reverse := (len(e)-len(value))%2 == 1
		if strings.HasPrefix(value, "geoip:") || strings.HasPrefix(value, "ext:") || strings.HasPrefix(value, "ext-ip:") {
			asset = true
			continue
		}
		_, network, _ := net.ParseCIDR(value)
		address := net.ParseIP(value)
		if network == nil && address == nil {
			continue
		}
		hasExcluded = hasExcluded || reverse
		for i, ip := range ips {
			if (network != nil && network.Contains(ip)) || (address != nil && address.Equal(ip)) {
				if !reverse {
					return true, false
				}
				inExcluded[i] = true
			}
		}
	}
	if hasExcluded && slices.Contains(inExcluded, false) {
		return true, false
	}
	return false, asset
}

// portInRange checks a port spec like "443", "1000-2000" or a comma list.
func portInRange(spec, port string) bool {
	p, err := strconv.Atoi(port)
	if err != nil {
		return false
	}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if from, to, ok := strings.Cut(part, "-"); ok {
			f, err1 := strconv.Atoi(from)
			t, err2 := strconv.Atoi(to)
			if err1 == nil && err2 == nil && p >= f && p <= t {
				return true
			}
			continue
		}
		if n, err := strconv.Atoi(part); err == nil && n == p {
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
