package v2ray

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/pkg/util/log"
	"golang.org/x/sys/unix"
)

// Protected by hijackerMu. A failed restore is retryable, including when the
// core is stopped and there will be no transparent-proxy teardown.
var resolverStatus = "idle"

func SystemResolverStatus() string {
	if conf.GetEnvironmentConfig().Lite {
		return ""
	}
	hijackerMu.Lock()
	defer hijackerMu.Unlock()
	if hijacker != nil && hijacker.replaced() {
		return "external"
	}
	return resolverStatus
}

// Read the persisted policy under the same lock as the write. A download or
// reconnect can outlive the settings snapshot that initiated it. In particular
// the core need not restart when only file ownership changes.
func resolverWritesAllowedLocked() bool {
	if conf.GetEnvironmentConfig().Lite || resolverStatus == "recoveryFailed" {
		return false
	}
	var policy struct {
		Preserve bool `json:"preserveResolvConf"`
	}
	if err := db.Get("system", "setting", &policy); err != nil {
		return errors.Is(err, db.ErrKeyNotFound)
	}
	return !policy.Preserve
}

// EnsureSystemResolver retains the original missing-file fallback. O_EXCL
// leaves even a dangling resolver-manager link untouched.
func EnsureSystemResolver() {
	hijackerMu.Lock()
	defer hijackerMu.Unlock()
	if _, err := os.Lstat(resolvPath); !errors.Is(err, os.ErrNotExist) || !resolverWritesAllowedLocked() {
		return
	}
	if _, err := os.Lstat(snapshotPath(resolvPath)); !errors.Is(err, os.ErrNotExist) {
		return
	}
	f, err := os.OpenFile(resolvPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err == nil {
		_, _ = f.WriteString("nameserver 223.6.6.6\n")
		_ = f.Close()
	}
}

// RecoverResolvConf also runs before database initialization. No snapshot
// means no writes, even to the advisory lock file.
func RecoverResolvConf() error {
	if conf.GetEnvironmentConfig().Lite {
		return nil
	}
	return removeResolvHijacker()
}

func recoverResolv(path string) error {
	if _, err := os.Lstat(snapshotPath(path)); errors.Is(err, os.ErrNotExist) {
		switch resolverStatus {
		case "busy", "takeoverFailed", "listenerUnavailable":
			resolverStatus = "idle"
		case "recoveryFailed":
			// Do not claim a successful restore when the snapshot is
			// missing and the live file still directs queries to us.
			data, readErr := os.ReadFile(path)
			if readErr != nil || string(data) == hijackedResolv {
				return errors.New("resolver snapshot missing during recovery")
			}
			resolverStatus = "external"
		}
		return nil
	} else if err != nil {
		return err
	}
	lock, err := lockResolver(path)
	if errors.Is(err, unix.EWOULDBLOCK) {
		resolverStatus = "busy" // Another instance owns this snapshot.
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	var external bool
	err = restoreResolvSnapshot(path, &external, nil)
	recordRestore(external, err)
	return err
}

func recordRestore(external bool, err error) {
	switch {
	case err != nil:
		resolverStatus = "recoveryFailed"
	case external:
		resolverStatus = "external"
	default:
		resolverStatus = "released"
	}
}

func removeResolvHijacker() error {
	hijackerMu.Lock()
	defer hijackerMu.Unlock()
	return releaseResolverLocked()
}

func releaseResolverLocked() error {
	if hijacker != nil {
		err := hijacker.Close() // waits for the last maintenance tick
		recordRestore(hijacker.external, err)
		hijacker = nil
		return err
	}
	if err := recoverResolv(resolvPath); err != nil {
		resolverStatus = "recoveryFailed"
		return err
	}
	return nil
}

func applyResolverListener(spec dnsModuleListenerSpec) error {
	hijackerMu.Lock()
	defer hijackerMu.Unlock()
	return applyResolverListenerLocked(spec)
}

func applyResolverListenerLocked(spec dnsModuleListenerSpec) error {
	if !spec.servesLocalResolver() {
		if resolverWritesAllowedLocked() && hijacker == nil {
			resolverStatus = "listenerUnavailable"
		}
		return nil
	}
	return takeResolverLocked(nil)
}

func takeResolverLocked(released *resolvSnapshot) error {
	if !resolverWritesAllowedLocked() {
		return nil
	}
	var err error
	if hijacker == nil {
		hijacker, err = acquireResolvHijacker(resolvPath, released)
	} else {
		err = hijacker.HijackResolv()
	}
	switch {
	case errors.Is(err, unix.EWOULDBLOCK):
		resolverStatus = "busy"
	case errors.Is(err, errResolverReplaced):
		resolverStatus = "external"
	case err != nil:
		resolverStatus = "takeoverFailed"
	default:
		resolverStatus = "managed"
	}
	return err
}

// PublishResolverPolicy serializes the policy write with both periodic
// maintenance and missing-file repairs. Lock order is lifecycle -> hijackerMu
// -> database. Never call back into the process manager from save.
func (m *CoreProcessManager) PublishResolverPolicy(preserve, live bool, save func() error) error {
	if conf.GetEnvironmentConfig().Lite {
		return save()
	}
	m.lifecycle.Lock()
	defer m.lifecycle.Unlock()
	hijackerMu.Lock()
	defer hijackerMu.Unlock()
	previous := hijacker
	var released resolvSnapshot
	if preserve {
		if err := releaseResolverLocked(); err != nil {
			log.Warn("cannot release system resolver: %v", err)
			return fmt.Errorf("%w (core running: %t)", ErrResolverRecovery, m.Running())
		}
		if previous != nil && resolverStatus == "released" {
			// Restoring a symlink creates a new inode. Record the version we
			// handed back before calling save, while still under hijackerMu.
			released = previous.original
			released.info, _ = os.Lstat(resolvPath)
		}
	}
	if err := save(); err != nil {
		// A failed settings write leaves the old policy in force. Only
		// resume our own previous takeover, never overwrite a new owner.
		if released.Kind != "" {
			return errors.Join(err, takeResolverLocked(&released))
		}
		return err
	}
	if !preserve && live && m.ServiceRunning() {
		t := m.GetRunningTemplate()
		var spec dnsModuleListenerSpec
		if t != nil && shouldLocalDnsListen(t.Setting) && json.Unmarshal(t.DnsModuleConfig, &spec) == nil {
			if err := applyResolverListenerLocked(spec); err != nil {
				log.Warn("could not take over system resolver: %v", err)
			}
		}
	}
	return nil
}
