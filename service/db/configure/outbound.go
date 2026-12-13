package configure

import (
	"fmt"
	"strings"
)

type ObservatoryType string

func (t ObservatoryType) String() string {
	return string(t)
}

const (
	LeastPing  ObservatoryType = "leastping"
	RoundRobin ObservatoryType = "roundRobin"
	Random     ObservatoryType = "random"
)

func (t ObservatoryType) Canonical() (ObservatoryType, error) {
	switch strings.ToLower(strings.TrimSpace(string(t))) {
	case "", "leastping":
		return LeastPing, nil
	case "roundrobin":
		return RoundRobin, nil
	case "random":
		return Random, nil
	default:
		return "", fmt.Errorf("type must be leastping, roundRobin or random")
	}
}

// Preserve inactive options and tolerate omitted fields from older clients.
func (s *OutboundSetting) Normalize(previous OutboundSetting) error {
	kind, err := s.Type.Canonical()
	if err != nil {
		return err
	}
	s.Type = kind
	if kind != LeastPing || s.ProbeURL == "" {
		s.ProbeURL = previous.ProbeURL
	}
	if kind != LeastPing || s.ProbeInterval == "" {
		s.ProbeInterval = previous.ProbeInterval
	}
	return nil
}

type OutboundMemberRule struct {
	SubscriptionIDs []int64 `json:"subscriptionIDs"`
	Mode            string  `json:"mode"`
	Pattern         string  `json:"pattern"`
	ExcludePattern  *string `json:"excludePattern,omitempty"`
}

type OutboundSetting struct {
	MemberRule    *OutboundMemberRule `json:"memberRule,omitempty"`
	PreProxy      string              `json:"preProxy,omitempty"`
	ProbeURL      string              `json:"probeURL"`
	ProbeInterval string              `json:"probeInterval"`
	Type          ObservatoryType     `json:"type"`
}

// ValidatePreProxies checks the full graph, including currently inactive groups.
func ValidatePreProxies(settings map[string]OutboundSetting) error {
	state := map[string]int{}
	var visit func(string) error
	visit = func(group string) error {
		if state[group] == 1 {
			return fmt.Errorf("circular pre-proxy dependency at %q", group)
		}
		if state[group] == 2 {
			return nil
		}
		state[group] = 1
		if pre := settings[group].PreProxy; pre != "" {
			if _, exists := settings[pre]; !exists {
				return fmt.Errorf("pre-proxy group %q does not exist", pre)
			}
			if err := visit(pre); err != nil {
				return err
			}
		}
		state[group] = 2
		return nil
	}
	for group := range settings {
		if err := visit(group); err != nil {
			return err
		}
	}
	return nil
}

// DefaultOutboundSetting returns an OutboundSetting with default values.
func DefaultOutboundSetting() OutboundSetting {
	return OutboundSetting{
		ProbeURL:      DefaultProbeURL,
		ProbeInterval: DefaultProbeInterval,
		Type:          ObservatoryType(DefaultOutboundType),
	}
}
