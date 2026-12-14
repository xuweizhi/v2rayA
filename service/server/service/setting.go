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
	s := configure.GetSettingNotNil()
	if s == nil {
		s = configure.NewSetting()
		_ = configure.SetSetting(s)
	}
	if s.LogLevel == "" {
		s.LogLevel = conf.GetEnvironmentConfig().LogLevel
	}
	return s
}

func UpdateSetting(setting *configure.Setting) (err error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	return updateSettingLocked(setting)
}

// PatchSetting applies just the fields edited by a single dialog. Reading and
// merging under the same lock prevents a concurrent save from being undone.
func PatchSetting(patch json.RawMessage) (bool, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	patch = bytes.TrimSpace(patch)
	if len(patch) == 0 || patch[0] != '{' {
		return false, errors.New("invalid settings patch")
	}
	next := GetSetting()
	if err := json.Unmarshal(patch, next); err != nil {
		return false, errors.New("invalid settings patch")
	}
	if next.WebdavConnectionMode != "" && !configure.IsValidWebdavConnectionMode(next.WebdavConnectionMode) {
		return false, errors.New("invalid WebDAV connection mode")
	}
	configure.MigrateSetting(next)
	if next.MuxOn == configure.Yes && (next.Mux < 1 || next.Mux > 1024) {
		return false, errors.New("mux should be between 1 and 1024")
	}
	return next.Novice, updateSettingLocked(next)
}

func updateSettingLocked(setting *configure.Setting) (err error) {
	if setting == nil {
		return errors.New("missing settings")
	}
	previous := GetSetting()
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
			return nil
		}
		if reflect.DeepEqual(proxySettings(*setting), proxySettings(*previous)) {
			if err := configure.SetSetting(setting); err != nil {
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

// Only exclude values consumed outside the proxy. New settings continue to
// require a reload by default.
func proxySettings(s configure.Setting) configure.Setting {
	s.Novice, s.AutoBackup = false, false
	s.WebdavUrl, s.WebdavUsername, s.WebdavPassword, s.WebdavConnectionMode = "", "", "", ""
	s.ProxyModeWhenSubscribe = ""
	s.GFWListAutoUpdateMode, s.GFWListAutoUpdateIntervalHour = "", 0
	s.SubscriptionAutoUpdateMode, s.SubscriptionAutoUpdateIntervalHour = "", 0
	return s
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

// The caller holds membershipMu while publishing or restoring the settings and core.
func persistAndApplySettingLocked(setting, previous *configure.Setting) error {
	wasRunning := v2ray.ProcessManager.Running()
	rollback, err := configure.PublishSetting(setting, previous)
	if err != nil {
		return err
	}
	if !wasRunning || configure.GetConnectedServers().Len() == 0 {
		return nil
	}
	if err := v2ray.UpdateV2RayConfig(); err != nil {
		err = errors.Join(fmt.Errorf("invalid config: %w", err), rollback())
		if !v2ray.ProcessManager.Running() {
			err = errors.Join(err, v2ray.UpdateV2RayConfig())
		}
		return err
	}
	return nil
}
