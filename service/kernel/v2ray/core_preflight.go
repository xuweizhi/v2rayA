package v2ray

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"github.com/v2rayA/v2rayA/kernel/v2ray/where"
)

// Keep the normal core working directory, merge order and environment. Only
// the main configuration is private. In particular this is not a probe.
func runCoreConfigTest(ctx context.Context, bin, assets string, content []byte) error {
	dir, err := os.MkdirTemp("", "v2raya-config-test-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	config := filepath.Join(dir, "config.json")
	if err = os.WriteFile(config, content, 0600); err != nil {
		return err
	}
	args, env := coreArgs(bin, config, asset.GetV2rayConfigDirPath(), assets, false)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(args[1:], "-test")...)
	cmd.Dir, cmd.Env = filepath.Dir(bin), env
	// Do not retain output, which can contain credentials and provider data.
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("core rejected candidate configuration")
	}
	return ctx.Err()
}

// File identity and modification metadata avoid hashing all GeoIP/GeoSite data
// on every update. Config fragments are small and are compared by content.
type coreDependencies struct {
	bin, assets string
	fragments   [32]byte
	files       map[string]os.FileInfo
}

func readCoreDependencies() (coreDependencies, error) {
	var d coreDependencies
	bin, err := where.GetV2rayBinPath()
	if err != nil {
		return d, err
	}
	d.bin = bin
	d.assets = asset.GetV2rayLocationAssetOverride()
	d.fragments, err = fragmentDigest(filepath.Dir(bin), nil)
	if err != nil {
		return d, err
	}
	core, err := os.Stat(bin)
	if err != nil {
		return d, err
	}
	d.files = map[string]os.FileInfo{bin: core}
	entries, err := os.ReadDir(d.assets)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return d, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".dat") {
			continue
		}
		path := filepath.Join(d.assets, entry.Name())
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} // unused dangling link
		if err != nil {
			return d, err
		}
		d.files[path] = info
	}
	return d, nil
}

func (d coreDependencies) validate() error {
	now, err := readCoreDependencies()
	if err != nil {
		return err
	}
	if now.bin != d.bin || now.assets != d.assets || now.fragments != d.fragments || len(now.files) != len(d.files) {
		return ErrCoreInputsChanged
	}
	for path, old := range d.files {
		next := now.files[path]
		if next == nil || !os.SameFile(old, next) || old.Size() != next.Size() || old.Mode() != next.Mode() || !old.ModTime().Equal(next.ModTime()) {
			return ErrCoreInputsChanged
		}
	}
	return nil
}

var ErrCoreInputsChanged = errors.New("core inputs changed during preflight")

// PreparedCore owns the one generated template and the exact bytes checked by
// the child. A successful launch transfers ownership to the process manager.
type PreparedCore struct {
	template *Template
	deps     coreDependencies
}

func (c *PreparedCore) Close() {
	if c != nil && c.template != nil {
		_ = c.template.Close()
		c.template = nil
	}
}

func (s *CoreSelection) Prepare() (*PreparedCore, error) {
	return s.PrepareWith(nil)
}

// PrepareWith allows the caller to control cancellation and locking while
// generating individual outbounds. A nil builder uses normal configuration.
func (s *CoreSelection) PrepareWith(build ConfigureNode) (*PreparedCore, error) {
	tmpl, err := s.template(nil, nil, build)
	if err != nil {
		return nil, err
	}
	tmpl.preparedConfig, err = tmpl.serializeConfig()
	if err != nil {
		_ = tmpl.Close()
		return nil, err
	}
	return &PreparedCore{template: tmpl}, nil
}

// Test runs outside both the membership and the core lifecycle locks.
func (c *PreparedCore) Test(ctx context.Context) error {
	deps, err := readCoreDependencies()
	if err != nil {
		return err
	}
	if err = runCoreConfigTest(ctx, deps.bin, deps.assets, c.template.preparedConfig); err != nil {
		return err
	}
	if err = deps.validate(); err != nil {
		return err
	}
	c.deps = deps
	return ctx.Err()
}
