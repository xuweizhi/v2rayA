package serverObj

import (
	"encoding/base64"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/v2rayA/v2rayA/kernel/coreObj"
)

func init() {
	FromLinkRegister("socks", NewSOCKS)
	FromLinkRegister("socks5", NewSOCKS)
	EmptyRegister("socks5", func() (ServerObj, error) {
		return new(SOCKS), nil
	})
}

type SOCKS struct {
	Name     string `json:"name"`
	Server   string `json:"server"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	Protocol string `json:"protocol"`
}

func NewSOCKS(link string) (ServerObj, error) {
	return ParseSocksURL(link)
}

func ParseSocksURL(u string) (data *SOCKS, err error) {
	// Older v2rayN versions encode user:password@host:port as one base64 string.
	if raw, alias := strings.CutPrefix(u, "socks://"); alias {
		authority, fragment, hasFragment := strings.Cut(raw, "#")
		if !strings.Contains(authority, "@") {
			if decoded, ok := decodeSocksBase64(authority); ok {
				if at := strings.LastIndex(decoded, "@"); at >= 0 {
					user, password, ok := strings.Cut(decoded[:at], ":")
					if !ok {
						return nil, ErrInvalidParameter
					}
					u = "socks5://" + url.UserPassword(user, password).String() + "@" + decoded[at+1:]
					if hasFragment {
						u += "#" + fragment
					}
				}
			}
		}
	}
	t, err := url.Parse(u)
	if err != nil {
		return nil, ErrInvalidParameter
	}
	var port int
	if t.Port() != "" {
		port, err = strconv.Atoi(t.Port())
		if err != nil || port < 0 || port > 65535 {
			return nil, ErrInvalidParameter
		}
	}
	if t.Hostname() == "" || (t.Scheme == "socks" && port == 0) {
		return nil, ErrInvalidParameter
	}
	data = &SOCKS{
		Name:   t.Fragment,
		Server: t.Hostname(),
		Port:   port,
	}
	if t.User != nil && len(t.User.String()) > 0 {
		data.Username = t.User.Username()
		data.Password, _ = t.User.Password()
	}
	switch t.Scheme {
	case "socks", "socks5":
		if t.Scheme == "socks" && t.User != nil {
			if _, plain := t.User.Password(); !plain {
				raw := t.User.Username()
				if !strings.Contains(raw, ":") {
					var ok bool
					raw, ok = decodeSocksBase64(raw)
					if !ok {
						return nil, ErrInvalidParameter
					}
				}
				user, password, found := strings.Cut(raw, ":")
				if !found {
					return nil, ErrInvalidParameter
				}
				data.Username, data.Password = user, password
			}
		}
		data.Protocol = "socks5"
		if data.Port == 0 {
			data.Port = 1080
		}
	default:
		data.Protocol = t.Scheme
	}
	return data, nil
}

func decodeSocksBase64(s string) (string, bool) {
	for _, codec := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		b, err := codec.DecodeString(s)
		if err == nil {
			return string(b), true
		}
	}
	return "", false
}

func (h *SOCKS) Configuration(info PriorInfo) (c Configuration, err error) {
	// socks5 is natively supported by v2ray/xray core; use a direct outbound
	// instead of routing through the daeuniverse/outbound plugin chain.
	servers := []coreObj.Server{
		{Address: h.Server, Port: h.Port},
	}
	if h.Username != "" {
		servers[0].Users = []coreObj.OutboundUser{
			{User: h.Username, Pass: h.Password},
		}
	}
	return Configuration{
		CoreOutbound: coreObj.OutboundObject{
			Tag:      info.Tag,
			Protocol: "socks",
			Settings: coreObj.Settings{
				Servers: servers,
			},
		},
		UDPSupport: true,
	}, nil
}

func (h *SOCKS) ExportToURL() string {
	var user *url.Userinfo
	if h.Username != "" {
		user = url.UserPassword(h.Username, h.Password)
	}
	u := &url.URL{
		Scheme:   h.Protocol,
		User:     user,
		Host:     net.JoinHostPort(h.Server, strconv.Itoa(h.Port)),
		Fragment: h.Name,
	}
	return u.String()
}

func (h *SOCKS) NeedPluginPort() bool {
	return false
}

func (h *SOCKS) ProtoToShow() string {
	return h.Protocol
}

func (h *SOCKS) GetProtocol() string {
	return h.Protocol
}

func (h *SOCKS) GetHostname() string {
	return h.Server
}

func (h *SOCKS) GetPort() int {
	return h.Port
}

func (h *SOCKS) GetName() string {
	return h.Name
}

func (h *SOCKS) SetName(name string) {
	h.Name = name
}
