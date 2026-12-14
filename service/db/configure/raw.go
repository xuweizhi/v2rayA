package configure

import (
	"fmt"

	jsoniter "github.com/json-iterator/go"
	"github.com/tidwall/gjson"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

// LatencyMeta describes a saved measurement without retaining target URLs or credentials.
// A latency from an older database without this metadata is historical.
type LatencyMeta struct {
	Kind         string `json:"kind"`
	Backend      string `json:"backend,omitempty"`
	MeasuredAt   int64  `json:"measuredAt"`
	CustomTarget bool   `json:"customTarget,omitempty"`
}

type ServerRaw struct {
	// Populated only for display and revision checks. Never serialize a placeholder.
	UnavailableHash string `json:"-"`

	// These invalidation markers are consumed by a successful subscription
	// reconciliation or a persisted measurement of this particular node.
	BackendChanged bool `json:"backendChanged,omitempty"`
	DNSChanged     bool `json:"dnsChanged,omitempty"`
	// Retained marks a missing provider node kept for a still-active connection.
	Retained    bool                `json:"retained,omitempty"`
	ServerObj   serverObj.ServerObj `json:"serverObj"`
	Latency     string              `json:"latency"`
	LatencyMeta *LatencyMeta        `json:"latencyMeta,omitempty"`
	Disabled    bool                `json:"disabled,omitempty"`
	Fav         bool                `json:"fav,omitempty"`
}

// ClearMeasurement also removes internal probe state. Neither belongs to
// the node's configuration when computing list or subscription revisions.
func (s *ServerRaw) ClearMeasurement() {
	s.Latency, s.LatencyMeta = "", nil
	s.BackendChanged, s.DNSChanged = false, false
}

// SubscriptionExtra holds per-subscription advanced settings that are stored
// in a single JSON column of the subscriptions table.
type SubscriptionExtra struct {
	// AgePassword is the local age identity or passphrase used for this provider.
	AgePassword string `json:"agePassword,omitempty"`
	// UserAgent is the User-Agent used when downloading the subscription.
	// Empty means the default clash-compatible UA.
	UserAgent string `json:"userAgent,omitempty"`
	// UserAgentAppend appends the v2rayA UA to the configured User-Agent.
	UserAgentAppend bool `json:"userAgentAppend,omitempty"`
	// XHWID is the value of the X-HWID request header (device binding).
	XHWID string `json:"xhwid,omitempty"`
	// DownloadStrategy controls how the subscription is downloaded:
	// "" (follow system), preferProxy, preferDirect, onlyProxy, onlyDirect.
	DownloadStrategy string `json:"downloadStrategy,omitempty"`
	// IncludeRegex keeps only nodes whose name matches this regular expression.
	IncludeRegex string `json:"includeRegex,omitempty"`
	// ExcludeRegex drops nodes whose name matches this regular expression.
	ExcludeRegex string `json:"excludeRegex,omitempty"`
	// FilterField selects the regular-expression target: name (default) or host.
	FilterField      string   `json:"filterField,omitempty"`
	IncludeProtocols []string `json:"includeProtocols,omitempty"`
	// NodeDNS overrides the provider list without changing global DNS settings.
	PreferNodeDNS   bool     `json:"preferNodeDNS,omitempty"`
	NodeDNS         []string `json:"nodeDNS,omitempty"`
	ProviderNodeDNS []string `json:"providerNodeDNS,omitempty"`
	// UpdateIntervalHour is the per-subscription auto-update interval in hours.
	// 0 means follow the global setting.
	UpdateIntervalHour int `json:"updateIntervalHour,omitempty"`
	// LastUpdateTime is the unix timestamp of the last successful update.
	LastUpdateTime int64 `json:"lastUpdateTime,omitempty"`
	// Announce is the plain-text announcement from the last successful provider update.
	Announce string `json:"announce,omitempty"`
	// DisabledTags are node names that the user disabled.
	DisabledTags []string `json:"disabledTags,omitempty"`
	// RemovedTags are node names deleted by the user; they stay removed
	// across subscription updates.
	RemovedTags []string `json:"removedTags,omitempty"`
	// FavTags are node names marked as favorite.
	FavTags []string `json:"favTags,omitempty"`
	// Upload/Download/Total/Expire are parsed from the
	// subscription-userinfo response header.
	Upload   int64 `json:"upload,omitempty"`
	Download int64 `json:"download,omitempty"`
	Total    int64 `json:"total,omitempty"`
	Expire   int64 `json:"expire,omitempty"`
}

type SubscriptionRaw struct {
	DatabaseID      int64             `json:"databaseID,omitempty"`
	Remarks         string            `json:"remarks,omitempty"`
	Address         string            `json:"address"`
	Status          string            `json:"status"` //update time, error info, etc.
	Servers         []ServerRaw       `json:"servers"`
	Info            string            `json:"info"` // maybe include some info from provider
	AutoSelect      bool              `json:"autoSelect"`
	DecryptPassword string            `json:"decryptPassword,omitempty"`
	Extra           SubscriptionExtra `json:"extra,omitempty"`
}

func Bytes2SubscriptionRaw(b []byte) (*SubscriptionRaw, error) {
	var s SubscriptionRaw
	rawList := gjson.GetBytes(b, "servers").Array()
	for _, raw := range rawList {
		var obj serverObj.ServerObj
		obj, err := serverObj.New(raw.Get("serverObj.protocol").String())
		if err != nil {
			return nil, err
		}
		s.Servers = append(s.Servers, ServerRaw{ServerObj: obj})
	}
	if err := jsoniter.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	for i := range s.Servers {
		if s.Servers[i].ServerObj == nil {
			return nil, fmt.Errorf("missing subscription server %d", i+1)
		}
	}
	if s.Servers == nil {
		s.Servers = []ServerRaw{}
	}
	return &s, nil
}

func Bytes2ServerRaw(b []byte) (*ServerRaw, error) {
	var s ServerRaw
	var obj serverObj.ServerObj
	protocol := gjson.GetBytes(b, "serverObj.protocol").String()
	if protocol == "" {
		log.Warn("empty protocol, fallback to vmess: %v", gjson.GetBytes(b, "serverObj.ps").String())
		protocol = "vmess"
	}
	obj, err := serverObj.New(protocol)
	if err != nil {
		return nil, err
	}
	if !gjson.GetBytes(b, "serverObj").IsObject() {
		return nil, fmt.Errorf("missing server object")
	}
	s.ServerObj = obj
	if err := jsoniter.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return &s, nil
}
