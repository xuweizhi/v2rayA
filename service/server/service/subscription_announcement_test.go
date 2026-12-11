package service

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"filippo.io/age"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/touch"
)

const announcementTestNode = "socks5://one:secret@node.example:1080#node"

func TestSubscriptionAnnouncementFormats(t *testing.T) {
	encode := base64.StdEncoding.EncodeToString
	for _, tc := range []struct {
		name, header, body, want string
	}{
		{"plain header", "maintenance", announcementTestNode, "maintenance"},
		{"multiline unicode", "base64:" + encode([]byte(" 维护\r\n明日\x00\t更新 ")), announcementTestNode, "维护\n明日 更新"},
		{"invalid base64", "base64:?", "#announce: lower priority\n" + announcementTestNode, "previous"},
		{"invalid UTF-8", "base64:/w==", announcementTestNode, "previous"},
		{"clear with empty header", "", "#announce: ignored\n" + announcementTestNode, ""},
		{"first body entry", "-", "#announce: \n#announce: ignored\n" + announcementTestNode, ""},
		{"outer encoded list", "-", encode([]byte("#announce: base64:" + encode([]byte("升级")) + "\n" + announcementTestNode)), "升级"},
		{"take header", "current", "#announce: older\n" + announcementTestNode, "current"},
		{"unprefixed text", "-", "#announce: dGVzdA==\n" + announcementTestNode, "dGVzdA=="},
		{"decode once", "-", "#announce: base64:" + encode([]byte("base64:dGVzdA==")) + "\n" + announcementTestNode, "base64:dGVzdA=="},
		{"rune limit", "-", "#announce: " + strings.Repeat("星", 201) + "\n" + announcementTestNode, strings.Repeat("星", 200)},
		{"missing notice", "-", announcementTestNode, ""},
		{"structured profile", "-", "#announce: not a list\nproxies:\n  - {name: app, type: socks5, server: node.example, port: 1080}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.header != "-" {
					w.Header().Set("Announce", tc.header)
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer source.Close()
			result, err := ResolveSubscriptionWithClient(source.URL, source.Client(), "", configure.SubscriptionExtra{Announce: "previous"})
			if err != nil || result.announce != tc.want || result.report.Imported != 1 || result.report.Skipped != 0 {
				t.Fatalf("announcement %q, report %+v, error %v", result.announce, result.report, err)
			}
		})
	}
}

func TestSubscriptionAnnouncementLifecycle(t *testing.T) {
	resetReviewDB(t)
	var response atomic.Value
	response.Store("#announce: first\n" + announcementTestNode)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=1; download=2; total=10; expire=1800000000")
		body := response.Load().(string)
		if r.URL.Path == "/second" {
			body = "#announce: independent\n" + announcementTestNode
		}
		_, _ = io.WriteString(w, body)
	}))
	defer source.Close()
	label := "same name"
	for _, path := range []string{"/first", "/second"} {
		if _, err := ImportProfile(ImportRequest{URL: source.URL + path, Remarks: &label}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		subs := touch.GenerateTouch().Subscriptions
		if len(subs) != 2 || subs[0].Extra.Announce != want || subs[1].Extra.Announce != "independent" ||
			len(subs[0].Servers) != 1 || subs[0].Total != 10 || subs[0].Upload != 1 || subs[0].Download != 2 || subs[0].Expire != 1800000000 {
			t.Fatalf("unexpected subscription state: %+v", subs)
		}
	}
	check("first")
	for _, tc := range []struct{ body, want string }{
		{"#announce: renewed\n" + announcementTestNode, "renewed"},
		{"#announce: base64:?\n" + announcementTestNode, "renewed"},
		{announcementTestNode, ""},
		{"#announce: before edit\n" + announcementTestNode, "before edit"},
	} {
		response.Store(tc.body)
		err := UpdateScheduledSubscription(0, configure.GetSubscription(0).DatabaseID)
		if err != nil {
			t.Fatal(err)
		}
		check(tc.want)
	}
	response.Store("#announce: failed\nnot a node")
	if err := UpdateSubscription(0, false); err == nil {
		t.Fatal("invalid profile should fail")
	}
	check("before edit")
	edit := touch.GenerateTouch().Subscriptions[0]
	edit.Extra.Announce = "edited in browser"
	edit.Remarks = "renamed"
	if err := ModifySubscriptionRemark(edit); err != nil {
		t.Fatal(err)
	}
	check("before edit")
	edit.Address = source.URL + "/changed"
	if err := ModifySubscriptionRemark(edit); err != nil {
		t.Fatal(err)
	}
	check("")
}

func TestEncryptedBodyAnnouncement(t *testing.T) {
	resetReviewDB(t)
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	var cipher bytes.Buffer
	writer, err := age.Encrypt(&cipher, identity.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(writer, "#announce: encrypted message\n"+announcementTestNode); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	var body atomic.Value
	body.Store(cipher.Bytes())
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body.Load().([]byte))
	}))
	defer source.Close()
	if _, err := ImportProfile(ImportRequest{URL: source.URL, AgePassword: identity.String()}); err != nil {
		t.Fatal(err)
	}
	body.Store(cipher.Bytes()[:cipher.Len()-1])
	if err := UpdateSubscription(0, false); err == nil {
		t.Fatal("truncated ciphertext should fail")
	}
	if got := touch.GenerateTouch().Subscriptions[0].Extra.Announce; got != "encrypted message" {
		t.Fatalf("announcement after failed encrypted refresh = %q", got)
	}
}
