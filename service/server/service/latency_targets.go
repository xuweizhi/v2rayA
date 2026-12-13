package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

type latencyPosition struct {
	kind       configure.TouchType
	sub, index int
}

type latencyIdentity struct {
	standalone, subscription int64
	digest                   [32]byte
	policy                   string
}

type latencyRow struct {
	rowID    int64
	position latencyPosition
	identity latencyIdentity
	server   *configure.ServerRaw
	dns      []string
}

type latencyTarget struct {
	which        configure.Which
	identity     latencyIdentity
	backend      string
	customTarget bool
	automatic    bool
	node         serverObj.ServerObj
	dns          []string
}

// All native node types are pointer-backed structs. Clear display-only
// fields on a private copy using each protocol's setter, which also clears
// any fragment on stored links. Never modify the live node or persist the hash.
func connectionDigest(obj serverObj.ServerObj) ([32]byte, error) {
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return [32]byte{}, fmt.Errorf("missing node configuration")
	}
	copy := reflect.New(v.Elem().Type())
	copy.Elem().Set(v.Elem())
	node := copy.Interface().(serverObj.ServerObj)
	node.SetName("")
	// V stores the original VLESS URI or VMess share format version.
	// The parsed connection fields, not that input spelling, drive the core.
	if v, ok := node.(*serverObj.V2Ray); ok {
		v.V = ""
	}
	encoded, err := json.Marshal(node)
	if err != nil {
		return [32]byte{}, fmt.Errorf("invalid node configuration")
	}
	return sha256.Sum256(encoded), nil
}

// Subscription row ids are reused by position on refresh. Within a stable
// subscription, match the configuration and resolver policy instead.
func latencyRows(ctx context.Context, tx *sql.Tx, standalone, subs []int64, byID bool) ([]latencyRow, error) {
	// Query the selected servers and the siblings needed to detect ambiguity
	// within each selected subscription. Provider lists can be very large.
	nodeKey, subKey := "n.sort", "s.sort"
	if byID {
		nodeKey, subKey = "n.id", "s.id"
	}
	nodeIDs, _ := json.Marshal(standalone)
	subIDs, _ := json.Marshal(subs)
	rows, err := tx.QueryContext(ctx, `SELECT n.id, n.sort, n.type, COALESCE(s.id,0), COALESCE(s.sort,0),
        n.config_json, COALESCE(s.extra_json,'{}')
        FROM servers n LEFT JOIN subscriptions s ON s.id=n.sub_id
        WHERE (n.type='server' AND `+nodeKey+` IN (SELECT value FROM json_each(?)))
           OR (n.type='subscription_server' AND `+subKey+` IN (SELECT value FROM json_each(?)))`, string(nodeIDs), string(subIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	policies := make(map[int64][]string)
	var result []latencyRow
	for rows.Next() {
		var r latencyRow
		var kind string
		var raw, extra []byte
		if err := rows.Scan(&r.rowID, &r.position.index, &kind, &r.identity.subscription, &r.position.sub, &raw, &extra); err != nil {
			return nil, err
		}
		r.position.index++
		r.position.kind = configure.ServerType
		if kind == "server" {
			r.identity.standalone = r.rowID
		} else {
			r.position.kind = configure.SubscriptionServerType
			var ok bool
			r.dns, ok = policies[r.identity.subscription]
			if !ok {
				var e configure.SubscriptionExtra
				if err := json.Unmarshal(extra, &e); err != nil {
					return nil, err
				}
				r.dns = e.EffectiveNodeDNS()
				policies[r.identity.subscription] = r.dns
			}
		}
		r.server, err = configure.Bytes2ServerRaw(raw)
		if err != nil || r.server.ServerObj == nil {
			return nil, fmt.Errorf("cannot read latency target %d", r.rowID)
		}
		r.identity.digest, err = connectionDigest(r.server.ServerObj)
		if err != nil {
			return nil, err
		}
		r.identity.policy = strings.Join(r.dns, "\x00")
		result = append(result, r)
	}
	return result, rows.Err()
}

func snapshotLatencyTargets(ctx context.Context, which []*configure.Which, setting *configure.Setting) ([]latencyTarget, int, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	tx, err := db.GetDB().BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var standalone, subs []int64
	for _, w := range which {
		if w == nil {
			continue
		}
		switch w.TYPE {
		case configure.ServerType:
			standalone = append(standalone, int64(w.ID-1))
		case configure.SubscriptionServerType:
			subs = append(subs, int64(w.Sub))
		}
	}
	rows, err := latencyRows(ctx, tx, standalone, subs, false)
	if err != nil {
		return nil, 0, err
	}
	positions := make(map[latencyPosition]latencyRow, len(rows))
	counts := map[latencyIdentity]int{}
	for _, r := range rows {
		counts[r.identity]++
		positions[r.position] = r
	}
	targets := make([]latencyTarget, 0, len(which))
	skipped := 0
	seen := map[latencyPosition]bool{}
	for _, w := range which {
		if w == nil || w.TYPE == configure.SubscriptionType {
			continue
		}
		pos := latencyPosition{w.TYPE, w.Sub, w.ID}
		if w.TYPE == configure.ServerType {
			pos.sub = 0
		}
		if seen[pos] {
			continue
		}
		seen[pos] = true
		row, ok := positions[pos]
		if !ok || counts[row.identity] != 1 {
			skipped++
			continue
		}
		node := row.server
		clean := configure.Which{TYPE: w.TYPE, Sub: pos.sub, ID: w.ID, Outbound: w.Outbound}
		targets = append(targets, latencyTarget{which: clean, identity: row.identity, node: node.ServerObj, dns: row.dns, backend: v2ray.EffectiveBackend(node.ServerObj, setting)})
	}
	return targets, skipped, nil
}

func saveProbeResults(ctx context.Context, targets []latencyTarget) ([]*configure.Which, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	tx, err := db.GetDB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var standalone, subs []int64
	for _, target := range targets {
		if target.identity.standalone != 0 {
			standalone = append(standalone, target.identity.standalone)
		} else {
			subs = append(subs, target.identity.subscription)
		}
	}
	rows, err := latencyRows(ctx, tx, standalone, subs, true)
	if err != nil {
		return nil, err
	}
	current := make(map[latencyIdentity][]latencyRow, len(rows))
	for _, row := range rows {
		current[row.identity] = append(current[row.identity], row)
	}
	// Read backend defaults inside the write transaction as they can change
	// while the probe is running.
	defaults := configure.NewSetting()
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT value FROM system_config WHERE key='system:setting'`).Scan(&raw)
	if err == nil {
		if err := json.Unmarshal([]byte(raw), defaults); err != nil {
			return nil, err
		}
	} else if err != sql.ErrNoRows {
		return nil, err
	}
	result := make([]*configure.Which, 0, len(targets))
	for _, target := range targets {
		matches := current[target.identity]
		if len(matches) != 1 || v2ray.EffectiveBackend(target.node, defaults) != target.backend {
			continue
		}
		r := matches[0]
		if target.automatic && (r.server.Disabled || r.server.Retained) {
			continue
		}
		w := target.which
		meta, err := json.Marshal(configure.LatencyMeta{Kind: "http", Backend: target.backend, MeasuredAt: time.Now().Unix(), CustomTarget: target.customTarget})
		if err != nil {
			return nil, err
		}
		w.Sub, w.ID = r.position.sub, r.position.index
		if _, err = tx.ExecContext(ctx, `UPDATE servers SET config_json=json_set(config_json,'$.latency',?,'$.latencyMeta',json(?)) WHERE id=?`, w.Latency, string(meta), r.rowID); err != nil {
			return nil, err
		}
		result = append(result, &w)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}
