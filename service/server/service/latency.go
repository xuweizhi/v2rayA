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

func PingAtRevision(ctx context.Context, which []*configure.Which, timeout time.Duration, revision string) ([]*configure.Which, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	if err := checkNodesRevision(revision); err != nil {
		return nil, err
	}
	nodes := configure.NewWhiches(which).GetNonDuplicated()
	nodes = slices.DeleteFunc(nodes, func(w *configure.Which) bool { return w.TYPE == configure.SubscriptionType })
	dialer := httpClient.GetDirectDialer()
	policies := map[int][]string{}
	var wg sync.WaitGroup
	for _, w := range nodes {
		var dns []string
		if w.TYPE == configure.SubscriptionServerType {
			var found bool
			if dns, found = policies[w.Sub]; !found {
				if sub := configure.GetSubscription(w.Sub); sub != nil {
					dns = sub.Extra.EffectiveNodeDNS()
				}
				policies[w.Sub] = dns
			}
		}
		wg.Go(func() {
			_ = w.PingWithDialer(ctx, timeout, dialer, func(ctx context.Context, host string) ([]string, error) {
				return latencyResolver(ctx, host, dns, dialer)
			})
		})
	}
	wg.Wait()
	return nodes, ctx.Err()
}

var latencyRuns struct {
	sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
	stopping bool
}

func StopLatencyTests() {
	latencyRuns.Lock()
	latencyRuns.stopping = true
	done := latencyRuns.done
	if done != nil {
		latencyRuns.cancel()
	}
	latencyRuns.Unlock()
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
	latencyRuns.Lock()
	if latencyRuns.stopping || latencyRuns.done != nil {
		latencyRuns.Unlock()
		return nil, nil, errProbeBusy
	}
	ctx, cancel := context.WithCancel(parent)
	latencyRuns.cancel, latencyRuns.done = cancel, make(chan struct{})
	latencyRuns.Unlock()
	return ctx, func() {
		cancel()
		latencyRuns.Lock()
		close(latencyRuns.done)
		latencyRuns.done, latencyRuns.cancel = nil, nil
		latencyRuns.Unlock()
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
