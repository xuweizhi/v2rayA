//go:build linux

package v2ray

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/v2rayA/v2rayA/pkg/util/log"
	"golang.org/x/sys/unix"
)

const (
	HijackFlag     = "# v2rayA DNS hijack"
	hijackedResolv = HijackFlag + "\nnameserver 127.2.0.17\nnameserver 119.29.29.29\n"
	checkInterval  = 3 * time.Second
)

var (
	resolvPath          = "/etc/resolv.conf"
	hijackerMu          sync.Mutex
	hijacker            *ResolvHijacker
	errResolverReplaced = errors.New("system resolver changed ownership")
)

// The snapshot distinguishes a missing file from an empty one. Link targets
// are stored verbatim, including dangling and relative symlinks.
type resolvSnapshot struct {
	Kind string      `json:"kind"`
	Data []byte      `json:"data,omitempty"`
	Mode os.FileMode `json:"mode,omitempty"`
	// Identity of the takeover file, including when it replaced a link.
	// A truncated prefix is recoverable only on that same file.
	File *resolvFileID `json:"file,omitempty"`
	info os.FileInfo
}

type resolvFileID struct {
	Device uint64 `json:"dev"`
	Inode  uint64 `json:"ino"`
	Birth  int64  `json:"birth,omitempty"`
}

func resolverFileID(path string, info os.FileInfo) resolvFileID {
	st := info.Sys().(*syscall.Stat_t)
	id := resolvFileID{Device: uint64(st.Dev), Inode: st.Ino}
	// A removed inode may already have been reused by the next retry.
	var sx unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME|unix.STATX_INO, &sx) == nil &&
		sx.Mask&unix.STATX_BTIME != 0 && sx.Ino == id.Inode {
		id.Birth = sx.Btime.Sec*1e9 + int64(sx.Btime.Nsec)
	}
	return id
}

func sameResolverVersion(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() &&
		a.Sys().(*syscall.Stat_t).Ctim == b.Sys().(*syscall.Stat_t).Ctim
}

func snapshotPath(path string) string { return path + ".v2raya.json" }

// Keep the lock file at a stable pathname. Unlinking it on close could let a
// new process acquire a different inode while another still holds this one.
func lockResolver(path string) (*os.File, error) {
	lock, err := os.OpenFile(path+".v2raya.lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("lock resolver %s: %w", path, err)
	}
	return lock, nil
}

func snapshotResolv(path string) (resolvSnapshot, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return resolvSnapshot{Kind: "missing"}, nil
	}
	if err != nil {
		return resolvSnapshot{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		return resolvSnapshot{Kind: "link", Data: []byte(target), info: info}, err
	}
	if !info.Mode().IsRegular() {
		return resolvSnapshot{}, fmt.Errorf("%s is not a regular file or symlink", path)
	}
	data, err := os.ReadFile(path)
	if err == nil && string(data) == hijackedResolv {
		// A release predating snapshots died during a hijack. It left no
		// original to recover; use its normal stopped resolver list.
		data = []byte(HijackFlag + "\nnameserver 223.6.6.6\nnameserver 119.29.29.29\n")
	}
	return resolvSnapshot{Kind: "file", Data: data, Mode: info.Mode().Perm(), info: info}, err
}

func syncResolvDir(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func atomicResolvFile(path string, data []byte, mode os.FileMode) error {
	return installResolvFile(path, data, mode, func(tmp string) error { return os.Rename(tmp, path) })
}

func installResolvFile(path string, data []byte, mode os.FileMode, install func(string) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".v2raya-resolv-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Chmod(mode); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = install(tmp.Name()); err != nil {
		return err
	}
	return syncResolvDir(path)
}

func replaceResolver(tmp, path string, expected os.FileInfo) error {
	if expected == nil {
		err := unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, path, unix.RENAME_NOREPLACE)
		if errors.Is(err, os.ErrExist) {
			return errResolverReplaced
		}
		return err
	}
	now, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !sameResolverVersion(expected, now) {
		return errResolverReplaced
	}
	return os.Rename(tmp, path)
}

// Update regular files in place to preserve ownership and support Docker's
// bind-mounted resolv.conf. Replacing a symlink instead leaves its target intact.
func writeResolv(path string, data []byte, mode os.FileMode, expected os.FileInfo) error {
	if expected == nil {
		return installResolvFile(path, data, mode, func(tmp string) error { return replaceResolver(tmp, path, expected) })
	}
	file, err := os.OpenFile(path, os.O_WRONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to write non-regular resolver %s", path)
	}
	if !sameResolverVersion(expected, info) {
		return errResolverReplaced
	}
	if err = file.Truncate(0); err != nil {
		return err
	}
	if _, err = file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}

func discardResolvSnapshot(path string) error {
	err := os.Remove(snapshotPath(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func restoreResolvSnapshot(path string, external *bool, active *resolvSnapshot) error {
	leaveExternal := func() error {
		if external != nil {
			*external = true
		}
		return discardResolvSnapshot(path)
	}
	var original resolvSnapshot
	raw, err := os.ReadFile(snapshotPath(path))
	if errors.Is(err, os.ErrNotExist) {
		if active == nil {
			return nil
		}
		// We still hold the advisory lock and have the pre-takeover copy.
		// A missing sidecar cannot by itself mean a successful release.
		original = *active
	} else if err != nil {
		return err
	} else if err := json.Unmarshal(raw, &original); err != nil {
		return fmt.Errorf("read resolver snapshot: %w", err)
	}
	switch original.Kind {
	case "file", "missing":
	case "link":
		if len(original.Data) == 0 {
			return fmt.Errorf("empty symlink target in resolver snapshot")
		}
	default:
		return fmt.Errorf("unknown resolver snapshot kind %q", original.Kind)
	}
	// A resolver manager may have installed its own configuration during a
	// reboot. Only roll back our resolver, including an interrupted in-place
	// write on a bind mount. An already restored file needs no second write.
	info, statErr := os.Lstat(path)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
	case statErr != nil:
		return statErr
	case info.Mode()&os.ModeSymlink != 0:
		return leaveExternal()
	case info.Mode().IsRegular():
		if original.File != nil && *original.File != resolverFileID(path, info) {
			return leaveExternal()
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		// Snapshots from older releases have no file identity. A full
		// takeover marker is required in that case.
		partial := original.File != nil && original.Kind == "file" &&
			(bytes.HasPrefix([]byte(hijackedResolv), data) || len(data) < len(original.Data) && bytes.HasPrefix(original.Data, data))
		if string(data) != hijackedResolv && !partial {
			return leaveExternal()
		}
	default:
		return fmt.Errorf("unexpected resolver file type at %s", path)
	}
	switch original.Kind {
	case "file":
		err = writeResolv(path, original.Data, original.Mode, info)
	case "link":
		// A rename over the live resolver avoids a window without DNS.
		var dir string
		dir, err = os.MkdirTemp(filepath.Dir(path), ".v2raya-resolv-link-*")
		if err == nil {
			defer os.RemoveAll(dir)
			link := filepath.Join(dir, "resolv.conf")
			if err = os.Symlink(string(original.Data), link); err == nil {
				err = replaceResolver(link, path, info)
			}
		}
	case "missing":
		if info == nil {
			break
		}
		if now, e := os.Lstat(path); e == nil && !sameResolverVersion(info, now) {
			return leaveExternal()
		} else if errors.Is(e, os.ErrNotExist) {
			break
		} else if e != nil {
			return e
		}
		err = os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	}
	if errors.Is(err, errResolverReplaced) {
		return leaveExternal()
	}
	if err != nil {
		return err
	}
	if err := syncResolvDir(path); err != nil {
		return err
	}
	return discardResolvSnapshot(path)
}

// readSystemResolvConf also serves template reloads while the proxy is running.
// In that case the live file would point the new core's bootstrap back to itself.
func readSystemResolvConf() ([]byte, error) {
	hijackerMu.Lock()
	defer hijackerMu.Unlock()
	if hijacker == nil || hijacker.replaced() {
		data, err := os.ReadFile(resolvPath)
		if err == nil && string(data) == hijackedResolv {
			// A pending recovery or another owner must not make this
			// instance forward its bootstrap queries to itself.
			return nil, nil
		}
		return data, err
	}
	original := hijacker.original
	if original.Kind != "link" {
		return original.Data, nil
	}
	target := string(original.Data)
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(hijacker.path), target)
	}
	return os.ReadFile(target)
}

type ResolvHijacker struct {
	original resolvSnapshot
	path     string
	lock     *os.File
	done     chan struct{}
	stopped  chan struct{}
	mu       sync.Mutex
	external bool
	owned    *resolvFileID
}

func newResolvHijacker(path string) (*ResolvHijacker, error) {
	return acquireResolvHijacker(path, nil)
}

func acquireResolvHijacker(path string, released *resolvSnapshot) (_ *ResolvHijacker, err error) {
	lock, err := lockResolver(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			lock.Close()
		}
	}()
	if released == nil {
		// A previous instance may have saved the original and then crashed.
		var external bool
		if err = restoreResolvSnapshot(path, &external, nil); err != nil {
			return nil, err
		}
		if external {
			return nil, errResolverReplaced
		}
	} else if _, err := os.Lstat(snapshotPath(path)); !errors.Is(err, os.ErrNotExist) {
		// We removed our snapshot when releasing. A new one belongs to
		// another owner and must not be replayed by a failed settings save.
		return nil, errors.Join(errResolverReplaced, err)
	}
	original, err := snapshotResolv(path)
	if err != nil {
		return nil, err
	}
	if released != nil && (!sameResolverVersion(released.info, original.info) || released.Kind != original.Kind ||
		released.Mode != original.Mode || !bytes.Equal(released.Data, original.Data)) {
		return nil, errResolverReplaced
	}
	h := &ResolvHijacker{original: original, path: path, lock: lock, done: make(chan struct{}), stopped: make(chan struct{})}
	if err = h.HijackResolv(); err != nil {
		if h.owned == nil {
			return nil, err
		}
		if errors.Is(err, errResolverReplaced) {
			return nil, errors.Join(err, discardResolvSnapshot(path))
		}
		return nil, errors.Join(err, h.restore())
	}
	go func() {
		defer close(h.stopped)
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-h.done:
				return
			case <-ticker.C:
				if err := h.HijackResolv(); err != nil {
					log.Warn("refresh system resolver: %v", err)
				}
			}
		}
	}()
	return h, nil
}

func (h *ResolvHijacker) replaced() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.external
}

// A resolver manager can replace the pathname at any time. A subsequent
// timer tick or Close must not overwrite its file, even an empty one.
func (h *ResolvHijacker) checkOwner(info os.FileInfo) bool {
	if h.owned != nil && info != nil && (info.Mode()&os.ModeSymlink != 0 ||
		info.Mode().IsRegular() && *h.owned != resolverFileID(h.path, info)) {
		h.external = true
	}
	return !h.external
}

func (h *ResolvHijacker) saveSnapshot(path string, info os.FileInfo) error {
	id := resolverFileID(path, info)
	s := h.original
	s.File = &id
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err = atomicResolvFile(snapshotPath(h.path), raw, 0600); err != nil {
		return err
	}
	h.owned = &id
	return nil
}

func (h *ResolvHijacker) restore() error {
	s := h.original
	s.File = h.owned
	return restoreResolvSnapshot(h.path, &h.external, &s)
}

func (h *ResolvHijacker) HijackResolv() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	select {
	case <-h.done:
		return nil
	default:
	}
	info, err := os.Lstat(h.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if h.owned == nil && !sameResolverVersion(h.original.info, info) {
		return errResolverReplaced
	}
	if !h.checkOwner(info) {
		return nil
	}
	if info == nil || info.Mode()&os.ModeSymlink != 0 {
		// Record the new inode before installing it. This also covers
		// maintenance after deletion and a crash immediately after rename.
		return installResolvFile(h.path, []byte(hijackedResolv), 0644, func(tmp string) error {
			next, err := os.Lstat(tmp)
			if err != nil {
				return err
			}
			if err = h.saveSnapshot(tmp, next); err != nil {
				return err
			}
			return replaceResolver(tmp, h.path, info)
		})
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unexpected resolver file type at %s", h.path)
	}
	if h.owned == nil {
		if err = h.saveSnapshot(h.path, info); err != nil {
			return err
		}
	}
	current, err := os.ReadFile(h.path)
	if err != nil || bytes.Equal(current, []byte(hijackedResolv)) {
		return err
	}
	return writeResolv(h.path, []byte(hijackedResolv), 0644, info)
}

func (h *ResolvHijacker) Close() error {
	h.mu.Lock()
	select {
	case <-h.done:
	default:
		close(h.done)
	}
	h.mu.Unlock()
	<-h.stopped // Wait for an in-flight tick before restoring the snapshot.
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lock == nil {
		return nil
	}
	info, err := os.Lstat(h.path)
	if h.checkOwner(info) {
		err = h.restore()
	} else {
		err = discardResolvSnapshot(h.path)
	}
	closeErr := h.lock.Close()
	h.lock = nil
	return errors.Join(err, closeErr)
}
