package service

import (
	"errors"
	"fmt"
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
	if setting == nil {
		return errors.New("missing settings")
	}
	previous := GetSetting()
	if setting.RoutingRules == nil {
		setting.RoutingRules = previous.RoutingRules
	} else if routingRulesRevision(setting.RoutingRules) != routingRulesRevision(previous.RoutingRules) {
		for _, r := range previous.RoutingRules {
			if r.Enabled != nil || len(r.Source) > 0 || len(r.InboundTag) > 0 {
				return ErrRoutingRulesChanged
			}
		}
		if err := configure.ValidateRoutingRules(setting.RoutingRules); err != nil {
			return err
		}
	}
	if err := setting.Validate(); err != nil {
		return err
	}
	if setting.LogLevel == "" {
		setting.LogLevel = conf.GetEnvironmentConfig().LogLevel
	}
	if !configure.IsValidWebdavConnectionMode(setting.WebdavConnectionMode) {
		return fmt.Errorf("invalid WebDAV connection mode")
	}
	if (setting.Transparent == configure.TransparentGfwlist || setting.RulePortMode == configure.GfwlistMode) && !asset.DoesV2rayAssetExist("LoyalsoldierSite.dat") {
		return fmt.Errorf("cannot find GFWList files. update GFWList and try again")
	}
	ipForwardWasOn := ipforward.IsIpForwardOn()
	defer func() {
		if err == nil {
			return
		}
		log.SetLogLevel(previous.LogLevel)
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
	log.SetLogLevel(setting.LogLevel)
	if err := persistAndApplySettingLocked(setting, previous); err != nil {
		return err
	}
	if conf.TickerUpdateGFWList != nil {
		if setting.GFWListAutoUpdateMode == configure.AutoUpdateAtIntervals {
			conf.TickerUpdateGFWList.Reset(configure.AutoUpdateInterval(setting.GFWListAutoUpdateIntervalHour))
		} else {
			conf.TickerUpdateGFWList.Reset(24 * time.Hour * 365 * 100)
		}
	}
	if conf.TickerUpdateSubscription != nil {
		if setting.SubscriptionAutoUpdateMode == configure.AutoUpdateAtIntervals {
			conf.TickerUpdateSubscription.Reset(configure.AutoUpdateInterval(setting.SubscriptionAutoUpdateIntervalHour))
		} else {
			conf.TickerUpdateSubscription.Reset(24 * time.Hour * 365 * 100)
		}
	}
	return
}

// The caller holds membershipMu while publishing or restoring the settings and core.
func persistAndApplySettingLocked(setting, previous *configure.Setting) (err error) {
	wasRunning := v2ray.ProcessManager.Running()
	if err := configure.SetSetting(setting); err != nil {
		return err
	}
	if !wasRunning || configure.GetConnectedServers().Len() == 0 {
		return nil
	}
	if err := v2ray.UpdateV2RayConfig(); err != nil {
		err = errors.Join(fmt.Errorf("invalid config: %w", err), configure.SetSetting(previous))
		if !v2ray.ProcessManager.Running() {
			err = errors.Join(err, v2ray.UpdateV2RayConfig())
		}
		return err
	}
	return nil
}
