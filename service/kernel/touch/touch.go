package touch

import (
	"encoding/hex"
	"encoding/json"
	jsoniter "github.com/json-iterator/go"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/pkg/util/log"
	"net"
	"net/url"
	"strconv"
	"time"
)

/*
Touch是树型结构的前后端通信形式，其结构设计和前端统一。
*/
type SubscriptionStatus string
type Touch struct {
	Revision         string             `json:"revision"`
	Servers          []Server           `json:"servers"`
	Subscriptions    []Subscription     `json:"subscriptions"`
	ConnectedServers []*configure.Which `json:"connectedServer"` //冗余一个信息，方便查找
}
type Server struct {
	ID          int                    `json:"id"`
	TYPE        configure.TouchType    `json:"_type"`
	Name        string                 `json:"name"`
	Address     string                 `json:"address"`
	Net         string                 `json:"net"`
	PingLatency string                 `json:"pingLatency"`
	LatencyMeta *configure.LatencyMeta `json:"latencyMeta,omitempty"`
	Disabled    bool                   `json:"disabled,omitempty"`
	Retained    bool                   `json:"retained,omitempty"`
	Fav         bool                   `json:"fav,omitempty"`
}
type Subscription struct {
	CheckRevision   string                      `json:"checkRevision,omitempty"`
	SourceID        int64                       `json:"sourceID"`
	HasAgePassword  bool                        `json:"hasAgePassword,omitempty"`
	AgePassword     *string                     `json:"agePassword,omitempty"` // Write-only: nil keeps the stored credential.
	Remarks         string                      `json:"remarks,omitempty"`
	ID              int                         `json:"id"`
	TYPE            configure.TouchType         `json:"_type"`
	Host            string                      `json:"host"`
	Address         string                      `json:"address"`
	Status          SubscriptionStatus          `json:"status"`
	Info            string                      `json:"info"`
	Servers         []Server                    `json:"servers"`
	AutoSelect      bool                        `json:"autoSelect"`
	DecryptPassword string                      `json:"decryptPassword,omitempty"`
	Extra           configure.SubscriptionExtra `json:"extra,omitempty"`
	Upload          int64                       `json:"upload,omitempty"`
	Download        int64                       `json:"download,omitempty"`
	Total           int64                       `json:"total,omitempty"`
	Expire          int64                       `json:"expire,omitempty"`
}

func NewUpdateStatus() SubscriptionStatus {
	return SubscriptionStatus(time.Now().Local().Format("2006-1-2 15:04:05"))
}

/* Mapping []TouchServerRaw to []Server */
func serverRawsToServers(rss []configure.ServerRaw, setting *configure.Setting) (ts []Server) {
	ts = make([]Server, len(rss))
	for i, v := range rss {
		if v.ServerObj == nil {
			ts[i] = Server{ID: i + 1, Name: "[unavailable]", Net: "—", Disabled: true}
			continue
		}
		var address string
		if v.ServerObj.GetPort() == 0 {
			address = v.ServerObj.GetHostname()
		} else {
			address = net.JoinHostPort(v.ServerObj.GetHostname(), strconv.Itoa(v.ServerObj.GetPort()))
		}
		if v.LatencyMeta != nil && v.LatencyMeta.Backend != v2ray.EffectiveBackend(v.ServerObj, setting) {
			v.Latency, v.LatencyMeta = "", nil
		}
		ts[i] = Server{
			ID:          i + 1,
			Name:        v.ServerObj.GetName(),
			Address:     address,
			Net:         v.ServerObj.ProtoToShow(),
			PingLatency: v.Latency,
			LatencyMeta: v.LatencyMeta,
			Disabled:    v.Disabled,
			Retained:    v.Retained,
			Fav:         v.Fav,
		}
	}
	return
}

// GenerateTouch generates a touch from database
func GenerateTouch() (t Touch) {
	setting := configure.GetSettingNotNil()
	servers := configure.GetServers()
	t.Servers = serverRawsToServers(servers, setting)
	subscriptions := configure.GetSubscriptions()
	t.Revision = NodesRevision(servers, subscriptions, setting)
	t.Subscriptions = make([]Subscription, len(subscriptions))
	for i, v := range subscriptions {
		u, err := url.Parse(v.Address)
		if err != nil {
			// it may is OOCv1
			tmp := make(map[string]string)
			_ = jsoniter.Unmarshal([]byte(v.Address), &tmp)
			if addr, ok := tmp["baseUrl"]; !ok {
				log.Warn("%v", err)
				continue
			} else {
				u, err = url.Parse(addr)
				if err != nil {
					log.Warn("%v", err)
					continue
				}
			}
		}
		publicExtra := v.Extra
		publicExtra.AgePassword = ""
		t.Subscriptions[i] = Subscription{
			SourceID:        v.DatabaseID,
			HasAgePassword:  v.Extra.AgePassword != "",
			Remarks:         v.Remarks,
			ID:              i + 1,
			Host:            u.Host,
			Address:         v.Address,
			Status:          SubscriptionStatus(v.Status),
			Servers:         serverRawsToServers(v.Servers, setting),
			Info:            v.Info,
			AutoSelect:      v.AutoSelect,
			DecryptPassword: v.DecryptPassword,
			Extra:           publicExtra,
			Upload:          v.Extra.Upload,
			Download:        v.Extra.Download,
			Total:           v.Extra.Total,
			Expire:          v.Extra.Expire,
		}
	}
	t.ConnectedServers = configure.GetConnectedServers().Get()
	//补充TYPE
	for i := range t.Subscriptions {
		t.Subscriptions[i].TYPE = configure.SubscriptionType
		for j := range t.Subscriptions[i].Servers {
			t.Subscriptions[i].Servers[j].TYPE = configure.SubscriptionServerType
		}
	}
	for i := range t.Servers {
		t.Servers[i].TYPE = configure.ServerType
	}
	return
}

// NodesRevision binds a review to the list that is actually on screen.
// Measurements are intentionally excluded. Changes to credentials, backend,
// source order or subscription preferences invalidate pending edits.
func NodesRevision(servers []configure.ServerRaw, subs []configure.SubscriptionRaw, setting *configure.Setting) string {
	mac := common.NewPreviewRevision("node-list")
	enc := json.NewEncoder(mac)
	if err := enc.Encode([]string{setting.SsBackend, setting.TrojanBackend}); err != nil {
		return ""
	}
	write := func(nodes []configure.ServerRaw) bool {
		if err := enc.Encode(len(nodes)); err != nil {
			return false
		}
		for _, n := range nodes {
			n.ClearMeasurement()
			if n.UnavailableHash != "" && enc.Encode(n.UnavailableHash) != nil {
				return false
			}
			if err := enc.Encode(n); err != nil {
				return false
			}
		}
		return true
	}
	if !write(servers) {
		return ""
	}
	for _, sub := range subs {
		nodes := sub.Servers
		sub.Servers = nil
		if err := enc.Encode(sub); err != nil || !write(nodes) {
			return ""
		}
	}
	return hex.EncodeToString(mac.Sum(nil))
}
