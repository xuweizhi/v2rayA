package v2ray

import (
	"fmt"
	"strconv"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

type serverInfo struct {
	Info         serverObj.ServerObj
	OutboundName string
	PluginPort   int
	NodeDNS      []string
}

func GroupWrapper(ps string) string {
	return fmt.Sprintf("『%v』", ps)
}

type ServerData struct {
	RawServerInfos          []serverInfo
	ServerInfos             []serverInfo
	OutboundName2Setting    map[string]configure.OutboundSetting
	Link2ServerInfos        map[string][]*serverInfo
	Link2ServerObj          map[string]serverObj.ServerObj
	OutboundName2ServerObjs map[string][]serverObj.ServerObj
}

func NewServerData(serverInfos []serverInfo) (serverData *ServerData) {
	// guarantee that an v2ray outbound is reusable for balancers
	var rawServerInfos = make([]serverInfo, len(serverInfos))
	copy(rawServerInfos, serverInfos)
	link2ServerInfos := make(map[string][]*serverInfo)
	link2ServerObj := make(map[string]serverObj.ServerObj)
	var links []string
	for i, info := range serverInfos {
		link := info.Info.ExportToURL()
		if _, exists := link2ServerObj[link]; !exists {
			links = append(links, link)
		}
		link2ServerObj[link] = info.Info
		link2ServerInfos[link] = append(link2ServerInfos[link], &serverInfos[i])
	}
	// make ps unique
	mPsRenaming := make(map[string]struct{})
	for _, link := range links {
		ps := link2ServerObj[link].GetName()
		cnt := 2
		for {
			if _, ok := mPsRenaming[ps]; !ok {
				mPsRenaming[ps] = struct{}{}
				link2ServerObj[link].SetName(ps)
				break
			}
			ps = fmt.Sprintf("%v(%v)", link2ServerObj[link].GetName(), strconv.Itoa(cnt))
			cnt++
		}
	}

	outboundName2ServerObjs := make(map[string][]serverObj.ServerObj)
	for _, link := range links {
		for _, oi := range link2ServerInfos[link] {
			outboundName2ServerObjs[oi.OutboundName] = append(outboundName2ServerObjs[oi.OutboundName], link2ServerObj[link])
		}
	}

	settings := make(map[string]configure.OutboundSetting)
	for outbound := range outboundName2ServerObjs {
		settings[outbound] = configure.GetOutboundSetting(outbound)
	}
	for outbound := range outboundName2ServerObjs {
		pre := settings[outbound].PreProxy
		if _, exists := settings[pre]; pre == "" || exists {
			continue
		}
		if rule := configure.GetOutboundSetting(pre).MemberRule; rule != nil {
			// An empty automatic group is still a configured destination. Its
			// chain ends here until it has an upstream node to dial again.
			settings[pre] = configure.OutboundSetting{MemberRule: rule}
		}
	}

	sd := &ServerData{
		RawServerInfos:          rawServerInfos,
		ServerInfos:             serverInfos,
		Link2ServerInfos:        link2ServerInfos,
		Link2ServerObj:          link2ServerObj,
		OutboundName2ServerObjs: outboundName2ServerObjs,
		OutboundName2Setting:    settings,
	}
	sd.registerReferencedEmptyGroups(configure.GetSettingNotNil())
	return sd
}

func (sd *ServerData) registerEmptyAutoGroup(name string) {
	if name == "" || name == "direct" || name == "block" {
		return
	}
	if _, exists := sd.OutboundName2Setting[name]; exists {
		return
	}
	if rule := configure.GetOutboundSetting(name).MemberRule; rule != nil {
		// An empty automatic group is still a configured destination. Registering
		// it lets applyPreProxies emit a blackhole outbound so dependent routes
		// fail closed instead of being dropped or falling through.
		sd.OutboundName2Setting[name] = configure.OutboundSetting{MemberRule: rule}
	}
}

func (sd *ServerData) registerReferencedEmptyGroups(setting *configure.Setting) {
	if sd == nil {
		return
	}
	if sd.OutboundName2Setting == nil {
		sd.OutboundName2Setting = make(map[string]configure.OutboundSetting)
	}
	if setting != nil {
		for _, r := range setting.RoutingRules {
			if r.Active() {
				sd.registerEmptyAutoGroup(r.Outbound)
			}
		}
	}
	for _, ci := range configure.GetCustomInbounds() {
		sd.registerEmptyAutoGroup(ci.Outbound)
	}
}

func (sd *ServerData) ServerObj2ServerInfos() map[serverObj.ServerObj][]*serverInfo {
	m := make(map[serverObj.ServerObj][]*serverInfo)
	for link, sObj := range sd.Link2ServerObj {
		m[sObj] = sd.Link2ServerInfos[link]
	}
	return m
}

func (sd *ServerData) Ps2OutboundNames() map[string][]string {
	ps2OutboundNames := make(map[string][]string)
	for outboundName, objs := range sd.OutboundName2ServerObjs {
		for _, vi := range objs {
			ps2OutboundNames[vi.GetName()] = append(ps2OutboundNames[vi.GetName()], outboundName)
		}
	}
	return ps2OutboundNames
}

// resolveEffectiveBackend returns the effective backend ("v2ray" or "") for a ServerObj.
// It checks the node's own backend setting first, then falls back to the system setting.
