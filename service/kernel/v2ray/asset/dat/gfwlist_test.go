package dat

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/v2fly/v2ray-core/v5/app/router/routercommon"
	"github.com/v2rayA/v2rayA/conf"
	"google.golang.org/protobuf/proto"
)

func tempSite(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	params := conf.GetEnvironmentConfig()
	old := params.V2rayAssetsDirectory
	t.Cleanup(func() { params.V2rayAssetsDirectory = old })
	params.V2rayAssetsDirectory = dir
	return filepath.Join(dir, SiteFile)
}

func sampleRules(t *testing.T) []byte {
	t.Helper()
	raw, err := proto.Marshal(&routercommon.GeoSiteList{Entry: []*routercommon.GeoSite{{CountryCode: "GFW", Domain: []*routercommon.Domain{{Type: routercommon.Domain_RootDomain, Value: "example.org"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestEmptyGFWListKeepsOldFile(t *testing.T) {
	path := tempSite(t)
	old := time.Unix(1700000000, 0)
	if err := os.WriteFile(path, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	valid := sampleRules(t)
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"empty", nil}, {"html", []byte("<html>login</html>")}, {"truncated", valid[:len(valid)-1]},
		{"no domains", []byte{10, 3, 10, 1, 'a'}}, {"invalid domain", []byte{10, 5, 10, 1, 'a', 18, 0}},
		{"oversized field", []byte{10, 255, 255, 255, 127}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(tc.body) }))
			defer server.Close()
			if _, err := UpdateLocalGFWListByCustomLink(server.URL + "/?key=hidden"); err == nil || strings.Contains(err.Error(), "hidden") {
				t.Fatalf("unexpected error %v", err)
			}
			body, err := os.ReadFile(path)
			if err != nil || string(body) != "previous" {
				t.Fatalf("lost original %q: %v", body, err)
			}
			info, err := os.Stat(path)
			if err != nil || !info.ModTime().Equal(old) {
				t.Fatal("changed original modification time")
			}
			files, _ := os.ReadDir(filepath.Dir(path))
			if len(files) != 1 {
				t.Fatal("left temporary rules")
			}
		})
	}
}

func TestSiteDownloadChecksum(t *testing.T) {
	data := sampleRules(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
	defer server.Close()
	for _, checksum := range []string{fmt.Sprintf("%x", sha256.Sum256(data)), strings.Repeat("0", 64)} {
		f, err := os.CreateTemp(t.TempDir(), "candidate")
		if err != nil {
			t.Fatal(err)
		}
		err = downloadSite(t.Context(), f, server.URL, checksum)
		f.Close()
		if (err != nil) != strings.HasPrefix(checksum, "00000") {
			t.Fatalf("checksum: %v", err)
		}
	}
}

func TestSitePublishCancelAndConflict(t *testing.T) {
	path := tempSite(t)
	// Force the target into the temporary asset directory, even on systems
	// with a packaged copy of the rule database.
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	data := sampleRules(t)
	start := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/blocked" {
			close(start)
			<-r.Context().Done()
			return
		}
		_, _ = w.Write(data)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, e := WithSiteUpdate(ctx, server.URL+"/blocked", true, (*SiteCandidate).Replace); done <- e }()
	select {
	case <-start:
	case <-time.After(3 * time.Second):
		t.Fatal("download not started")
	}
	if err := DeleteGFWList(); !errors.Is(err, ErrSiteBusy) {
		t.Fatal(err)
	}
	if _, err := UpdateLocalGFWListByCustomLink(server.URL); !errors.Is(err, ErrSiteBusy) {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	_, err := WithSiteUpdate(t.Context(), server.URL, true, func(c *SiteCandidate) error {
		if !c.Codes["gfw"] {
			t.Fatal("missing code")
		}
		return errors.New("publish failed")
	})
	if err == nil {
		t.Fatal("missing commit failure")
	}
	if b, _ := os.ReadFile(path); string(b) != "old" {
		t.Fatal("publish failure changed old file")
	}
	if _, err := UpdateLocalGFWListByCustomLink(server.URL); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != string(data) {
		t.Fatal("valid update missing")
	}
}

func TestRealSite(t *testing.T) {
	path := os.Getenv("V2RAYA_TEST_GEOSITE")
	if path == "" {
		t.Skip("set V2RAYA_TEST_GEOSITE to a GeoSite file")
	}
	codes, err := validateSiteFile(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("validated %d non-empty categories", len(codes))
}
