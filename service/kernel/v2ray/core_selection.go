package v2ray

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/mohae/deepcopy"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

// CoreSelection is an ordered view of the nodes used by a main core. It can
// refer to candidate rows that have not been published to SQLite.
type CoreSelection struct {
	infos     []serverInfo
	active    string
	exact     [32]byte
	effective [32]byte
	simple    bool
}

// CoreSettings returns a comparison key. Only exclude values consumed outside the proxy. New settings continue to
// require a reload by default.
func CoreSettings(s configure.Setting) configure.Setting {
	if s.InboundSniffing == configure.InboundSniffingDisable || s.InboundSniffing == "" {
		s.RouteOnly = false
		s.TransparentRouteOnly = configure.TransparentRouteInherit
	} else if EffectiveTransparentRouteOnly(&s) == s.RouteOnly {
		s.TransparentRouteOnly = configure.TransparentRouteInherit
	}
	s.PreserveResolvConf = false // applied independently under the lifecycle lock
	s.Novice, s.AutoBackup = false, false
	s.WebdavUrl, s.WebdavUsername, s.WebdavPassword, s.WebdavConnectionMode = "", "", "", ""
	s.ProxyModeWhenSubscribe = ""
	s.GFWListAutoUpdateMode, s.GFWListAutoUpdateIntervalHour = "", 0
	s.SubscriptionAutoUpdateMode, s.SubscriptionAutoUpdateIntervalHour = "", 0
	return s
}

func ReadCoreSelection(members *configure.Whiches, nodes configure.NodeSnapshot, active string) (*CoreSelection, error) {
	_, infos, err := connectedServerObjs(members, nodes)
	if err != nil {
		return nil, err
	}
	if len(infos) == 0 {
		return nil, NoConnectedServerErr
	}
	sel := &CoreSelection{infos: infos, active: active, simple: true}
	// The temporary API, probe and plugin ports have not been allocated yet.
	// Compare inputs to the generator, never two independently generated files.
	prefs, err := configure.ReadCorePreferences()
	if err != nil {
		return nil, err
	}
	*prefs.Setting = CoreSettings(*prefs.Setting)
	var accounts [][2]string
	if prefs.Ports.Vmess > 0 {
		accounts, err = configure.GetAccounts()
		if err != nil {
			return nil, err
		}
		slices.SortFunc(accounts, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	}
	groups := map[string]configure.OutboundSetting{}
	namesInOrder, err := configure.ReadOutbounds()
	if err != nil {
		return nil, err
	}
	for _, name := range namesInOrder {
		groups[name], err = configure.ReadOutboundSetting(name)
		if err != nil {
			return nil, err
		}
	}
	base := common.NewPreviewRevision("core-inputs")
	if err := json.NewEncoder(base).Encode([]any{
		active, groups, prefs, accounts, getSystemDnsServers(),
	}); err != nil {
		return nil, err
	}
	// Exact equality guards a prepared config across an unlocked preflight.
	// It includes display labels and positional references.
	exact := common.NewPreviewRevision("core-preflight")
	exact.Write(base.Sum(nil))
	if err = json.NewEncoder(exact).Encode([]any{members, infos}); err != nil {
		return nil, err
	}
	exact.Sum(sel.exact[:0])

	// Only static, single-member groups with unique names can ignore a label
	// change. Balanced groups and pre-proxies have tag and order dependencies.
	normalized := json.NewEncoder(base)
	used := make(map[string]bool, len(infos))
	names := make(map[string]bool, len(infos))
	for _, info := range infos {
		group := groups[info.OutboundName]
		name := info.Info.GetName()
		if used[info.OutboundName] || names[name] || group.MemberRule != nil || group.PreProxy != "" {
			sel.simple = false
			break
		}
		used[info.OutboundName] = true
		names[name] = true
		info.Info = deepcopy.Copy(info.Info).(serverObj.ServerObj)
		serverObj.NormalizeConnection(info.Info)
		if err := normalized.Encode(info); err != nil {
			return nil, err
		}
	}
	if sel.simple {
		base.Sum(sel.effective[:0])
	}
	return sel, nil
}

func (s *CoreSelection) SameInput(other *CoreSelection) bool {
	return s != nil && other != nil && s.exact == other.exact
}

func (s *CoreSelection) MatchesRunning(t *Template) bool {
	return s != nil && s.simple && t != nil && len(t.pluginManagers) == 0 && !t.HasPendingRuleChanges() && s.effective == t.selectionKey
}

func (s *CoreSelection) Template() (*Template, error) {
	return s.template(nil, nil, nil)
}

func (s *CoreSelection) template(setting *configure.Setting, preview *sitePreview, build ConfigureNode) (*Template, error) {
	// NewServerData may disambiguate duplicate names. Never point it at the
	// rows a caller will subsequently commit or restore.
	infos := slices.Clone(s.infos)
	objects := make([]serverObj.ServerObj, len(infos))
	for i := range infos {
		obj := deepcopy.Copy(infos[i].Info).(serverObj.ServerObj)
		objects[i] = obj
		infos[i].Info = obj
	}
	ports, err := findAvailablePluginPorts(objects)
	if err != nil {
		return nil, err
	}
	for index, port := range ports {
		infos[index].PluginPort = port
	}
	t, err := newTemplate(infos, setting, preview, s.active, build)
	if err != nil {
		return nil, err
	}
	if setting == nil && s.simple {
		t.selectionKey = s.effective
	}
	return t, nil
}
