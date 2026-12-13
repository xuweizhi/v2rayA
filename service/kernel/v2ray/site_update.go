package v2ray

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"time"

	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"github.com/v2rayA/v2rayA/kernel/v2ray/where"
)

// ActivateSite is called after downloading, under the membership lock. Keep
// lifecycle until the same generation has been checked or recovered.
func (m *CoreProcessManager) ActivateSite(ctx context.Context, c *asset.SiteCandidate) error {
	m.lifecycle.Lock()
	defer m.lifecycle.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	old := m.Process()
	view := &sitePreview{candidate: c, dependencies: map[string]string{}}
	var next *Template
	if old != nil {
		t, err := templateFromConnectedServers(nil, view)
		if err != nil {
			return fmt.Errorf("building candidate configuration: %w", err)
		}
		defer func() {
			if m.GetRunningTemplate() != t {
				_ = t.Close()
			}
		}()
		for _, rule := range t.Routing.Rules {
			if err = view.checkDomains(rule.Domain); err != nil {
				return fmt.Errorf("checking active rules: %w", err)
			}
		}
		if err = view.test(ctx, t); err != nil {
			return fmt.Errorf("rules preflight: %w", err)
		}
		if view.referenced {
			next = t
			next.preview = nil
		}
		select {
		case <-old.done:
			return errors.New("core exited during rules preflight")
		default:
		}
	} else {
		if err := view.checkStopped(configure.GetSettingNotNil()); err != nil {
			return fmt.Errorf("checking configured rules: %w", err)
		}
		if bin, err := where.GetV2rayBinPath(); err == nil {
			if _, err := view.fragments(filepath.Dir(bin)); err != nil {
				return fmt.Errorf("checking configured rules: %w", err)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := c.Backup(next != nil)
	if err != nil {
		return fmt.Errorf("backing up rules: %w", err)
	}
	if err = c.Replace(); err != nil {
		return errors.Join(fmt.Errorf("installing rules: %w", err), tx.Finish())
	}

	// From here on we must finish publishing or restore, even if the client left.
	if _, err = asset.GetV2rayLocationAsset(asset.SiteFile); err != nil {
		err = fmt.Errorf("publishing asset link: %w", err)
	} else if next != nil {
		err = m.startSiteTemplate(next)
	}
	if err == nil {
		if err = tx.Finish(); err == nil {
			return nil
		}
		err = fmt.Errorf("finalizing rules: %w", err)
	}
	if m.Process() != old && m.Running() {
		m.stop(true)
	}
	restoreErr := tx.Restore()
	if restoreErr == nil && next != nil && m.Process() != old {
		var previous *Template
		previous, restoreErr = NewTemplateFromConnectedServers(nil)
		if restoreErr == nil {
			restoreErr = m.startSiteTemplate(previous)
		}
	}
	if restoreErr == nil {
		restoreErr = tx.Finish()
	}
	if restoreErr != nil {
		return fmt.Errorf("%w; rollback failed (backups preserved): %w", err, restoreErr)
	}
	return fmt.Errorf("%w; previous state restored", err)
}

func (m *CoreProcessManager) startSiteTemplate(t *Template) error {
	if err := m.startLocked(t); err != nil {
		return fmt.Errorf("restarting core: %w", err)
	}
	p := m.Process()
	if err := waitSiteReady(p); err != nil {
		m.stop(true)
		return fmt.Errorf("checking new core: %w", err)
	}
	return nil
}

// NewProcess checks API reachability. DNS starts separately and its TCP and
// UDP sockets are both required by the bundled core. Probe locally without
// sending DNS traffic to an upstream.
func waitSiteReady(p *Process) error {
	if p == nil {
		return errors.New("missing core process")
	}
	var dns struct {
		Listener struct {
			Address string   `json:"listen_addr"`
			Extra   []string `json:"extra_listen_addrs"`
		} `json:"listener"`
	}
	if config := p.template.DnsModuleConfig; len(config) != 0 {
		if err := json.Unmarshal(config, &dns); err != nil {
			return errors.New("invalid DNS listener configuration")
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for _, addr := range append([]string{dns.Listener.Address}, dns.Listener.Extra...) {
		if addr == "" {
			continue
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return fmt.Errorf("DNS listener: %w", err)
		}
		if port == "0" {
			continue
		}
		switch host {
		case "", "0.0.0.0":
			host = "127.0.0.1"
		case "::":
			host = "::1"
		}
		for {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 150*time.Millisecond)
			if err == nil {
				_ = conn.Close()
				break
			}
			if time.Now().After(deadline) {
				return errors.New("DNS listener did not become ready")
			}
			select {
			case <-p.done:
				return errors.New("core exited before DNS became ready")
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	select {
	case <-p.done:
		return errors.New("new core exited")
	case <-time.After(150 * time.Millisecond):
		return nil
	}
}
