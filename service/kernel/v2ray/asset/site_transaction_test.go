package asset

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
)

func TestInterruptedSiteUpdate(t *testing.T) {
	for _, kind := range []string{"first", "file", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			env := conf.GetEnvironmentConfig()
			old := *env
			defer func() { *env = old }()
			env.Config = dir
			env.V2rayAssetsDirectory = dir
			path := filepath.Join(dir, SiteFile)
			cfg := GetV2rayConfigPath()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			write := func(name, body string) { t.Helper(); check(os.WriteFile(name, []byte(body), 0600)) }
			content := func(name string) string { t.Helper(); data, err := os.ReadFile(name); check(err); return string(data) }
			when := time.Unix(1700000000, 0)
			switch kind {
			case "file":
				write(path, "old")
			case "symlink":
				write(filepath.Join(dir, "upstream"), "old")
				if err := os.Symlink("upstream", path); err != nil {
					t.Skip(err)
				}
			}
			if kind != "first" {
				check(os.Chtimes(path, when, when))
			}
			write(cfg, "previous")
			info, _ := os.Lstat(path)
			c := &SiteCandidate{Path: path + ".new", Target: path, Original: info}
			write(c.Path, "candidate")
			tx, err := c.Backup(true)
			check(err)
			check(c.Replace())
			write(cfg, "damaged")
			if _, err = c.Backup(true); err == nil {
				t.Fatal("allowed overlapping transaction")
			}
			check(tx.Restore()) // Simulate another interruption before Finish.
			if !HasPendingSite() {
				t.Fatal("lost recovery point")
			}
			running, err := RecoverPendingSite()
			check(err)
			if !running || content(cfg) != "previous" || HasPendingSite() {
				t.Fatal("incomplete recovery")
			}
			if kind == "first" {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatal("left first install behind")
				}
			} else {
				info, err := os.Stat(path)
				check(err)
				if !info.ModTime().Equal(when) || content(path) != "old" {
					t.Fatal("old file or time lost")
				}
				if kind == "symlink" {
					link, err := os.Readlink(path)
					check(err)
					if link != "upstream" {
						t.Fatal(link)
					}
				}
			}
			if ok, err := RecoverPendingSite(); err != nil || ok {
				t.Fatal("replayed completed transaction")
			}
		})
	}
}

func TestRulesChangedWhileDownloading(t *testing.T) {
	path := filepath.Join(t.TempDir(), SiteFile)
	c := SiteCandidate{Target: path}
	if err := os.WriteFile(path, []byte("another update"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Backup(false); err == nil {
		t.Fatal("overwrote a concurrent edit")
	}
}
