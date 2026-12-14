package serverObj

import (
	"encoding/json"
	"testing"
)

func TestAnyTLSPeerAliasAndSNIPrecedence(t *testing.T) {
	sni := func(url string) string {
		n, err := ParseAnyTLSURL(url)
		if err != nil {
			t.Fatal(err)
		}
		conf, err := n.Configuration(PriorInfo{Offline: true})
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			SNI string `json:"sni"`
		}
		if err := json.Unmarshal(conf.CoreOutbound.Settings.Inlined, &got); err != nil {
			t.Fatal(err)
		}
		return got.SNI
	}
	before, after := sni("anytls://example@demo.test:1234?peer=custom.test"), sni("anytls://example@demo.test:1234/?sni=custom.test")
	if before != "custom.test" || before != after || sni("anytls://example@demo.test:1234?sni=custom.test&peer=ignored.test") != before {
		t.Errorf("AnyTLS SNI changed from %q to %q after editing without field changes", before, after)
	}
}

func TestRemovedTransportRemainsExportable(t *testing.T) {
	for _, network := range []string{"quic", "http", "h2", "h3"} {
		node, err := ParseVlessURL("vless://id@demo.test:443?type=" + network)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = node.Configuration(PriorInfo{Offline: true}); err == nil {
			t.Errorf("configured %s", network)
		}
		saved, err := ParseVlessURL(node.ExportToURL())
		if err != nil || saved.Net != network {
			t.Fatalf("lost original network %q: %v", network, err)
		}
	}
}
