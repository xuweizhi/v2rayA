package serverObj

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/v2rayA/v2rayA/kernel/coreObj"
)

func init() {
	FromLinkRegister("anytls", NewAnyTLS)
	EmptyRegister("anytls", func() (ServerObj, error) {
		return new(AnyTLS), nil
	})
}

type AnyTLS struct {
	Name          string `json:"name"`
	Server        string `json:"server"`
	Port          int    `json:"port"`
	Protocol      string `json:"protocol"`
	Link          string `json:"link"`
	AllowInsecure bool   `json:"allowInsecure"`
}

func NewAnyTLS(link string) (ServerObj, error) {
	return ParseAnyTLSURL(link)
}

func ParseAnyTLSURL(link string) (data *AnyTLS, err error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	port := 443
	if u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return nil, ErrInvalidParameter
	}
	if u.Port() != "" {
		port, err = strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 {
			return nil, ErrInvalidParameter
		}
	}
	q := u.Query()
	allowInsecure := isQueryTruthy(q.Get("insecure")) ||
		isQueryTruthy(q.Get("allow_insecure")) ||
		isQueryTruthy(q.Get("allowInsecure"))
	return &AnyTLS{
		Name:          u.Fragment,
		Server:        u.Hostname(),
		Port:          port,
		Protocol:      "anytls",
		Link:          link,
		AllowInsecure: allowInsecure,
	}, nil
}

// anytlsSettings holds the settings serialized into the hybrid-core xray config.
type anytlsSettings struct {
	Address              string `json:"address"`
	Port                 int    `json:"port"`
	Password             string `json:"password"`
	SNI                  string `json:"sni,omitempty"`
	MinIdleSessions      int    `json:"min_idle_sessions,omitempty"`
	AllowInsecure        bool   `json:"allow_insecure,omitempty"`
	PinnedPeerCertSha256 string `json:"pinned_peer_cert_sha256,omitempty"`
	VerifyPeerCertByName string `json:"verify_peer_cert_by_name,omitempty"`
}

func (s *AnyTLS) Configuration(info PriorInfo) (c Configuration, err error) {
	u, err := url.Parse(s.Link)
	if err != nil {
		return c, fmt.Errorf("anytls: parse link: %w", err)
	}

	password := ""
	if u.User != nil {
		password = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			password += ":" + pw
		}
	}
	q := u.Query()
	sni := q.Get("sni")
	if sni == "" {
		sni = q.Get("peer")
	}
	minIdle, _ := strconv.Atoi(q.Get("minIdleSession"))
	if minIdle < 0 {
		minIdle = 0
	}

	settingsJSON, err := json.Marshal(anytlsSettings{
		Address:              s.Server,
		Port:                 s.Port,
		Password:             password,
		SNI:                  sni,
		MinIdleSessions:      minIdle,
		AllowInsecure:        s.AllowInsecure,
		PinnedPeerCertSha256: q.Get("pinnedPeerCertSha256"),
		VerifyPeerCertByName: q.Get("verifyPeerCertByName"),
	})
	if err != nil {
		return c, fmt.Errorf("anytls: marshal settings: %w", err)
	}

	return Configuration{
		CoreOutbound: coreObj.OutboundObject{
			Tag:      info.Tag,
			Protocol: "anytls",
			Settings: coreObj.Settings{Inlined: settingsJSON},
		},
		UDPSupport: true,
	}, nil
}

func (s *AnyTLS) ExportToURL() string {
	return updateLinkFragment(s.Link, s.Name)
}

func (s *AnyTLS) NeedPluginPort() bool {
	return false
}

func (s *AnyTLS) ProtoToShow() string {
	return fmt.Sprintf("anytls")
}

func (s *AnyTLS) GetProtocol() string {
	return s.Protocol
}

func (s *AnyTLS) GetHostname() string {
	return s.Server
}

func (s *AnyTLS) GetPort() int {
	return s.Port
}

func (s *AnyTLS) GetName() string {
	return s.Name
}

func (s *AnyTLS) SetName(name string) {
	s.Name = name
	s.Link = updateLinkFragment(s.Link, name)
}
