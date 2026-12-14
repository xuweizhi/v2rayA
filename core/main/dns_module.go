// Package main provides DNS module integration for v2raya-core.
// The DNS module starts after xray-core and listens on the configured port (default 52353).
// v2rayA (the service layer) writes DNS module configuration into the xray JSON config file
// under the "dns_module" key; v2raya-core reads it here at startup.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/v2rayA/v2raya-core/dns"
	xcore "github.com/xtls/xray-core/core"
)

// dnsModuleManager manages the lifecycle of the DNS module within v2raya-core.
// It reads the "dns_module" configuration from xray's JSON config files and
// starts/stops the DNS listener independently of xray-core.
type dnsModuleManager struct {
	module *dns.DnsModule
	mu     sync.Mutex
}

var dnsMgr dnsModuleManager

// startDnsModuleWithXray connects the DNS module to the running dispatcher.
func startDnsModuleWithXray(cfg *dns.DnsModuleConfig, srv *xcore.Instance) error {
	if cfg == nil {
		log.Println("[dns module] no dns_module config found, skipping")
		return nil
	}

	// Create the xray dispatcher adapter for internal routing.
	adapter, err := newXrayDispatcherAdapter(srv)
	if err != nil {
		return fmt.Errorf("dns module: create dispatcher: %w", err)
	}

	module := dns.NewDnsModule(cfg)

	// 在 Start 之前设置 xray-core 路由调度器和 geosite 解析器，
	// 确保监听器启动前所有 geosite: 规则已完成展开，消除启动竞态窗口。
	module.SetDispatcher(adapter)
	module.SetGeositeResolver(geositeResolver)

	if err := module.Start(); err != nil {
		return fmt.Errorf("dns module: start failed: %w", err)
	}

	dnsMgr.mu.Lock()
	dnsMgr.module = module
	dnsMgr.mu.Unlock()

	log.Printf("[dns module] started successfully, listening on %s", cfg.Listener.ListenAddr)
	return nil
}

// stopDnsModule gracefully stops the DNS module.
func stopDnsModule() {
	dnsMgr.mu.Lock()
	module := dnsMgr.module
	dnsMgr.module = nil
	dnsMgr.mu.Unlock()

	if module != nil {
		log.Println("[dns module] stopping...")
		if err := module.Stop(); err != nil {
			log.Printf("[dns module] stop error: %v", err)
		}
		log.Println("[dns module] stopped")
	}
}

// parseDNSModuleConfig applies defaults to omitted fields. Keep negative
// values intact so validation can report the malformed setting.
func parseDNSModuleConfig(raw json.RawMessage) (*dns.DnsModuleConfig, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var cfg dns.DnsModuleConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshal dns_module config: %w", err)
	}

	// Apply defaults where needed.
	if cfg.Listener.ListenAddr == "" {
		cfg.Listener.ListenAddr = dns.DefaultListenAddr
	}
	if cfg.Listener.Timeout == 0 {
		cfg.Listener.Timeout = dns.DefaultTimeout
	}
	if cfg.Cache.Size == 0 {
		cfg.Cache.Size = dns.DefaultCacheSize
	}
	if cfg.Cache.MinTTL == 0 {
		cfg.Cache.MinTTL = dns.DefaultMinTTL
	}
	if cfg.Cache.MaxTTL == 0 {
		cfg.Cache.MaxTTL = dns.DefaultMaxTTL
	}

	// The library falls back to a never-matching rule when no resolver
	// exists. The managed core has a resolver, so missing files and tags
	// should produce a useful startup error before any socket is opened.
	for i, rule := range cfg.Rules {
		for _, patterns := range [][]string{rule.Domain, rule.DomainSuffix} {
			for _, pattern := range patterns {
				tag, isSite := strings.CutPrefix(pattern, "geosite:")
				if !isSite && !strings.HasPrefix(pattern, "ext:") {
					continue
				}
				if _, err := readGeositeReference(tag); err != nil {
					return nil, fmt.Errorf("dns_module rule %d (%s): %w", i+1, pattern, err)
				}
			}
		}
	}
	return &cfg, nil
}

// waitForDnsModuleReady blocks until the DNS module is healthy or a timeout expires.
// This allows the transparent proxy setup (iptables rules) to wait for DNS readiness.
func waitForDnsModuleReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		dnsMgr.mu.Lock()
		module := dnsMgr.module
		dnsMgr.mu.Unlock()

		if module != nil && module.Healthy() {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("dns module: not ready within %v", timeout)
}

// DnsModuleReady returns true if the DNS module is running and healthy.
// This is used by external health checks (e.g., from v2rayA service via API).
func DnsModuleReady() bool {
	dnsMgr.mu.Lock()
	module := dnsMgr.module
	dnsMgr.mu.Unlock()
	return module != nil && module.Healthy()
}
