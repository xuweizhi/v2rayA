package serverObj

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	jsoniter "github.com/json-iterator/go"
	"github.com/tidwall/gjson"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/common/ntp"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

func init() {
	FromLinkRegister("vmess", NewV2Ray)
	FromLinkRegister("vless", NewV2Ray)
	EmptyRegister("vmess", func() (ServerObj, error) {
		return new(V2Ray), nil
	})
	EmptyRegister("vless", func() (ServerObj, error) {
		return new(V2Ray), nil
	})
}

type V2Ray struct {
	Ps                     string `json:"ps"`
	Add                    string `json:"add"`
	Port                   string `json:"port"`
	ID                     string `json:"id"`
	Aid                    string `json:"aid"`
	Security               string `json:"scy"`
	Net                    string `json:"net"`
	Type                   string `json:"type"`
	Host                   string `json:"host"`
	SNI                    string `json:"sni,omitempty"`
	Path                   string `json:"path"`
	TLS                    string `json:"tls"`
	Fingerprint            string `json:"fingerprint,omitempty"`
	PublicKey              string `json:"pbk,omitempty"`
	ShortId                string `json:"sid,omitempty"`
	SpiderX                string `json:"spx,omitempty"`
	Flow                   string `json:"flow,omitempty"`
	Encryption             string `json:"encryption,omitempty"`
	Alpn                   string `json:"alpn,omitempty"`
	PinnedPeerCertSha256   string `json:"pinnedPeerCertSha256,omitempty"`
	VerifyPeerCertByName   string `json:"verifyPeerCertByName,omitempty"`
	Key                    string `json:"key,omitempty"`
	QuicSecurity           string `json:"quicSecurity"`
	XHTTPMode              string `json:"xhttpMode,omitempty"`
	XHTTPHeaders           string `json:"xhttpHeaders,omitempty"` // JSON-encoded map[string]string
	NoGRPCHeader           bool   `json:"noGRPCHeader,omitempty"`
	NoSSEHeader            bool   `json:"noSSEHeader,omitempty"`
	UplinkHTTPMethod       string `json:"uplinkHTTPMethod,omitempty"`
	ScMaxEachPostBytesFrom int    `json:"scMaxEachPostBytesFrom,omitempty"`
	ScMaxEachPostBytesTo   int    `json:"scMaxEachPostBytesTo,omitempty"`
	ScMinPostsIntervalFrom int    `json:"scMinPostsIntervalFrom,omitempty"`
	ScMinPostsIntervalTo   int    `json:"scMinPostsIntervalTo,omitempty"`
	ScMaxBufferedPosts     int    `json:"scMaxBufferedPosts,omitempty"`
	ScStreamUpServerFrom   int    `json:"scStreamUpServerFrom,omitempty"`
	ScStreamUpServerTo     int    `json:"scStreamUpServerTo,omitempty"`
	XPaddingBytesFrom      int    `json:"xPaddingBytesFrom,omitempty"`
	XPaddingBytesTo        int    `json:"xPaddingBytesTo,omitempty"`
	XmuxMaxConcurFrom      int    `json:"xmuxMaxConcurFrom,omitempty"`
	XmuxMaxConcurTo        int    `json:"xmuxMaxConcurTo,omitempty"`
	XmuxMaxConnFrom        int    `json:"xmuxMaxConnFrom,omitempty"`
	XmuxMaxConnTo          int    `json:"xmuxMaxConnTo,omitempty"`
	XmuxCMaxReuseFrom      int    `json:"xmuxCMaxReuseFrom,omitempty"`
	XmuxCMaxReuseTo        int    `json:"xmuxCMaxReuseTo,omitempty"`
	XmuxHMaxReqFrom        int    `json:"xmuxHMaxReqFrom,omitempty"`
	XmuxHMaxReqTo          int    `json:"xmuxHMaxReqTo,omitempty"`
	XmuxHMaxReusableFrom   int    `json:"xmuxHMaxReusableFrom,omitempty"`
	XmuxHMaxReusableTo     int    `json:"xmuxHMaxReusableTo,omitempty"`
	XmuxHKeepAlive         int64  `json:"xmuxHKeepAlive,omitempty"`
	MaxEarlyData           string `json:"maxEarlyData,omitempty"`        // WebSocket Early Data 最大字节数
	EarlyDataHeaderName    string `json:"earlyDataHeaderName,omitempty"` // WebSocket Early Data 头部名称
	MultiMode              string `json:"multiMode,omitempty"`           // gRPC MultiMode
	IdleTimeout            string `json:"idleTimeout,omitempty"`         // gRPC IdleTimeout (秒)
	HealthCheckTimeout     string `json:"healthCheckTimeout,omitempty"`  // gRPC HealthCheckTimeout (秒)
	PermitWithoutStream    string `json:"permitWithoutStream,omitempty"` // gRPC PermitWithoutStream
	InitialWindowsSize     string `json:"initialWindowsSize,omitempty"`  // gRPC InitialWindowsSize
	// Mux carries the sing-box style multiplex option (mux=smux|yamux|h2mux|1).
	// It is parsed and preserved on export, but not yet applied by the core.
	Mux string `json:"mux,omitempty"`
	// BrutalUp/BrutalDown carry the brutal congestion control parameters
	// (brutal=up,down). Parsed and preserved, not yet applied by the core.
	BrutalUp   string `json:"brutalUp,omitempty"`
	BrutalDown string `json:"brutalDown,omitempty"`
	// TLSFragment/TLSTricks carry hiddify-style anti-censorship parameters.
	// Parsed and preserved; not yet applied by the core.
	TLSFragment string `json:"tlsFragment,omitempty"`
	TLSTricks   string `json:"tlsTricks,omitempty"`
	V           string `json:"v"`
	Protocol    string `json:"protocol"`
}

// queryInt parses an integer query parameter; returns 0 if missing or invalid.
func queryInt(u *url.URL, key string) int {
	v := u.Query().Get(key)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0
	}
	return n
}

// setIntQuery sets an integer URL query parameter only when non-zero.
func setIntQuery(q *url.Values, key string, val int) {
	if val != 0 {
		q.Set(key, strconv.Itoa(val))
	}
}

func NewV2Ray(link string) (ServerObj, error) {
	if strings.HasPrefix(link, "vmess://") {
		return ParseVmessURL(link)
	} else if strings.HasPrefix(link, "vless://") {
		return ParseVlessURL(link)
	}
	return nil, ErrInvalidParameter
}

func v2rayNetwork(name string) string {
	switch network := strings.ToLower(name); network {
	case "", "raw":
		return "tcp"
	case "websocket":
		return "ws"
	case "splithttp":
		return "xhttp"
	case "mkcp":
		return "kcp"
	default:
		return network
	}
}

func ParseVlessURL(vless string) (data *V2Ray, err error) {
	u, err := url.Parse(vless)
	if err != nil {
		return nil, err
	}
	data = &V2Ray{
		Ps:                   u.Fragment,
		Add:                  u.Hostname(),
		Port:                 u.Port(),
		ID:                   u.User.Username(),
		Aid:                  u.Query().Get("aid"),
		Net:                  v2rayNetwork(u.Query().Get("type")),
		Type:                 u.Query().Get("headerType"),
		Host:                 u.Query().Get("host"),
		SNI:                  u.Query().Get("sni"),
		Path:                 u.Query().Get("path"),
		TLS:                  u.Query().Get("security"),
		Fingerprint:          u.Query().Get("fp"),
		PublicKey:            u.Query().Get("pbk"),
		ShortId:              u.Query().Get("sid"),
		SpiderX:              u.Query().Get("spx"),
		Flow:                 u.Query().Get("flow"),
		Encryption:           u.Query().Get("encryption"),
		Alpn:                 u.Query().Get("alpn"),
		Mux:                  u.Query().Get("mux"),
		BrutalUp:             u.Query().Get("brutalUp"),
		BrutalDown:           u.Query().Get("brutalDown"),
		TLSFragment:          u.Query().Get("tlsfragment"),
		TLSTricks:            u.Query().Get("tls-tricks"),
		PinnedPeerCertSha256: u.Query().Get("pinnedPeerCertSha256"),
		VerifyPeerCertByName: u.Query().Get("verifyPeerCertByName"),
		Key:                  u.Query().Get("key"),
		V:                    vless,
		Protocol:             "vless",
	}
	if data.Net == "grpc" {
		data.Path = u.Query().Get("serviceName")
	}
	if data.Type == "" {
		data.Type = "none"
	}
	if data.TLS == "" {
		data.TLS = "none"
	}
	if data.Net == "kcp" {
		data.Path = u.Query().Get("seed")
	}
	if data.Net == "httpupgrade" {
		data.Path = u.Query().Get("path")
		data.Host = u.Query().Get("host")
	}
	// Parse the combined brutal=up,down form when the dedicated keys are absent.
	if data.BrutalUp == "" && data.BrutalDown == "" {
		if brutal := u.Query().Get("brutal"); brutal != "" {
			var parts []string
			if strings.Contains(brutal, ",") {
				parts = strings.SplitN(brutal, ",", 2)
			} else if strings.Contains(brutal, ":") {
				parts = strings.SplitN(brutal, ":", 2)
			} else {
				parts = []string{brutal}
			}
			if len(parts) >= 2 {
				data.BrutalUp, data.BrutalDown = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			} else if len(parts) == 1 {
				data.BrutalUp = strings.TrimSpace(parts[0])
			}
		}
	}
	if data.Net == "quic" {
		data.QuicSecurity = u.Query().Get("quicSecurity")
	}
	if data.Net == "xhttp" {
		data.XHTTPMode = u.Query().Get("xhttpMode")
		if data.XHTTPMode == "" {
			data.XHTTPMode = u.Query().Get("mode")
		}
		if data.XHTTPMode == "" {
			data.XHTTPMode = "auto"
		}
		data.XHTTPHeaders = u.Query().Get("xhttpHeaders")
		data.NoGRPCHeader = u.Query().Get("noGRPCHeader") == "true"
		data.NoSSEHeader = u.Query().Get("noSSEHeader") == "true"
		data.UplinkHTTPMethod = u.Query().Get("uplinkHTTPMethod")
		data.ScMaxEachPostBytesFrom = queryInt(u, "scMaxEachPostBytesFrom")
		data.ScMaxEachPostBytesTo = queryInt(u, "scMaxEachPostBytesTo")
		data.ScMinPostsIntervalFrom = queryInt(u, "scMinPostsIntervalFrom")
		data.ScMinPostsIntervalTo = queryInt(u, "scMinPostsIntervalTo")
		data.ScMaxBufferedPosts = queryInt(u, "scMaxBufferedPosts")
		data.ScStreamUpServerFrom = queryInt(u, "scStreamUpServerFrom")
		data.ScStreamUpServerTo = queryInt(u, "scStreamUpServerTo")
		data.XPaddingBytesFrom = queryInt(u, "xPaddingBytesFrom")
		data.XPaddingBytesTo = queryInt(u, "xPaddingBytesTo")
		data.XmuxMaxConcurFrom = queryInt(u, "xmuxMaxConcurFrom")
		data.XmuxMaxConcurTo = queryInt(u, "xmuxMaxConcurTo")
		data.XmuxMaxConnFrom = queryInt(u, "xmuxMaxConnFrom")
		data.XmuxMaxConnTo = queryInt(u, "xmuxMaxConnTo")
		data.XmuxCMaxReuseFrom = queryInt(u, "xmuxCMaxReuseFrom")
		data.XmuxCMaxReuseTo = queryInt(u, "xmuxCMaxReuseTo")
		data.XmuxHMaxReqFrom = queryInt(u, "xmuxHMaxReqFrom")
		data.XmuxHMaxReqTo = queryInt(u, "xmuxHMaxReqTo")
		data.XmuxHMaxReusableFrom = queryInt(u, "xmuxHMaxReusableFrom")
		data.XmuxHMaxReusableTo = queryInt(u, "xmuxHMaxReusableTo")
		data.XmuxHKeepAlive = int64(queryInt(u, "xmuxHKeepAlive"))
	}
	data.MaxEarlyData = u.Query().Get("maxEarlyData")
	data.EarlyDataHeaderName = u.Query().Get("earlyDataHeaderName")
	data.MultiMode = u.Query().Get("multiMode")
	data.IdleTimeout = u.Query().Get("idleTimeout")
	data.HealthCheckTimeout = u.Query().Get("healthCheckTimeout")
	data.PermitWithoutStream = u.Query().Get("permitWithoutStream")
	data.InitialWindowsSize = u.Query().Get("initialWindowsSize")
	return data, nil
}

func ParseVmessURL(vmess string) (data *V2Ray, err error) {
	if !strings.HasPrefix(vmess, "vmess://") {
		return nil, ErrInvalidParameter
	}
	var info V2Ray
	// perform base64 decoding and unmarshal to VmessInfo
	raw, err := common.Base64StdDecode(vmess[8:])
	if err != nil {
		raw, err = common.Base64URLDecode(vmess[8:])
	}
	if err != nil {
		// not in json format, try to resolve as vmess://BASE64(Security:ID@Add:Port)?remarks=Ps&obfsParam=Host&Path=Path&obfs=Net&tls=TLS
		var u *url.URL
		u, err = url.Parse(vmess)
		if err != nil {
			return
		}
		re := regexp.MustCompile(`^([^:]*):(.+)@(.+):(\d+)$`)
		s := vmess[8:]
		if idx := strings.IndexAny(s, "?#"); idx >= 0 {
			s = s[:idx]
		}
		s, err = common.Base64StdDecode(s)
		if err != nil {
			s, _ = common.Base64URLDecode(s)
		}
		subMatch := re.FindStringSubmatch(s)
		if subMatch == nil {
			err = fmt.Errorf("unrecognized vmess address")
			return
		}
		q := u.Query()
		ps := q.Get("remarks")
		if ps == "" {
			ps = q.Get("remark")
		}
		if ps == "" {
			ps = u.Fragment
		}
		obfs := q.Get("obfs")
		obfsParam := q.Get("obfsParam")
		path := q.Get("path")
		if obfs == "kcp" || obfs == "mkcp" {
			m := make(map[string]string)
			//cater to v2rayN definition
			_ = jsoniter.Unmarshal([]byte(obfsParam), &m)
			path = m["seed"]
			obfsParam = ""
		}
		aid := q.Get("alterId")
		if aid == "" {
			aid = q.Get("aid")
		}
		security := q.Get("scy")
		if security == "" {
			security = q.Get("security")
		}
		if security == "" {
			security = subMatch[1]
		}
		sni := q.Get("sni")
		add := strings.TrimPrefix(strings.TrimSuffix(subMatch[3], "]"), "[")
		info = V2Ray{
			ID:       subMatch[2],
			Add:      add,
			Port:     subMatch[4],
			Ps:       ps,
			Host:     obfsParam,
			Path:     path,
			SNI:      sni,
			Net:      obfs,
			Aid:      aid,
			Security: security,
			TLS:      map[string]string{"1": "tls"}[q.Get("tls")],
		}
	} else {
		// fuzzily handle legacy allowInsecure (ignore for backward compatibility)
		if allowInsecure := gjson.Get(raw, "allowInsecure"); allowInsecure.Exists() {
			// allowInsecure is deprecated, silently ignore
		}
		// Older v2rayA releases exported a few fields with the wrong JSON type
		// (xhttpHeaders as array, multiMode/permitWithoutStream as boolean).
		// Normalize them into the string form the struct expects.
		var m map[string]interface{}
		if e := jsoniter.Unmarshal([]byte(raw), &m); e == nil {
			normalizeVmessFields(m)
			if b, e := jsoniter.Marshal(m); e == nil {
				raw = string(b)
			}
		}
		err = jsoniter.Unmarshal([]byte(raw), &info)
		if err != nil {
			return
		}
	}
	// correct the wrong vmess as much as possible
	if strings.HasPrefix(info.Host, "/") && info.Path == "" {
		info.Path = info.Host
		info.Host = ""
	}
	if info.Aid == "" {
		info.Aid = "0"
	}
	info.Protocol = "vmess"
	info.Net = v2rayNetwork(info.Net)
	return &info, nil
}

// normalizeVmessFields coerces legacy JSON values that leaked into string fields
// of V2Ray back into the JSON-encoded string form the struct expects.
func normalizeVmessFields(m map[string]interface{}) {
	coerceStringField := func(key string) {
		v, ok := m[key]
		if !ok {
			return
		}
		switch val := v.(type) {
		case bool:
			m[key] = strconv.FormatBool(val)
		case []interface{}:
			// legacy array-of-{key,value} form for xhttpHeaders
			hdrs := make(map[string]string)
			for _, e := range val {
				if obj, ok := e.(map[string]interface{}); ok {
					if k, _ := obj["key"].(string); k != "" {
						hdrs[k], _ = obj["value"].(string)
					}
				}
			}
			m[key] = ""
			if len(hdrs) > 0 {
				b, _ := jsoniter.Marshal(hdrs)
				m[key] = string(b)
			}
		case map[string]interface{}:
			m[key] = ""
			if len(val) > 0 {
				b, _ := jsoniter.Marshal(val)
				m[key] = string(b)
			}
		}
	}
	coerceStringField("xhttpHeaders")
	coerceStringField("multiMode")
	coerceStringField("permitWithoutStream")
}

// Current Xray represents the legacy KCP checksum/encryption and packet header as UDP masks.
func setLegacyKCP(stream *coreObj.StreamSettings, header, seed string) {
	stream.Network = "mkcp"
	stream.KcpSettings = &coreObj.KcpSettings{Mtu: 1350, Tti: 50, UplinkCapacity: 12, DownlinkCapacity: 100}
	encoding, _ := jsoniter.Marshal(map[string]string{"value": seed})
	masks := []coreObj.UdpMask{{Type: "mkcp-legacy", Settings: encoding}}
	if header != "" && header != "none" {
		if header == "wechat-video" {
			header = "wechat"
		}
		obfuscation, _ := jsoniter.Marshal(map[string]string{"header": header})
		masks = append(masks, coreObj.UdpMask{Type: "mkcp-legacy", Settings: obfuscation})
	}
	stream.FinalMask = &coreObj.FinalMask{Udp: masks}
}

// WithConnectionDefaults returns the effective defaults used when constructing
// the outbound. Matching a refresh must use the same values without changing
// the user's original link or the stored node.
func (v V2Ray) WithConnectionDefaults() V2Ray {
	v.Net = v2rayNetwork(v.Net)
	if v.Net == "grpc" && v.Path == "" {
		v.Path = "GunService"
	}
	if v.TLS == "" {
		v.TLS = "none"
	}
	switch strings.ToLower(v.Protocol) {
	case "vmess":
		if v.Security == "" {
			v.Security = "auto"
		}
		if v.Aid == "" {
			v.Aid = "0"
		}
	case "vless":
		if v.Encryption == "" {
			v.Encryption = "none"
		}
	}
	return v
}

// ValidateTransport is separate from parsing. Existing profiles must remain
// readable and exportable even after the bundled core removes a transport.
func ValidateTransport(node ServerObj) error {
	var network string
	switch n := node.(type) {
	case *V2Ray:
		network = v2rayNetwork(n.Net)
		switch network {
		case "tcp", "ws", "kcp", "grpc", "httpupgrade", "xhttp":
			return nil
		}
	case *Trojan:
		network = strings.ToLower(n.Type)
		switch network {
		case "", "tcp", "raw", "original", "ws", "websocket", "kcp", "mkcp", "grpc":
			return nil
		}
	default:
		return nil
	}
	switch network {
	case "h2", "h3", "http", "quic":
		return fmt.Errorf("transport %q was removed from v2raya_core", network)
	default:
		return fmt.Errorf("unsupported transport for %s", node.GetProtocol())
	}
}

func (original *V2Ray) Configuration(info PriorInfo) (c Configuration, err error) {
	if err := ValidateTransport(original); err != nil {
		return c, err
	}
	v := original.WithConnectionDefaults()
	core := coreObj.OutboundObject{
		Tag:      info.Tag,
		Protocol: v.Protocol,
	}
	port, _ := strconv.Atoi(v.Port)
	switch strings.ToLower(v.Protocol) {
	case "vmess", "vless":
		id := v.ID
		if !info.Offline && v.Mux != "" && v.Mux != "0" && !strings.EqualFold(v.Mux, "false") && !strings.EqualFold(v.Mux, "none") {
			log.Warn("node %q: mux=%v is not supported by the core yet, ignoring multiplex", v.Ps, v.Mux)
		}
		if !info.Offline && (v.BrutalUp != "" || v.BrutalDown != "") {
			log.Warn("node %q: brutal congestion control (%v,%v) is not supported by the core yet, ignoring", v.Ps, v.BrutalUp, v.BrutalDown)
		}
		network := v.Net
		if l := len([]byte(id)); l < 32 || l > 36 {
			id = common.StringToUUID5(id)
		}
		core.StreamSettings = &coreObj.StreamSettings{
			Network: network,
		}
		switch strings.ToLower(v.Protocol) {
		case "vmess":
			if !info.Offline {
				if ok, t, err := ntp.IsDatetimeSynced(); err == nil && !ok {
					return Configuration{}, fmt.Errorf("please sync datetime first. Your datetime is %v, and the "+
						"correct datetime is %v", time.Now().Local().Format(ntp.DisplayFormat), t.Local().Format(ntp.DisplayFormat))
				}
			}
			var aid int
			if _aid, err := strconv.Atoi(v.Aid); err == nil {
				aid = _aid
			}
			core.Settings.Vnext = []coreObj.Vnext{
				{
					Address: v.Add,
					Port:    port,
					Users: []coreObj.User{
						{
							ID:       id,
							AlterID:  aid,
							Security: v.Security,
						},
					},
				},
			}
		case "vless":
			core.Settings.Vnext = []coreObj.Vnext{
				{
					Address: v.Add,
					Port:    port,
					Users: []coreObj.User{
						{
							ID:         id,
							Encryption: v.Encryption,
						},
					},
				},
			}
			// if network == "tcp" {
			// 	tcpSetting := coreObj.TCPSettings{
			// 		Header: coreObj.TCPHeader{
			// 			Type: "none",
			// 		},
			// 	}
			// 	core.StreamSettings.TCPSettings = &tcpSetting
			// }
		}
		// 根据传输协议(network)修改streamSettings
		//TODO: QUIC
		switch network {
		case "grpc":
			grpcSettings := coreObj.GrpcSettings{
				ServiceName: v.Path,
			}
			// 解析 gRPC MultiMode
			if v.MultiMode != "" {
				if mm, err := strconv.ParseBool(v.MultiMode); err == nil {
					grpcSettings.MultiMode = mm
				}
			}
			// 解析 gRPC IdleTimeout
			if v.IdleTimeout != "" {
				if it, err := strconv.Atoi(v.IdleTimeout); err == nil {
					grpcSettings.IdleTimeout = it
				}
			}
			// 解析 gRPC HealthCheckTimeout
			if v.HealthCheckTimeout != "" {
				if hct, err := strconv.Atoi(v.HealthCheckTimeout); err == nil {
					grpcSettings.HealthCheckTimeout = hct
				}
			}
			// 解析 gRPC PermitWithoutStream
			if v.PermitWithoutStream != "" {
				if pws, err := strconv.ParseBool(v.PermitWithoutStream); err == nil {
					grpcSettings.PermitWithoutStream = pws
				}
			}
			// 解析 gRPC InitialWindowsSize
			if v.InitialWindowsSize != "" {
				if iws, err := strconv.Atoi(v.InitialWindowsSize); err == nil {
					grpcSettings.InitialWindowsSize = iws
				}
			}
			core.StreamSettings.GrpcSettings = &grpcSettings
		case "ws":
			wsSettings := coreObj.WsSettings{
				Path: v.Path,
				Headers: coreObj.Headers{
					Host: v.Host,
				},
			}
			// 解析 WebSocket Early Data
			if v.MaxEarlyData != "" {
				if med, err := strconv.Atoi(v.MaxEarlyData); err == nil && med > 0 {
					wsSettings.MaxEarlyData = med
					if v.EarlyDataHeaderName != "" {
						wsSettings.EarlyDataHeaderName = v.EarlyDataHeaderName
					}
				}
			}
			core.StreamSettings.WsSettings = &wsSettings
		case "kcp":
			setLegacyKCP(core.StreamSettings, v.Type, v.Path)
		case "tcp":
			if strings.ToLower(v.Type) == "http" {
				tcpSetting := coreObj.TCPSettings{
					ConnectionReuse: true,
					Header: coreObj.TCPHeader{
						Type: "http",
						Request: coreObj.HTTPRequest{
							Version: "1.1",
							Method:  "GET",
							Path:    strings.Split(v.Path, ","),
							Headers: coreObj.HTTPReqHeader{
								Host: strings.Split(v.Host, ","),
								UserAgent: []string{
									"Mozilla/5.0 (Windows NT 10.0; WOW64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/55.0.2883.75 Safari/537.36",
									"Mozilla/5.0 (iPhone; CPU iPhone OS 10_0_2 like Mac OS X) AppleWebKit/601.1 (KHTML, like Gecko) CriOS/53.0.2785.109 Mobile/14A456 Safari/601.1.46",
								},
								AcceptEncoding: []string{"gzip, deflate"},
								Connection:     []string{"keep-alive"},
								Pragma:         "no-cache",
							},
						},
						Response: coreObj.HTTPResponse{
							Version: "1.1",
							Status:  "200",
							Reason:  "OK",
							Headers: coreObj.HTTPRespHeader{
								ContentType:      []string{"application/octet-stream", "video/mpeg"},
								TransferEncoding: []string{"chunked"},
								Connection:       []string{"keep-alive"},
								Pragma:           "no-cache",
							},
						},
					},
				}
				tcpSetting.Header.Request.Headers.Host = strings.Split(v.Host, ",")
				if v.Path != "" {
					tcpSetting.Header.Request.Path = strings.Split(v.Path, ",")
					for i := range tcpSetting.Header.Request.Path {
						if !strings.HasPrefix(tcpSetting.Header.Request.Path[i], "/") {
							tcpSetting.Header.Request.Path[i] = "/" + tcpSetting.Header.Request.Path[i]
						}
					}
				} else {
					tcpSetting.Header.Request.Path = []string{"/"}
				}
				core.StreamSettings.TCPSettings = &tcpSetting
			}
		case "httpupgrade":
			core.StreamSettings.HTTPUPGRADESettings = &coreObj.HTTPUPGRADESettings{
				Path: v.Path,
				Host: v.Host,
			}
		case "xhttp":
			xs := &coreObj.XHTTPSettings{
				Path:             v.Path,
				Host:             v.Host,
				Mode:             v.XHTTPMode,
				NoGRPCHeader:     v.NoGRPCHeader,
				NoSSEHeader:      v.NoSSEHeader,
				UplinkHTTPMethod: v.UplinkHTTPMethod,
			}
			// Parse custom headers
			if v.XHTTPHeaders != "" {
				var hdrs map[string]string
				if err := jsoniter.UnmarshalFromString(v.XHTTPHeaders, &hdrs); err == nil {
					xs.Headers = hdrs
				}
			}
			// Range configs
			if v.ScMaxEachPostBytesFrom != 0 || v.ScMaxEachPostBytesTo != 0 {
				xs.ScMaxEachPostBytes = &coreObj.XHTTPRangeConfig{From: int32(v.ScMaxEachPostBytesFrom), To: int32(v.ScMaxEachPostBytesTo)}
			}
			if v.ScMinPostsIntervalFrom != 0 || v.ScMinPostsIntervalTo != 0 {
				xs.ScMinPostsIntervalMs = &coreObj.XHTTPRangeConfig{From: int32(v.ScMinPostsIntervalFrom), To: int32(v.ScMinPostsIntervalTo)}
			}
			if v.ScMaxBufferedPosts != 0 {
				xs.ScMaxBufferedPosts = int64(v.ScMaxBufferedPosts)
			}
			if v.ScStreamUpServerFrom != 0 || v.ScStreamUpServerTo != 0 {
				xs.ScStreamUpServerSecs = &coreObj.XHTTPRangeConfig{From: int32(v.ScStreamUpServerFrom), To: int32(v.ScStreamUpServerTo)}
			}
			if v.XPaddingBytesFrom != 0 || v.XPaddingBytesTo != 0 {
				xs.XPaddingBytes = &coreObj.XHTTPRangeConfig{From: int32(v.XPaddingBytesFrom), To: int32(v.XPaddingBytesTo)}
			}
			// Xmux
			xmux := &coreObj.XHTTPXmux{HKeepAlivePeriod: v.XmuxHKeepAlive}
			if v.XmuxMaxConcurFrom != 0 || v.XmuxMaxConcurTo != 0 {
				xmux.MaxConcurrency = &coreObj.XHTTPRangeConfig{From: int32(v.XmuxMaxConcurFrom), To: int32(v.XmuxMaxConcurTo)}
			}
			if v.XmuxMaxConnFrom != 0 || v.XmuxMaxConnTo != 0 {
				xmux.MaxConnections = &coreObj.XHTTPRangeConfig{From: int32(v.XmuxMaxConnFrom), To: int32(v.XmuxMaxConnTo)}
			}
			if v.XmuxCMaxReuseFrom != 0 || v.XmuxCMaxReuseTo != 0 {
				xmux.CMaxReuseTimes = &coreObj.XHTTPRangeConfig{From: int32(v.XmuxCMaxReuseFrom), To: int32(v.XmuxCMaxReuseTo)}
			}
			if v.XmuxHMaxReqFrom != 0 || v.XmuxHMaxReqTo != 0 {
				xmux.HMaxRequestTimes = &coreObj.XHTTPRangeConfig{From: int32(v.XmuxHMaxReqFrom), To: int32(v.XmuxHMaxReqTo)}
			}
			if v.XmuxHMaxReusableFrom != 0 || v.XmuxHMaxReusableTo != 0 {
				xmux.HMaxReusableSecs = &coreObj.XHTTPRangeConfig{From: int32(v.XmuxHMaxReusableFrom), To: int32(v.XmuxHMaxReusableTo)}
			}
			// Only attach xmux if any field is set
			if xmux.MaxConcurrency != nil || xmux.MaxConnections != nil ||
				xmux.CMaxReuseTimes != nil || xmux.HMaxRequestTimes != nil ||
				xmux.HMaxReusableSecs != nil || xmux.HKeepAlivePeriod != 0 {
				xs.Xmux = xmux
			}
			core.StreamSettings.XHTTPSettings = xs
		default:
			return Configuration{}, fmt.Errorf("unexpected transport type: %v", v.Net)
		}
		if strings.ToLower(v.TLS) == "tls" {
			core.StreamSettings.Security = "tls"
			pins, err := coreObj.PinnedPeerCertSha256Hex(v.PinnedPeerCertSha256)
			if err != nil {
				return Configuration{}, err
			}
			core.StreamSettings.TLSSettings = &coreObj.TLSSettings{
				PinnedPeerCertSha256: pins,
				VerifyPeerCertByName: v.VerifyPeerCertByName,
			}
			// SNI
			if v.SNI != "" {
				core.StreamSettings.TLSSettings.ServerName = v.SNI
			} else if v.Host != "" {
				core.StreamSettings.TLSSettings.ServerName = strings.TrimSpace(strings.SplitN(v.Host, ",", 2)[0])
			}
			// Alpn
			if v.Alpn != "" {
				alpn := strings.Split(v.Alpn, ",")
				for i := range alpn {
					alpn[i] = strings.TrimSpace(alpn[i])
				}
				core.StreamSettings.TLSSettings.Alpn = alpn
			}
			// uTLS fingerprint
			core.StreamSettings.TLSSettings.Fingerprint = v.Fingerprint
		} else if strings.ToLower(v.TLS) == "xtls" {
			core.StreamSettings.Security = "xtls"
			pins, err := coreObj.PinnedPeerCertSha256Hex(v.PinnedPeerCertSha256)
			if err != nil {
				return Configuration{}, err
			}
			core.StreamSettings.XTLSSettings = &coreObj.TLSSettings{
				PinnedPeerCertSha256: pins,
				VerifyPeerCertByName: v.VerifyPeerCertByName,
			}
			// SNI
			if v.SNI != "" {
				core.StreamSettings.XTLSSettings.ServerName = v.SNI
			} else if v.Host != "" {
				core.StreamSettings.XTLSSettings.ServerName = strings.TrimSpace(strings.SplitN(v.Host, ",", 2)[0])
			}
			if v.Alpn != "" {
				alpn := strings.Split(v.Alpn, ",")
				for i := range alpn {
					alpn[i] = strings.TrimSpace(alpn[i])
				}
				core.StreamSettings.XTLSSettings.Alpn = alpn
			}
		} else if strings.ToLower(v.TLS) == "reality" {
			core.StreamSettings.Security = "reality"
			core.StreamSettings.RealitySettings = &coreObj.RealitySettings{
				ServerName:  v.SNI,
				Fingerprint: v.Fingerprint,
				Show:        false,
				PublicKey:   v.PublicKey,
				ShortID:     v.ShortId,
				SpiderX:     v.SpiderX,
			}
		}
		// Flow
		if v.Flow != "" {
			vnext := core.Settings.Vnext.([]coreObj.Vnext)
			vnext[0].Users[0].Flow = v.Flow
			core.Settings.Vnext = vnext
		}
	}
	return Configuration{
		CoreOutbound: core,
		PluginChain:  "",
		UDPSupport:   true,
	}, nil
}

func (v *V2Ray) ExportToURL() string {
	switch v.Protocol {
	case "vless":
		// https://github.com/XTLS/Xray-core/issues/91
		var query = make(url.Values)
		network := v2rayNetwork(v.Net)
		setValue(&query, "type", network)
		setValue(&query, "security", v.TLS)
		switch network {
		case "ws", "http", "h2":
			setValue(&query, "path", v.Path)
			setValue(&query, "host", v.Host)
			if v.MaxEarlyData != "" {
				setValue(&query, "maxEarlyData", v.MaxEarlyData)
			}
			if v.EarlyDataHeaderName != "" {
				setValue(&query, "earlyDataHeaderName", v.EarlyDataHeaderName)
			}
		case "kcp":
			setValue(&query, "headerType", v.Type)
			setValue(&query, "seed", v.Path)
		case "tcp":
			setValue(&query, "headerType", v.Type)
			setValue(&query, "host", v.Host)
			setValue(&query, "path", v.Path)
		case "grpc":
			setValue(&query, "serviceName", v.Path)
			setValue(&query, "multiMode", v.MultiMode)
			setValue(&query, "idleTimeout", v.IdleTimeout)
			setValue(&query, "healthCheckTimeout", v.HealthCheckTimeout)
			setValue(&query, "permitWithoutStream", v.PermitWithoutStream)
			setValue(&query, "initialWindowsSize", v.InitialWindowsSize)
		case "httpupgrade":
			setValue(&query, "path", v.Path)
			setValue(&query, "host", v.Host)
		case "quic":
			setValue(&query, "headerType", v.Type)
			setValue(&query, "key", v.Key)
			setValue(&query, "quicSecurity", v.QuicSecurity)
		case "xhttp":
			setValue(&query, "path", v.Path)
			setValue(&query, "host", v.Host)
			setValue(&query, "xhttpMode", v.XHTTPMode)
			if v.XHTTPHeaders != "" {
				setValue(&query, "xhttpHeaders", v.XHTTPHeaders)
			}
			if v.NoGRPCHeader {
				setValue(&query, "noGRPCHeader", "true")
			}
			if v.NoSSEHeader {
				setValue(&query, "noSSEHeader", "true")
			}
			if v.UplinkHTTPMethod != "" {
				setValue(&query, "uplinkHTTPMethod", v.UplinkHTTPMethod)
			}
			setIntQuery(&query, "scMaxEachPostBytesFrom", v.ScMaxEachPostBytesFrom)
			setIntQuery(&query, "scMaxEachPostBytesTo", v.ScMaxEachPostBytesTo)
			setIntQuery(&query, "scMinPostsIntervalFrom", v.ScMinPostsIntervalFrom)
			setIntQuery(&query, "scMinPostsIntervalTo", v.ScMinPostsIntervalTo)
			setIntQuery(&query, "scMaxBufferedPosts", v.ScMaxBufferedPosts)
			setIntQuery(&query, "scStreamUpServerFrom", v.ScStreamUpServerFrom)
			setIntQuery(&query, "scStreamUpServerTo", v.ScStreamUpServerTo)
			setIntQuery(&query, "xPaddingBytesFrom", v.XPaddingBytesFrom)
			setIntQuery(&query, "xPaddingBytesTo", v.XPaddingBytesTo)
			setIntQuery(&query, "xmuxMaxConcurFrom", v.XmuxMaxConcurFrom)
			setIntQuery(&query, "xmuxMaxConcurTo", v.XmuxMaxConcurTo)
			setIntQuery(&query, "xmuxMaxConnFrom", v.XmuxMaxConnFrom)
			setIntQuery(&query, "xmuxMaxConnTo", v.XmuxMaxConnTo)
			setIntQuery(&query, "xmuxCMaxReuseFrom", v.XmuxCMaxReuseFrom)
			setIntQuery(&query, "xmuxCMaxReuseTo", v.XmuxCMaxReuseTo)
			setIntQuery(&query, "xmuxHMaxReqFrom", v.XmuxHMaxReqFrom)
			setIntQuery(&query, "xmuxHMaxReqTo", v.XmuxHMaxReqTo)
			setIntQuery(&query, "xmuxHMaxReusableFrom", v.XmuxHMaxReusableFrom)
			setIntQuery(&query, "xmuxHMaxReusableTo", v.XmuxHMaxReusableTo)
			if v.XmuxHKeepAlive != 0 {
				setValue(&query, "xmuxHKeepAlive", strconv.FormatInt(v.XmuxHKeepAlive, 10))
			}
		}
		if v.TLS != "none" {
			setValue(&query, "flow", v.Flow)
			setValue(&query, "sni", v.SNI)
			setValue(&query, "alpn", v.Alpn)
			setValue(&query, "pinnedPeerCertSha256", v.PinnedPeerCertSha256)
			setValue(&query, "verifyPeerCertByName", v.VerifyPeerCertByName)
			setValue(&query, "fp", v.Fingerprint)
			if v.TLS == "reality" {
				setValue(&query, "pbk", v.PublicKey)
				setValue(&query, "sid", v.ShortId)
				setValue(&query, "spx", v.SpiderX)
			}
		}
		if v.Encryption != "" && v.Encryption != "none" {
			setValue(&query, "encryption", v.Encryption)
		}
		if v.Mux != "" {
			setValue(&query, "mux", v.Mux)
		}
		if v.TLSFragment != "" {
			setValue(&query, "tlsfragment", v.TLSFragment)
		}
		if v.TLSTricks != "" {
			setValue(&query, "tls-tricks", v.TLSTricks)
		}
		if v.BrutalUp != "" || v.BrutalDown != "" {
			setValue(&query, "brutal", v.BrutalUp+","+v.BrutalDown)
		}

		U := url.URL{
			Scheme:   "vless",
			User:     url.User(v.ID),
			Host:     net.JoinHostPort(v.Add, v.Port),
			RawQuery: query.Encode(),
			Fragment: v.Ps,
		}
		return U.String()
	case "vmess":
		export := *v
		export.V, export.Net = "2", v2rayNetwork(v.Net)
		b, _ := jsoniter.Marshal(export)
		return "vmess://" + base64.RawStdEncoding.EncodeToString(b)
	}
	log.Warn("unexpected protocol: %v", v.Protocol)
	return ""
}

func (v *V2Ray) NeedPluginPort() bool {
	return false
}

func (v *V2Ray) ProtoToShow() string {
	if v.TLS != "" && v.TLS != "none" {
		return fmt.Sprintf("%v(%v+%v)", v.Protocol, v.Net, v.TLS)
	}
	return fmt.Sprintf("%v(%v)", v.Protocol, v.Net)
}

func (v *V2Ray) GetProtocol() string {
	return v.Protocol
}

func (v *V2Ray) GetHostname() string {
	return v.Add
}

func (v *V2Ray) GetPort() int {
	p, _ := strconv.Atoi(v.Port)
	return p
}

func (v *V2Ray) GetName() string {
	return v.Ps
}

func (v *V2Ray) SetName(name string) {
	v.Ps = name
}
