package asset

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/v2rayA/v2rayA/conf"
)

func TestExplicitAssetDirectoryIsAuthoritative(t *testing.T) {
	env := conf.GetEnvironmentConfig()
	orig := env.V2rayAssetsDirectory
	t.Cleanup(func() { env.V2rayAssetsDirectory = orig })
	dir := t.TempDir()
	env.V2rayAssetsDirectory = dir
	t.Setenv("XRAY_LOCATION_ASSET", t.TempDir())
	for _, name := range []string{"geoip.dat", "geosite.dat", SiteFile} {
		want := filepath.Join(dir, name)
		for _, resolve := range []func(string) (string, error){Lookup, GetV2rayLocationAsset, DownloadTarget} {
			if got, err := resolve(name); err != nil || got != want {
				t.Fatalf("asset %s: got %q, %v", name, got, err)
			}
		}
		if DoesV2rayAssetExist(name) {
			t.Fatalf("system copy hid missing %s", name)
		}
		if err := os.WriteFile(want, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
		if !DoesV2rayAssetExist(name) {
			t.Fatalf("missing %s", name)
		}
	}
}
