package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

type ExitIPRequest struct {
	Which    *configure.Which `json:"which,omitempty"`
	Outbound string           `json:"outbound,omitempty"`
	Revision string           `json:"revision,omitempty"`
}

type ExitIPResult struct {
	IP               string    `json:"ip"`
	Region           string    `json:"region,omitempty"`
	Path             string    `json:"path"`
	MeasuredAt       time.Time `json:"measuredAt"`
	SingleConnection bool      `json:"singleConnection"`
}

var (
	errExitConfig      = errors.New("exit_config")
	errExitChoice      = errors.New("exit_choice")
	errExitUnavailable = errors.New("exit_unavailable")
	errExitChanged     = errors.New("exit_changed")
	errExitConnection  = errors.New("exit_connection")
	errExitResponse    = errors.New("exit_response")
	errExitTimeout     = errors.New("exit_timeout")
)

// Never take an endpoint from the caller. Only public HTTPS endpoints without
// credentials, query parameters or fragments are suitable for the UI.
func ExitIPTarget() string {
	target := strings.TrimSpace(conf.GetEnvironmentConfig().ExitIPURL)
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return ""
	}
	return u.String()
}

func QueryExitIP(ctx context.Context, req ExitIPRequest) (ExitIPResult, error) {
	return queryExitIP(ctx, req, &tls.Config{MinVersion: tls.VersionTLS12})
}

func queryExitIP(parent context.Context, req ExitIPRequest, tlsConfig *tls.Config) (ExitIPResult, error) {
	var result ExitIPResult
	if (req.Which != nil) == (req.Outbound != "") || req.Outbound == "direct" {
		return result, errExitChoice
	}
	endpoint := ExitIPTarget()
	if endpoint == "" {
		return result, errExitConfig
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	if req.Which == nil {
		tmpl := v2ray.ProcessManager.StableProbeTemplate()
		if tmpl == nil {
			return result, errExitUnavailable
		}
		dial, path, err := groupProbeDial(tmpl, req.Outbound)
		if err != nil {
			return result, errExitUnavailable
		}
		result, err = fetchExitIP(ctx, endpoint, tlsConfig, func(ctx context.Context, network, address string) (net.Conn, error) {
			if v2ray.ProcessManager.StableProbeTemplate() != tmpl {
				return nil, errExitChanged
			}
			return dial(ctx, network, address)
		})
		if v2ray.ProcessManager.StableProbeTemplate() != tmpl || errors.Is(err, errExitChanged) {
			return ExitIPResult{}, errExitChanged
		}
		if err != nil {
			return ExitIPResult{}, err
		}
		result.Path = path
		result.SingleConnection = tmpl.ProbeRotating[req.Outbound]
		return result, nil
	}
	run, finish, err := beginProbeRun(ctx)
	if err != nil {
		return result, err
	}
	defer finish()
	targets, setting, _, err := snapshotDiagnostics(run, []*configure.Which{req.Which}, req.Revision)
	if errors.Is(err, ErrPreviewChanged) {
		return result, err
	}
	if err != nil || len(targets) != 1 {
		return result, errExitChoice
	}
	measureErr := errExitUnavailable
	err = runProbeTargets(run, targets, setting, 1, false, func(probeCtx context.Context, node v2ray.ProbeNode) {
		if node.Error != "" {
			return
		}
		dial, err := localProbeDial(node.Port)
		if err != nil {
			return
		}
		result, measureErr = fetchExitIP(probeCtx, endpoint, tlsConfig, dial)
	})
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ExitIPResult{}, errExitTimeout
	}
	if err != nil {
		return ExitIPResult{}, errExitUnavailable
	}
	if measureErr != nil {
		return ExitIPResult{}, measureErr
	}
	result.Path = fmt.Sprintf("node #%d", req.Which.ID)
	if req.Which.TYPE == configure.SubscriptionServerType {
		result.Path = fmt.Sprintf("subscription #%d / %s", req.Which.Sub+1, result.Path)
	}
	return result, nil
}

const maxExitResponse = 4096

// The HTTP transport may only open a connection through the supplied SOCKS
// entry. No client cookies, auth headers, environment proxies or redirects.
func fetchExitIP(parent context.Context, endpoint string, config *tls.Config, dial dnsProbeDial) (ExitIPResult, error) {
	var empty ExitIPResult
	if dial == nil || config == nil {
		return empty, errExitConfig
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	transport := &http.Transport{
		// net/http may detach the request context from pending dials. This
		// transport serves one request, so stop its SOCKS handshake as well.
		DialContext:     func(_ context.Context, network, address string) (net.Conn, error) { return dial(ctx, network, address) },
		TLSClientConfig: config.Clone(), DisableKeepAlives: true, DisableCompression: true,
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil || req.URL.Scheme != "https" || req.URL.User != nil {
		return empty, errExitConfig
	}
	req.Header.Set("User-Agent", "")
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errExitChanged) {
			return empty, errExitChanged
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return empty, errExitTimeout
		}
		return empty, errExitConnection
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxExitResponse {
		return empty, errExitResponse
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxExitResponse+1))
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return empty, errExitTimeout
	}
	if err != nil || len(body) > maxExitResponse {
		return empty, errExitResponse
	}
	result, err := decodeExitIP(body)
	if err != nil {
		return empty, err
	}
	result.MeasuredAt = time.Now().UTC()
	return result, nil
}

func decodeExitIP(body []byte) (ExitIPResult, error) {
	ip, region := strings.TrimSpace(string(body)), ""
	if strings.HasPrefix(ip, "{") {
		var response struct {
			IP     string          `json:"ip"`
			Region json.RawMessage `json:"region"`
		}
		if err := json.Unmarshal(body, &response); err != nil {
			return ExitIPResult{}, errExitResponse
		}
		ip = response.IP
		if json.Unmarshal(response.Region, &region) != nil || utf8.RuneCountInString(region) > 100 || strings.IndexFunc(region, unicode.IsControl) != -1 {
			region = ""
		}
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Zone() != "" {
		return ExitIPResult{}, errExitResponse
	}
	return ExitIPResult{IP: addr.Unmap().String(), Region: strings.TrimSpace(region)}, nil
}
