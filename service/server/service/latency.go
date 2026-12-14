package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/v2rayA/v2rayA/common/httpClient"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/touch"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

const HttpTestURL = "https://gstatic.com/generate_204"

func Ping(which []*configure.Which, timeout time.Duration) ([]*configure.Which, error) {
	return PingContext(context.Background(), which, timeout)
}

func PingContext(ctx context.Context, which []*configure.Which, timeout time.Duration) ([]*configure.Which, error) {
	return PingAtRevision(ctx, which, timeout, "")
}

const maxParallelPing = 32

// Ping is read-only. Do not keep either the mutation gate or the membership
// lock across a network operation. Older clients without a revision also get
// a consistent result or a stale-selection error.
func PingAtRevision(parent context.Context, which []*configure.Which, timeout time.Duration, revision string) ([]*configure.Which, error) {
	ctx, finish, err := pingRuns.begin(parent)
	if err != nil {
		return nil, err
	}
	defer finish()
	targets, rev, err := snapshotPingTargets(which, revision)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return []*configure.Which{}, nil
	}
	dialer := httpClient.GetDirectDialer()
	jobs := make(chan *pingTarget)
	var wg sync.WaitGroup
	for range min(maxParallelPing, len(targets)) {
		wg.Go(func() {
			for target := range jobs {
				if ctx.Err() != nil {
					return
				}
				_ = target.which.PingEndpoint(ctx, timeout, dialer, func(ctx context.Context, host string) ([]string, error) {
					return latencyResolver(ctx, host, target.dns, dialer)
				}, target.host, target.port)
			}
		})
	}
enqueue:
	for i := range targets {
		select {
		case jobs <- &targets[i]:
		case <-ctx.Done():
			break enqueue
		}
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	membershipMu.Lock()
	err = checkNodesRevision(rev)
	membershipMu.Unlock()
	if err != nil {
		return nil, err
	}
	results := make([]*configure.Which, len(targets))
	for i := range targets {
		results[i] = &targets[i].which
	}
	return results, nil
}

type pingTarget struct {
	which configure.Which
	host  string
	port  int
	dns   []string
}

func snapshotPingTargets(which []*configure.Which, revision string) ([]pingTarget, string, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	snapshot, err := configure.ReadNodeSnapshot()
	if err != nil {
		return nil, "", err
	}
	rev := touch.NodesRevision(snapshot.Servers, snapshot.Subscriptions, configure.GetSettingNotNil())
	if rev == "" || revision != "" && revision != rev {
		return nil, "", ErrPreviewChanged
	}
	targets := make([]pingTarget, 0, len(which))
	seen := make(map[latencyPosition]bool)
	for _, w := range which {
		if w == nil || w.TYPE == configure.SubscriptionType {
			continue
		}
		key := latencyPosition{w.TYPE, w.Sub, w.ID}
		if w.TYPE == configure.ServerType {
			key.sub = 0
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		node, err := snapshot.Locate(w)
		if err != nil {
			continue
		}
		t := pingTarget{which: configure.Which{TYPE: w.TYPE, Sub: key.sub, ID: w.ID, Outbound: w.Outbound}, host: node.ServerObj.GetHostname(), port: node.ServerObj.GetPort()}
		if w.TYPE == configure.SubscriptionServerType {
			t.dns = snapshot.Subscriptions[w.Sub].Extra.EffectiveNodeDNS()
		}
		targets = append(targets, t)
	}
	return targets, rev, nil
}

// Ping does not start a temporary core. Give it its own bounded run so
// concurrent requests cannot multiply the worker limit or block HTTP probes.
var latencyRuns, pingRuns probeRun

type probeRun struct {
	sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
	stopping bool
}

func StopLatencyTests() {
	pingRuns.stop()
	latencyRuns.stop()
}

func (run *probeRun) stop() {
	run.Lock()
	run.stopping = true
	done := run.done
	if done != nil {
		run.cancel()
	}
	run.Unlock()
	if done != nil {
		<-done
	}
}

func TestHttpLatency(which []*configure.Which, timeout time.Duration, maxParallel int, showLog bool, url string) ([]*configure.Which, error) {
	result, _, err := TestHttpLatencyContext(context.Background(), which, timeout, maxParallel, showLog, url)
	return result, err
}

var errProbeBusy = errors.New("probe busy or service shutting down")

// All standalone probes share a single temporary core budget.
func beginProbeRun(parent context.Context) (context.Context, func(), error) {
	return latencyRuns.begin(parent)
}

func (run *probeRun) begin(parent context.Context) (context.Context, func(), error) {
	if err := parent.Err(); err != nil {
		return nil, nil, err
	}
	run.Lock()
	if run.stopping || run.done != nil {
		run.Unlock()
		return nil, nil, errProbeBusy
	}
	ctx, cancel := context.WithCancel(parent)
	run.cancel, run.done = cancel, make(chan struct{})
	run.Unlock()
	return ctx, func() {
		cancel()
		run.Lock()
		close(run.done)
		run.done, run.cancel = nil, nil
		run.Unlock()
	}, nil
}

func TestHttpLatencyContext(parent context.Context, which []*configure.Which, timeout time.Duration, maxParallel int, showLog bool, url string) ([]*configure.Which, int, error) {
	return TestHTTPAtRevision(parent, which, timeout, maxParallel, showLog, url, "")
}

func TestHTTPAtRevision(parent context.Context, which []*configure.Which, timeout time.Duration, maxParallel int, showLog bool, url, revision string) ([]*configure.Which, int, error) {
	ctx, finish, err := beginProbeRun(parent)
	if err != nil {
		return nil, 0, err
	}
	defer finish()
	targets, setting, skipped, err := snapshotSelectedNodes(ctx, which, revision, true)
	if err != nil {
		return nil, 0, err
	}
	err = measureHTTP(ctx, targets, setting, maxParallel, timeout, url, func(t *latencyTarget) {
		if showLog {
			log.Info("Probe completed for node %d", t.which.ID)
		}
	})
	if err != nil {
		return nil, 0, err
	}
	results, err := saveProbeResults(ctx, targets)
	return results, skipped + len(targets) - len(results), err
}

func measureHTTP(ctx context.Context, targets []latencyTarget, setting *configure.Setting, maxParallel int, timeout time.Duration, url string, progress func(*latencyTarget)) error {
	return runProbeTargets(ctx, targets, setting, maxParallel, false, func(measureCtx context.Context, node v2ray.ProbeNode) {
		t := &targets[node.Index]
		t.customTarget = url != "" && url != HttpTestURL
		if node.Error != "" {
			t.which.Latency = node.Error
		} else {
			httpLatencyContext(measureCtx, &t.which, node.Port, timeout, url)
		}
		if progress != nil && ctx.Err() == nil {
			progress(t)
		}
	})
}

// measure may run concurrently, once per eligible target. Configuration or
// resolution errors are also delivered to it without making a network test.
func runProbeTargets(ctx context.Context, targets []latencyTarget, setting *configure.Setting, maxParallel int, udp bool, measure func(context.Context, v2ray.ProbeNode)) error {
	dialer := httpClient.GetDirectDialer()
	if !v2ray.ProcessManager.ServiceRunning() || setting.TransparentType == configure.TransparentTun || setting.TransparentType == configure.TransparentSystemProxy {
		setting.Transparent = configure.TransparentClose
	}
	batchSize := max(1, min(32, maxParallel))
	// A core has one resolver namespace. Separate policies before adding
	// exact endpoint records, including the default (system) policy.
	batches := map[string][]int{}
	for i, t := range targets {
		key := strings.Join(t.dns, "\x00")
		batches[key] = append(batches[key], i)
	}
	for _, indexes := range batches {
		for batch := range slices.Chunk(indexes, batchSize) {
			nodes := make([]v2ray.ProbeNode, len(batch))
			var wg sync.WaitGroup
			for i, index := range batch {
				target := &targets[index]
				nodes[i].Node, nodes[i].Index, nodes[i].UDP = target.node, index, udp
				if (len(target.dns) == 0 && target.node.NeedPluginPort()) || net.ParseIP(target.node.GetHostname()) != nil {
					continue
				}
				wg.Go(func() {
					ips, err := latencyResolver(ctx, target.node.GetHostname(), target.dns, dialer)
					if len(target.dns) == 0 {
						nodes[i].Addresses = v2ray.FilterIPs(ips)
						return
					}
					if err != nil {
						nodes[i].Error = "subscription DNS lookup failed"
						return
					}
					nodes[i].Addresses = ips
				})
			}
			wg.Wait()
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := v2ray.RunProbeBatch(ctx, setting, nodes, measure); err != nil {
				return err
			}
			for _, node := range nodes {
				if node.Error != "" {
					measure(ctx, node)
				}
			}
		}
	}
	return ctx.Err()
}

func httpLatency(which *configure.Which, port string, timeout time.Duration, customTestUrl string) {
	httpLatencyContext(context.Background(), which, port, timeout, customTestUrl)
}

func httpLatencyContext(ctx context.Context, which *configure.Which, port string, timeout time.Duration, customTestUrl string) {
	proxyURL := &url.URL{Scheme: "socks5", Host: net.JoinHostPort("127.0.0.1", port)}
	c := &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	defer c.CloseIdleConnections()
	t := time.Now()
	// NOT follow redirects
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	testUrl := HttpTestURL
	if len(customTestUrl) != 0 {
		testUrl = customTestUrl
	}
	req, err := http.NewRequestWithContext(ctx, "GET", testUrl, nil)
	if err != nil {
		which.Latency = "INVALID URL"
		return
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	req.Header.Set("Connection", "close")
	req.Header.Set("User-Agent", "curl/7.70.0")
	resp, err := c.Do(req)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 400 {
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				which.Latency = "TIMEOUT"
				return
			}
			var recErr tls.RecordHeaderError
			if errors.As(err, &recErr) {
				which.Latency = "INVALID"
				return
			}
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				which.Latency = "NOT STABLE"
				return
			}
			var requestErr *url.Error
			if errors.As(err, &requestErr) {
				err = requestErr.Err
			}
			which.Latency = err.Error()
		} else {
			which.Latency = "BAD RESPONSE"
		}
		return
	}
	which.Latency = fmt.Sprintf("%.0fms", time.Since(t).Seconds()*1000)
}

func IsSupported(which configure.Which) (bool, error) {
	server, err := which.LocateServerRaw()
	if err != nil {
		return false, err
	}
	err = v2ray.ValidateNodeOutbound(server.ServerObj)
	return err == nil, err
}
