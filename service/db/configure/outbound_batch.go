package configure

import (
	"database/sql"
	"fmt"
	"strings"

	jsoniter "github.com/json-iterator/go"
	"github.com/v2rayA/v2rayA/db"
)

// InsertOutboundGroups and its compensating transaction are called under
// the membership lock. Refuse to replace even orphaned settings.
type NewOutboundGroup struct {
	Name    string
	Setting OutboundSetting
	Members *Whiches
}

func InsertOutboundGroups(groups []NewOutboundGroup, keepActive string) error {
	names := GetOutbounds()
	for _, group := range groups {
		if err := ValidateOutboundName(group.Name); err != nil {
			return err
		}
		for _, name := range names {
			if strings.EqualFold(name, group.Name) {
				return fmt.Errorf("outbound %q already exists", group.Name)
			}
		}
		names = append(names, group.Name)
	}
	return db.ReadModifyWrite(func(tx *sql.Tx) error {
		if keepActive != "" {
			value, err := jsoniter.MarshalToString(keepActive)
			if err != nil {
				return err
			}
			if _, err = tx.Exec("INSERT OR REPLACE INTO system_config (key,value) VALUES ('system:activeOutbound',?)", value); err != nil {
				return err
			}
		}
		for _, group := range groups {
			if _, err := tx.Exec("INSERT INTO outbound_names (name, sort) SELECT ?, COALESCE(MAX(sort), -1) + 1 FROM outbound_names", group.Name); err != nil {
				return err
			}
			put := func(key string, value any) error {
				b, err := jsoniter.MarshalToString(value)
				if err != nil {
					return err
				}
				_, err = tx.Exec("INSERT INTO system_config (key,value) VALUES (?,?)", "outbound."+group.Name+":"+key, b)
				return err
			}
			if err := put("setting", group.Setting); err != nil {
				return err
			}
			if group.Members != nil {
				if err := put("connectedServers", group.Members); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func RollbackNewOutboundGroups(groups []NewOutboundGroup, keepActive string) error {
	return db.ReadModifyWrite(func(tx *sql.Tx) error {
		if keepActive != "" {
			if _, err := tx.Exec("DELETE FROM system_config WHERE key='system:activeOutbound'"); err != nil {
				return err
			}
		}
		for _, group := range groups {
			bucket := "outbound." + group.Name + ":"
			if _, err := tx.Exec("DELETE FROM system_config WHERE key IN (?, ?)", bucket+"setting", bucket+"connectedServers"); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM outbound_names WHERE name = ?", group.Name); err != nil {
				return err
			}
		}
		return nil
	})
}
