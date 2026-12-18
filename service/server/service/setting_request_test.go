package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

func TestMigrateAndValidateSettingDefaultsMissingWebdavMode(t *testing.T) {
	setting := configure.NewSetting()
	setting.WebdavConnectionMode = ""

	if err := migrateAndValidateSetting(setting); err != nil {
		t.Fatalf("migrateAndValidateSetting() error = %v", err)
	}
	if setting.WebdavConnectionMode != configure.WebdavConnectionFollowSubscription {
		t.Fatalf("WebdavConnectionMode = %q, want %q", setting.WebdavConnectionMode, configure.WebdavConnectionFollowSubscription)
	}
}

func TestMigrateAndValidateSettingRejectsInvalidWebdavMode(t *testing.T) {
	setting := configure.NewSetting()
	setting.WebdavConnectionMode = configure.WebdavConnectionMode("unexpected")

	if err := migrateAndValidateSetting(setting); err == nil {
		t.Fatal("migrateAndValidateSetting() accepted an invalid WebDAV connection mode")
	}
}

// PUT from a pre-option Web UI must not silently turn file writes back on.
func TestSettingPolicyRoundTrip(t *testing.T) {
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	lite := env.Lite
	env.Lite = true
	t.Cleanup(func() { env.Lite = lite })
	s := GetSetting()
	if s.TransparentRouteOnly != configure.TransparentRouteInherit || s.PreserveResolvConf {
		t.Fatalf("unexpected defaults")
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]json.RawMessage
	if err = json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	delete(legacy, "transparentRouteOnly")
	delete(legacy, "preserveResolvConf")
	old, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PatchSetting([]byte(`{"transparentRouteOnly":"routeOnly","preserveResolvConf":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceSetting(old); err != nil {
		t.Fatal(err)
	}
	if _, err := PatchSetting([]byte(`{"novice":true}`)); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{`{"transparentRouteOnly":""}`, `{"transparentRouteOnly":"all"}`, `{"transparentRouteOnly":false}`, `{"transparentRouteOnly":null}`, `{"preserveResolvConf":null}`, `{"preserveResolvConf":"false"}`, `null`} {
		if _, err := PatchSetting([]byte(invalid)); err == nil {
			t.Errorf("PATCH accepted %s", invalid)
		}
		if err := ReplaceSetting([]byte(invalid)); err == nil {
			t.Errorf("PUT accepted %s", invalid)
		}
	}
	got := GetSetting()
	if got.TransparentRouteOnly != configure.TransparentRouteOnly || !got.PreserveResolvConf {
		t.Fatal("policy lost after legacy PUT, partial PATCH or rejected save")
	}
	if err := ReplaceSetting(raw); err != nil {
		t.Fatal(err)
	}
	got = GetSetting()
	if got.TransparentRouteOnly != configure.TransparentRouteInherit || got.PreserveResolvConf {
		t.Fatal("explicit reset ignored")
	}
}

func TestSettingEffectiveTransparentMode(t *testing.T) {
	s := configure.NewSetting()
	s.TransparentType = configure.TransparentTun
	s.Transparent = configure.TransparentProxy
	s.RouteOnly = true
	a := v2ray.CoreSettings(*s)
	s.TransparentRouteOnly = configure.TransparentRouteOnly
	b := v2ray.CoreSettings(*s)
	if a.TransparentRouteOnly != b.TransparentRouteOnly {
		t.Error("equivalent override forces reload")
	}
	s.RouteOnly = false
	if v2ray.CoreSettings(*s).TransparentRouteOnly == configure.TransparentRouteInherit {
		t.Error("active override lost")
	}
	s.InboundSniffing = configure.InboundSniffingDisable
	if v2ray.CoreSettings(*s).TransparentRouteOnly != configure.TransparentRouteInherit {
		t.Error("disabled override forces reload")
	}
}

// Swap actual SQLite backups using the startup path in a second directory.
// Exercise a missing key, an explicit false, and the opt-in protection value.
func TestSettingsBackupRestoreCompatibility(t *testing.T) {
	for _, kind := range []string{"legacy", "disabled", "enabled"} {
		t.Run(kind, func(t *testing.T) {
			resetReviewDB(t)
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			input := configure.NewSetting()
			input.AutoBackup = false
			input.TproxyExcludedInterfaces = ""
			input.DnsCacheEnabled = false
			input.PreserveResolvConf = kind == "enabled"
			input.TransparentRouteOnly = configure.TransparentRouteOverride
			off := false
			input.RoutingRules = []configure.RoutingRuleItem{{Enabled: &off, Network: "tcp", Outbound: "unavailable"}}
			check(configure.SetSetting(input))
			if kind == "legacy" {
				_, err := db.GetDB().Exec("UPDATE system_config SET value=json_remove(value,'$.preserveResolvConf','$.transparentRouteOnly') WHERE key='system:setting'")
				check(err)
				input.TransparentRouteOnly = configure.TransparentRouteInherit
			}
			item, err := CreateBackup()
			check(err)
			path, err := BackupPath(item.Name)
			check(err)
			data, err := os.ReadFile(path)
			check(err)
			dir := t.TempDir()
			restoreFixture(t, filepath.Join(dir, "v2raya.db"), "old")
			check(os.WriteFile(stageRestore(t, dir), data, 0600))
			check(applyPendingRestore(dir))
			check(db.Close())
			env := conf.GetEnvironmentConfig()
			old := env.Config
			env.Config = dir
			defer func() { err := db.Close(); env.Config = old; check(err) }()
			actual, err := configure.ReadSetting()
			check(err)
			if actual.PreserveResolvConf != input.PreserveResolvConf || actual.TransparentRouteOnly != input.TransparentRouteOnly || actual.DnsCacheEnabled || actual.TproxyExcludedInterfaces != "" || len(actual.RoutingRules) != 1 || actual.RoutingRules[0].Enabled == nil || *actual.RoutingRules[0].Enabled {
				t.Fatal("restored policy, cleared interfaces, DNS boolean or disabled rule changed")
			}
		})
	}
}
