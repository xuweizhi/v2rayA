package service

import (
	"strings"
	"testing"

	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
)

func TestUnchangedSettingDoesNotWrite(t *testing.T) {
	resetReviewDB(t)
	setting := configure.NewSetting()
	setting.RoutingRules = []configure.RoutingRuleItem{{Outbound: "direct", Domain: []string{"example.org"}}}
	if err := configure.SetSetting(setting); err != nil {
		t.Fatal(err)
	}
	// SetSetting uses INSERT OR REPLACE. Fail any attempted save so this
	// test also detects a needless write when the core is stopped.
	if _, err := db.GetDB().Exec(`CREATE TRIGGER reject_setting BEFORE INSERT ON system_config
		WHEN NEW.key = 'system:setting' BEGIN SELECT RAISE(ABORT, 'unexpected write'); END`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.GetDB().Exec("DROP TRIGGER reject_setting"); err != nil {
			t.Error(err)
		}
	})
	if err := UpdateSetting(GetSetting()); err != nil {
		t.Fatal(err)
	}
	legacy := GetSetting()
	legacy.RoutingRules = nil
	if err := UpdateSetting(legacy); err != nil {
		t.Fatal(err)
	}
	if len(legacy.RoutingRules) != 1 {
		t.Fatal("omitted routing rules were lost")
	}
	legacy.Novice = !legacy.Novice
	if err := UpdateSetting(legacy); err == nil || !strings.Contains(err.Error(), "unexpected write") {
		t.Fatalf("a changed preference must surface the write failure, got %v", err)
	}
}
