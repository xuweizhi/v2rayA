package v2ray

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

// A batch owns its listeners, plugin processes, config and child core. It has no
// host networking hooks or reference to the running core's process manager.
type ProbeNode struct {
	Index     int
	UDP       bool
	Node      serverObj.ServerObj
	Addresses []string
	Port      string
	Error     string
}

func RunProbeBatch(ctx context.Context, setting *configure.Setting, nodes []ProbeNode, measure func(context.Context, ProbeNode)) error {
	dir, err := os.MkdirTemp("", "v2raya-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// The child must bind ports just released by this process. Give it one
	// more attempt with fresh ports before isolating an invalid outbound.
	err = runProbeOnce(ctx, dir, setting, nodes, measure)
	if !errors.Is(err, errProbeStart) {
		return err
	}
	return runProbeSubset(ctx, dir, setting, nodes, measure)
}

func runProbeSubset(ctx context.Context, dir string, setting *configure.Setting, nodes []ProbeNode, measure func(context.Context, ProbeNode)) error {
	err := runProbeOnce(ctx, dir, setting, nodes, measure)
	if !errors.Is(err, errProbeStart) {
		return err
	}
	if len(nodes) == 1 {
		nodes[0].Error = "probe core rejected this node or its required configuration"
		return nil
	}
	mid := len(nodes) / 2
	if err := runProbeSubset(ctx, dir, setting, nodes[:mid], measure); err != nil {
		return err
	}
	return runProbeSubset(ctx, dir, setting, nodes[mid:], measure)
}

var errProbeStart = errors.New("probe core exited before its listeners were ready")

func runProbeOnce(parent context.Context, dir string, setting *configure.Setting, nodes []ProbeNode, measure func(context.Context, ProbeNode)) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	tmpl := &Template{Setting: setting}
	defer tmpl.Close()
	tmpl.Log = &coreObj.Log{Loglevel: "none", Access: "none", Error: "none"}
	var listeners []io.Closer
	release := func() {
		for _, l := range listeners {
			l.Close()
		}
		listeners = nil
	}
	defer release()
	reserve := func(udp bool) (int, error) {
		port, sockets, err := reserveProbePort(udp, net.ListenPacket)
		listeners = append(listeners, sockets...)
		return port, err
	}
	for i := range nodes {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := &nodes[i]
		if target.Error != "" {
			continue
		}
		port, err := reserve(target.UDP)
		if err != nil {
			return err
		}
		pluginPort := 0
		if target.Node.NeedPluginPort() {
			if len(target.Addresses) > 0 {
				target.Error = "plugin does not support subscription DNS in latency tests"
				continue
			}
			pluginPort, err = reserve(false)
			if err != nil {
				return err
			}
		}
		target.Port = strconv.Itoa(port)
		start := len(tmpl.Outbounds)
		cfgCtx, stopConfig := context.WithTimeout(ctx, time.Duration(conf.GetEnvironmentConfig().CoreStartupTimeout)*time.Second)
		err = tmpl.insertProbeOutbound(cfgCtx, target.Node, port, pluginPort, target.UDP)
		stopConfig()
		if err != nil {
			target.Error = "invalid or unsupported probe outbound"
			if errors.Is(err, ErrUnsupportedUDP) {
				target.Error = ErrUnsupportedUDP.Error()
			}
			target.Port = ""
			continue
		}
		if len(target.Addresses) > 0 {
			if tmpl.DNS == nil {
				tmpl.DNS = &coreObj.DNS{Hosts: coreObj.Hosts{}, Servers: []interface{}{"localhost"}}
			}
			tmpl.DNS.Hosts[target.Node.GetHostname()] = target.Addresses
			for j := start; j < len(tmpl.Outbounds); j++ {
				out := &tmpl.Outbounds[j]
				if out.StreamSettings == nil {
					out.StreamSettings = &coreObj.StreamSettings{}
				}
				if out.StreamSettings.Sockopt == nil {
					out.StreamSettings.Sockopt = &coreObj.Sockopt{}
				}
				out.StreamSettings.Sockopt.DomainStrategy = "ForceIP"
			}
		}
	}
	if len(tmpl.Inbounds) == 0 {
		return ctx.Err()
	}
	tmpl.Routing.DomainStrategy = "AsIs"
	tmpl.SetOutboundSockopt()
	data, err := json.Marshal(tmpl)
	if err != nil {
		return fmt.Errorf("encode probe configuration: %w", err)
	}
	path := filepath.Join(dir, "probe.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	release()
	if err = tmpl.startPluginManagers(ctx); err != nil {
		return fmt.Errorf("%w: could not start required plugin", errProbeStart)
	}
	cmd, _, err := startCoreConfig(ctx, path, "", dir)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done); cancel() }()
	defer func() { cancel(); <-done }()
	timeout := time.Duration(conf.GetEnvironmentConfig().CoreStartupTimeout) * time.Second
	ready, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	for _, node := range nodes {
		if node.Port == "" || node.Error != "" {
			continue
		}
		if err = waitProbeSOCKS(ready, node.Port); err != nil {
			if parent.Err() != nil {
				return parent.Err()
			}
			if errors.Is(ready.Err(), context.DeadlineExceeded) {
				return errors.New("probe SOCKS listener startup timed out")
			}
			return errProbeStart
		}
	}
	var wg sync.WaitGroup
	for _, node := range nodes {
		if node.Error == "" {
			wg.Go(func() { measure(ctx, node) })
		}
	}
	wg.Wait()
	if parent.Err() == nil && ctx.Err() != nil {
		return errors.New("probe core exited during measurement")
	}
	return parent.Err()
}

func waitProbeSOCKS(ctx context.Context, port string) error {
	for {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", "127.0.0.1:"+port)
		if err == nil {
			conn.SetDeadline(time.Now().Add(250 * time.Millisecond))
			_, err = conn.Write([]byte{5, 1, 0})
			var reply [2]byte
			if err == nil {
				_, err = io.ReadFull(conn, reply[:])
			}
			conn.Close()
			if err == nil && reply == [2]byte{5, 0} {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(30 * time.Millisecond):
		}
	}
}

var ErrUnsupportedUDP = errors.New("node does not support UDP")

// Keep the TCP/UDP pair reserved until the entire configuration is built.
// Never silently fall back to a stream-only inbound on a port collision.
func reserveProbePort(udp bool, listenPacket func(string, string) (net.PacketConn, error)) (int, []io.Closer, error) {
	var last error
	for range 16 {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return 0, nil, err
		}
		port := listener.Addr().(*net.TCPAddr).Port
		if !udp {
			return port, []io.Closer{listener}, nil
		}
		packet, err := listenPacket("udp4", listener.Addr().String())
		if err == nil {
			return port, []io.Closer{listener, packet}, nil
		}
		_ = listener.Close()
		last = err
	}
	return 0, nil, fmt.Errorf("reserving probe socket pair: %w", last)
}
