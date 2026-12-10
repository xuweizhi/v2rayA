package serverObj

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/v2rayA/v2rayA/kernel/coreObj"
)

func init() {
	FromLinkRegister("wireguard", NewWireGuard)
	EmptyRegister("wireguard", func() (ServerObj, error) {
		return new(WireGuard), nil
	})
}

type WireGuard struct {
	Name         string `json:"name"`
	Server       string `json:"server"`
	Port         int    `json:"port"`
	PublicKey    string `json:"publicKey"`
	SecretKey    string `json:"secretKey"`
	Address      string `json:"address"`
	PrivateKey   string `json:"privateKey"`
	PreSharedKey string `json:"preSharedKey"`
	DNS          string `json:"dns,omitempty"`
	AllowedIPs   string `json:"allowedIPs"`
	KeepAlive    int    `json:"keepAlive"`
	Workers      int    `json:"workers"`
	Mtu          int    `json:"mtu"`
	Reserved     string `json:"reserved"`
	KernelMode   bool   `json:"kernelMode"`
	Protocol     string `json:"protocol"`
}

func NewWireGuard(link string) (ServerObj, error) {
	return ParseWireGuardURL(link)
}

func ParseWireGuardURL(link string) (data *WireGuard, err error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return nil, err
	}
	q := u.Query()
	alias := func(name, alternate string) (string, error) {
		value := ""
		seen := false
		for _, key := range []string{name, alternate} {
			for _, v := range q[key] {
				if seen && value != v {
					return "", fmt.Errorf("conflicting WireGuard %s values", name)
				}
				value, seen = v, true
			}
		}
		return value, nil
	}
	pub, err := alias("publicKey", "publickey")
	if err != nil {
		return nil, err
	}
	if pub == "" {
		return nil, errors.New("missing WireGuard public key")
	}
	psk, err := alias("preSharedKey", "presharedkey")
	if err != nil {
		return nil, err
	}
	keepAlive, _ := strconv.Atoi(q.Get("keepAlive"))
	workers, _ := strconv.Atoi(q.Get("workers"))
	mtu, _ := strconv.Atoi(q.Get("mtu"))

	privateKey := ""
	if u.User != nil {
		privateKey = u.User.Username()
	}

	return &WireGuard{
		Name:         u.Fragment,
		Server:       u.Hostname(),
		Port:         port,
		PrivateKey:   privateKey,
		PublicKey:    pub,
		Address:      q.Get("address"),
		DNS:          strings.Join(q["dns"], ","),
		PreSharedKey: psk,
		AllowedIPs:   q.Get("allowedIPs"),
		KeepAlive:    keepAlive,
		Workers:      workers,
		Mtu:          mtu,
		Reserved:     q.Get("reserved"),
		KernelMode:   q.Get("kernelMode") == "true",
		Protocol:     "wireguard",
	}, nil
}

func (s *WireGuard) Configuration(info PriorInfo) (c Configuration, err error) {
	if s.PublicKey == "" {
		return c, errors.New("missing WireGuard public key: refresh the subscription or re-import the original configuration")
	}
	// Parse AllowedIPs
	var allowedIPs []string
	for _, entry := range strings.Split(s.AllowedIPs, ",") {
		entry = strings.TrimSpace(entry)
		if entry != "" {
			allowedIPs = append(allowedIPs, entry)
		}
	}
	if len(allowedIPs) == 0 {
		allowedIPs = []string{"0.0.0.0/0", "::/0"}
	}

	// Parse Address (comma-separated, trimmed, omitting empties; nil lets Xray use its default)
	var addresses []string
	for _, entry := range strings.Split(s.Address, ",") {
		entry = strings.TrimSpace(entry)
		if entry != "" {
			addresses = append(addresses, entry)
		}
	}

	// Parse Reserved
	var reserved []int
	if s.Reserved != "" {
		parts := strings.Split(s.Reserved, ",")
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				v, _ := strconv.Atoi(p)
				reserved = append(reserved, v)
			}
		}
	}

	// Build WireGuard settings
	settings := coreObj.WireGuardSettings{
		SecretKey: s.privateKey(),
		Peers: []coreObj.WireGuardPeer{{
			Endpoint:     net.JoinHostPort(s.Server, strconv.Itoa(s.Port)),
			PublicKey:    s.PublicKey,
			PreSharedKey: s.PreSharedKey,
			AllowedIPs:   allowedIPs,
			KeepAlive:    s.KeepAlive,
		}},
		NoKernelTun: !s.KernelMode,
	}

	if len(addresses) > 0 {
		settings.Address = addresses
	}
	if s.Mtu > 0 {
		settings.Mtu = s.Mtu
	}
	if len(reserved) > 0 {
		settings.Reserved = reserved
	}

	settingsJSON, err := json.Marshal(settings)
	if err != nil {
		return c, err
	}

	return Configuration{
		CoreOutbound: coreObj.OutboundObject{
			Tag:      info.Tag,
			Protocol: "wireguard",
			Settings: coreObj.Settings{Inlined: settingsJSON},
		},
		UDPSupport: true,
	}, nil
}

func (s *WireGuard) privateKey() string {
	if s.PrivateKey != "" {
		return s.PrivateKey
	}
	return s.SecretKey
}

func (s *WireGuard) ExportToURL() string {
	var query = make(url.Values)
	setValue(&query, "publicKey", s.PublicKey)
	setValue(&query, "address", s.Address)
	setValue(&query, "dns", s.DNS)
	setValue(&query, "preSharedKey", s.PreSharedKey)
	setValue(&query, "allowedIPs", s.AllowedIPs)
	if s.KeepAlive > 0 {
		setValue(&query, "keepAlive", strconv.Itoa(s.KeepAlive))
	}
	if s.Workers > 0 {
		setValue(&query, "workers", strconv.Itoa(s.Workers))
	}
	if s.Mtu > 0 {
		setValue(&query, "mtu", strconv.Itoa(s.Mtu))
	}
	if s.Reserved != "" {
		setValue(&query, "reserved", s.Reserved)
	}
	if s.KernelMode {
		setValue(&query, "kernelMode", "true")
	}

	u := url.URL{
		Scheme:   "wireguard",
		User:     url.User(s.privateKey()),
		Host:     net.JoinHostPort(s.Server, strconv.Itoa(s.Port)),
		RawQuery: query.Encode(),
		Fragment: s.Name,
	}
	return u.String()
}

func (s *WireGuard) NeedPluginPort() bool { return false }
func (s *WireGuard) ProtoToShow() string  { return "WireGuard" }
func (s *WireGuard) GetProtocol() string  { return s.Protocol }
func (s *WireGuard) GetHostname() string  { return s.Server }
func (s *WireGuard) GetPort() int         { return s.Port }
func (s *WireGuard) GetName() string      { return s.Name }
func (s *WireGuard) SetName(name string)  { s.Name = name }
