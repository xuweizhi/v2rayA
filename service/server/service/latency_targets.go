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
	eligible bool
	dns      []string
}

type latencyTarget struct {
	which        configure.Which
	identity     latencyIdentity
	backend      string
	customTarget bool
	automatic    bool
	saved        bool
	node         serverObj.ServerObj
	dns          []string
}

// All native node types are pointer-backed structs. Clear display-only
// fields on a private copy using each protocol's setter, which also clears
// any fragment on stored links. Never modify the live node or persist the hash.
func connectionDigest(obj serverObj.ServerObj) ([32]byte, error) {
	node := copyNode(obj)
	if node == nil {
		return [32]byte{}, fmt.Errorf("missing node configuration")
	}
	node.SetName("")
	// V stores the original VLESS URI or VMess share format version.
	// The parsed connection fields, not that input spelling, drive the core.
	if v, ok := node.(*serverObj.V2Ray); ok {
		*v = v.WithConnectionDefaults()
		v.V = ""
	}
	encoded, err := json.Marshal(node)
	if err != nil {
		return [32]byte{}, fmt.Errorf("invalid node configuration")
	}
	return sha256.Sum256(encoded), nil
}

func copyNode(obj serverObj.ServerObj) serverObj.ServerObj {
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return nil
	}
	copy := reflect.New(v.Elem().Type())
	copy.Elem().Set(v.Elem())
	return copy.Interface().(serverObj.ServerObj)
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
	policies := make(map[int64]*configure.SubscriptionExtra)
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
			if policies[r.identity.subscription] == nil {
				var e configure.SubscriptionExtra
				if err := json.Unmarshal(extra, &e); err != nil {
					return nil, err
				}
				policies[r.identity.subscription] = &e
			}
			r.dns = policies[r.identity.subscription].EffectiveNodeDNS()
		}
		r.server, err = configure.Bytes2ServerRaw(raw)
		if err != nil || r.server.ServerObj == nil {
			return nil, fmt.Errorf("cannot read latency target %d", r.rowID)
		}
		r.eligible = !r.server.Retained && enabledNode(r.server, policies[r.identity.subscription])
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
	return snapshotLatencyTargetsLocked(ctx, which, setting, true)
}

func snapshotDiagnostics(ctx context.Context, which []*configure.Which, revision string) ([]latencyTarget, *configure.Setting, int, error) {
	return snapshotSelectedNodes(ctx, which, revision, false)
}

func snapshotSelectedNodes(ctx context.Context, which []*configure.Which, revision string, writeBack bool) ([]latencyTarget, *configure.Setting, int, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	if err := checkNodesRevision(revision); err != nil {
		return nil, nil, 0, err
	}
	setting := configure.GetSettingNotNil()
	targets, skipped, err := snapshotLatencyTargetsLocked(ctx, which, setting, writeBack || revision == "")
	return targets, setting, skipped, err
}

func snapshotLatencyTargetsLocked(ctx context.Context, which []*configure.Which, setting *configure.Setting, requireUnique bool) ([]latencyTarget, int, error) {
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
		// A revision-checked, read-only diagnostic identifies a row by its
		// position. Only writes (or legacy unversioned selections) need a
		// unique connection identity across the source.
		if !ok || requireUnique && counts[row.identity] != 1 {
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
	var saved []int
	for idx, target := range targets {
		matches := current[target.identity]
		if len(matches) != 1 || v2ray.EffectiveBackend(target.node, defaults) != target.backend {
			continue
		}
		r := matches[0]
		if target.automatic && !r.eligible {
			continue
		}
		w := target.which
		meta, err := json.Marshal(configure.LatencyMeta{Kind: "http", Backend: target.backend, MeasuredAt: time.Now().Unix(), CustomTarget: target.customTarget})
		if err != nil {
			return nil, err
		}
		w.Sub, w.ID = r.position.sub, r.position.index
		if _, err = tx.ExecContext(ctx, `UPDATE servers SET config_json=json_set(json_remove(config_json,'$.backendChanged','$.dnsChanged'),'$.latency',?,'$.latencyMeta',json(?)) WHERE id=?`, w.Latency, string(meta), r.rowID); err != nil {
			return nil, err
		}
		result = append(result, &w)
		saved = append(saved, idx)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	for _, index := range saved {
		targets[index].saved = true
	}
	return result, nil
}

// Probe candidates have no stable row number. Resolve identity, policy and
// backend in one snapshot and reject both duplicates and stale candidates.
func snapshotProbeRefs(ctx context.Context, refs []probeRef) ([]latencyTarget, *configure.Setting, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	setting := configure.GetSettingNotNil()
	tx, err := db.GetDB().BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	ids := []int64{}
	seen := map[int64]bool{}
	for _, ref := range refs {
		id := ref.identity.subscription
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	rows, err := latencyRows(ctx, tx, nil, ids, true)
	if err != nil {
		return nil, nil, err
	}
	unique := map[latencyIdentity]*latencyRow{}
	for i := range rows {
		key := rows[i].identity
		if _, ok := unique[key]; ok {
			unique[key] = nil
		} else {
			unique[key] = &rows[i]
		}
	}
	targets := make([]latencyTarget, 0, len(refs))
	for _, ref := range refs {
		row := unique[ref.identity]
		if row == nil || !row.eligible || v2ray.EffectiveBackend(row.server.ServerObj, setting) != ref.backend {
			continue
		}
		delete(unique, ref.identity)
		targets = append(targets, latencyTarget{identity: ref.identity, backend: ref.backend, automatic: true, node: row.server.ServerObj, dns: row.dns,
			which: configure.Which{TYPE: row.position.kind, Sub: row.position.sub, ID: row.position.index}})
	}
	return targets, setting, nil
}
