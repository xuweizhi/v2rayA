package asset

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/v2rayA/v2rayA/conf"
)

const SiteFile = "LoyalsoldierSite.dat"

// SiteCandidate is only valid during the publish callback. It has been synced,
// checked against the upstream checksum (when available), and decoded.
type SiteCandidate struct {
	Path, Target string
	Codes        map[string]bool
	Original     os.FileInfo
}

func (c *SiteCandidate) Replace() error {
	return os.Rename(c.Path, c.Target)
}

func HasPendingSite() bool {
	_, err := os.Lstat(transactionPath("pending.json"))
	return !errors.Is(err, os.ErrNotExist)
}

// The manifest is installed last and removed first. Until it is removed,
// even an interrupted restore can be retried from the same private copies.
type SiteTransaction struct {
	Target      string
	Running     bool
	Site        savedFile
	Config      savedFile
	RuntimePath string
	RuntimeLink string
}

type savedFile struct {
	Exists   bool
	Mode     os.FileMode
	Modified time.Time
	Link     string
}

func transactionPath(name string) string {
	return filepath.Join(conf.GetEnvironmentConfig().Config, ".rules-update", name)
}

func atomicCopy(dst string, src io.Reader, mode os.FileMode, modified time.Time) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".rules-copy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, src)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if !modified.IsZero() {
		if err = os.Chtimes(f.Name(), modified, modified); err != nil {
			return err
		}
	}
	return os.Rename(f.Name(), dst)
}

func snapshotFile(path, name string) (savedFile, error) {
	var file savedFile
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return file, err
	}
	file = savedFile{Exists: true, Mode: info.Mode().Perm(), Modified: info.ModTime()}
	if info.Mode()&os.ModeSymlink != 0 {
		file.Link, err = os.Readlink(path)
		return file, err
	}
	if !info.Mode().IsRegular() {
		return file, fmt.Errorf("cannot save non-regular %s", name)
	}
	src, err := os.Open(path)
	if err != nil {
		return file, err
	}
	defer src.Close()
	return file, atomicCopy(transactionPath(name), src, 0600, time.Time{})
}

func (file savedFile) restore(path, name string) error {
	if !file.Exists {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if file.Link != "" {
		dir, err := os.MkdirTemp(filepath.Dir(path), ".rules-link-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		tmp := filepath.Join(dir, "link")
		if err = os.Symlink(file.Link, tmp); err != nil {
			return err
		}
		return os.Rename(tmp, path)
	}
	src, err := os.Open(transactionPath(name))
	if err != nil {
		return err
	}
	defer src.Close()
	return atomicCopy(path, src, file.Mode, file.Modified)
}

func clearBackups() {
	for _, name := range []string{"site.bak", "config.bak"} {
		_ = os.Remove(transactionPath(name))
	}
	_ = os.Remove(transactionPath(""))
}

func (c *SiteCandidate) Backup(running bool) (tx *SiteTransaction, err error) {
	current, err := os.Lstat(c.Target)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if (current == nil) != (c.Original == nil) || current != nil && (!os.SameFile(c.Original, current) || current.Size() != c.Original.Size() || !current.ModTime().Equal(c.Original.ModTime())) {
		return nil, errors.New("rules file changed during update")
	}
	if err = os.MkdirAll(transactionPath(""), 0700); err != nil {
		return nil, err
	}
	if _, e := os.Lstat(transactionPath("pending.json")); !errors.Is(e, os.ErrNotExist) {
		return nil, errors.New("unresolved rule update, recover it before updating again")
	}
	defer func() {
		if err != nil {
			clearBackups()
		}
	}()
	tx = &SiteTransaction{Target: c.Target, Running: running}
	if runtimePath := filepath.Join(GetV2rayLocationAssetOverride(), SiteFile); runtimePath != c.Target && getAssetLocationOverride() == "" {
		tx.RuntimePath = runtimePath
		tx.RuntimeLink, err = os.Readlink(runtimePath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("invalid runtime link: %w", err)
		}
	}
	if tx.Site, err = snapshotFile(c.Target, "site.bak"); err != nil {
		return nil, err
	}
	if running {
		if tx.Config, err = snapshotFile(GetV2rayConfigPath(), "config.bak"); err != nil {
			return nil, err
		}
	}
	b, err := json.Marshal(tx)
	if err != nil {
		return nil, err
	}
	if err = atomicCopy(transactionPath("pending.json"), bytes.NewReader(b), 0600, time.Time{}); err != nil {
		return nil, err
	}
	return tx, nil
}

// Restore leaves the manifest and backup in place until the previous service
// has also been restored. A failed rollback must remain recoverable.
func (tx *SiteTransaction) Restore() error {
	err := tx.Site.restore(tx.Target, "site.bak")
	// XDG runtime directories can disappear or change between sessions.
	if tx.RuntimePath != "" && getAssetLocationOverride() == "" && tx.RuntimePath == filepath.Join(GetV2rayLocationAssetOverride(), SiteFile) {
		if current, e := os.Readlink(tx.RuntimePath); e == nil && current == tx.Target && current != tx.RuntimeLink {
			old := savedFile{Exists: tx.RuntimeLink != "", Link: tx.RuntimeLink}
			err = errors.Join(err, old.restore(tx.RuntimePath, ""))
		}
	}
	if tx.Running {
		err = errors.Join(err, tx.Config.restore(GetV2rayConfigPath(), "config.bak"))
	}
	return err
}

func (tx *SiteTransaction) Finish() error {
	if err := os.Remove(transactionPath("pending.json")); err != nil {
		return err
	}
	clearBackups()
	return nil
}

// RecoverPendingSite is called before update timers and proxy auto-start.
// Never follow an arbitrary target from a manifest in another configuration.
func RecoverPendingSite() (bool, error) {
	b, err := os.ReadFile(transactionPath("pending.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var tx SiteTransaction
	if err = json.Unmarshal(b, &tx); err != nil {
		return false, err
	}
	target, err := DownloadTarget(SiteFile)
	if err != nil {
		return false, err
	}
	if tx.Target != target {
		return false, errors.New("asset directory changed during incomplete rules update")
	}
	if err = tx.Restore(); err != nil {
		return false, err
	}
	return tx.Running, tx.Finish()
}
