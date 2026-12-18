package service

import (
	"net"
	"strconv"
	"strings"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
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

// The same unique connection identities drive both latency reuse and the
// conservative decision to keep a running single-member group.
type subscriptionConnections struct {
	before, after connectionIndex
}

// matchStatic maps selected old row indexes to one-based IDs. Reserve all
// unique identities first, even for unselected accounts. Otherwise an account
// that disappeared could claim a surviving sibling by its old label.
func (c *subscriptionConnections) matchStatic(before, after []configure.ServerRaw, selected map[int]int) error {
	remaining := len(selected)
	if remaining == 0 {
		return nil
	}
	claimed := make([]bool, len(after))
	for key, old := range c.before.unique {
		if next, found := c.after.unique[key]; found && old >= 0 && next >= 0 {
			claimed[next] = true
			if _, wanted := selected[old]; wanted {
				selected[old] = next + 1
				remaining--
			}
		}
	}
	// Locally retained rows do not participate in provider deltas. They can
	// reconnect to a returning account, but cannot displace a current one.
	if remaining == 0 {
		return nil
	}
	for old, node := range before {
		if _, wanted := selected[old]; !wanted || !node.Retained {
			continue
		}
		key, err := connectionDigest(node.ServerObj)
		if err != nil {
			return err
		}
		if next, found := c.after.unique[key]; found && next >= 0 && !claimed[next] {
			selected[old] = next + 1
			claimed[next] = true
			remaining--
		}
	}
	// Keep provider credential and endpoint rotations working. Each weaker
	// hint must be unique on both sides. Skip these indexes on the common
	// path where every selected connection is still present.
	match := func(key func(serverObj.ServerObj) string) {
		if remaining == 0 {
			return
		}
		unique := func(rows []configure.ServerRaw) map[string]int {
			ids := make(map[string]int, len(rows))
			for i, row := range rows {
				if row.ServerObj == nil {
					continue
				}
				k := key(row.ServerObj)
				if _, exists := ids[k]; exists {
					ids[k] = 0
				} else {
					ids[k] = i + 1
				}
			}
			return ids
		}
		previous, next := unique(before), unique(after)
		for old, id := range selected {
			if id != 0 {
				continue
			}
			k := key(before[old].ServerObj)
			target := next[k]
			if k == "" || previous[k] != old+1 || target == 0 || claimed[target-1] {
				continue
			}
			// A duplicate credential cannot be uniquely reserved above,
			// but it still cannot represent another account's rotation.
			identity := c.after.keys[target-1]
			if _, existed := c.before.unique[identity]; existed && identity != c.before.keys[old] {
				continue
			}
			selected[old] = target
			claimed[target-1] = true
			remaining--
		}
	}
	match(serverObj.ServerObj.ExportToURL)
	match(func(obj serverObj.ServerObj) string {
		return obj.GetProtocol() + "://" + net.JoinHostPort(obj.GetHostname(), strconv.Itoa(obj.GetPort()))
	})
	match(serverObj.ServerObj.GetName)
	return nil
}

func reconcileMeasurements(old *configure.SubscriptionRaw, fresh []configure.ServerRaw, next configure.SubscriptionExtra, setting *configure.Setting) (SubscriptionDelta, error) {
	return new(subscriptionConnections).reconcile(old, fresh, next, setting)
}

func (c *subscriptionConnections) reconcile(old *configure.SubscriptionRaw, fresh []configure.ServerRaw, next configure.SubscriptionExtra, setting *configure.Setting) (delta SubscriptionDelta, err error) {
	before, err := indexConnections(old.Servers)
	if err != nil {
		return delta, err
	}
	after, err := indexConnections(fresh)
	if err != nil {
		return delta, err
	}
	c.before, c.after = before, after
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
