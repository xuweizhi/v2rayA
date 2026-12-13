package service

import (
	"strings"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

// SubscriptionDelta is the difference between provider lists, excluding
// local copies. Retained separately counts all rows still kept for existing
// connections. Probe identities stay in memory and never enter the API.
type SubscriptionDelta struct {
	Added          int  `json:"added"`
	Changed        int  `json:"changed"`
	Removed        int  `json:"removed"`
	Retained       int  `json:"retained"`
	Skipped        int  `json:"skipped"`
	DNSChanged     bool `json:"dnsChanged,omitempty"`
	BackendChanged int  `json:"backendChanged,omitempty"`
	candidates     []probeRef
}

type probeRef struct {
	identity latencyIdentity
	backend  string
}

type connectionIndex struct {
	keys   [][32]byte
	unique map[[32]byte]int
	names  map[string]int
}

func indexConnections(nodes []configure.ServerRaw) (connectionIndex, error) {
	idx := connectionIndex{make([][32]byte, len(nodes)), make(map[[32]byte]int, len(nodes)), make(map[string]int)}
	for i, node := range nodes {
		if node.Retained || node.ServerObj == nil {
			continue
		}
		key, err := connectionDigest(node.ServerObj)
		if err != nil {
			return idx, err
		}
		idx.keys[i] = key
		if _, ok := idx.unique[key]; ok {
			idx.unique[key] = -1
		} else {
			idx.unique[key] = i
		}
		if name := node.ServerObj.GetName(); name != "" {
			if _, ok := idx.names[name]; ok {
				idx.names[name] = -1
			} else {
				idx.names[name] = i
			}
		}
	}
	return idx, nil
}

func reconcileMeasurements(old *configure.SubscriptionRaw, fresh []configure.ServerRaw, next configure.SubscriptionExtra, setting *configure.Setting) (delta SubscriptionDelta, err error) {
	before, err := indexConnections(old.Servers)
	if err != nil {
		return delta, err
	}
	after, err := indexConnections(fresh)
	if err != nil {
		return delta, err
	}
	oldPolicy := strings.Join(old.Extra.EffectiveNodeDNS(), "\x00")
	newPolicy := strings.Join(next.EffectiveNodeDNS(), "\x00")
	delta.DNSChanged = oldPolicy != newPolicy
	consumed := make([]bool, len(old.Servers))
	for i := range fresh {
		n := &fresh[i]
		if n.Retained || n.ServerObj == nil {
			continue
		}
		key := after.keys[i]
		j, found := before.unique[key]
		if after.unique[key] < 0 || (found && j < 0) {
			delta.Skipped++
			continue
		}
		backend := v2ray.EffectiveBackend(n.ServerObj, setting)
		if found {
			consumed[j] = true
			prev := old.Servers[j]
			backendChanged := prev.BackendChanged || prev.LatencyMeta != nil && prev.LatencyMeta.Backend != backend
			if backendChanged {
				delta.BackendChanged++
			}
			if prev.DNSChanged {
				delta.DNSChanged = true
			}
			if oldPolicy == newPolicy && !prev.DNSChanged && !backendChanged {
				n.Latency, n.LatencyMeta = prev.Latency, prev.LatencyMeta
				continue
			}
			delta.Changed++
		} else {
			// A unique label may explain a replacement in the summary. Never
			// inherit a measurement by label, or count an exact match twice.
			name := n.ServerObj.GetName()
			prev, ok := before.names[name]
			if name != "" && ok && prev >= 0 && after.names[name] == i {
				_, matched := after.unique[before.keys[prev]]
				if !matched && before.unique[before.keys[prev]] >= 0 {
					consumed[prev] = true
					delta.Changed++
				} else {
					delta.Added++
				}
			} else {
				delta.Added++
			}
		}
		if !enabledNode(n, &next) {
			delta.Skipped++
			continue
		}
		delta.candidates = append(delta.candidates, probeRef{identity: latencyIdentity{subscription: old.DatabaseID, digest: key, policy: newPolicy}, backend: backend})
	}
	for i, n := range old.Servers {
		if n.Retained || n.ServerObj == nil || consumed[i] {
			continue
		}
		if _, stillPresent := after.unique[before.keys[i]]; !stillPresent {
			delta.Removed++
		}
	}
	return delta, nil
}
