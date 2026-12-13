package service

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/touch"
)

func TestVMessChecksFollowBundledCoreSecurity(t *testing.T) {
	resetReviewDB(t)
	for _, security := range []string{"", "auto", "none", "NONE", "zero", "ZeRo", "aes-128-gcm", "chacha20-poly1305"} {
		raw := fmt.Sprintf(`{"v":"2","add":"public.example","port":"443","id":"11111111-1111-4111-a111-111111111111","net":"tcp","scy":%q}`, security)
		link := "vmess://" + base64.StdEncoding.EncodeToString([]byte(raw))
		page, err := CheckNodes(NodeCheckRequest{Link: link})
		if err != nil || len(page.Items) != 1 || page.Items[0].Code != "noFinding" || page.Items[0].Severity != "ok" {
			t.Errorf("scy=%q: %+v, %v", security, page.Items, err)
		}
	}
}

func TestNodeChecksUseEmittedSettings(t *testing.T) {
	resetReviewDB(t)
	env := conf.GetEnvironmentConfig()
	old := *env
	defer func() { *env = old }()
	script := filepath.Join(t.TempDir(), "should-not-run")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch \"$0.called\"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	env.PluginManager, env.V2rayBin = script, script
	const v = "vless://00000000-0000-0000-0000-000000000001@public.example:443?type=tcp&"
	for _, tc := range []struct{ link, code string }{
		{v + "security=none&encryption=none#hidden", "plainTransport"},
		{v + "security=none&encryption=mlkem768x25519plus.native.0rtt.test", "noFinding"},
		{v + "security=tls&allowInsecure=1", "noFinding"},
		{v + "security=reality&sni=test.example&pbk=test", "noFinding"},
		{strings.Replace(v, "public.example", "192.168.0.2", 1) + "security=none&encryption=none", "localPlaintext"},
		{"trojan://secret@public.example:443", "noFinding"},
		{"anytls://secret@public.example:443?insecure=1", "skipVerify"},
		{"anytls://secret@public.example:443?insecure=false", "noFinding"},
		{"socks5://user:secret@public.example:8888", "plainTransport"},
		{"socks5://[::1]:8888", "localPlaintext"},
		{"unknown-plugin://hidden", "unchecked"},
	} {
		p, err := CheckNodes(NodeCheckRequest{Link: tc.link})
		if err != nil || len(p.Items) != 1 || p.Items[0].Code != tc.code {
			t.Errorf("expected %s got %+v, %v", tc.code, p, err)
		}
		b, _ := json.Marshal(p)
		if strings.Contains(string(b), "secret") || strings.Contains(string(b), "example") || strings.Contains(string(b), "hidden") {
			t.Error("leaked node inputs")
		}
	}
	if inspectNode(&serverObj.Plugin{}, configure.NewSetting()).Code != "unchecked" {
		t.Fatal("unsupported plugin")
	}
	if _, err := os.Stat(script + ".called"); !os.IsNotExist(err) {
		t.Fatal("called external program")
	}
}

func TestNodeReviewGuardsEditsAndPreferences(t *testing.T) {
	resetReviewDB(t)
	raw := "vless://00000000-0000-0000-0000-000000000001@public.example:443?type=tcp&security=none&encryption=none#hidden"
	report, err := ImportProfile(ImportRequest{URL: raw, Content: true})
	if err != nil || report.Imported != 1 || len(report.Warnings) != 1 || report.Warnings[0].Code != "plainTransport" || report.Warnings[0].Index != 1 || configure.GetServers()[0].Disabled {
		t.Fatalf("%+v %v", report, err)
	}
	first := reviewNode(t, "first")
	second := reviewNode(t, "second")
	if err := configure.AppendSubscriptions([]*configure.SubscriptionRaw{{Address: "https://provider.example", Servers: []configure.ServerRaw{first, second}}}); err != nil {
		t.Fatal(err)
	}
	view := touch.GenerateTouch()
	sub := view.Subscriptions[0]
	req := NodeCheckRequest{Revision: view.Revision, SourceID: sub.SourceID, Offset: 1, Limit: 1}
	p, err := CheckNodes(req)
	if err != nil || p.Total != 2 || len(p.Items) != 1 || p.Items[0].Which.ID != 2 || p.Items[0].SourceID != sub.SourceID {
		t.Fatalf("%+v %v", p, err)
	}
	which := configure.Which{TYPE: configure.ServerType, ID: 1, Link: "secret"}
	items, err := CheckNodes(NodeCheckRequest{Whiches: []configure.Which{which}, Revision: p.Revision})
	if err != nil || len(items.Items) != 1 || items.Items[0].Which.Link != "" {
		t.Fatal(items, err)
	}
	sr := configure.GetServers()[0]
	sr.Latency = "12ms"
	if err = configure.SetServer(0, &sr); err != nil {
		t.Fatal(err)
	}
	if _, err = CheckNodes(req); err != nil {
		t.Fatal("measurement invalidated list", err)
	}
	if err = configure.SetServer(0, &second); err != nil {
		t.Fatal(err)
	}
	if _, err = CheckNodes(req); !errors.Is(err, ErrPreviewChanged) {
		t.Fatal(err)
	}
	if _, err = ImportProfile(ImportRequest{URL: raw, Which: &which, CheckRevision: p.Revision}); !errors.Is(err, ErrPreviewChanged) {
		t.Fatal(err)
	}
	sub.CheckRevision = p.Revision
	sub.Extra.DisabledTags = []string{"first"}
	if err = ModifySubscriptionRemark(sub); !errors.Is(err, ErrPreviewChanged) {
		t.Fatal(err)
	}
	if configure.GetServers()[0].ServerObj.GetName() != "second" || configure.GetSubscription(0).Servers[0].Disabled {
		t.Fatal("stale review mutated nodes")
	}
}
