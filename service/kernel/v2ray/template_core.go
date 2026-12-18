package v2ray

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	jsoniter "github.com/json-iterator/go"
	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"github.com/v2rayA/v2rayA/kernel/v2ray/where"
)

type Template struct {
	Log       *coreObj.Log             `json:"log,omitempty"`
	Inbounds  []coreObj.Inbound        `json:"inbounds"`
	Outbounds []coreObj.OutboundObject `json:"outbounds"`
	Routing   struct {
		DomainStrategy string                `json:"domainStrategy"`
		DomainMatcher  string                `json:"domainMatcher,omitempty"`
		Rules          []coreObj.RoutingRule `json:"rules"`
		Balancers      []coreObj.Balancer    `json:"balancers,omitempty"`
	} `json:"routing"`
	DNS              *coreObj.DNS              `json:"dns,omitempty"`
	MultiObservatory *coreObj.MultiObservatory `json:"multiObservatory,omitempty"`
	Observatory      *coreObj.ObservatoryItem  `json:"observatory,omitempty"`
	API              *coreObj.APIObject        `json:"api,omitempty"`
	Policy           *coreObj.Policy           `json:"policy,omitempty"`
	Stats            *coreObj.Stats            `json:"stats,omitempty"`
	// DnsModuleConfig 是新 DNS 模块的配置，由 v2raya-core 启动时解析并启动 DNS 监听器。
	DnsModuleConfig json.RawMessage `json:"dns_module,omitempty"`

	Variant            where.Variant      `json:"-"`
	CoreVersion        string             `json:"-"`
	OutboundTags       []string           `json:"-"`
	ApiCloses          []func()           `json:"-"`
	ApiPort            int                `json:"-"`
	Setting            *configure.Setting `json:"-"`
	ProbePorts         map[string]int     `json:"-"`
	ProbePaths         map[string]string  `json:"-"`
	ProbeRotating      map[string]bool    `json:"-"`
	observatoryTags    []string
	editorRules        editorRules
	preview            *sitePreview
	selectionKey       [32]byte
	preparedConfig     []byte
	pluginManagers     []pluginManagerNode
	outboundNames      []string
	defaultProxyTag    string
	LogicalInboundTags map[string]string `json:"-"` // emitted IP-family tags to configured names
	internalRoutes     []coreObj.RoutingRule
	probeReservations  []net.Listener
	serverInfoMap      map[string]*serverInfo `json:"-"` // outbound tag -> server info
	closeOnce          sync.Once
}

// These three editors persist their changes separately. The settings dialog
// applies them together, even when the main settings themselves did not change.
// Keep the snapshot private to the template that actually started.
type editorRules struct {
	routingA        string
	domainsExcluded []string
	whiteIPs        configure.TproxyWhiteIpGroups
}

func usesIPWhitelist(s *configure.Setting) bool {
	return IsTransparentOn(s) && (s.TransparentType == configure.TransparentRedirect || s.TransparentType == configure.TransparentTproxy)
}

func (t *Template) HasPendingRuleChanges() bool {
	if t == nil || t.Setting == nil {
		return false
	}
	s, applied := t.Setting, t.editorRules
	if s.RulePortMode == configure.RoutingAMode && applied.routingA != configure.GetRoutingA() {
		return true
	}
	if s.InboundSniffing != "" && s.InboundSniffing != configure.InboundSniffingDisable &&
		!slices.Equal(applied.domainsExcluded, splitNonEmptyLines(configure.GetDomainsExcluded())) {
		return true
	}
	if usesIPWhitelist(s) {
		current := configure.GetTproxyWhiteIpGroups()
		return !slices.Equal(applied.whiteIPs.CountryCodes, current.CountryCodes) ||
			!slices.Equal(applied.whiteIPs.CustomIps, current.CustomIps)
	}
	return false
}

func (t *Template) Close() error {
	if t == nil {
		return nil
	}
	t.closeOnce.Do(func() {
		closes := t.ApiCloses
		t.ApiCloses = nil
		for _, f := range closes {
			if f != nil {
				f()
			}
		}
	})
	return nil
}

func NewTemplate(serverInfos []serverInfo, setting *configure.Setting) (t *Template, err error) {
	return newTemplate(serverInfos, setting, nil, configure.GetActiveOutbound(), nil)
}

func newTemplate(serverInfos []serverInfo, setting *configure.Setting, preview *sitePreview, active string, build ConfigureNode) (t *Template, err error) {
	serverData := NewServerData(serverInfos)
	if setting != nil {
		setting.FillEmpty()
	} else {
		setting = configure.GetSettingNotNil()
	}
	serverData.registerReferencedEmptyGroups(setting)

	var tmplJson Template
	// read template json
	raw := []byte(TemplateJson)
	err = jsoniter.Unmarshal(raw, &tmplJson)
	if err != nil {
		return nil, fmt.Errorf("error occurs while reading template json, please check whether templateJson variable is correct json format")
	}
	tmplJson.Variant, tmplJson.CoreVersion, _ = where.GetV2rayServiceVersion()
	t = &tmplJson
	t.preview = preview
	defer t.releaseProbeReservations()
	defer func(tmpl *Template) {
		if err != nil {
			_ = tmpl.Close()
		}
	}(t)
	t.Setting = setting
	if usesIPWhitelist(setting) {
		t.editorRules.whiteIPs = configure.GetTproxyWhiteIpGroups()
	}
	// log
	logLevel := setting.LogLevel
	if logLevel == "" {
		logLevel = conf.GetEnvironmentConfig().LogLevel
	}
	logLevel = strings.ToLower(logLevel)
	t.Log = new(coreObj.Log)
	switch logLevel {
	case "trace", "debug":
		t.Log.Loglevel = "debug"
		t.Log.Access = ""
		t.Log.Error = ""
	case "info":
		t.Log.Loglevel = "info"
		t.Log.Access = ""
		t.Log.Error = "none"
	case "warn", "warning":
		t.Log.Loglevel = "warning"
		t.Log.Access = "none"
		t.Log.Error = ""
	case "error":
		t.Log.Loglevel = "error"
		t.Log.Access = "none"
		t.Log.Error = ""
	default:
		t.Log = nil
	}
	// resolve Outbounds
	_, outboundTags, err := t.resolveOutbounds(serverData, build)
	if err != nil {
		return nil, err
	}
	t.OutboundTags = outboundTags
	t.outboundNames = make([]string, len(serverData.ServerInfos))
	for i, info := range serverData.ServerInfos {
		t.outboundNames[i] = info.OutboundName
	}
	t.defaultProxyTag = active
	if len(serverData.OutboundName2ServerObjs[t.defaultProxyTag]) == 0 {
		// A refresh can empty the selected group. Never send its traffic via another exit.
		t.defaultProxyTag = "block"
	}
	if err = t.applyPreProxies(serverData); err != nil {
		return nil, err
	}

	//set inbound ports according to the setting
	if err = t.setInbound(setting); err != nil {
		return nil, err
	}
	if err = t.addProbeInbounds(serverData); err != nil {
		return nil, err
	}
	// When TinyTun is active it handles DNS routing natively; v2ray only forwards traffic.
	// Skip the DNS module for that mode.
	isTinyTunMode := setting.TransparentType == configure.TransparentTun && IsTransparentOn(setting)
	if isTinyTunMode {
		for _, info := range serverInfos {
			if len(info.NodeDNS) > 0 && net.ParseIP(info.Info.GetHostname()) == nil {
				return nil, fmt.Errorf("subscription node DNS is not supported in TinyTun mode; disable it for this subscription or use redirect/tproxy")
			}
		}
	}
	if !isTinyTunMode {
		//生成新 DNS 模块配置
		if err = t.setDNS(serverInfos); err != nil {
			return nil, err
		}
	}
	// 路由域名匹配器
	t.Routing.DomainMatcher = "mph"
	//rule port routing
	if err = t.setRulePortRouting(); err != nil {
		return nil, err
	}
	//transparent routing
	if IsTransparentOn(setting) {
		if err = t.setTransparentRouting(); err != nil {
			return nil, err
		}
	}
	//set vmess inbound routing
	t.setVmessInboundRouting()
	// Apply explicit user inbounds after the generated rule-port inheritance.
	t.PrependCustomRoutingRules()
	// set api
	if t.API == nil {
		if _, err = t.SetAPI(serverData); err != nil {
			return nil, err
		}
	}
	// set routing whitelist
	var whitelist []Addr
	for _, info := range serverInfos {
		port := ""
		if info.Info.GetPort() != 0 {
			port = strconv.Itoa(info.Info.GetPort())
		}
		whitelist = append(whitelist, Addr{
			host: info.Info.GetHostname(),
			port: port,
		})
	}
	t.setWhitelistRouting(whitelist)

	t.updatePrivateRouting()

	// add spare tire outbound routing. Fix: https://github.com/v2rayA/v2rayA/issues/447
	t.Routing.Rules = append(t.Routing.Rules, coreObj.RoutingRule{Type: "field", Port: "0-65535", OutboundTag: t.defaultProxyTag})

	// Internal routes must precede user rules and node-address direct rules.
	t.Routing.Rules = append(t.internalRoutes, t.Routing.Rules...)
	t.internalRoutes = nil
	// Set group routing. This should be put in the end of routing setters.
	t.setGroupRouting()

	t.optimizeGeoipMemoryOccupation()

	//set outboundSockopt
	t.SetOutboundSockopt()

	//set inbound listening address and routing
	t.setDualStack()

	//check if there are any duplicated tags
	if err = t.checkDuplicatedTags(); err != nil {
		return nil, err
	}
	//check if there are any duplicated inbound ports
	if err = t.checkDuplicatedInboundSockets(); err != nil {
		return nil, err
	}

	return t, nil
}

func (t *Template) ToConfigBytes() []byte {
	data, _ := t.serializeConfig()
	return data
}

func (t *Template) serializeConfig() ([]byte, error) {
	if len(t.internalRoutes) > 0 {
		t.Routing.Rules = append(t.internalRoutes, t.Routing.Rules...)
		t.internalRoutes = nil
	}
	return jsoniter.Marshal(t)
}

func WriteV2rayConfig(content []byte) (err error) {
	path := asset.GetV2rayConfigPath()
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*.new")
	if err != nil {
		return fmt.Errorf("WriteV2rayConfig: %w", err)
	}
	defer os.Remove(f.Name())
	_, err = f.Write(content)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("WriteV2rayConfig: %w", err)
	}
	return
}

func NewEmptyTemplate(setting *configure.Setting) (t *Template) {
	t = new(Template)
	t.Variant, t.CoreVersion, _ = where.GetV2rayServiceVersion()
	if setting != nil {
		setting.FillEmpty()
	} else {
		setting = configure.GetSettingNotNil()
	}
	t.Setting = setting
	return t
}
