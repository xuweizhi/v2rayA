package serverObj

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestV2rayNShareCompatibility(t *testing.T) {
	node, err := ParseWireGuardURL("wireguard://private@host:1234?publickey=pub%2B&presharedkey=psk%2F&dns=::1")
	if err != nil || node.PublicKey != "pub+" || node.PreSharedKey != "psk/" {
		t.Fatal("WireGuard aliases", err)
	}
	wg, err := ParseWireGuardURL(node.ExportToURL())
	if err != nil || *wg != *node {
		t.Fatal("WireGuard round trip", err)
	}
	for _, query := range []string{"publicKey=a&publickey=b", "publicKey=&publickey=b", "publickey=a&presharedkey=x&preSharedKey=y", "address=::1"} {
		if _, err := ParseWireGuardURL("wireguard://key@host:1234?" + query); err == nil {
			t.Fatal("accepted missing or conflicting key")
		}
	}
	const id = "00000000-0000-4000-8000-000000000001"
	for _, sep := range []string{":", "%3A"} {
		n, err := ParseTuicURL("tuic://" + id + sep + "p%40ss%3A%252F@[::1]:443?sni=host")
		if err != nil || n.UUID != id || n.Password != "p@ss:%2F" {
			t.Fatal("TUIC credentials", err)
		}
		old := *n
		old.UUID, old.Password = id+":"+n.Password, ""
		for _, item := range []*Tuic{n, &old} {
			round, err := ParseTuicURL(item.ExportToURL())
			if err != nil || *round != *n {
				t.Fatal("TUIC round trip", err)
			}
			c, err := item.Configuration(PriorInfo{})
			if err != nil || !strings.Contains(string(c.CoreOutbound.Settings.Inlined), `"password":"p@ss:%2F"`) {
				t.Fatal("TUIC core credentials", err)
			}
		}
	}
	b64 := base64.RawStdEncoding.EncodeToString
	for _, link := range []string{"socks://" + b64([]byte("user:p:a")) + "@[::1]:1081", "socks://" + b64([]byte("user:p:a@[::1]:1081")), "socks5://user:p%3Aa@[::1]:1081", "socks://user%3Ap%3Aa@[::1]:1081"} {
		n, err := NewFromLink(strings.SplitN(link, ":", 2)[0], link)
		if err != nil {
			t.Fatal(err)
		}
		s := n.(*SOCKS)
		if s.Protocol != "socks5" || s.Server != "::1" || s.Username != "user" || s.Password != "p:a" || s.Port != 1081 {
			t.Fatal("SOCKS tuple")
		}
		rt, err := ParseSocksURL(s.ExportToURL())
		if err != nil || *s != *rt {
			t.Fatal("SOCKS round trip", err)
		}
	}
	for _, link := range []string{"socks://bad!", "socks://bad!@host:1080", "socks://dXNlcjpw====@host:1080"} {
		if _, err := ParseSocksURL(link); err == nil {
			t.Fatal("accepted invalid SOCKS alias encoding")
		}
	}
	for _, authority := range []string{"host", "host:443", "[::1]"} {
		n, err := ParseAnyTLSURL("anytls://p%252F@" + authority + "?sni=test")
		if err != nil || n.Port != 443 {
			t.Fatal("AnyTLS default", err)
		}
		c, err := n.Configuration(PriorInfo{})
		if err != nil || !strings.Contains(string(c.CoreOutbound.Settings.Inlined), `"password":"p%2F"`) {
			t.Fatal("AnyTLS credentials", err)
		}
	}
	for _, port := range []string{"", "0", "65536", "bad"} {
		if _, e := ParseAnyTLSURL("anytls://x@host:" + port); e == nil {
			t.Fatal("accepted invalid port", port)
		}
	}
}
