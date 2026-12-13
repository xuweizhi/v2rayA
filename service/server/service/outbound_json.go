package service

import (
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

// Read JSON data only. Never hand a complete configuration to the core,
// evaluate references, or delegate unknown protocols to a plugin.
const (
	MaxOutboundJSON    = 2 << 20
	maxOutboundEntries = 1024
	maxOutboundDepth   = 32
	maxJSONValues      = 100000
)

var (
	errJSONInvalid = errors.New("json_invalid")
	errJSONLimit   = errors.New("json_limit")
)

type jsonObject map[string]any

// Token decoding makes duplicate keys and case-sensitive field names
// unambiguous. Limit depth and total values even in ignored root sections.
func decodeOutboundArray(source string) ([]any, error) {
	if len(source) > MaxOutboundJSON {
		return nil, errJSONLimit
	}
	if !utf8.ValidString(source) {
		return nil, errJSONInvalid
	}
	dec := json.NewDecoder(strings.NewReader(strings.TrimPrefix(source, "\uFEFF")))
	dec.UseNumber()
	count := 0
	var read func(int) (any, error)
	read = func(depth int) (any, error) {
		count++
		if depth > maxOutboundDepth || count > maxJSONValues {
			return nil, errJSONLimit
		}
		token, err := dec.Token()
		if err != nil {
			return nil, errJSONInvalid
		}
		switch token {
		case json.Delim('{'):
			obj := jsonObject{}
			for dec.More() {
				k, err := dec.Token()
				key, ok := k.(string)
				if err != nil || !ok {
					return nil, errJSONInvalid
				}
				if _, exists := obj[key]; exists {
					return nil, errJSONInvalid
				}
				value, err := read(depth + 1)
				if err != nil {
					return nil, err
				}
				obj[key] = value
			}
			if end, err := dec.Token(); err != nil || end != json.Delim('}') {
				return nil, errJSONInvalid
			}
			return obj, nil
		case json.Delim('['):
			var list []any
			for dec.More() {
				v, err := read(depth + 1)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			if end, err := dec.Token(); err != nil || end != json.Delim(']') {
				return nil, errJSONInvalid
			}
			return list, nil
		}
		return token, nil
	}
	value, err := read(1)
	if err != nil {
		return nil, err
	}
	if _, err = dec.Token(); err != io.EOF {
		return nil, errJSONInvalid
	}
	root, _ := value.(jsonObject)
	list, ok := root["outbounds"].([]any)
	if !ok || len(list) == 0 {
		return nil, errJSONInvalid
	}
	if len(list) > maxOutboundEntries {
		return nil, errJSONLimit
	}
	return list, nil
}

func (o jsonObject) only(keys ...string) bool {
	for k := range o {
		found := false
		for _, key := range keys {
			if key == k {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (o jsonObject) text(key string) string { s, _ := o[key].(string); return s }
func validNodeText(s string, limit int) bool {
	return len(s) <= limit && !strings.ContainsRune(s, utf8.RuneError) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validNodeHost(s string) bool {
	if ip, err := netip.ParseAddr(s); err == nil {
		return ip.Zone() == ""
	}
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(s, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if r != '-' && !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
				return false
			}
		}
	}
	return true
}

type jsonEndpoint struct {
	host, username, password, method string
	port                             int
}

func (e *jsonEndpoint) address(obj jsonObject, host, port string) bool {
	n, ok := obj[port].(json.Number)
	value, err := n.Int64()
	if !ok || err != nil || value < 1 || value > 65535 || !validNodeHost(obj.text(host)) {
		return false
	}
	e.host, e.port = obj.text(host), int(value)
	return true
}

func (e *jsonEndpoint) socksAuth(obj jsonObject, user, pass string) string {
	_, hasUser := obj[user]
	_, hasPass := obj[pass]
	if !hasUser && !hasPass {
		return ""
	}
	e.username, e.password = obj.text(user), obj.text(pass)
	if e.username == "" || e.password == "" || !validNodeText(e.username, 255) || !validNodeText(e.password, 255) {
		return "auth"
	}
	return ""
}

func (e *jsonEndpoint) shadowsocks(obj jsonObject) string {
	e.method, e.password = obj.text("method"), obj.text("password")
	switch e.method {
	case "aes-128-gcm", "aes-256-gcm", "chacha20-poly1305", "chacha20-ietf-poly1305":
	default:
		return "cipher"
	}
	if e.password == "" || !validNodeText(e.password, 4096) {
		return "auth"
	}
	return ""
}

func (e *jsonEndpoint) xray(obj jsonObject, protocol string) string {
	if !obj.only("tag", "protocol", "settings") {
		return "options"
	}
	settings, ok := obj["settings"].(jsonObject)
	if !ok {
		return "invalid"
	}
	_, nested := settings["servers"]
	if nested {
		if !settings.only("servers") {
			return "options"
		}
		servers, ok := settings["servers"].([]any)
		if !ok || len(servers) != 1 {
			return "multiple"
		}
		settings, ok = servers[0].(jsonObject)
		if !ok {
			return "invalid"
		}
	}
	if !e.address(settings, "address", "port") {
		return "endpoint"
	}
	if protocol == "shadowsocks" {
		if !settings.only("address", "port", "method", "password") {
			return "options"
		}
		return e.shadowsocks(settings)
	}
	if !nested {
		if !settings.only("address", "port", "user", "pass") {
			return "options"
		}
		return e.socksAuth(settings, "user", "pass")
	}
	if !settings.only("address", "port", "users") {
		return "options"
	}
	raw, exists := settings["users"]
	if !exists {
		return ""
	}
	users, ok := raw.([]any)
	if !ok || len(users) > 1 {
		return "auth"
	}
	if len(users) == 0 {
		return ""
	}
	user, ok := users[0].(jsonObject)
	if !ok || len(user) == 0 || !user.only("user", "pass") {
		return "auth"
	}
	return e.socksAuth(user, "user", "pass")
}

func (e *jsonEndpoint) singBox(obj jsonObject, protocol string) string {
	if !e.address(obj, "server", "server_port") {
		return "endpoint"
	}
	if protocol == "shadowsocks" {
		if !obj.only("tag", "type", "server", "server_port", "method", "password") {
			return "options"
		}
		return e.shadowsocks(obj)
	}
	if !obj.only("tag", "type", "server", "server_port", "version", "username", "password") {
		return "options"
	}
	if v, ok := obj["version"]; ok && v != "5" {
		return "version"
	}
	return e.socksAuth(obj, "username", "password")
}

type JSONOutboundItem struct {
	Index      int            `json:"index"`
	Source     string         `json:"source"`
	Tag        string         `json:"tag"`
	Protocol   string         `json:"protocol"`
	Importable bool           `json:"importable"`
	Reason     string         `json:"reason,omitempty"`
	Warning    *ImportWarning `json:"warning,omitempty"`
}

func (item *JSONOutboundItem) convert(raw any) (serverObj.ServerObj, string) {
	obj, ok := raw.(jsonObject)
	if !ok {
		return nil, "invalid"
	}
	if value, exists := obj["tag"]; exists {
		name, ok := value.(string)
		if !ok || !validNodeText(name, 512) {
			return nil, "invalid"
		}
		item.Tag = name
	}
	_, xray := obj["protocol"]
	_, sing := obj["type"]
	if xray == sing {
		return nil, "invalid"
	}
	item.Source, item.Protocol = "Xray", obj.text("protocol")
	if sing {
		item.Source, item.Protocol = "sing-box", obj.text("type")
	}
	if item.Protocol != "socks" && item.Protocol != "shadowsocks" {
		if !validNodeText(item.Protocol, 32) {
			item.Protocol = ""
		}
		return nil, "unsupported"
	}
	var endpoint jsonEndpoint
	var reason string
	if xray {
		reason = endpoint.xray(obj, item.Protocol)
	} else {
		reason = endpoint.singBox(obj, item.Protocol)
	}
	if reason != "" {
		return nil, reason
	}
	var node serverObj.ServerObj
	if item.Protocol == "socks" {
		node = &serverObj.SOCKS{Name: item.Tag, Server: endpoint.host, Port: endpoint.port, Username: endpoint.username, Password: endpoint.password, Protocol: "socks5"}
	} else {
		node = &serverObj.Shadowsocks{Name: item.Tag, Server: endpoint.host, Port: endpoint.port, Password: endpoint.password, Cipher: endpoint.method, Protocol: "shadowsocks"}
	}
	// Every accepted entry must survive a native share-link round trip.
	again, err := serverObj.NewNativeFromLink(node.GetProtocol(), node.ExportToURL())
	if err != nil || !reflect.DeepEqual(again, node) {
		return nil, "roundtrip"
	}
	return node, ""
}
