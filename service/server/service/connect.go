package service

import (
	"errors"
	"fmt"

	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/ipforward"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

var V2OnlyFeatureError = fmt.Errorf("v2fly/v2ray-core only feature")

func StopV2ray() (err error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	manualStopSeq++
	v2ray.ProcessManager.Stop(true)
	return nil
}
func StartV2ray() (err error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	if err = checkSupport(nil); err != nil {
		return err
	}
	//configure the ip forward
	setting := GetSetting()
	if setting.IpForward != ipforward.IsIpForwardOn() {
		e := ipforward.WriteIpForward(setting.IpForward)
		if e != nil {
			log.Warn("Connect: %v", e)
		}
	}
	if css := configure.GetConnectedServers(); css.Len() == 0 {
		return fmt.Errorf("failed: no server is selected. please select at least one server")
	}
	return v2ray.UpdateV2RayConfig()
}

func Disconnect(which configure.Which, clearOutbound bool) error {
	return DisconnectAtRevision(which, clearOutbound, "")
}

func DisconnectAtRevision(which configure.Which, clearOutbound bool, revision string) error {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	if err := checkNodesRevision(revision); err != nil {
		return err
	}
	if which.Outbound == "" {
		which.Outbound = "proxy"
	}
	if configure.GetOutboundSetting(which.Outbound).MemberRule != nil {
		return fmt.Errorf("turn off automatic group membership before editing members")
	}
	if err := disconnect(which, clearOutbound); err != nil {
		return err
	}
	if which.Outbound == configure.DefaultOutboundName {
		proxySelectionSeq++
	}
	return nil
}

// ActiveOutbound waits for any in-progress switch (including rollback).
func ActiveOutbound() string {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	return configure.GetActiveOutbound()
}

func SwitchActiveOutbound(group string) error {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	if !outboundExists(group) || configure.GetConnectedServersByOutbound(group).Len() == 0 {
		return fmt.Errorf("select at least one node in group %q before switching to it", group)
	}
	previous := configure.GetPreferredOutbound()
	if previous == group {
		return nil
	}
	const key = "system:activeOutbound"
	return applyOutboundState(map[string]any{key: group}, map[string]any{key: previous})
}

// DeleteOutbound serializes removal with timer-driven membership refreshes.
func DeleteOutbound(group string) error {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	if err := configure.CheckOutboundDependencies(group); err != nil {
		return err
	}
	if configure.GetConnectedServersByOutbound(group).Len() > 0 {
		if err := disconnect(configure.Which{Outbound: group}, true); err != nil {
			return err
		}
	}
	return configure.RemoveOutbound(group)
}

func disconnect(which configure.Which, clearOutbound bool) (err error) {
	if which.Outbound == "" {
		which.Outbound = "proxy"
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("failed to disconnect: %w", err)
		}
	}()
	lastConnected := configure.GetConnectedServersByOutbound(which.Outbound)
	wasRunning := v2ray.ProcessManager.Running()
	if clearOutbound {
		err = configure.ClearConnects(which.Outbound)
	} else {
		err = configure.RemoveConnect(which)
	}
	if err != nil {
		return
	}
	//update the v2ray config and restart v2ray
	if wasRunning {
		defer func() {
			if err != nil {
				err = errors.Join(err, restoreOutboundConnections(which.Outbound, lastConnected))
				if !v2ray.ProcessManager.Running() {
					err = errors.Join(err, v2ray.UpdateV2RayConfig())
				}
			}
		}()
		if err = v2ray.UpdateV2RayConfig(); err != nil {
			return
		}
	}
	return
}

func checkAssetsExist(setting *configure.Setting) error {
	if !asset.DoesV2rayAssetExist("geoip.dat") || !asset.DoesV2rayAssetExist("geosite.dat") {
		return fmt.Errorf("geoip.dat or geosite.dat file does not exists")
	}
	if setting.RulePortMode == configure.GfwlistMode || setting.Transparent == configure.TransparentGfwlist {
		if !asset.DoesV2rayAssetExist("LoyalsoldierSite.dat") {
			return fmt.Errorf("GFWList file does not exists. Try updating GFWList please")
		}
	}
	return nil
}

func checkSupport(toAppend []*configure.Which) (err error) {
	setting := GetSetting()
	if err = checkAssetsExist(setting); err != nil {
		return err
	}
	// Both v2ray-core and xray-core support load balancing now
	// No need to restrict multiple servers for any core type
	return nil
}

func Connect(which *configure.Which) error {
	return ConnectAtRevision(which, "")
}

// Check the revision and resolve positional IDs in the same critical section.
// A source can publish a different list before its whole batch completes.
func ConnectAtRevision(which *configure.Which, revision string) error {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	if err := checkNodesRevision(revision); err != nil {
		return err
	}
	if err := connect(which); err != nil {
		return err
	}
	if which.Outbound == configure.DefaultOutboundName {
		proxySelectionSeq++
	}
	return nil
}

func connect(which *configure.Which) (err error) {
	log.Trace("Connect: begin")
	defer log.Trace("Connect: done")
	defer func() {
		if err != nil {
			err = fmt.Errorf("failed to connect: %w", err)
		}
	}()
	if which == nil {
		return fmt.Errorf("which can not be nil")
	}
	if which.Outbound == "" {
		which.Outbound = "proxy"
	}
	if configure.GetOutboundSetting(which.Outbound).MemberRule != nil {
		return fmt.Errorf("turn off automatic group membership before editing members")
	}
	if _, err = which.LocateServerRaw(); err != nil {
		return err
	}
	if !outboundExists(which.Outbound) {
		return fmt.Errorf("outbound %q does not exist", which.Outbound)
	}
	setting := GetSetting()
	if err = checkSupport([]*configure.Which{which}); err != nil {
		if !errors.Is(err, V2OnlyFeatureError) {
			return err
		}
		if err = configure.ClearConnects(which.Outbound); err != nil {
			return err
		}
	}
	//configure the ip forward
	if setting.IpForward != ipforward.IsIpForwardOn() {
		e := ipforward.WriteIpForward(setting.IpForward)
		if e != nil {
			log.Warn("Connect: %v", e)
		}
	}
	//locate server
	currentConnected := configure.GetConnectedServersByOutbound(which.Outbound)
	wasRunning := v2ray.ProcessManager.Running()
	defer func() {
		// if error occurs, restore the result of connecting
		if err != nil {
			err = errors.Join(err, restoreOutboundConnections(which.Outbound, currentConnected))
			if wasRunning && !v2ray.ProcessManager.Running() {
				err = errors.Join(err, v2ray.UpdateV2RayConfig())
			}
		}
	}()
	//save the result of connecting to database
	if err = configure.AddConnect(*which); err != nil {
		return
	}
	//update the v2ray config and start/restart v2ray.
	//UpdateV2RayConfig starts the core when it is not running, so a connect
	//request always takes effect instead of silently only saving the selection.
	if err = v2ray.UpdateV2RayConfig(); err != nil {
		return
	}
	return
}

func outboundExists(name string) bool {
	for _, group := range configure.GetOutbounds() {
		if group == name {
			return true
		}
	}
	return false
}

func restoreOutboundConnections(group string, previous *configure.Whiches) error {
	if previous.Len() == 0 {
		return configure.ClearConnects(group)
	}
	return configure.OverwriteConnects(previous)
}

// ReplaceOutboundConnections atomically replaces members of one outbound group.
// It updates v2ray config once after DB changes, and rolls back on failure.
func ReplaceOutboundConnections(outbound string, touches []configure.Which) error {
	return ReplaceOutboundConnectionsAtRevision(outbound, touches, "")
}

func ReplaceOutboundConnectionsAtRevision(outbound string, touches []configure.Which, revision string) (err error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	snapshot, err := checkedNodeSnapshot(revision)
	if err != nil {
		return err
	}
	log.Trace("ReplaceOutboundConnections: begin")
	defer log.Trace("ReplaceOutboundConnections: done")
	defer func() {
		if err != nil {
			err = fmt.Errorf("failed to replace outbound connections: %w", err)
		}
	}()

	if outbound == "" {
		outbound = "proxy"
	}

	if configure.GetOutboundSetting(outbound).MemberRule != nil {
		return fmt.Errorf("turn off automatic group membership before editing members")
	}
	if !outboundExists(outbound) {
		return fmt.Errorf("outbound %q does not exist", outbound)
	}

	// Normalize outbound and deduplicate touches.
	normalized := configure.NewWhiches(nil)
	seen := make(map[string]struct{})
	for i, wt := range touches {
		if wt.ID <= 0 {
			return fmt.Errorf("invalid touch id at index %d: %d", i, wt.ID)
		}
		switch wt.TYPE {
		case configure.ServerType:
			wt.Sub = 0
		case configure.SubscriptionServerType:
			if wt.Sub < 0 {
				return fmt.Errorf("invalid subscription index at index %d: %d", i, wt.Sub)
			}
		default:
			return fmt.Errorf("invalid touch type at index %d: %q", i, wt.TYPE)
		}
		if _, err := snapshot.Locate(&wt); err != nil {
			return err
		}
		wt.Outbound = outbound
		key := fmt.Sprintf("%s/%d/%d", wt.TYPE, wt.ID, wt.Sub)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		normalized.Add(wt)
	}

	backup := configure.GetConnectedServersByOutbound(outbound)
	if err := db.Set("outbound."+outbound, "connectedServers", normalized); err != nil {
		return err
	}
	if v2ray.ProcessManager.Running() {
		if err := v2ray.UpdateV2RayConfig(); err != nil {
			err = errors.Join(err, db.Set("outbound."+outbound, "connectedServers", backup))
			if !v2ray.ProcessManager.Running() {
				err = errors.Join(err, v2ray.UpdateV2RayConfig())
			}
			return err
		}
	}
	if outbound == configure.DefaultOutboundName {
		proxySelectionSeq++
	}

	return nil
}
