package v2ray

import (
	"context"
	"errors"
	"net"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/v2rayA/v2rayA/common/netTools"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

const (
	connectivityCheckInterval = 15 * time.Second
	connectivityCheckTimeout  = 5 * time.Second
	connectivityParallelism   = 4
	connectivityResumeDelay   = time.Second
	// connectivityBackoffBase is the initial retry delay after the first consecutive
	// probe failure (30 s).  Subsequent failures double the delay up to
	// connectivityBackoffMax to avoid a rapid stop→start oscillation loop.
	connectivityBackoffBase = 30 * time.Second
	// connectivityBackoffMax caps the exponential backoff delay.
	connectivityBackoffMax = 120 * time.Second
)

// connectivityStartupDelay is the initial wait before the first connectivity
// probe.  On Windows it is larger to accommodate wintun driver initialisation.
var connectivityStartupDelay time.Duration

func init() {
	connectivityStartupDelay = 5 * time.Second
	if runtime.GOOS == "windows" {
		connectivityStartupDelay = 15 * time.Second
	}
}

// hasActivePhysicalInterface checks whether at least one non-loopback, non-TUN
// network interface is up and has a routable unicast address. Used in TProxy
// and Redirect modes so we do not dial dokodemo-door on 127.0.0.1:52345 (which
// would trigger Xray isLoopBack rejections and cannot detect physical network loss).
func hasActivePhysicalInterface() bool {
	interfaces, err := net.Interfaces()
	if err != nil {
		return true
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if runtime.GOOS == "linux" && iface.Flags&net.FlagRunning == 0 {
			continue
		}
		ifName := strings.ToLower(iface.Name)
		if strings.HasPrefix(ifName, "tun") || strings.HasPrefix(ifName, "utun") || strings.HasPrefix(ifName, "tap") || strings.HasPrefix(ifName, "veth") || strings.HasPrefix(ifName, "docker") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok || ipnet.IP == nil {
				continue
			}
			ip := ipnet.IP
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
				continue
			}
			if v4 := ip.To4(); v4 != nil && v4[0] == 169 && v4[1] == 254 {
				continue
			}
			return true
		}
	}
	return false
}

type connectivityResult uint8

const (
	connectivityPending connectivityResult = iota
	connectivityOnline
	connectivityOffline
)

type connectivityTarget struct {
	address string
	udp     bool
}

// Each monitor owns its target order and cursor. Never reorder the template
// or carry a previous process's progress into a replacement.
type connectivityProbe struct {
	targets     []connectivityTarget
	next        int
	preferFirst bool
	dial        func(context.Context, string, string) (net.Conn, error)
}

func newConnectivityProbe(t *Template) *connectivityProbe {
	// TinyTun excludes node endpoints. On Linux, mark both the connections
	// and their DNS lookups to keep them out of TProxy and Redirect.
	dialer := &net.Dialer{Timeout: time.Second}
	if runtime.GOOS == "linux" && t.Setting.TransparentType != configure.TransparentTun {
		dialer.Control = netTools.DirectSocketControl
	}
	dialer.Resolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Control: dialer.Control}).DialContext(ctx, network, addr)
	}}
	p := &connectivityProbe{dial: dialer.DialContext}
	seen := make(map[string]int)
	for _, tag := range t.OutboundTags {
		info := t.serverInfoMap[tag]
		if info == nil || info.Info == nil {
			continue
		}
		host := info.Info.GetHostname()
		ip := net.ParseIP(host)
		if host == "" || strings.EqualFold(host, "localhost") || ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
			continue
		}
		address := net.JoinHostPort(host, strconv.Itoa(info.Info.GetPort()))
		if i, ok := seen[address]; ok {
			p.targets[i].udp = p.targets[i].udp || usesUDPTransport(info.Info)
			continue
		}
		seen[address] = len(p.targets)
		p.targets = append(p.targets, connectivityTarget{address: address, udp: usesUDPTransport(info.Info)})
	}
	return p
}

func (p *connectivityProbe) check(ctx context.Context) connectivityResult {
	if !hasActivePhysicalInterface() {
		p.next = 0
		return connectivityOffline
	}
	return p.checkTargets(ctx)
}

func (p *connectivityProbe) checkTargets(ctx context.Context) connectivityResult {
	// Local-only tunnels have no external endpoint to measure.
	if len(p.targets) == 0 {
		return connectivityOnline
	}
	ctx, cancel := context.WithTimeout(ctx, connectivityCheckTimeout)
	defer cancel()
	for p.next < len(p.targets) {
		end := min(p.next+connectivityParallelism, len(p.targets))
		if p.preferFirst {
			// A healthy connection normally needs only one dial per interval.
			end = 1
		}
		winner := p.checkBatch(ctx, p.targets[p.next:end])
		if winner >= 0 {
			i := p.next + winner
			p.targets[0], p.targets[i] = p.targets[i], p.targets[0]
			p.preferFirst = true
			p.next = 0
			return connectivityOnline
		}
		if ctx.Err() != nil {
			// A deadline may interrupt the last batch. Give it a full attempt
			// next time, leaving the current transparent rules untouched.
			return connectivityPending
		}
		p.preferFirst = false
		p.next = end
	}
	p.next = 0
	return connectivityOffline
}

// Cancel on the first positive result and join all dials before returning.
func (p *connectivityProbe) checkBatch(ctx context.Context, batch []connectivityTarget) int {
	if len(batch) == 1 {
		if p.reachable(ctx, batch[0]) {
			return 0
		}
		return -1
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan int, len(batch))
	for i, target := range batch {
		go func() {
			if p.reachable(ctx, target) {
				results <- i
			} else {
				results <- -1
			}
		}()
	}
	winner := -1
	for range batch {
		if i := <-results; i >= 0 && winner < 0 {
			winner = i
			cancel()
		}
	}
	return winner
}

func (p *connectivityProbe) reachable(ctx context.Context, target connectivityTarget) bool {
	if ctx.Err() != nil {
		return false
	}
	c, err := p.dial(ctx, "tcp", target.address)
	if err == nil {
		c.Close()
		return true
	}
	// A TCP reset also proves that the remote host responded.
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	// A filtered TCP port is inconclusive for a UDP-only transport.
	if target.udp && ctx.Err() == nil {
		if conn, err := p.dial(ctx, "udp", target.address); err == nil {
			conn.Close()
			return true
		}
	}
	return false
}

func usesUDPTransport(node serverObj.ServerObj) bool {
	switch n := node.(type) {
	case *serverObj.Hysteria2, *serverObj.Juicity, *serverObj.Tuic, *serverObj.WireGuard:
		return true
	case *serverObj.V2Ray:
		return n.Net == "quic" || n.Net == "kcp" || n.Net == "mkcp"
	case *serverObj.Mieru:
		return strings.EqualFold(n.Transport, "udp")
	}
	return false
}

// connectivityBackoffDelay returns the delay to wait after consecutiveFailures
// consecutive probe failures, using exponential backoff capped at
// connectivityBackoffMax.
func connectivityBackoffDelay(consecutiveFailures int) time.Duration {
	delay := connectivityBackoffBase
	for i := 1; i < consecutiveFailures; i++ {
		delay *= 2
		if delay >= connectivityBackoffMax {
			return connectivityBackoffMax
		}
	}
	return delay
}

func (m *CoreProcessManager) startConnectivityMonitor(expectedGen uint64, proc *Process) {
	t := proc.template
	if t == nil || t.Setting == nil || !IsTransparentOn(t.Setting) || t.Setting.TransparentType == configure.TransparentSystemProxy {
		return
	}

	m.mu.Lock()
	if m.startGen != expectedGen || m.p != proc {
		m.mu.Unlock()
		return
	}
	m.stopConnectivityMonitorLocked()
	ctx, cancel := context.WithCancel(context.Background())
	m.connectivityStop = cancel
	m.mu.Unlock()

	go m.connectivityLoop(ctx, expectedGen, proc)
}

func (m *CoreProcessManager) connectivityLoop(ctx context.Context, expectedGen uint64, expectedProc *Process) {
	// Wait for the transparent proxy (e.g. TinyTun) to fully initialize before
	// the first connectivity check.  Probing too early on Windows can yield a
	// false network-unavailable result while the wintun driver is still setting
	// up routes, which would stop TinyTun prematurely and leave the frontend
	// stuck on "检测中" (Checking).
	delay := connectivityStartupDelay
	probe := newConnectivityProbe(expectedProc.template)
	failureCount := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		stop, result := m.syncConnectivityStateForGen(ctx, expectedGen, expectedProc, probe.check)
		if stop {
			return
		}

		switch result {
		case connectivityPending:
			delay = connectivityResumeDelay
		case connectivityOffline:
			failureCount++
			delay = connectivityBackoffDelay(failureCount)
		case connectivityOnline:
			failureCount = 0
			delay = connectivityCheckInterval
		}
	}
}

// Probe outside the lifecycle lock, then recheck ownership before changing rules.
func (m *CoreProcessManager) syncConnectivityStateForGen(ctx context.Context, expectedGen uint64, expectedProc *Process, check func(context.Context) connectivityResult) (stop bool, result connectivityResult) {
	m.mu.Lock()
	if ctx.Err() != nil || m.p == nil || m.startGen != expectedGen || m.p != expectedProc {
		m.mu.Unlock()
		return true, connectivityPending
	}
	t := expectedProc.template
	setting := t.Setting
	m.mu.Unlock()
	if setting.TransparentType == configure.TransparentSystemProxy || !IsTransparentOn(setting) {
		return false, connectivityOnline
	}
	result = check(ctx)
	if result == connectivityPending {
		return ctx.Err() != nil, result
	}
	online := result == connectivityOnline
	m.lifecycle.Lock()
	defer m.lifecycle.Unlock()
	m.mu.Lock()
	if ctx.Err() != nil || m.startGen != expectedGen || m.p != expectedProc {
		m.mu.Unlock()
		return true, connectivityPending
	}
	paused := m.networkPaused
	m.mu.Unlock()
	if paused == !online {
		return false, result
	}
	if online {
		if err := m.setupTransparentProxy(setting, t); err != nil {
			log.Warn("failed to resume transparent proxy after network recovery: %v", err)
			return false, connectivityOffline
		}
	} else {
		deleteTransparentProxyRulesKeepSystemProxyFn()
	}
	m.mu.Lock()
	m.networkPaused = !online
	m.mu.Unlock()
	ApiFeed.ProductMessage("running_state", map[string]interface{}{"running": online, "networkPaused": !online})
	return false, result
}
