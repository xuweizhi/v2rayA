package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	jsoniter "github.com/json-iterator/go"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/common/httpClient"
	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
	"github.com/v2rayA/v2rayA/kernel/touch"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

type SIP008 struct {
	Version        int                   `json:"version"`
	Username       string                `json:"username"`
	UserUUID       string                `json:"user_uuid"`
	BytesUsed      uint64                `json:"bytes_used"`
	BytesRemaining uint64                `json:"bytes_remaining"`
	Servers        []jsoniter.RawMessage `json:"servers"`
}

type sip008Server struct {
	Server     string `json:"server"`
	ServerPort int    `json:"server_port"`
	Password   string `json:"password"`
	Method     string `json:"method"`
	Plugin     string `json:"plugin"`
	PluginOpts string `json:"plugin_opts"`
	Remarks    string `json:"remarks"`
}

func resolveSIP008(raw string, report *ImportResult) (infos []serverObj.ServerObj, sip SIP008, err error) {
	if jsoniter.Unmarshal([]byte(raw), &sip) != nil {
		return nil, sip, errors.New("invalid SIP008 profile metadata or servers list")
	}
	for index, data := range sip.Servers {
		var server sip008Server
		if jsoniter.Unmarshal(data, &server) != nil {
			report.skip(fmt.Sprintf("SIP008 server %d: invalid field type", index+1))
			continue
		}
		if server.Server == "" || server.ServerPort <= 0 || server.ServerPort > 65535 || server.Method == "" || server.Password == "" {
			report.skip(fmt.Sprintf("SIP008 server %d: missing address, port, cipher or password", index+1))
			continue
		}
		rawQuery := url.Values{}
		if server.Plugin != "" {
			// SIP008's "plugin" is the plugin name and "plugin_opts" its options;
			// combine them into the ss:// "plugin=name;opts" parameter.
			plugin := server.Plugin
			if server.PluginOpts != "" {
				plugin += ";" + server.PluginOpts
			}
			rawQuery.Set("plugin", plugin)
		}
		u := url.URL{
			Scheme:   "ss",
			User:     url.UserPassword(server.Method, server.Password),
			Host:     net.JoinHostPort(server.Server, strconv.Itoa(server.ServerPort)),
			RawQuery: rawQuery.Encode(),
			Fragment: server.Remarks,
		}
		obj, err := serverObj.NewFromLink("shadowsocks", u.String())
		if err != nil {
			report.skip(fmt.Sprintf("SIP008 server %d: invalid Shadowsocks node", index+1))
			continue
		}
		infos = append(infos, obj)
	}
	return
}

type SubscriptionUserInfo struct {
	Upload   int64
	Download int64
	Total    int64
	Expire   time.Time
}

func (sui *SubscriptionUserInfo) String() string {
	var outputs []string
	if sui.Download != -1 {
		outputs = append(outputs, fmt.Sprintf("download: %v GB", sui.Download/1e9))
	}
	if sui.Upload != -1 {
		outputs = append(outputs, fmt.Sprintf("upload: %v GB", sui.Upload/1e9))
	}
	if sui.Total != -1 {
		outputs = append(outputs, fmt.Sprintf("total: %v GB", sui.Total/1e9))
	}
	if !sui.Expire.IsZero() {
		outputs = append(outputs, fmt.Sprintf("expire: %v UTC", sui.Expire.Format("2006-01-02 15:04")))
	}
	return strings.Join(outputs, "; ")
}

func parseSubscriptionUserInfo(str string) SubscriptionUserInfo {
	fields := strings.Split(str, ";")
	sui := SubscriptionUserInfo{
		Upload:   -1,
		Download: -1,
		Total:    -1,
		Expire:   time.Time{},
	}
	for _, field := range fields {
		field = strings.TrimSpace(field)
		kv := strings.SplitN(field, "=", 2)
		if len(kv) < 2 {
			continue
		}
		v, e := strconv.ParseInt(kv[1], 10, 64)
		if e != nil {
			continue
		}
		switch kv[0] {
		case "upload":
			sui.Upload = v
		case "download":
			sui.Download = v
		case "total":
			sui.Total = v
		case "expire":
			sui.Expire = time.Unix(v, 0).UTC()
		}
	}
	return sui
}

// subscriptionFetchResult is the parsed result of fetching a subscription.
type subscriptionFetchResult struct {
	report   ImportResult
	infos    []serverObj.ServerObj
	status   string
	traffic  SubscriptionUserInfo
	nodeDNS  []string
	announce string
	// Only the downloaded plugin objects are checked outside membershipMu.
	// Native backends are evaluated afresh on each pass through the plan.
	pluginChecks map[*serverObj.Plugin]error
}

// ResolveSubscriptionWithClient downloads and parses a subscription. The
// per-subscription advanced options (User-Agent, X-HWID, download strategy,
// filters) come from extra; password is the decrypt password for encrypted
// subscriptions.
func ResolveSubscriptionWithClient(source string, client *http.Client, password string, extra configure.SubscriptionExtra) (result subscriptionFetchResult, err error) {
	return resolveSubscriptionContext(context.Background(), source, client, password, extra)
}

type subscriptionHTTPError int

func (e subscriptionHTTPError) Error() string {
	return fmt.Sprintf("subscription server returned HTTP %d", e)
}

func resolveSubscriptionContext(ctx context.Context, source string, client *http.Client, password string, extra configure.SubscriptionExtra) (result subscriptionFetchResult, err error) {
	if err = extra.Validate(); err != nil {
		return result, err
	}
	c := *client
	if c.Timeout < 30*time.Second {
		c.Timeout = 30 * time.Second
	}

	// Per-subscription User-Agent.
	ua := "clash-verge"
	if extra.UserAgent != "" {
		ua = extra.UserAgent
	}
	if extra.UserAgentAppend {
		ua += " v2rayA/" + conf.Version
	}
	headers := map[string]string{}
	if extra.XHWID != "" {
		headers["X-HWID"] = extra.XHWID
	}

	// Download strategy: try the configured order of direct/proxy clients.
	clients, err := subscriptionDownloadClients(&c, extra)
	if err != nil {
		return
	}
	defer func() {
		for _, cl := range clients {
			if cl == nil || cl == &c {
				continue
			}
			if tr, ok := cl.Transport.(*http.Transport); ok {
				tr.CloseIdleConnections()
			}
		}
	}()
	var res *http.Response
	for i, cl := range clients {
		if err = ctx.Err(); err != nil {
			return
		}
		res, err = httpClient.GetWithHeaders(ctx, cl, source, ua, headers)
		if err == nil {
			break
		}
		// The transport includes the subscription URL (and often its token) in
		// url.Error. Keep its underlying cause for diagnostics on all clients.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if i < len(clients)-1 {
			log.Warn("subscription download via client %d/%d failed: %v; trying next", i+1, len(clients), err)
		}
	}
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices {
		return result, subscriptionHTTPError(res.StatusCode)
	}
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	b, err = common.DecodeSubscriptionBody(b, res.Header.Get("Subscription-Encryption"), password, extra.AgePassword)
	if err != nil {
		return result, err
	}
	profile, err := parseProfileContext(ctx, string(b))
	if err != nil {
		return subscriptionFetchResult{report: profile.report}, err
	}
	infos := filterServersByExtra(profile.nodes, extra)
	if excluded := len(profile.nodes) - len(infos); excluded > 0 {
		profile.report.Imported = len(infos)
		profile.report.Skipped += excluded
		if len(profile.report.Reasons) < maxImportReasons {
			profile.report.Reasons = append(profile.report.Reasons, fmt.Sprintf("%d nodes excluded by subscription filters", excluded))
		}
	}
	status := profile.status
	subscriptionUserInfo := res.Header.Get("Subscription-Userinfo")
	sui := parseSubscriptionUserInfo(subscriptionUserInfo)
	if len(status) > 0 {
		status = sui.String() + "|" + status
	} else {
		status = sui.String()
	}
	return subscriptionFetchResult{
		infos: infos, status: status, traffic: sui, nodeDNS: profile.nodeDNS, report: profile.report,
		announce: subscriptionAnnouncement(res.Header, profile.rawAnnouncement, extra.Announce),
	}, nil
}

// subscriptionDownloadClients returns the HTTP clients to try in order,
// based on the per-subscription download strategy.
func subscriptionDownloadClients(system *http.Client, extra configure.SubscriptionExtra) ([]*http.Client, error) {
	strategy := extra.DownloadStrategy
	if strategy == "" {
		// Follow the system: the default client already honors the
		// transparent proxy when active.
		return []*http.Client{system}, nil
	}
	direct := httpClient.GetHttpClientDirect()
	direct.Timeout = system.Timeout
	if strategy == "onlyDirect" {
		return []*http.Client{direct}, nil
	}
	ports := configure.GetPortsNotNil()
	if ports.Socks5 <= 0 {
		switch strategy {
		case "onlyProxy":
			return nil, fmt.Errorf("download strategy is %q but the proxy port is not configured", strategy)
		default:
			return []*http.Client{direct}, nil
		}
	}
	proxyURL, err := url.Parse(fmt.Sprintf("socks5://127.0.0.1:%d", ports.Socks5))
	if err != nil {
		return nil, fmt.Errorf("invalid proxy port %d: %w", ports.Socks5, err)
	}
	proxyClient := &http.Client{
		Timeout: direct.Timeout,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
	}
	switch strategy {
	case "onlyProxy":
		return []*http.Client{proxyClient}, nil
	case "preferProxy":
		return []*http.Client{proxyClient, direct}, nil
	case "preferDirect":
		return []*http.Client{direct, proxyClient}, nil
	default:
		return nil, fmt.Errorf("invalid subscription download strategy %q", strategy)
	}
}

// filterServersByExtra applies the per-subscription include/exclude regexes
// and the "removed node" memory to a parsed node list.
func filterServersByExtra(infos []serverObj.ServerObj, extra configure.SubscriptionExtra) []serverObj.ServerObj {
	removed := make(map[string]bool, len(extra.RemovedTags))
	for _, t := range extra.RemovedTags {
		removed[t] = true
	}
	var includeRe, excludeRe *regexp.Regexp
	var err error
	if extra.IncludeRegex != "" {
		if includeRe, err = regexp.Compile(extra.IncludeRegex); err != nil {
			log.Warn("invalid include regex %q: %v", extra.IncludeRegex, err)
			includeRe = nil
		}
	}
	if extra.ExcludeRegex != "" {
		if excludeRe, err = regexp.Compile(extra.ExcludeRegex); err != nil {
			log.Warn("invalid exclude regex %q: %v", extra.ExcludeRegex, err)
			excludeRe = nil
		}
	}
	out := make([]serverObj.ServerObj, 0, len(infos))
	for _, info := range infos {
		if info == nil {
			continue
		}
		name := info.GetName()
		if len(extra.IncludeProtocols) > 0 {
			found := false
			for _, protocol := range extra.IncludeProtocols {
				if protocol == info.GetProtocol() {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		target := name
		if extra.FilterField == "host" {
			target = info.GetHostname()
		}
		if removed[name] {
			continue
		}
		if includeRe != nil && !includeRe.MatchString(target) {
			continue
		}
		if excludeRe != nil && excludeRe.MatchString(target) {
			continue
		}
		out = append(out, info)
	}
	return out
}

// applyServerFlags marks a server raw with its per-node flags (disabled,
// favorite) from the subscription extra.
func applyServerFlags(sr *configure.ServerRaw, extra configure.SubscriptionExtra) {
	sr.Disabled, sr.Fav = false, false
	if sr.ServerObj == nil {
		return
	}
	name := sr.ServerObj.GetName()
	for _, t := range extra.DisabledTags {
		if t == name {
			sr.Disabled = true
			break
		}
	}
	for _, t := range extra.FavTags {
		if t == name {
			sr.Fav = true
			break
		}
	}
}

func ResolveByLines(raw string) (infos []serverObj.ServerObj, status string, err error) {
	p, err := parseProfile(raw)
	return p.nodes, p.status, err
}

func getDataUsageStatus(bytesUsed, bytesRemaining uint64) (status string) {
	if bytesUsed != 0 {
		status = fmt.Sprintf("Used: %.2f GiB", float64(bytesUsed)/1024/1024/1024)
		if bytesRemaining != 0 {
			status += fmt.Sprintf(" | Remaining: %.2f GiB", float64(bytesRemaining)/1024/1024/1024)
		}
	}
	return
}

func planSubscription(index int, subscriptions []configure.SubscriptionRaw, result subscriptionFetchResult, opt refreshOptions, plan *subscriptionPlan) (err error) {
	oldRaw := subscriptions[index]
	extra := oldRaw.Extra
	subscriptionInfos := result.infos
	status := result.status
	nextExtra := oldRaw.Extra
	nextExtra.ProviderNodeDNS = result.nodeDNS
	dnsChanged := !slices.Equal(oldRaw.Extra.EffectiveNodeDNS(), nextExtra.EffectiveNodeDNS())
	infoServerRaws := make([]configure.ServerRaw, len(subscriptionInfos))
	groups, err := configure.ReadOutbounds()
	if err != nil {
		return err
	}
	proxy, err := configure.ReadOutboundSetting(configure.DefaultOutboundName)
	if err != nil {
		return err
	}
	previous := make(map[string]*configure.Whiches, len(groups))
	autoSelect := opt.scheduled && opt.allowSelection() && oldRaw.AutoSelect && proxy.MemberRule == nil
	var connections []*configure.Which
	for _, group := range groups {
		previous[group], err = configure.ReadConnectedServersByOutbound(group)
		if err != nil {
			return err
		}
		for _, w := range previous[group].Get() {
			fromSource := w.TYPE == configure.SubscriptionServerType && w.Sub == index
			if fromSource && (w.ID <= 0 || w.ID > len(oldRaw.Servers) || oldRaw.Servers[w.ID-1].ServerObj == nil) {
				return fmt.Errorf("invalid saved member in %s", group)
			}
			if autoSelect && group == "proxy" && fromSource {
				// These positions are replaced from the freshly downloaded source.
				continue
			}
			copy := *w
			connections = append(connections, &copy)
		}
	}
	for i, info := range subscriptionInfos {
		raw := configure.ServerRaw{ServerObj: info}
		applyServerFlags(&raw, extra)
		if plugin, ok := info.(*serverObj.Plugin); ok && autoSelect && enabledNode(&raw, &extra) {
			// A concurrent edit can enable selection after the download.
			// Never launch an unchecked helper under membershipMu.
			if _, checked := result.pluginChecks[plugin]; !checked {
				return errSourceChanged
			}
		}
		infoServerRaws[i] = raw
	}
	settings, err := readSetting()
	if err != nil {
		return err
	}
	plan.connections = new(subscriptionConnections)
	if plan.delta, err = plan.connections.reconcile(&oldRaw, infoServerRaws, nextExtra, settings); err != nil {
		return err
	}
	ruleMembers, err := refreshRuleMembers(index, subscriptions, infoServerRaws, previous)
	if err != nil {
		return err
	}
	// Resolve each static membership once, even if several groups share it.
	static := make(map[int]int)
	for _, w := range connections {
		_, managed := ruleMembers[w.Outbound]
		if !managed && w.TYPE == configure.SubscriptionServerType && w.Sub == index {
			static[w.ID-1] = 0
		}
	}
	if err = plan.connections.matchStatic(oldRaw.Servers, infoServerRaws, static); err != nil {
		return err
	}
	// Nonempty rules replace the entire group. With no matches, preserve the
	// original node (including its old label) unless it was explicitly disabled.
	standalone := standaloneMembers{}
	var byLink map[string]int
	for group, matches := range ruleMembers {
		if len(matches) != 0 {
			continue
		}
		if err := validateRetainedMembers(group, previous[group].Get(), subscriptions, standalone); err != nil {
			return err
		}
		if byLink == nil {
			byLink = make(map[string]int, len(infoServerRaws))
			for i, n := range infoServerRaws {
				byLink[n.ServerObj.ExportToURL()] = i + 1
			}
		}
	}
	kept := make(map[int]int)
	cssAfter := make([]*configure.Which, 0, len(connections))
	for _, w := range connections {
		nodes, managed := ruleMembers[w.Outbound]
		if managed && (len(nodes) > 0 || !enabledMember(w, subscriptions, standalone)) {
			continue
		}
		if w.TYPE == configure.SubscriptionServerType && w.Sub == index {
			old := w.ID - 1
			n := oldRaw.Servers[old]
			id := static[old]
			if managed {
				id = byLink[n.ServerObj.ExportToURL()]
				if id > 0 && !enabledNode(&infoServerRaws[id-1], &extra) {
					continue
				}
			} else if id == 0 && opt.disconnect {
				continue
			}
			if id == 0 {
				id = kept[old]
			}
			if id == 0 {
				n.Retained = true
				if dnsChanged {
					n.Latency, n.LatencyMeta = "", nil
				}
				infoServerRaws = append(infoServerRaws, n)
				id = len(infoServerRaws)
				kept[old] = id
			}
			w.ID = id
		}
		cssAfter = append(cssAfter, w)
	}
	var connectedServerChanged bool
	grouped := map[string]*configure.Whiches{}
	for _, group := range groups {
		grouped[group] = configure.NewWhiches(nil)
	}
	seen := make(map[string]map[memberPosition]bool)
	for _, w := range cssAfter {
		if seen[w.Outbound] == nil {
			seen[w.Outbound] = make(map[memberPosition]bool)
		}
		pos := memberPosition{w.TYPE, w.Sub, w.ID}
		if seen[w.Outbound][pos] {
			continue
		}
		seen[w.Outbound][pos] = true
		grouped[w.Outbound].Add(*w)
	}
	for group, nodes := range ruleMembers {
		if len(nodes) > 0 {
			grouped[group] = configure.NewWhiches(nodes)
		}
	}
	startIfStopped := false
	if autoSelect {
		validate := v2ray.NewOutboundValidator(opt.ctx, settings)
		grouped["proxy"], startIfStopped = selectSubscriptionNodes(index, previous["proxy"], infoServerRaws[:len(subscriptionInfos)], extra, func(obj serverObj.ServerObj) error {
			if plugin, ok := obj.(*serverObj.Plugin); ok {
				return result.pluginChecks[plugin]
			}
			return validate(obj)
		})
	}
	nextStates := map[string]any{}
	oldStates := map[string]any{}
	for group, members := range grouped {
		prev := previous[group]
		if !sameMembers(members.Get(), prev.Get()) {
			oldStates[memberKey(group)] = prev
			nextStates[memberKey(group)] = members
			connectedServerChanged = true
		}
		// A provider can replace a node at the very same list position.
		// Share URLs are a matching hint only. Some do not encode every
		// transport option used by the core.
		if memberEndpointsChanged(members.Get(), index, oldRaw.Servers, infoServerRaws) {
			connectedServerChanged = true
		}
	}
	subscriptions[index].Servers = infoServerRaws
	subscriptions[index].Status = string(touch.NewUpdateStatus())
	subscriptions[index].Info = status
	subscriptions[index].Extra.LastUpdateTime = time.Now().Unix()
	subscriptions[index].Extra.Announce = result.announce

	subscriptions[index].Extra.ProviderNodeDNS = result.nodeDNS
	subscriptions[index].Extra.Upload = result.traffic.Upload
	subscriptions[index].Extra.Download = result.traffic.Download
	subscriptions[index].Extra.Total = result.traffic.Total
	if !result.traffic.Expire.IsZero() {
		subscriptions[index].Extra.Expire = result.traffic.Expire.Unix()
	} else {
		subscriptions[index].Extra.Expire = 0
	}
	// All rows appended after the provider list are local copies. An older
	// name may still be needed by a group even when the provider offers
	// the identical connection under a new name (Removed == 0).
	plan.delta.Retained = len(infoServerRaws) - len(subscriptionInfos)
	plan.index, plan.old, plan.next = index, &oldRaw, &subscriptions[index]
	plan.subscriptions = subscriptions
	plan.oldStates, plan.nextStates = oldStates, nextStates
	plan.changed, plan.dnsChanged = connectedServerChanged, dnsChanged
	plan.start = startIfStopped && opt.allowStart()
	plan.autoSelect = autoSelect
	plan.refreshed = true
	return nil
}

func memberEndpointsChanged(members []*configure.Which, index int, before, after []configure.ServerRaw) bool {
	for _, w := range members {
		if w.TYPE != configure.SubscriptionServerType || w.Sub != index {
			continue
		}
		pos := w.ID - 1
		if pos < 0 || pos >= len(before) || pos >= len(after) || before[pos].ServerObj == nil || after[pos].ServerObj == nil ||
			!reflect.DeepEqual(before[pos].ServerObj, after[pos].ServerObj) {
			return true
		}
	}
	return false
}

func ModifySubscriptionRemark(subscription touch.Subscription) error {
	return ModifySubscriptionContext(context.Background(), subscription)
}

func ModifySubscriptionContext(ctx context.Context, subscription touch.Subscription) error {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	return publishSubscriptionLocked(ctx, func(p *subscriptionPlan) error {
		p.editsRemarks = true
		return planSubscriptionRemark(subscription, p)
	}, &refreshOutcome{})
}

func planSubscriptionRemark(subscription touch.Subscription, p *subscriptionPlan) error {
	if err := checkNodesRevision(subscription.CheckRevision); err != nil {
		return err
	}
	if err := subscription.Extra.Validate(); err != nil {
		return err
	}
	addr := strings.TrimSpace(subscription.Address)
	u, err := url.Parse(addr)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("subscription address must be a valid HTTP or HTTPS URL")
	}
	index := subscription.ID - 1
	previous := configure.GetSubscription(index)
	if previous == nil {
		return fmt.Errorf("failed to find the corresponding subscription")
	}
	if subscription.SourceID != 0 && subscription.SourceID != previous.DatabaseID {
		return ErrPreviewChanged
	}
	updated := *previous

	// Provider and telemetry data come from subscription downloads, never from the editor.
	subscription.Extra.Announce = previous.Extra.Announce
	if addr != previous.Address {
		subscription.Extra.Announce = ""
	}
	subscription.Extra.ProviderNodeDNS = previous.Extra.ProviderNodeDNS
	subscription.Extra.LastUpdateTime = previous.Extra.LastUpdateTime
	subscription.Extra.Upload = previous.Extra.Upload
	subscription.Extra.Download = previous.Extra.Download
	subscription.Extra.Total = previous.Extra.Total
	subscription.Extra.Expire = previous.Extra.Expire
	// The overview omits AGE identities. An ordinary metadata edit must keep
	// the saved credential; an explicit empty value clears it.
	subscription.Extra.AgePassword = previous.Extra.AgePassword
	if subscription.AgePassword != nil {
		subscription.Extra.AgePassword = *subscription.AgePassword
	}
	reload := !slices.Equal(previous.Extra.EffectiveNodeDNS(), subscription.Extra.EffectiveNodeDNS())
	updated.Extra = subscription.Extra
	updated.Remarks = subscription.Remarks
	updated.Address = addr
	updated.AutoSelect = subscription.AutoSelect
	updated.DecryptPassword = subscription.DecryptPassword

	membershipChanged := !slices.Equal(previous.Extra.DisabledTags, updated.Extra.DisabledTags) ||
		!slices.Equal(previous.Extra.RemovedTags, updated.Extra.RemovedTags)
	// Preserve identity even when two different nodes share a display name.
	newIDs := make([]int, len(previous.Servers)+1)
	updated.Servers = make([]configure.ServerRaw, 0, len(previous.Servers))
	for i, node := range previous.Servers {
		if node.ServerObj != nil && slices.Contains(updated.Extra.RemovedTags, node.ServerObj.GetName()) {
			membershipChanged = true
			continue
		}
		if reload || addr != previous.Address {
			node.Latency, node.LatencyMeta = "", nil
		}
		// The next refresh sees the edited DNS in both snapshots. Remember
		// the invalidation until that refresh or a new measurement commits.
		if reload && !node.Retained {
			node.DNSChanged = true
		}
		wasDisabled := node.Disabled
		applyServerFlags(&node, updated.Extra)
		if wasDisabled != node.Disabled {
			membershipChanged = true
		}
		updated.Servers = append(updated.Servers, node)
		newIDs[i+1] = len(updated.Servers)
	}
	// Earlier versions could leave a disabled node selected. Repeating a
	// PATCH with the same flags should repair only groups still using it.
	if !membershipChanged && len(updated.Extra.DisabledTags) > 0 {
		groups, err := configure.ReadOutbounds()
		if err != nil {
			return err
		}
		for _, group := range groups {
			setting, err := configure.ReadOutboundSetting(group)
			if err != nil {
				return err
			}
			if setting.MemberRule == nil {
				continue
			}
			members, err := configure.ReadConnectedServersByOutbound(group)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(members.Get(), func(w *configure.Which) bool {
				return w.TYPE == configure.SubscriptionServerType && w.Sub == index && w.ID > 0 &&
					w.ID <= len(updated.Servers) && updated.Servers[w.ID-1].Disabled
			}) {
				membershipChanged = true
				break
			}
		}
	}
	if !membershipChanged {
		p.index, p.old, p.next = index, previous, &updated
		p.dnsChanged = reload
		return nil
	}
	return planSubscriptionEdit(index, previous, updated, newIDs, reload, p)
}

// Recompute automatic groups for edits to either flags or node details.
// The caller holds membershipMu. Provider rows and members share one commit.
func planSubscriptionEdit(index int, previous *configure.SubscriptionRaw, updated configure.SubscriptionRaw, newIDs []int, dnsChanged bool, p *subscriptionPlan) error {
	var reload bool
	var subs []configure.SubscriptionRaw
	standalone := standaloneMembers{}
	oldStates, nextStates := map[string]any{}, map[string]any{}
	groups, err := configure.ReadOutbounds()
	if err != nil {
		return err
	}
	for _, group := range groups {
		old, err := configure.ReadConnectedServersByOutbound(group)
		if err != nil {
			return err
		}
		setting, err := configure.ReadOutboundSetting(group)
		if err != nil {
			return err
		}
		rule := setting.MemberRule
		remapped := make([]*configure.Which, 0, old.Len())
		for _, w := range old.Get() {
			if w.TYPE != configure.SubscriptionServerType || w.Sub != index {
				remapped = append(remapped, w)
				continue
			}
			if w.ID < 1 || w.ID >= len(newIDs) {
				return fmt.Errorf("invalid saved member in %s", group)
			}
			if newIDs[w.ID] == 0 {
				continue
			}
			member := *w
			member.ID = newIDs[w.ID]
			remapped = append(remapped, &member)
		}
		if affectedRule(rule, updated.DatabaseID, index, old.Get()) {
			if subs == nil {
				var err error
				subs, err = configure.ReadSubscriptions()
				if err != nil {
					return err
				}
				if index >= len(subs) || subs[index].DatabaseID != updated.DatabaseID {
					return fmt.Errorf("subscription changed during edit")
				}
				subs[index] = updated
			}
			matches, err := matchOutboundMembers(group, *rule, subs)
			if err != nil {
				return err
			}
			if len(matches) == 0 {
				if err := validateRetainedMembers(group, remapped, subs, standalone); err != nil {
					return err
				}
			}
			remapped = effectiveMembers(matches, remapped, subs, standalone)
		}
		if !sameMembers(old.Get(), remapped) {
			oldStates[memberKey(group)] = old
			nextStates[memberKey(group)] = configure.NewWhiches(remapped)
			reload = true
		} else if memberEndpointsChanged(remapped, index, previous.Servers, updated.Servers) {
			reload = true
		}
	}
	p.index, p.old, p.next = index, previous, &updated
	p.oldStates, p.nextStates = oldStates, nextStates
	p.subscriptions = subs
	p.changed, p.dnsChanged = reload, dnsChanged
	return nil
}

func subscriptionSelection(index int, previous *configure.Whiches, servers []configure.ServerRaw, extra configure.SubscriptionExtra) (*configure.Whiches, bool) {
	validate := v2ray.NewOutboundValidator(context.Background(), configure.GetSettingNotNil())
	return selectSubscriptionNodes(index, previous, servers, extra, validate)
}

// Replace only this subscription's slice of the group. Keep the position of
// its first member and the ordering of all unrelated members.
func selectSubscriptionNodes(index int, previous *configure.Whiches, servers []configure.ServerRaw, extra configure.SubscriptionExtra, validate func(serverObj.ServerObj) error) (*configure.Whiches, bool) {
	var selected []*configure.Which
	for i, node := range servers {
		if node.Retained || !enabledNode(&node, &extra) {
			continue
		}
		if err := validate(node.ServerObj); err != nil {
			log.Warn("[AutoSelect] skipping unsupported node %d of subscription %d", i+1, index)
			continue
		}
		selected = append(selected, &configure.Which{TYPE: configure.SubscriptionServerType, Sub: index, ID: i + 1, Outbound: "proxy"})
	}
	next := configure.NewWhiches(nil)
	hasSelection := len(selected) > 0
	for _, w := range previous.Get() {
		if w.TYPE == configure.SubscriptionServerType && w.Sub == index {
			next.Touches = append(next.Touches, selected...)
			selected = nil
			continue
		}
		next.Add(*w)
	}
	next.Touches = append(next.Touches, selected...)
	return next, hasSelection
}

// The direct selection entry point operates on stored rows. Like a scheduled
// refresh, it must not hold membershipMu while executing external validators.
func selectStoredNodesLocked(index int, previous *configure.Whiches, sub *configure.SubscriptionRaw, disconnect bool) (*configure.Whiches, bool, error) {
	servers := sub.Servers
	if disconnect {
		servers = nil
	}
	external := slices.ContainsFunc(servers, func(n configure.ServerRaw) bool {
		_, ok := n.ServerObj.(*serverObj.Plugin)
		return ok && !n.Retained && enabledNode(&n, &sub.Extra)
	})
	if !external {
		members, start := subscriptionSelection(index, previous, servers, sub.Extra)
		return members, start, nil
	}
	stop, selection := manualStopSeq, proxySelectionSeq
	run, err := beginSubscriptionRun(context.Background())
	if err != nil {
		return nil, false, err
	}
	defer run.finish()
	settings, err := readSetting()
	if err != nil {
		return nil, false, err
	}
	validate := v2ray.NewOutboundValidator(run.ctx, settings)
	var interrupted error
	members, start := func() (*configure.Whiches, bool) {
		membershipMu.Unlock()
		defer membershipMu.Lock()
		return selectSubscriptionNodes(index, previous, servers, sub.Extra, func(node serverObj.ServerObj) error {
			if interrupted != nil {
				return interrupted
			}
			err := validate(node)
			if serverObj.PluginInterrupted(err) {
				interrupted = err
			}
			return err
		})
	}()
	if interrupted != nil {
		return nil, false, interrupted
	}
	current, err := readSetting()
	if err != nil {
		return nil, false, err
	}
	if stop != manualStopSeq || selection != proxySelectionSeq || !reflect.DeepEqual(settings, current) ||
		configure.GetOutboundSetting("proxy").MemberRule != nil || !reflect.DeepEqual(sub, configure.GetSubscription(index)) ||
		!sameMembers(previous.Get(), configure.GetConnectedServersByOutbound("proxy").Get()) {
		return nil, false, errSourceChanged
	}
	return members, start, run.ctx.Err()
}

func SelectServersFromSubscription(index int, shouldDisconnect bool) error {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	if configure.GetOutboundSetting("proxy").MemberRule != nil {
		return nil
	}
	sub := configure.GetSubscription(index)
	if sub == nil {
		return fmt.Errorf("subscription %d not found", index)
	}
	previous := configure.GetConnectedServersByOutbound("proxy")
	members, start, err := selectStoredNodesLocked(index, previous, sub, shouldDisconnect)
	if err != nil {
		return err
	}
	wasRunning := v2ray.ProcessManager.Process() != nil
	if !sameMembers(previous.Get(), members.Get()) {
		key := memberKey("proxy")
		if err := applyOutboundState(map[string]any{key: members}, map[string]any{key: previous}); err != nil {
			return err
		}
	}
	if start && !wasRunning {
		if err := v2ray.UpdateV2RayConfig(); err != nil {
			return errors.Join(err, restoreOutboundConnections("proxy", previous))
		}
	}
	return nil
}

func AutoSelectServersFromSubscriptions(shouldDisconnect bool) error {
	for i, sub := range configure.GetSubscriptions() {
		if sub.AutoSelect {
			if err := SelectServersFromSubscription(i, shouldDisconnect); err != nil {
				return err
			}
		}
	}
	return nil
}

// PreviewSubscriptionFilter never downloads a profile or alters stored nodes.
func PreviewSubscriptionFilter(id int, extra configure.SubscriptionExtra) (int, int, error) {
	if err := extra.Validate(); err != nil {
		return 0, 0, err
	}
	if id < 1 || id > configure.GetLenSubscriptions() {
		return 0, 0, fmt.Errorf("subscription not found")
	}
	raw := configure.GetSubscription(id - 1)
	if raw == nil {
		return 0, 0, fmt.Errorf("subscription not found")
	}
	var nodes []serverObj.ServerObj
	for _, node := range raw.Servers {
		if node.ServerObj != nil {
			nodes = append(nodes, node.ServerObj)
		}
	}
	return len(nodes), len(filterServersByExtra(nodes, extra)), nil
}
