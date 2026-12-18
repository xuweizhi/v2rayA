package v2ray

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use the bundled parser for all supported fragment formats. Like a normal
// launch, a relative directory is resolved from the core's working directory.
func TestCorePreflightWithMainCore(t *testing.T) {
	real := os.Getenv("V2RAYA_NETNS_TEST_CORE")
	if real == "" {
		t.Skip("requires an isolated main core")
	}
	env := isolatedNodeDB(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	env.V2rayBin = filepath.Join(dir, "core")
	check(os.Symlink(real, env.V2rayBin))
	env.V2rayAssetsDirectory = t.TempDir()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	content := []byte(`{"outbounds":[{"tag":"direct","protocol":"freedom"}]}`)
	test := func() error {
		return runCoreConfigTest(context.Background(), env.V2rayBin, env.V2rayAssetsDirectory, content)
	}
	check(test())
	bad := filepath.Join(dir, "fragments")
	check(os.Mkdir(bad, 0700))
	t.Setenv("XRAY_LOCATION_CONFDIR", "fragments")
	for _, ext := range []string{"json", "jsonc", "yaml", "yml", "toml"} {
		path := filepath.Join(bad, "fragment."+ext)
		check(os.WriteFile(path, []byte("[SECRET-MUST-NOT-LEAK"), 0600))
		if err := test(); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("bad %s fragment not rejected privately: %v", ext, err)
		}
		env.V2rayConfigDirectory = "clean"
		if err := os.Mkdir(filepath.Join(dir, "clean"), 0700); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
		check(test())
		env.V2rayConfigDirectory = "fragments"
		if err := test(); err == nil {
			t.Fatal("ignored explicit confdir")
		}
		env.V2rayConfigDirectory = ""
		check(os.Remove(path))
	}
	// A malicious or hung subprocess must be reaped, with temporary files
	// removed on cancellation as well as on the normal exit paths.
	shell := filepath.Join(dir, "sleep")
	check(os.WriteFile(shell, []byte("#!/bin/sh\nexec sleep 20\n"), 0700))
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if err := runCoreConfigTest(ctx, shell, dir, content); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("missing deadline", err)
	}
	entries, err := os.ReadDir(tmp)
	check(err)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "v2raya-config-test-") {
			t.Fatal("private test directory leaked")
		}
	}
}

func TestPreflightDetectsChangedDependencies(t *testing.T) {
	env := isolatedNodeDB(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) { t.Helper(); check(os.WriteFile(path, []byte(content), 0600)) }
	assets := t.TempDir()
	env.V2rayAssetsDirectory = assets
	env.V2rayBin = filepath.Join(assets, "core")
	write(env.V2rayBin, "first")
	fragments := filepath.Join(assets, "conf")
	env.V2rayConfigDirectory = fragments
	assertChanged := func(change func()) {
		t.Helper()
		input, err := readCoreDependencies()
		check(err)
		check(input.validate())
		change()
		if err := input.validate(); err == nil {
			t.Fatal("stale input accepted")
		}
	}
	assertChanged(func() { check(os.Mkdir(fragments, 0700)) })
	doc := filepath.Join(fragments, "x.json")
	assertChanged(func() { write(doc, "{}") })
	assertChanged(func() { write(doc, "[]") })
	assertChanged(func() { check(os.Remove(doc)) })
	a, b := filepath.Join(assets, "a"), filepath.Join(assets, "b")
	write(a, "aaaa")
	write(b, "bbbb")
	asset := filepath.Join(assets, "x.dat")
	assertChanged(func() { check(os.Symlink(a, asset)) })
	assertChanged(func() { check(os.Remove(asset)); check(os.Symlink(b, asset)) })
	assertChanged(func() { check(os.Remove(asset)) })
	assertChanged(func() { check(os.Rename(a, env.V2rayBin)) })
}
