package v2ray

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
)

func resolverFixture(t *testing.T) string {
	t.Helper()
	env := isolatedNodeDB(t)
	env.Lite = false
	original, status := resolvPath, resolverStatus
	resolvPath, resolverStatus = filepath.Join(t.TempDir(), "resolv.conf"), "idle"
	t.Cleanup(func() {
		_ = removeResolvHijacker()
		resolvPath, resolverStatus = original, status
	})
	return resolvPath
}

func setFilePolicy(t *testing.T, preserve bool) {
	t.Helper()
	s := configure.GetSettingNotNil()
	s.PreserveResolvConf = preserve
	if err := ProcessManager.PublishResolverPolicy(preserve, true, func() error { return configure.SetSetting(s) }); err != nil {
		t.Fatal(err)
	}
}

func TestResolverForwardingAndFilePolicyAreIndependent(t *testing.T) {
	path := resolverFixture(t)
	env := conf.GetEnvironmentConfig()
	s := configure.NewSetting()
	for _, mode := range []configure.TransparentType{configure.TransparentRedirect, configure.TransparentTproxy, configure.TransparentTun, configure.TransparentSystemProxy} {
		s.TransparentType = mode
		for _, lite := range []bool{false, true} {
			env.Lite = lite
			for _, preserve := range []bool{false, true} {
				s.PreserveResolvConf = preserve
				s.Transparent = configure.TransparentClose
				if shouldLocalDnsListen(s) {
					t.Fatal("disabled transparent mode would intercept DNS")
				}
				s.Transparent = configure.TransparentProxy
				if err := configure.SetSetting(s); err != nil {
					t.Fatal(err)
				}
				want := !lite && (mode == configure.TransparentRedirect || mode == configure.TransparentTproxy)
				if shouldLocalDnsListen(s) != want || ShouldLocalDnsListen() != want {
					t.Fatalf("forwarding mismatch for %s, lite=%t, preserve=%t", mode, lite, preserve)
				}
				if lite || preserve {
					EnsureSystemResolver()
					if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("created a missing system file without permission")
					}
				}
			}
		}
	}
}

func TestPreservedResolverNeverCreatedOrReplaced(t *testing.T) {
	for _, kind := range []string{"file", "empty", "missing", "absolute", "relative", "dangling"} {
		t.Run(kind, func(t *testing.T) {
			path := resolverFixture(t)
			const original = "nameserver 192.0.2.33\nsearch example.org\n"
			want := original
			target := filepath.Join(filepath.Dir(path), "external")
			link := ""
			switch kind {
			case "file", "empty":
				if kind == "empty" {
					want = ""
				}
				if err := os.WriteFile(path, []byte(want), 0400); err != nil {
					t.Fatal(err)
				}
			case "absolute", "relative", "dangling":
				link = target
				if kind != "absolute" {
					link = filepath.Base(target)
				}
				if kind != "dangling" {
					if err := os.WriteFile(target, []byte(original), 0400); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(link, path); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.Lstat(path)
			setFilePolicy(t, true)
			EnsureSystemResolver()
			if err := resetResolvHijacker(); err != nil || hijacker != nil {
				t.Fatalf("takeover while protected: %v", err)
			}
			if err := RecoverResolvConf(); err != nil {
				t.Fatal(err)
			}
			for _, suffix := range []string{".v2raya.json", ".v2raya.lock"} {
				if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unexpected %s: %v", suffix, err)
				}
			}
			after, err := os.Lstat(path)
			if kind == "missing" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("missing resolver created")
				}
				return
			}
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || before.ModTime() != after.ModTime() {
				t.Fatal("resolver metadata changed")
			}
			if link != "" {
				if got, err := os.Readlink(path); err != nil || got != link {
					t.Errorf("link changed: %s, %v", got, err)
				}
			}
			if kind == "dangling" {
				if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
					t.Error("dangling target created")
				}
			} else {
				assertResolvContents(t, path, want)
			}
		})
	}
}

func TestResolverPolicySerializesRepairs(t *testing.T) {
	path := resolverFixture(t)
	setFilePolicy(t, false)
	EnsureSystemResolver()
	assertResolvContents(t, path, "nameserver 223.6.6.6\n")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 12 {
		wg.Go(func() {
			<-start
			EnsureSystemResolver()
			if err := resetResolvHijacker(); err != nil {
				t.Error(err)
			}
		})
	}
	s := configure.GetSettingNotNil()
	s.PreserveResolvConf = true
	err := ProcessManager.PublishResolverPolicy(true, true, func() error {
		close(start)
		return configure.SetSetting(s)
	})
	wg.Wait()
	if _, stat := os.Lstat(path); !errors.Is(stat, os.ErrNotExist) || err != nil || hijacker != nil {
		t.Fatalf("late repair after save: %v %v", err, stat)
	}
}

func TestResolverPolicyReleaseFailureAndRetry(t *testing.T) {
	path := resolverFixture(t)
	const original = "nameserver 192.0.2.42\n"
	if err := os.WriteFile(path, []byte(original), 0640); err != nil {
		t.Fatal(err)
	}
	if err := resetResolvHijacker(); err != nil || SystemResolverStatus() != "managed" {
		t.Fatalf("start takeover: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	saved := false
	err := ProcessManager.PublishResolverPolicy(true, true, func() error { saved = true; return nil })
	if err == nil || saved || hijacker != nil || SystemResolverStatus() != "recoveryFailed" {
		t.Fatalf("restore failure lost: saved=%t status=%s err=%v", saved, SystemResolverStatus(), err)
	}
	if _, err := os.Stat(snapshotPath(path)); err != nil {
		t.Fatal("snapshot should be retryable", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	EnsureSystemResolver()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("repaired while recovery pending")
	}
	setFilePolicy(t, true)
	assertResolvContents(t, path, original)
	if SystemResolverStatus() != "released" {
		t.Fatal(SystemResolverStatus())
	}
}

func TestResolverPolicyHonorsExternalOwner(t *testing.T) {
	path := resolverFixture(t)
	h, err := newResolvHijacker(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	setFilePolicy(t, true)
	if SystemResolverStatus() != "busy" {
		t.Fatal("lost other owner's lock")
	}
	assertResolvContents(t, path, hijackedResolv)
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	setFilePolicy(t, false)
	if err := resetResolvHijacker(); err != nil {
		t.Fatal(err)
	}
	if err := atomicResolvFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := hijacker.HijackResolv(); err != nil {
		t.Fatal(err)
	}
	assertResolvContents(t, path, "")
	setFilePolicy(t, true)
	if SystemResolverStatus() != "external" {
		t.Fatalf("external owner not detected: %s", SystemResolverStatus())
	}
	assertResolvContents(t, path, "")
}

func resetResolvHijacker() error {
	var spec dnsModuleListenerSpec
	spec.Listener.ListenAddr = "127.2.0.17:53"
	return applyResolverListener(spec)
}

func TestResolverPolicyWriteFailureKeepsPreviousOwner(t *testing.T) {
	path := resolverFixture(t)
	const original = "nameserver 192.0.2.40\n"
	if err := os.WriteFile(path, []byte(original), 0640); err != nil {
		t.Fatal(err)
	}
	setFilePolicy(t, false)
	if err := resetResolvHijacker(); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("save failed")
	if err := ProcessManager.PublishResolverPolicy(true, true, func() error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if SystemResolverStatus() != "managed" || configure.GetSettingNotNil().PreserveResolvConf {
		t.Fatal("failed save lost previous owner")
	}
	assertResolvContents(t, path, hijackedResolv)
	setFilePolicy(t, true)
	assertResolvContents(t, path, original)
	if err := os.WriteFile(path, []byte(hijackedResolv), 0644); err != nil {
		t.Fatal(err)
	}
	if servers := getSystemDnsServers(); len(servers) > 0 {
		t.Fatal("bootstrap loop", servers)
	}
}

func TestResolverRollbackRechecksReleasedEntry(t *testing.T) {
	const original = "nameserver 192.0.2.44\n"
	for _, kind := range []string{"link", "empty", "same-content", "in-place"} {
		t.Run(kind, func(t *testing.T) {
			path := resolverFixture(t)
			if err := os.WriteFile(path, []byte(original), 0644); err != nil {
				t.Fatal(err)
			}
			if err := resetResolvHijacker(); err != nil {
				t.Fatal(err)
			}
			var published os.FileInfo
			err := ProcessManager.PublishResolverPolicy(true, true, func() error {
				assertResolvContents(t, path, original)
				var err error
				switch kind {
				case "link":
					if err = os.Symlink("manager", path+".next"); err == nil {
						err = os.Rename(path+".next", path)
					}
				case "empty":
					err = atomicResolvFile(path, nil, 0644)
				case "same-content":
					err = atomicResolvFile(path, []byte(original), 0644)
				case "in-place":
					err = os.WriteFile(path, []byte("nameserver 192.0.2.99\n"), 0644)
				}
				if err != nil {
					t.Fatal(err)
				}
				if published, err = os.Lstat(path); err != nil {
					t.Fatal(err)
				}
				return os.ErrPermission
			})
			if !errors.Is(err, os.ErrPermission) || hijacker != nil || SystemResolverStatus() != "external" {
				t.Fatalf("unexpected rollback result: %v, status=%s", err, SystemResolverStatus())
			}
			if err = removeResolvHijacker(); err != nil {
				t.Fatal(err)
			}
			got, err := os.Lstat(path)
			if err != nil || !sameResolverVersion(published, got) {
				t.Fatalf("new resolver was overwritten: %v", err)
			}
		})
	}
}

func TestResolverRetryDistinguishesNewFilesFromPartialWrites(t *testing.T) {
	const original = "nameserver 192.0.2.53\n"
	for _, external := range []bool{true, false} {
		for _, contents := range []string{"", "nameserver ", "# v2rayA"} {
			t.Run(fmt.Sprintf("external=%v/%q", external, contents), func(t *testing.T) {
				path := resolverFixture(t)
				if err := os.WriteFile(path, []byte(original), 0644); err != nil {
					t.Fatal(err)
				}
				if err := resetResolvHijacker(); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, path+".held"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := removeResolvHijacker(); err == nil || SystemResolverStatus() != "recoveryFailed" {
					t.Fatal("expected a retryable failure")
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				want, status := contents, "external"
				if !external {
					if err := os.Rename(path+".held", path); err != nil {
						t.Fatal(err)
					}
					want, status = original, "released"
				}
				if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
					t.Fatal(err)
				}
				setFilePolicy(t, true)
				assertResolvContents(t, path, want)
				if SystemResolverStatus() != status {
					t.Fatalf("external=%t contents=%q: status %q", external, contents, SystemResolverStatus())
				}
			})
		}
	}
}

func TestResolverLostSnapshotUsesOwnedOriginal(t *testing.T) {
	for _, kind := range []string{"file", "link", "missing"} {
		t.Run(kind, func(t *testing.T) {
			path := resolverFixture(t)
			const original = "nameserver 192.0.2.54\n"
			var err error
			switch kind {
			case "file":
				err = os.WriteFile(path, []byte(original), 0640)
			case "link":
				err = os.Symlink("system-resolver", path)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = resetResolvHijacker(); err != nil {
				t.Fatal(err)
			}
			assertResolvContents(t, path, hijackedResolv)
			if err = os.Remove(snapshotPath(path)); err != nil {
				t.Fatal(err)
			}
			setFilePolicy(t, true)
			if err = removeResolvHijacker(); err != nil || SystemResolverStatus() != "released" {
				t.Fatalf("release: err=%v status=%s", err, SystemResolverStatus())
			}
			switch kind {
			case "file":
				assertResolvContents(t, path, original)
			case "link":
				if link, e := os.Readlink(path); e != nil || link != "system-resolver" {
					t.Fatalf("unexpected link %q: %v", link, e)
				}
			case "missing":
				if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
					t.Fatalf("missing file not restored: %v", e)
				}
			}
		})
	}
}

func TestResolverMaintenanceRecreatesRecoverableFile(t *testing.T) {
	for _, exit := range []string{"close", "crash", "lost-snapshot"} {
		t.Run(exit, func(t *testing.T) {
			path := resolverFixture(t)
			const original = "nameserver 192.0.2.55\n"
			if err := os.WriteFile(path, []byte(original), 0644); err != nil {
				t.Fatal(err)
			}
			h, err := newResolvHijacker(path)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			if err := h.HijackResolv(); err != nil {
				t.Fatal(err)
			}
			assertResolvContents(t, path, hijackedResolv)
			switch exit {
			case "crash":
				close(h.done)
				<-h.stopped
				if err := h.lock.Close(); err != nil {
					t.Fatal(err)
				}
				h.lock = nil
				if err := recoverResolv(path); err != nil {
					t.Fatal(err)
				}
			case "lost-snapshot":
				if err := os.Remove(snapshotPath(path)); err != nil {
					t.Fatal(err)
				}
			}
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			assertResolvContents(t, path, original)
		})
	}
}

func TestResolverRollbackOfUnchangedLink(t *testing.T) {
	path := resolverFixture(t)
	if err := os.Symlink("../resolver-managed", path); err != nil {
		t.Fatal(err)
	}
	if err := resetResolvHijacker(); err != nil {
		t.Fatal(err)
	}
	err := ProcessManager.PublishResolverPolicy(true, true, func() error { return os.ErrPermission })
	if !errors.Is(err, os.ErrPermission) || SystemResolverStatus() != "managed" {
		t.Fatalf("failed to resume takeover: %v", err)
	}
	assertResolvContents(t, path, hijackedResolv)
	setFilePolicy(t, true)
	if link, err := os.Readlink(path); err != nil || link != "../resolver-managed" {
		t.Fatalf("link after retry: %q, %v", link, err)
	}
}

func TestResolverLostSnapshotWithNewOwner(t *testing.T) {
	path := resolverFixture(t)
	if err := resetResolvHijacker(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(snapshotPath(path)); err != nil {
		t.Fatal(err)
	}
	if err := atomicResolvFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	setFilePolicy(t, true)
	if SystemResolverStatus() != "external" {
		t.Fatalf("lost external owner: %s", SystemResolverStatus())
	}
	assertResolvContents(t, path, "")
}
