package service

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

func TestWireGuardImportPaths(t *testing.T) {
	resetReviewDB(t)
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	contents := fmt.Sprintf("\ufeff# heading\r\n[Interface]\r\n Address = 10.4.0.2/32\nAddress=fd00::2/128\nMTU=1380\nPrivateKey=%s\nDNS=10.4.0.1\nDNS=fd00::1\nPostUp=secret-hook-value\n[Peer]\nPublicKey=%s\nEndpoint=[::1]:51820\nAllowedIPs=10.4.0.0/16\nAllowedIPs=fd00::/64 # local\nPersistentKeepalive=20\nPresharedKey=%s\n[Peer]\nEndpoint=server.invalid:443\nPublicKey=%s\nAllowedIPs=192.168.2.3\n[Peer]\nPublicKey=%s\nEndpoint=host:443\n", key, key, key, key, key)
	for _, source := range []string{contents, base64.StdEncoding.EncodeToString([]byte(contents))} {
		r, e := ImportProfile(ImportRequest{URL: source})
		if e != nil || r.Imported != 2 || r.Skipped != 1 || len(r.Warnings) != 3 {
			t.Fatalf("report %+v %v", r, e)
		}
		if strings.Contains(fmt.Sprint(r.Reasons, r.Warnings), key) || strings.Contains(fmt.Sprint(r.Warnings), "secret-hook-value") {
			t.Fatal("sensitive import diagnostic")
		}
	}
	ns := configure.GetServers()
	if ns[1].ServerObj.(*serverObj.WireGuard).AllowedIPs != "192.168.2.3/32" {
		t.Fatal("single IP allowed range widened")
	}
	node := ns[0].ServerObj.(*serverObj.WireGuard)
	if node.DNS != "10.4.0.1,fd00::1" || node.Address != "10.4.0.2/32,fd00::2/128" || node.Server != "::1" || node.KeepAlive != 20 || node.Mtu != 1380 {
		t.Fatal("incorrect interface or peer fields")
	}
	node, err := serverObj.ParseWireGuardURL(node.ExportToURL())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := node.Configuration(serverObj.PriorInfo{})
	raw := string(cfg.CoreOutbound.Settings.Inlined)
	if err != nil || !strings.Contains(raw, `"allowedIPs":["10.4.0.0/16","fd00::/64"]`) || strings.Contains(raw, "0.0.0.0/0") {
		t.Fatal("unexpected WireGuard networks")
	}
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, contents) }))
	defer sub.Close()
	report, err := ImportProfile(ImportRequest{URL: sub.URL})
	if err != nil || report.Imported != 2 || configure.GetLenSubscriptionServers(0) != 2 {
		t.Fatalf("subscription import: %+v %v", report, err)
	}
	for _, bad := range []string{strings.Replace(contents, "PrivateKey="+key, "PrivateKey=bad", 1), "[Interface]\nAddress=127.0.0.1\nPrivateKey=" + key + "\n[Peer]\nEndpoint=x:123"} {
		if _, err := ImportProfile(ImportRequest{URL: bad}); err == nil {
			t.Fatal("invalid interface or empty peer list accepted")
		}
	}
}
