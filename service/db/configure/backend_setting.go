package configure

import (
	"database/sql"

	jsoniter "github.com/json-iterator/go"
	"github.com/v2rayA/v2rayA/db"
)

// PublishSetting returns a compensating transaction for a failed core reload.
// The caller holds the same membership lock through application or rollback.
// Retain previous rows only while the affected backend is being applied.
func PublishSetting(next, previous *Setting) (func() error, error) {
	ss, trojan := next.SsBackend != previous.SsBackend, next.TrojanBackend != previous.TrojanBackend
	if !ss && !trojan {
		return func() error { return SetSetting(previous) }, SetSetting(next)
	}
	// Match the fallback cases in v2ray.EffectiveBackend. An explicit backend
	// overrides the system default, including when the old values were equal.
	const affected = ` WHERE COALESCE(json_extract(config_json,'$.serverObj.backend'),'')=''
        AND ((? AND json_extract(config_json,'$.serverObj.protocol') IN ('shadowsocks','ss'))
        OR (? AND json_extract(config_json,'$.serverObj.protocol') IN ('trojan','trojan-go')))`
	save := func(tx *sql.Tx, s *Setting) error {
		data, err := jsoniter.MarshalToString(s)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT OR REPLACE INTO system_config (key,value) VALUES ('system:setting',?)", data)
		return err
	}
	old := map[int64]string{}
	err := db.ReadModifyWrite(func(tx *sql.Tx) error {
		if err := save(tx, next); err != nil {
			return err
		}
		rows, err := tx.Query("SELECT id,config_json FROM servers"+affected, ss, trojan)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var raw string
			if err := rows.Scan(&id, &raw); err != nil {
				return err
			}
			old[id] = raw
		}
		if err := rows.Err(); err != nil {
			return err
		}
		// Also clear legacy numeric measurements without latencyMeta. Keep
		// the retest marker separate from any measurement shown to the user.
		_, err = tx.Exec(`UPDATE servers SET config_json=json_set(
           json_remove(config_json,'$.latencyMeta'),'$.latency','',
           '$.backendChanged', json('true'))`+affected, ss, trojan)
		return err
	})
	if err != nil {
		return nil, err
	}
	return func() error {
		return db.ReadModifyWrite(func(tx *sql.Tx) error {
			if err := save(tx, previous); err != nil {
				return err
			}
			for id, raw := range old {
				if _, err := tx.Exec("UPDATE servers SET config_json=? WHERE id=?", raw, id); err != nil {
					return err
				}
			}
			return nil
		})
	}, nil
}
