package service

import (
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/touch"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/kernel/v2ray/where"
)

type NodeCheckRequest struct {
	Whiches  []configure.Which `json:"whiches"`
	SourceID int64             `json:"sourceID"`
	Offset   int               `json:"offset"`
	Limit    int               `json:"limit"`
	Revision string            `json:"revision"`
	Link     string            `json:"link"`
}
type NodeCheck struct {
	Index    int              `json:"index"`
	Which    *configure.Which `json:"which,omitempty"`
	SourceID int64            `json:"sourceID,omitempty"`
	Code     string           `json:"code"`
	Field    string           `json:"field,omitempty"`
	Severity string           `json:"severity"`
}
type NodeCheckPage struct {
	Revision string      `json:"revision,omitempty"`
	Total    int         `json:"total"`
	Items    []NodeCheck `json:"items"`
}

func localEndpoint(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

func offlineOutbound(node serverObj.ServerObj, setting *configure.Setting) (serverObj.Configuration, error) {
	node = copyNode(node)
	if node == nil || node.NeedPluginPort() {
		return serverObj.Configuration{}, serverObj.ErrUnsupportedPlugin
	}
	return node.Configuration(serverObj.PriorInfo{Offline: true, Variant: where.V2rayaCore,
		Tag: "check", Backend: v2ray.EffectiveBackend(node, setting)})
}

// Inspect only settings emitted by the selected native backend. Checking a
// link must not run a core, plugin, resolver, NTP request or remote fetch.
func inspectNode(node serverObj.ServerObj, setting *configure.Setting) NodeCheck {
	unknown := NodeCheck{Code: "unchecked", Severity: "info"}
	cfg, err := offlineOutbound(node, setting)
	if err != nil || cfg.PluginChain != "" || cfg.PluginManagerServerLink != "" {
		return unknown
	}
	out := cfg.CoreOutbound
	clean := NodeCheck{Code: "noFinding", Severity: "ok"}
	if len(out.Settings.Inlined) > 0 {
		var opts struct {
			AllowInsecure bool `json:"allow_insecure"`
			Insecure      bool `json:"insecure"`
		}
		if json.Unmarshal(out.Settings.Inlined, &opts) != nil {
			return unknown
		}
		if opts.Insecure || opts.AllowInsecure {
			field := "allow_insecure"
			if opts.Insecure {
				field = "insecure"
			}
			return NodeCheck{Code: "skipVerify", Field: field, Severity: "warning"}
		}
	}
	if s := out.StreamSettings; s != nil {
		switch strings.ToLower(s.Security) {
		case "tls", "xtls", "reality":
			return clean
		case "", "none":
		default:
			return unknown
		}
	}
	field := "streamSettings.security"
	switch strings.ToLower(out.Protocol) {
	case "http", "socks":
	case "vless", "vmess":
		servers, ok := out.Settings.Vnext.([]coreObj.Vnext)
		if !ok || len(servers) != 1 || len(servers[0].Users) != 1 {
			return unknown
		}
		if strings.EqualFold(out.Protocol, "vmess") {
			// The bundled Xray VMessAccount.Build accepts AES-GCM and
			// ChaCha20-Poly1305, and maps other values (including "none"
			// and "zero") to AUTO, which selects one of those two ciphers.
			return clean
		}
		u := servers[0].Users[0]
		if u.Encryption != "" && !strings.EqualFold(u.Encryption, "none") {
			return clean
		}
		field = "encryption"
	case "shadowsocks":
		servers, ok := out.Settings.Servers.([]coreObj.Server)
		if !ok || len(servers) != 1 {
			return unknown
		}
		if servers[0].Method != "none" && servers[0].Method != "plain" {
			return clean
		}
		field = "method"
	case "wireguard", "anytls", "tuic", "juicity", "shadowtls", "mieru":
		return clean
	default:
		return unknown
	}
	if localEndpoint(node.GetHostname()) {
		return NodeCheck{Code: "localPlaintext", Field: field, Severity: "info"}
	}
	return NodeCheck{Code: "plainTransport", Field: field, Severity: "warning"}
}

func (report *ImportResult) reviewNodes(nodes []serverObj.ServerObj) {
	setting := configure.GetSettingNotNil()
	for i, node := range nodes {
		if len(report.Warnings) >= maxImportReasons {
			return
		}
		check := inspectNode(node, setting)
		if check.Severity != "ok" {
			report.Warnings = append(report.Warnings, ImportWarning{Index: i + 1, Code: check.Code, Field: check.Field, Severity: check.Severity})
		}
	}
}

func checkedNodeSnapshot(revision string) (configure.NodeSnapshot, error) {
	if revision == "" {
		return configure.NodeSnapshot{}, nil
	}
	snapshot, err := configure.ReadNodeSnapshot()
	if err == nil && touch.NodesRevision(snapshot.Servers, snapshot.Subscriptions, configure.GetSettingNotNil()) != revision {
		err = ErrPreviewChanged
	}
	return snapshot, err
}

func checkNodesRevision(revision string) error {
	_, err := checkedNodeSnapshot(revision)
	return err
}

func CheckNodes(req NodeCheckRequest) (page NodeCheckPage, err error) {
	if req.Link != "" {
		if len(req.Link) > 1<<20 || len(req.Whiches) > 0 || req.SourceID != 0 {
			return page, errors.New("expected one local node link")
		}
		scheme, _, _ := strings.Cut(req.Link, "://")
		node, err := serverObj.NewNativeFromLink(strings.ToLower(scheme), req.Link)
		if err != nil && !errors.Is(err, serverObj.ErrUnsupportedLinkType) && !errors.Is(err, serverObj.ErrUnsupportedPlugin) {
			return page, errors.New("invalid node parameters")
		}
		check := inspectNode(node, configure.GetSettingNotNil())
		check.Index = 1
		return NodeCheckPage{Total: 1, Items: []NodeCheck{check}}, nil
	}
	if req.Offset < 0 || req.Limit < 0 || req.Limit > 250 || req.SourceID < 0 || req.SourceID != 0 && len(req.Whiches) > 0 {
		return page, errors.New("invalid node selection or page")
	}
	if req.Limit == 0 {
		req.Limit = 100
	}
	membershipMu.Lock()
	snapshot, err := configure.ReadNodeSnapshot()
	standalone, subs := snapshot.Servers, snapshot.Subscriptions
	setting := configure.GetSettingNotNil()
	membershipMu.Unlock()
	if err != nil {
		return page, err
	}
	page.Revision = touch.NodesRevision(standalone, subs, setting)
	if page.Revision == "" || req.Revision != "" && page.Revision != req.Revision {
		return page, ErrPreviewChanged
	}
	page.Items = []NodeCheck{}
	sub := -1
	page.Total = len(req.Whiches)
	if page.Total == 0 {
		page.Total = len(standalone)
		if req.SourceID > 0 {
			sub = slices.IndexFunc(subs, func(s configure.SubscriptionRaw) bool { return s.DatabaseID == req.SourceID })
			if sub < 0 {
				return page, ErrPreviewChanged
			}
			page.Total = len(subs[sub].Servers)
		}
	}
	for i := req.Offset; i < min(page.Total, req.Offset+req.Limit); i++ {
		w := configure.Which{TYPE: configure.ServerType, ID: i + 1}
		if len(req.Whiches) > 0 {
			selected := req.Whiches[i]
			w.TYPE, w.ID, w.Sub = selected.TYPE, selected.ID, selected.Sub
		} else if sub >= 0 {
			w.TYPE, w.Sub = configure.SubscriptionServerType, sub
		}
		nodes := standalone
		var id int64
		if w.TYPE == configure.SubscriptionServerType {
			if w.Sub < 0 || w.Sub >= len(subs) {
				return page, ErrPreviewChanged
			}
			nodes, id = subs[w.Sub].Servers, subs[w.Sub].DatabaseID
		} else if w.TYPE != configure.ServerType {
			return page, errors.New("invalid node type")
		}
		if w.ID <= 0 || w.ID > len(nodes) {
			return page, ErrPreviewChanged
		}
		check := inspectNode(nodes[w.ID-1].ServerObj, setting)
		check.Index, check.Which, check.SourceID = i+1, &w, id
		page.Items = append(page.Items, check)
	}
	return page, nil
}
