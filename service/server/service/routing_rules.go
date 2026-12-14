package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

var ErrRoutingRulesChanged = errors.New("routing rules changed: reload the rule editor before saving")

type RoutingRulesState struct {
	Rules           []configure.RoutingRuleItem `json:"rules"`
	Revision        string                      `json:"revision"`
	Inbounds        []string                    `json:"inbounds"`
	InboundAliases  map[string]string           `json:"inboundAliases"`
	OutboundAliases map[string]string           `json:"outboundAliases"`
}

func routingRulesRevision(rules []configure.RoutingRuleItem) string {
	if rules == nil {
		rules = []configure.RoutingRuleItem{}
	}
	raw, _ := json.Marshal(rules)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func routingRulesState(setting *configure.Setting) RoutingRulesState {
	ports := configure.GetPortsNotNil()
	tags := []string{}
	for _, in := range []struct {
		tag  string
		port int
	}{
		{"socks", ports.Socks5}, {"http", ports.Http}, {"rule-socks", ports.Socks5WithPac}, {"rule-http", ports.HttpWithPac}, {"vmess", ports.Vmess},
	} {
		if in.port > 0 {
			tags = append(tags, in.tag)
		}
	}
	if v2ray.IsTransparentOn(setting) {
		tags = append(tags, "transparent")
		if setting.TransparentType == configure.TransparentSystemProxy {
			tags = append(tags, "transparent-socks")
		}
	}
	for _, in := range configure.GetCustomInbounds() {
		tags = append(tags, in.Tag)
	}
	aliases := map[string]string{}
	outAliases := map[string]string{}
	if tmpl := v2ray.ProcessManager.GetRunningTemplate(); tmpl != nil {
		outAliases = uniqueMemberGroups(tmpl.Outbounds)
		for actual, logical := range tmpl.LogicalInboundTags {
			if slices.Contains(tags, logical) {
				aliases[actual] = logical
			}
		}
	}
	rules := setting.RoutingRules
	if rules == nil {
		rules = []configure.RoutingRuleItem{}
	}
	return RoutingRulesState{Rules: rules, Revision: routingRulesRevision(rules), Inbounds: tags, InboundAliases: aliases, OutboundAliases: outAliases}
}

// Outbound tags in a connection may refer to members of a balancer.
func uniqueMemberGroups(outbounds []coreObj.OutboundObject) map[string]string {
	result := map[string]string{}
	for _, out := range outbounds {
		if len(out.Balancers) == 1 {
			result[out.Tag] = out.Balancers[0]
		}
	}
	return result
}

func GetRoutingRules() RoutingRulesState {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	return routingRulesState(GetSetting())
}

func UpdateRoutingRules(rules []configure.RoutingRuleItem, revision string) (RoutingRulesState, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	previous := GetSetting()
	state := routingRulesState(previous)
	if revision == "" || state.Revision != revision {
		return state, ErrRoutingRulesChanged
	}
	if rules == nil {
		return state, errors.New("rules must be an array")
	}
	if err := configure.ValidateRoutingRules(rules); err != nil {
		return state, err
	}
	// Keep inactive inbound or outbound references in existing configurations
	// editable even after their port is disabled or their group is removed.
	outbounds := append(configure.GetOutbounds(), "direct", "block")
	inbounds := slices.Clone(state.Inbounds)
	for _, old := range previous.RoutingRules {
		outbounds = append(outbounds, old.Outbound)
		inbounds = append(inbounds, old.InboundTag...)
	}
	for i, rule := range rules {
		if !slices.Contains(outbounds, rule.Outbound) {
			return state, fmt.Errorf("routing rule %d: unknown outbound %q", i+1, rule.Outbound)
		}
		for _, tag := range rule.InboundTag {
			if !slices.Contains(inbounds, tag) {
				return state, fmt.Errorf("routing rule %d: unknown inboundTag %q", i+1, tag)
			}
		}
	}
	if routingRulesRevision(rules) == state.Revision {
		return state, nil
	}
	next := *previous
	next.RoutingRules = rules
	if err := persistAndApplySettingLocked(&next, previous); err != nil {
		return state, err
	}
	AutoBackup()
	return routingRulesState(&next), nil
}
