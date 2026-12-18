//go:build !linux

package v2ray

import "os"

const HijackFlag = "# v2rayA DNS hijack"

func readSystemResolvConf() ([]byte, error) { return os.ReadFile("/etc/resolv.conf") }

func RecoverResolvConf() error                          { return nil }
func applyResolverListener(dnsModuleListenerSpec) error { return nil }
func removeResolvHijacker() error                       { return nil }
func EnsureSystemResolver()                             {}
func SystemResolverStatus() string                      { return "" }
func (m *CoreProcessManager) PublishResolverPolicy(preserve, live bool, save func() error) error {
	return save()
}
