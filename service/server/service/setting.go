package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/ipforward"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

func GetSetting() *configure.Setting {
	s, _ := readSetting()
	return s
}

func readSetting() (*configure.Setting, error) {
	s, err := configure.ReadSetting()
	if s.LogLevel == "" {
		s.LogLevel = conf.GetEnvironmentConfig().LogLevel
	}
	if err != nil {
		return s, errors.New("cannot read stored settings")
	}
	return s, nil
}

func UpdateSetting(setting *configure.Setting) (err error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	return updateSettingLocked(setting)
}

// PatchSetting applies just the fields edited by a single dialog. Reading and
// merging under the same lock prevents a concurrent save from being undone.
func PatchSetting(patch json.RawMessage) (bool, error) {
	return applySettingsJSON(patch, true)
}

func ReplaceSetting(raw json.RawMessage) error {
	_, err := applySettingsJSON(raw, false)
	return err
}

func applySettingsJSON(raw json.RawMessage, patch bool) (bool, error) {
	// encoding/json ignores null for scalar fields. Only an absent key may
	// inherit the saved value, including for PUTs sent by older clients.
	var fields struct {
		Route    json.RawMessage `json:"transparentRouteOnly"`
		Preserve json.RawMessage `json:"preserveResolvConf"`
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &fields) != nil ||
		bytes.Equal(fields.Route, []byte("null")) || bytes.Equal(fields.Preserve, []byte("null")) {
		return false, errors.New("invalid settings request")
	}
	membershipMu.Lock()
	defer membershipMu.Unlock()
	next, err := readSetting()
	if err != nil {
		return false, err
	}
	if !patch {
		next = &configure.Setting{TransparentRouteOnly: next.TransparentRouteOnly, PreserveResolvConf: next.PreserveResolvConf}
	}
	if err := json.Unmarshal(raw, next); err != nil || next.TransparentRouteOnly == "" {
		return false, errors.New("invalid settings request")
	}
	if err := migrateAndValidateSetting(next); err != nil {
		return false, err
	}
	return next.Novice, updateSettingLocked(next)
}

func migrateAndValidateSetting(s *configure.Setting) error {
	if s.WebdavConnectionMode != "" && !configure.IsValidWebdavConnectionMode(s.WebdavConnectionMode) {
		return errors.New("invalid WebDAV connection mode")
	}
	configure.MigrateSetting(s)
	if s.MuxOn == configure.Yes && (s.Mux < 1 || s.Mux > 1024) {
		return errors.New("mux should be between 1 and 1024")
	}
	return s.Validate()
}

func updateSettingLocked(setting *configure.Setting) (err error) {
	if setting == nil {
		return errors.New("missing settings")
	}
	previous, err := readSetting()
	if err != nil {
		return err
	}
	// Only UpdateRoutingRules may change the rules; it requires a revision,
	// including after the last rule has been deleted.
	if setting.RoutingRules != nil && routingRulesRevision(setting.RoutingRules) != routingRulesRevision(previous.RoutingRules) {
		return ErrRoutingRulesChanged
	}
	setting.RoutingRules = previous.RoutingRules
	if err := setting.Validate(); err != nil {
		return err
	}
	if setting.LogLevel == "" {
		setting.LogLevel = conf.GetEnvironmentConfig().LogLevel
	}
	if !configure.IsValidWebdavConnectionMode(setting.WebdavConnectionMode) {
		return fmt.Errorf("invalid WebDAV connection mode")
	}
	// A duplicate PUT must leave existing connections, forwarding and timers
	// untouched. Separately saved rule edits may still need to be applied.
	if !v2ray.ProcessManager.GetRunningTemplate().HasPendingRuleChanges() {
		if reflect.DeepEqual(setting, previous) {
			if setting.PreserveResolvConf && v2ray.SystemResolverStatus() == "recoveryFailed" {
				return v2ray.ProcessManager.PublishResolverPolicy(true, true, func() error { return nil })
			}
			return nil
		}
		if reflect.DeepEqual(v2ray.CoreSettings(*setting), v2ray.CoreSettings(*previous)) {
			if err := saveWithResolverPolicy(setting, previous, true, func() error {
				return configure.SetSetting(setting)
			}); err != nil {
				return err
			}
			updateSettingTimers(setting, previous)
			AutoBackup()
			return nil
		}
	}
	if (setting.Transparent == configure.TransparentGfwlist || setting.RulePortMode == configure.GfwlistMode) && !asset.DoesV2rayAssetExist("LoyalsoldierSite.dat") {
		return fmt.Errorf("cannot find GFWList files. update GFWList and try again")
	}
	if setting.TransparentType != previous.TransparentType || setting.Transparent != previous.Transparent {
		if err := v2ray.ValidateDNSRules(configure.GetDnsRulesNotNil(), setting); err != nil {
			return err
		}
	}
	ipForwardWasOn := ipforward.IsIpForwardOn()
	levelChanged := setting.LogLevel != previous.LogLevel
	defer func() {
		if err == nil {
			return
		}
		if levelChanged {
			log.SetLogLevel(previous.LogLevel)
		}
		if ipforward.IsIpForwardOn() != ipForwardWasOn {
			err = errors.Join(err, ipforward.WriteIpForward(ipForwardWasOn))
		}
	}()
	if setting.IpForward != ipforward.IsIpForwardOn() {
		e := ipforward.WriteIpForward(setting.IpForward)
		if e != nil {
			log.Warn("UpdateSetting: %v", e)
		}
	}
	if levelChanged {
		log.SetLogLevel(setting.LogLevel)
	}
	if err := persistAndApplySettingLocked(setting, previous); err != nil {
		return err
	}
	updateSettingTimers(setting, previous)
	AutoBackup()
	return nil
}

func updateSettingTimers(setting, previous *configure.Setting) {
	if conf.TickerUpdateGFWList != nil && (setting.GFWListAutoUpdateMode != previous.GFWListAutoUpdateMode ||
		setting.GFWListAutoUpdateIntervalHour != previous.GFWListAutoUpdateIntervalHour) {
		if setting.GFWListAutoUpdateMode == configure.AutoUpdateAtIntervals {
			conf.TickerUpdateGFWList.Reset(configure.AutoUpdateInterval(setting.GFWListAutoUpdateIntervalHour))
		} else {
			conf.TickerUpdateGFWList.Reset(24 * time.Hour * 365 * 100)
		}
	}
	if conf.TickerUpdateSubscription != nil && (setting.SubscriptionAutoUpdateMode != previous.SubscriptionAutoUpdateMode ||
		setting.SubscriptionAutoUpdateIntervalHour != previous.SubscriptionAutoUpdateIntervalHour) {
		if setting.SubscriptionAutoUpdateMode == configure.AutoUpdateAtIntervals {
			conf.TickerUpdateSubscription.Reset(configure.AutoUpdateInterval(setting.SubscriptionAutoUpdateIntervalHour))
		} else {
			conf.TickerUpdateSubscription.Reset(24 * time.Hour * 365 * 100)
		}
	}
}

func saveWithResolverPolicy(next, previous *configure.Setting, live bool, save func() error) error {
	if next.PreserveResolvConf != previous.PreserveResolvConf || next.PreserveResolvConf && v2ray.SystemResolverStatus() == "recoveryFailed" {
		return v2ray.ProcessManager.PublishResolverPolicy(next.PreserveResolvConf, live, save)
	}
	return save()
}

// The caller holds membershipMu while publishing or restoring the settings and core.
func persistAndApplySettingLocked(setting, previous *configure.Setting) error {
	wasRunning := v2ray.ProcessManager.Running()
	var rollback func() error
	err := saveWithResolverPolicy(setting, previous, false, func() (err error) {
		rollback, err = configure.PublishSetting(setting, previous)
		return err
	})
	if err != nil {
		return err
	}
	if !wasRunning || configure.GetConnectedServers().Len() == 0 {
		return nil
	}
	if err := v2ray.UpdateV2RayConfig(); err != nil {
		err = errors.Join(fmt.Errorf("invalid config: %w", err), saveWithResolverPolicy(previous, setting, true, rollback))
		if !v2ray.ProcessManager.Running() {
			err = errors.Join(err, v2ray.UpdateV2RayConfig())
		}
		return err
	}
	return nil
}
