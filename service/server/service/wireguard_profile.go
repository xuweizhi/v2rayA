package service

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

func wireGuardLine(line string) string {
	line, _, _ = strings.Cut(line, "#")
	return strings.TrimSpace(line)
}

func isWireGuardProfile(raw string) bool {
	for line := range strings.SplitSeq(raw, "\n") {
		if line = wireGuardLine(line); line != "" {
			return strings.EqualFold(line, "[Interface]")
		}
	}
	return false
}

type wgSection struct {
	fields map[string]string
	err    error
}

func wgValues(s string) []string {
	var values []string
	for part := range strings.SplitSeq(s, ",") {
		values = append(values, strings.TrimSpace(part))
	}
	return values
}

func wgKey(s string) bool {
	b, err := base64.StdEncoding.DecodeString(s)
	return err == nil && len(b) == 32
}

func wgPrefixes(value string) (string, error) {
	values := wgValues(value)
	for i, v := range values {
		if ip, err := netip.ParseAddr(v); err == nil && ip.Zone() == "" {
			values[i] = netip.PrefixFrom(ip, ip.BitLen()).String()
			continue
		}
		prefix, err := netip.ParsePrefix(v)
		if err != nil {
			return "", fmt.Errorf("invalid or missing network prefix")
		}
		values[i] = prefix.String()
	}
	return strings.Join(values, ","), nil
}

func wgNumber(fields map[string]string, key string, min, max int) (int, error) {
	v, ok := fields[key]
	if !ok {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("invalid %s", key)
	}
	return n, nil
}

func parseWireGuardProfile(raw string, report *ImportResult) ([]serverObj.ServerObj, error) {
	var iface *wgSection
	var section *wgSection
	var peers []*wgSection
	warnings := make(map[ImportWarning]bool)
	warn := func(code, field string) {
		message := ImportWarning{Code: code, Field: field}
		if !warnings[message] && len(report.Warnings) < maxImportReasons {
			warnings[message] = true
			report.Warnings = append(report.Warnings, message)
		}
	}
	for i, line := range strings.Split(raw, "\n") {
		line = wireGuardLine(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = &wgSection{fields: make(map[string]string)}
			switch strings.ToLower(line) {
			case "[interface]":
				if iface != nil {
					return nil, fmt.Errorf("line %d: duplicate Interface", i+1)
				}
				iface = section
			case "[peer]":
				peers = append(peers, section)
			default:
				return nil, fmt.Errorf("line %d: unknown WireGuard section", i+1)
			}
			continue
		}
		if section == nil {
			return nil, fmt.Errorf("line %d: missing WireGuard section", i+1)
		}
		field, value, found := strings.Cut(line, "=")
		field = strings.TrimSpace(field)
		key := strings.ToLower(field)
		value = strings.TrimSpace(value)
		if !found || value == "" {
			section.err = fmt.Errorf("line %d: missing field value", i+1)
			continue
		}
		multi := false
		if section == iface {
			switch key {
			case "address", "dns":
				multi = true
			case "privatekey", "mtu":
			case "table", "listenport", "fwmark", "preup", "postup", "predown", "postdown", "saveconfig":
				warn("wireguardHostField", field)
				continue
			default:
				section.err = fmt.Errorf("line %d: unknown Interface field", i+1)
				continue
			}
		} else {
			switch key {
			case "allowedips":
				multi = true
			case "publickey", "presharedkey", "persistentkeepalive", "endpoint":
			default:
				section.err = fmt.Errorf("line %d: unknown Peer field", i+1)
				continue
			}
		}
		if old, ok := section.fields[key]; ok {
			if multi {
				value = old + "," + value
			} else if old != value {
				section.err = fmt.Errorf("line %d: conflicting %s", i+1, key)
			}
		}
		section.fields[key] = value
	}
	if iface == nil {
		return nil, fmt.Errorf("missing WireGuard Interface")
	}
	if iface.err != nil {
		return nil, iface.err
	}
	f := iface.fields
	if !wgKey(f["privatekey"]) {
		return nil, fmt.Errorf("invalid or missing Interface PrivateKey")
	}
	addresses, err := wgPrefixes(f["address"])
	if err != nil {
		return nil, fmt.Errorf("invalid or missing Interface Address")
	}
	mtu, err := wgNumber(f, "mtu", 1, 65535)
	if err != nil {
		return nil, err
	}
	dns := ""
	if f["dns"] != "" {
		dns = strings.Join(wgValues(f["dns"]), ",")
		warn("wireguardDNS", "")
	}
	if len(peers) > 1 {
		warn("wireguardPeers", "")
	}
	if len(peers) == 0 {
		return nil, fmt.Errorf("WireGuard configuration contains no peers")
	}
	var nodes []serverObj.ServerObj
	names := make(map[string]int)
	for i, peer := range peers {
		node, err := wgPeer(peer)
		if err != nil {
			report.skip(fmt.Sprintf("peer %d: %v", i+1, err))
			continue
		}
		node.PrivateKey, node.Address, node.Mtu, node.DNS = f["privatekey"], addresses, mtu, dns
		nodes = append(nodes, node)
		names[node.Name]++
	}
	for _, obj := range nodes {
		node := obj.(*serverObj.WireGuard)
		if names[node.Name] > 1 {
			sum := sha256.Sum256([]byte(node.PublicKey))
			node.Name = fmt.Sprintf("%s (%x)", node.Name, sum[:4])
		}
	}
	return nodes, nil
}

func wgPeer(section *wgSection) (*serverObj.WireGuard, error) {
	if section.err != nil {
		return nil, section.err
	}
	f := section.fields
	if !wgKey(f["publickey"]) {
		return nil, fmt.Errorf("invalid or missing PublicKey")
	}
	if psk := f["presharedkey"]; psk != "" && !wgKey(psk) {
		return nil, fmt.Errorf("invalid PresharedKey")
	}
	host, port, err := net.SplitHostPort(f["endpoint"])
	if err != nil || host == "" {
		return nil, fmt.Errorf("invalid or missing Endpoint")
	}
	endpoint, err := url.Parse("udp://" + f["endpoint"])
	if err != nil || endpoint.User != nil || endpoint.Hostname() != host || endpoint.Host != f["endpoint"] {
		return nil, fmt.Errorf("invalid Endpoint")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("invalid Endpoint port")
	}
	ips, err := wgPrefixes(f["allowedips"])
	if err != nil {
		return nil, fmt.Errorf("invalid or missing AllowedIPs")
	}
	keep, err := wgNumber(f, "persistentkeepalive", 0, 65535)
	if err != nil {
		return nil, err
	}
	return &serverObj.WireGuard{Protocol: "wireguard", Name: net.JoinHostPort(host, port), Server: host, Port: n,
		PublicKey: f["publickey"], PreSharedKey: f["presharedkey"], AllowedIPs: ips, KeepAlive: keep}, nil
}
