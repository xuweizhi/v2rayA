package configure

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"time"

	jsoniter "github.com/json-iterator/go"
	"github.com/tidwall/gjson"
	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

// isJSONFieldExists 检查原始 JSON 中是否存在指定字段。
// 用于在迁移场景中判断字段是否由旧配置显式设置。
func isJSONFieldExists(raw []byte, field string) bool {
	return gjson.GetBytes(raw, field).Exists()
}

type Configure struct {
	Servers             []*ServerRaw        `json:"servers"`
	Subscriptions       []*SubscriptionRaw  `json:"subscriptions"`
	ConnectedServers    []*Which            `json:"connectedServers"`
	Setting             *Setting            `json:"setting"`
	Accounts            map[string]string   `json:"accounts"`
	Ports               Ports               `json:"ports"`
	DnsRules            []DnsRule           `json:"dnsRules"`
	RoutingA            *string             `json:"routingA"`
	DomainsExcluded     *string             `json:"domainsExcluded"`
	TproxyWhiteIpGroups TproxyWhiteIpGroups `json:"tproxyWhiteIpGroups"`
}

func New() *Configure {
	return &Configure{
		Servers:          make([]*ServerRaw, 0),
		Subscriptions:    make([]*SubscriptionRaw, 0),
		ConnectedServers: make([]*Which, 0),
		Setting:          NewSetting(),
		Accounts:         map[string]string{},
		Ports: Ports{
			Socks5:        20170,
			Socks5WithPac: 0,
			Http:          20171,
			HttpWithPac:   20172,
			Vmess:         0,
		},
		RoutingA:        nil,
		DomainsExcluded: nil,
	}
}
func decode(b []byte) (result []byte) {
	arr := bytes.Split(b, []byte(`\u00`))
	b2 := make([]byte, 0)
	result = arr[0]
	for i := 1; i <= len(arr); i++ {
		if i < len(arr) {
			b2 = append(b2, arr[i][0], arr[i][1])
		}
		if i == len(arr) || len(arr[i]) > 2 {
			dst := make([]byte, hex.DecodedLen(len(b2)))
			_, _ = hex.Decode(dst, b2)
			b2 = b2[:0]
			result = append(result, dst...)
			if i < len(arr) {
				result = append(result, arr[i][2:]...)
			}
		}
	}
	return
}

func SetConfigure(cfg *Configure) error {
	if err := db.BucketClear("system"); err != nil {
		return err
	}
	if err := db.BucketClear("touch"); err != nil {
		return err
	}
	if err := db.BucketClear("accounts"); err != nil {
		return err
	}
	for username, password := range cfg.Accounts {
		if err := SetAccount(username, password); err != nil {
			return err
		}
	}
	if err := AppendServers(cfg.Servers); err != nil {
		return err
	}
	if err := AppendSubscriptions(cfg.Subscriptions); err != nil {
		return err
	}
	if err := SetRoutingA(cfg.RoutingA); err != nil {
		return err
	}
	if cfg.DnsRules != nil {
		if err := SetDnsRules(cfg.DnsRules); err != nil {
			return err
		}
	}
	if err := OverwriteConnects(NewWhiches(cfg.ConnectedServers)); err != nil {
		return err
	}
	if err := SetSetting(cfg.Setting); err != nil {
		return err
	}
	if err := SetPorts(&cfg.Ports); err != nil {
		return err
	}
	return nil
}

func RemoveSubscriptions(indexes []int) (err error) {
	return db.ListRemove("touch", "subscriptions", indexes)
}

func RemoveServers(indexes []int) (err error) {
	return db.ListRemove("touch", "servers", indexes)
}
func SetServer(index int, server *ServerRaw) (err error) {
	if server != nil && server.UnavailableHash != "" {
		return fmt.Errorf("cannot save an unavailable server")
	}
	return db.ListSet("touch", "servers", index, server)
}
func SetSubscription(index int, subscription *SubscriptionRaw) (err error) {
	if subscription != nil {
		for _, node := range subscription.Servers {
			if node.UnavailableHash != "" {
				return fmt.Errorf("cannot save a subscription containing unavailable servers")
			}
		}
	}
	return db.ListSet("touch", "subscriptions", index, subscription)
}
func SetSetting(setting *Setting) (err error) {
	return db.Set("system", "setting", setting)
}
func SetPorts(ports *Ports) (err error) {
	return db.Set("system", "ports", ports)
}
func SetRoutingA(routingA *string) (err error) {
	return db.Set("system", "routingA", routingA)
}

func AppendServers(server []*ServerRaw) (err error) {
	return db.ListAppend("touch", "servers", server)
}
func AppendSubscriptions(subscription []*SubscriptionRaw) (err error) {
	return db.ListAppend("touch", "subscriptions", subscription)
}

func IsConfigureNotExists() bool {
	l, err := db.GetBucketLen("system")
	return err != nil || l == 0
}

// ReadServers keeps the database position of every row. A plugin may disappear
// between runs. Compacting the list here would redirect edits and saved groups.
func ReadServers() ([]ServerRaw, error) {
	rows, err := db.ListGetAll("touch", "servers")
	if err != nil {
		return nil, err
	}
	result := make([]ServerRaw, len(rows))
	for i, row := range rows {
		node, err := Bytes2ServerRaw(row)
		if err != nil {
			log.Warn("GetServers: unavailable row %d: %v", i+1, err)
			result[i] = unavailableServer(row)
			continue
		}
		result[i] = *node
	}
	return result, nil
}

func GetServers() []ServerRaw {
	rows, err := ReadServers()
	if err != nil {
		log.Warn("GetServers: %v", err)
	}
	return rows
}

// ReadSubscriptions refuses partial lists. Group members address nodes by
// position, so skipping a damaged subscription could select a different node.
func ReadSubscriptions() ([]SubscriptionRaw, error) {
	return readSubscriptions(false)
}

func GetSubscriptions() []SubscriptionRaw {
	subs, err := readSubscriptions(true)
	if err != nil {
		log.Warn("GetSubscriptions: %v", err)
	}
	return subs
}

func unavailableServer(row []byte) ServerRaw {
	return ServerRaw{Disabled: true, UnavailableHash: fmt.Sprintf("%x", sha256.Sum256(row))}
}

// A single unsupported plugin should not hide other servers or renumber
// subscriptions. This fallback is for read-only snapshots only. A writer
// replacing an entire subscription must still decode every original row.
func displaySubscription(row []byte) (SubscriptionRaw, error) {
	var sub SubscriptionRaw
	var data = struct {
		*SubscriptionRaw
		Nodes []json.RawMessage `json:"servers"`
	}{SubscriptionRaw: &sub}
	if err := json.Unmarshal(row, &data); err != nil {
		return sub, err
	}
	sub.Servers = make([]ServerRaw, len(data.Nodes))
	for i, b := range data.Nodes {
		node, err := Bytes2ServerRaw(b)
		if err != nil {
			sub.Servers[i] = unavailableServer(b)
		} else {
			sub.Servers[i] = *node
		}
	}
	return sub, nil
}

func readSubscriptions(allowUnavailable bool) ([]SubscriptionRaw, error) {
	subs := make([]SubscriptionRaw, 0)
	rows, err := db.ListGetAll("touch", "subscriptions")
	if err != nil {
		return subs, err
	}
	for index, row := range rows {
		sub, err := Bytes2SubscriptionRaw(row)
		if err != nil {
			if !allowUnavailable {
				return nil, fmt.Errorf("cannot read subscription %d: %w", index+1, err)
			}
			log.Warn("GetSubscriptions: unavailable row %d: %v", index+1, err)
			display, err := displaySubscription(row)
			if err != nil {
				return nil, fmt.Errorf("cannot read subscription %d: %w", index+1, err)
			}
			subs = append(subs, display)
			continue
		}
		subs = append(subs, *sub)
	}
	return subs, nil
}
func GetSubscription(index int) *SubscriptionRaw {
	b, err := db.ListGet("touch", "subscriptions", index)
	if err != nil {
		return nil
	}
	s, err := Bytes2SubscriptionRaw(b)
	if err != nil {
		log.Warn("%v", err)
		return nil
	}
	return s
}

func GetSettingNotNil() *Setting {
	s, _ := ReadSetting()
	return s
}

// ReadSetting migrates old records like GetSettingNotNil, but lets a writer
// distinguish a missing record from a failed read.
func ReadSetting() (*Setting, error) {
	r := new(Setting)
	b, e := db.GetRaw("system", "setting")
	if e == nil {
		if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
			e = fmt.Errorf("invalid stored settings")
		} else {
			e = jsoniter.Unmarshal(b, r)
		}
	}
	_ = common.FillEmpty(r, NewSetting())
	// Restore TproxyExcludedInterfaces from DB if user explicitly cleared it
	// FillEmpty replaces empty strings with defaults, but we need to preserve
	// user's intent to clear this field
	if e == nil && b != nil && isJSONFieldExists(b, "tproxyExcludedInterfaces") {
		var raw Setting
		if err := jsoniter.Unmarshal(b, &raw); err == nil {
			// If user explicitly saved an empty string, keep it empty
			r.TproxyExcludedInterfaces = raw.TproxyExcludedInterfaces
		}
	}
	if r.TransparentType == "" {
		r.TransparentType = TransparentRedirect
	}
	// 执行新 DNS 模块配置迁移（处理旧配置升级场景）
	MigrateSetting(r)
	// 处理 DNS 缓存布尔字段默认值：common.FillEmpty 跳过布尔字段，
	// 因此如果旧配置中缺少这些字段，它们会保持 false。
	if e == nil && b != nil {
		hasDNSListenAddr := isJSONFieldExists(b, "dnsListenAddr")
		hasDNSCacheEnabled := isJSONFieldExists(b, "dnsCacheEnabled")
		hasDNSPrefetch := isJSONFieldExists(b, "dnsPrefetch")
		hasDNSNegativeCache := isJSONFieldExists(b, "dnsNegativeCache")

		if !hasDNSListenAddr && !hasDNSCacheEnabled && !hasDNSPrefetch && !hasDNSNegativeCache {
			r.DnsCacheEnabled = true
			r.DnsPrefetch = true
			r.DnsNegativeCache = true
		}
	} else if e != nil || b == nil {
		r.DnsCacheEnabled = true
		r.DnsPrefetch = true
		r.DnsNegativeCache = true
	}
	if e == db.ErrKeyNotFound {
		e = nil
	}
	return r, e
}
func GetPortsNotNil() *Ports {
	ports, err := readPorts()
	if err != nil {
		// Corrupt data should not re-enable a deliberately disabled listener.
		log.Warn("GetPorts: invalid stored ports")
		return &Ports{}
	}
	return ports
}
func readPorts() (*Ports, error) {
	var ports *Ports
	err := db.Get("system", "ports", &ports)
	if err == db.ErrKeyNotFound {
		defaults := New().Ports
		return &defaults, nil
	}
	if err == nil && ports == nil {
		err = fmt.Errorf("invalid stored ports")
	}
	return ports, err
}

// CorePreferences contains stored template inputs other than the selected
// nodes and their groups. A corrupt row must not silently substitute defaults
// in a candidate that can replace a running core.
type CorePreferences struct {
	Setting   *Setting
	Ports     *Ports
	Inbounds  []CustomInbound
	DNS       []DnsRule
	Excluded  string
	RoutingA  string
	Whitelist TproxyWhiteIpGroups
}

func ReadCorePreferences() (p CorePreferences, err error) {
	p.Setting, err = ReadSetting()
	if err != nil {
		return p, err
	}
	p.Ports, err = readPorts()
	if err != nil {
		return p, err
	}
	for _, row := range []struct {
		key string
		dst any
	}{
		{"customInbounds", &p.Inbounds}, {"dnsRules", &p.DNS}, {"domainsExcluded", &p.Excluded},
		{"routingA", &p.RoutingA}, {"tproxyWhiteIpGroups", &p.Whitelist},
	} {
		if err := db.Get("system", row.key, row.dst); err != nil && err != db.ErrKeyNotFound {
			return p, fmt.Errorf("cannot read %s", row.key)
		}
	}
	if len(p.DNS) == 0 {
		p.DNS = append([]DnsRule(nil), DefaultDnsRules...)
	}
	if p.RoutingA == "" {
		p.RoutingA = RoutingATemplate
	}
	return p, nil
}

func GetCustomPacNotNil() *CustomPac {
	r := new(CustomPac)
	_ = db.Get("system", "customPac", r)
	if r.DefaultProxyMode == "" {
		r = &CustomPac{
			DefaultProxyMode: DefaultProxyMode,
			RoutingRules:     []RoutingRule{},
		}
	}
	return r
}
func GetRoutingA() (r string) {
	_ = db.Get("system", "routingA", &r)
	if r == "" {
		return RoutingATemplate
	}
	return
}
func SetDomainsExcluded(domains string) (err error) {
	return db.Set("system", "domainsExcluded", domains)
}

// ParseWhitelistNetwork accepts a single address or network. Existing backups
// may contain either representation.
func ParseWhitelistNetwork(value string) (netip.Prefix, error) {
	value = strings.TrimSpace(value)
	if prefix, err := netip.ParsePrefix(value); err == nil {
		return prefix.Masked(), nil
	}
	ip, err := netip.ParseAddr(value)
	if err != nil || ip.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("invalid whitelist address or CIDR %q", value)
	}
	return netip.PrefixFrom(ip, ip.BitLen()), nil
}

func SetTproxyWhiteIpGroups(countryCodes []string, customIps []string) (err error) {
	for _, entry := range customIps {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		if _, err := ParseWhitelistNetwork(entry); err != nil {
			return err
		}
	}
	return db.Set("system", "tproxyWhiteIpGroups", TproxyWhiteIpGroups{
		CountryCodes: countryCodes,
		CustomIps:    customIps,
	})
}
func GetDomainsExcluded() (r string) {
	db.Get("system", "domainsExcluded", &r)
	return r
}
func GetTproxyWhiteIpGroups() (r TproxyWhiteIpGroups) {
	db.Get("system", "tproxyWhiteIpGroups", &r)
	return r
}
func GetConnectedServers() (wts *Whiches) {
	outbounds := GetOutbounds()
	for _, outbound := range outbounds {
		w := GetConnectedServersByOutbound(outbound)
		if w != nil {
			if wts == nil {
				wts = new(Whiches)
			}
			wts.Extend(*w)
		}
	}
	if wts != nil && wts.Len() == 0 {
		wts = nil
	}
	return wts
}
func GetConnectedServersByOutbound(outbound string) *Whiches {
	r, _ := ReadConnectedServersByOutbound(outbound)
	return r
}

// ReadConnectedServersByOutbound distinguishes an empty group from a failed
// read. A failed read must never be published as a request to revoke routes.
func ReadConnectedServersByOutbound(outbound string) (*Whiches, error) {
	r := new(Whiches)
	if outbound == "" {
		outbound = "proxy"
	}
	bucket := fmt.Sprintf("outbound.%v", outbound)
	if err := db.Get(bucket, "connectedServers", r); err != nil {
		if err == db.ErrKeyNotFound {
			return nil, nil
		}
		return nil, err
	}
	// Older selections can omit the group in each touch. The bucket is authoritative.
	for _, member := range r.Get() {
		if member == nil {
			return nil, fmt.Errorf("invalid saved member in %s", outbound)
		}
		member.Outbound = outbound
	}
	return r, nil
}

func GetLenSubscriptions() int {
	l, err := db.ListLen("touch", "subscriptions")
	if err != nil {
		panic(err)
	}
	return l
}
func GetLenSubscriptionServers(index int) int {
	b, err := db.ListGet("touch", "subscriptions", index)
	if err != nil {
		log.Error("GetLenSubscriptionServers: %v", err)
		return 0
	}
	return len(gjson.GetBytes(b, "servers").Array())
}
func GetLenServers() int {
	l, err := db.ListLen("touch", "servers")
	if err != nil {
		panic(err)
	}
	return l
}
func ClearConnects(outbound string) error {
	if outbound == "" {
		outbound = "proxy"
	}
	return db.Set(fmt.Sprintf("outbound.%v", outbound), "connectedServers", nil)
}
func AddConnect(wt Which) (err error) {
	if wt.Outbound == "" {
		wt.Outbound = "proxy"
	}
	bucket := fmt.Sprintf("outbound.%v", wt.Outbound)
	var wcs Whiches
	_ = db.Get(bucket, "connectedServers", &wcs)
	// Normalize Outbound field of existing entries for consistent comparison
	for _, v := range wcs.Get() {
		if v.Outbound == "" {
			v.Outbound = "proxy"
		}
		if v.EqualTo(wt) {
			return nil
		}
	}
	wcs.Add(wt)
	return db.Set(bucket, "connectedServers", wcs)
}

// OverwriteConnects will replace each outbounds contained in given ws with whiches in the ws
func OverwriteConnects(ws *Whiches) (err error) {
	outWs := make(map[string][]*Which)
	for _, w := range ws.Get() {
		outWs[w.Outbound] = append(outWs[w.Outbound], w)
	}
	for out, ws := range outWs {
		whiches := new(Whiches)
		whiches.Touches = ws
		bucket := fmt.Sprintf("outbound.%v", out)
		if err := db.Set(bucket, "connectedServers", whiches); err != nil {
			return err
		}
	}
	return nil
}

func RemoveConnect(wt Which) (err error) {
	if wt.Outbound == "" {
		wt.Outbound = "proxy"
	}
	bucket := fmt.Sprintf("outbound.%v", wt.Outbound)
	var wcs Whiches
	_ = db.Get(bucket, "connectedServers", &wcs)
	// Normalize Outbound field of existing entries for consistent comparison
	for _, v := range wcs.Touches {
		if v.Outbound == "" {
			v.Outbound = "proxy"
		}
	}
	for i, v := range wcs.Touches {
		if v.EqualTo(wt) {
			wcs.Touches = append(wcs.Touches[:i], wcs.Touches[i+1:]...)
			return db.Set(bucket, "connectedServers", wcs)
		}
	}
	return fmt.Errorf("given server cannot be found in database")
}

// An empty preference preserves the first connected group for older installations.
func GetPreferredOutbound() string {
	name, _ := ReadPreferredOutbound()
	return name
}

func ReadPreferredOutbound() (string, error) {
	var name string
	err := db.Get("system", "activeOutbound", &name)
	if err == db.ErrKeyNotFound {
		err = nil
	}
	return name, err
}

func GetActiveOutbound() string {
	return activeOutboundFor(GetPreferredOutbound(), GetOutbounds(), GetConnectedServersByOutbound, GetOutboundSetting(DefaultOutboundName).MemberRule != nil)
}

// Empty preferred and automatic groups must keep their blocking behavior.
func activeOutboundFor(preferred string, groups []string, members func(string) *Whiches, automaticDefault bool) string {
	if preferred != "" {
		return preferred
	}
	for _, group := range groups {
		if members(group).Len() > 0 || group == DefaultOutboundName && automaticDefault {
			return group
		}
	}
	return DefaultOutboundName
}

// ReadCoreMembers resolves both the live database and an unpublished selection
// in the same group order. A failed read cannot stand in for an empty group.
func ReadCoreMembers(override func(string, *Whiches) *Whiches) (*Whiches, string, error) {
	groups, err := ReadOutbounds()
	if err != nil {
		return nil, "", err
	}
	preferred, err := ReadPreferredOutbound()
	if err != nil {
		return nil, "", err
	}
	proxy, err := ReadOutboundSetting(DefaultOutboundName)
	if err != nil {
		return nil, "", err
	}
	ordered := new(Whiches)
	next := make(map[string]*Whiches, len(groups))
	for _, group := range groups {
		members, err := ReadConnectedServersByOutbound(group)
		if err != nil {
			return nil, "", err
		}
		if override != nil {
			members = override(group, members)
		}
		next[group] = members
		for _, w := range members.Get() {
			if w == nil || w.ID <= 0 {
				return nil, "", fmt.Errorf("invalid member in %s", group)
			}
			member := *w
			member.Outbound = group
			ordered.Add(member)
		}
	}
	active := activeOutboundFor(preferred, groups, func(name string) *Whiches { return next[name] }, proxy.MemberRule != nil)
	return ordered, active, nil
}

func GetOutbounds() []string {
	outbounds, _ := ReadOutbounds()
	return outbounds
}

// Keep the legacy fallback for display callers. A publishing caller must
// distinguish an unreadable group list from a sole default group.
func ReadOutbounds() (outbounds []string, err error) {
	members, err := db.StringSetGetAll("outbounds", "names")
	for _, m := range members {
		if m != "proxy" {
			outbounds = append(outbounds, m)
		}
	}
	sort.Strings(outbounds)
	// "proxy" is always the first outbound.
	outbounds = append([]string{"proxy"}, outbounds...)
	return
}

// InitDefaultOutbound ensures the default "proxy" outbound group exists in the database.
// It should be called during system initialization.
func InitDefaultOutbound() error {
	members, err := db.StringSetGetAll("outbounds", "names")
	if err != nil {
		// bucket doesn't exist yet, create it with the default
		return db.SetAdd("outbounds", "names", DefaultOutboundName)
	}
	for _, m := range members {
		if m == DefaultOutboundName {
			return nil // already exists
		}
	}
	return db.SetAdd("outbounds", "names", DefaultOutboundName)
}

func ValidateOutboundName(outbound string) error {
	outbound = strings.TrimSpace(outbound)
	lower := strings.ToLower(outbound)
	if outbound == "" || strings.HasPrefix(lower, "v2raya-") {
		return fmt.Errorf("invalid or reserved outbound name")
	}
	if lower == "proxy" ||
		lower == "direct" ||
		lower == "block" {
		return fmt.Errorf("cannot add %v as the outbound name", outbound)
	}
	return nil
}

func AddOutbound(outbound string) error {
	return InsertOutboundGroups([]NewOutboundGroup{{Name: strings.TrimSpace(outbound), Setting: DefaultOutboundSetting()}}, "")
}

func SetOutboundSetting(outbound string, setting OutboundSetting) (err error) {
	if err := setting.Normalize(GetOutboundSetting(outbound)); err != nil {
		return err
	}
	if err := ValidateOutboundSetting(outbound, setting); err != nil {
		return err
	}
	return db.Set(fmt.Sprintf("outbound.%v", outbound), "setting", setting)
}

func ValidateOutboundSetting(outbound string, setting OutboundSetting) error {
	settings := map[string]OutboundSetting{}
	for _, name := range GetOutbounds() {
		settings[name] = GetOutboundSetting(name)
	}
	if _, exists := settings[outbound]; !exists {
		return fmt.Errorf("outbound %q does not exist", outbound)
	}
	settings[outbound] = setting
	if err := ValidatePreProxies(settings); err != nil {
		return err
	}
	kind, err := setting.Type.Canonical()
	if err != nil {
		return err
	}
	if kind != LeastPing {
		return nil
	}
	endpoint, err := url.Parse(setting.ProbeURL)
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") {
		return fmt.Errorf("probeURL must be an absolute HTTP or HTTPS URL")
	}
	d, err := time.ParseDuration(setting.ProbeInterval)
	if err != nil {
		return fmt.Errorf("invalid probeInterval")
	}
	if d <= 0 {
		return fmt.Errorf("probeInterval must be greater than 0")
	}
	return nil
}

func GetOutboundSetting(outbound string) OutboundSetting {
	setting, _ := ReadOutboundSetting(outbound)
	return setting
}

func ReadOutboundSetting(outbound string) (setting OutboundSetting, err error) {
	err = db.Get(fmt.Sprintf("outbound.%v", outbound), "setting", &setting)
	if err == db.ErrKeyNotFound {
		return DefaultOutboundSetting(), nil
	}
	if err != nil {
		return DefaultOutboundSetting(), err
	}
	kind, err := setting.Type.Canonical()
	if err != nil {
		kind = LeastPing
	}
	setting.Type = kind
	if setting.ProbeURL == "" {
		setting.ProbeURL = DefaultProbeURL
	}
	if setting.ProbeInterval == "" {
		setting.ProbeInterval = DefaultProbeInterval
	}
	return setting, nil
}

func RemoveOutbound(outbound string) (err error) {
	if err := CheckOutboundDependencies(outbound); err != nil {
		return err
	}
	if outbound == DefaultOutboundName {
		return fmt.Errorf("the default outbound cannot be deleted")
	}
	return db.ReadModifyWrite(func(tx *sql.Tx) error {
		bucket := "outbound." + outbound + ":"
		if _, err := tx.Exec("DELETE FROM system_config WHERE key IN (?, ?)", bucket+"setting", bucket+"connectedServers"); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM outbound_names WHERE name = ?", outbound)
		return err
	})
}

func SetAccount(username, password string) (err error) {
	return db.Set("accounts", username, password)
}
func ResetAccounts() (err error) {
	accounts, err := GetAccounts()
	if err != nil {
		return err
	}
	for _, account := range accounts {
		if err = db.Delete("accounts", account[0]); err != nil {
			return err
		}
	}
	return nil
}
func ExistsAccount(username string) bool {
	pwd, err := GetPasswordOfAccount(username)
	return err == nil && isAccountPasswordHash(pwd)
}

func GetPasswordOfAccount(username string) (pwd string, err error) {
	err = db.Get("accounts", username, &pwd)
	if err == nil && !isAccountPasswordHash(pwd) {
		return "", fmt.Errorf("account not found")
	}
	return
}

func GetAccounts() (accounts [][2]string, err error) {
	unames, err := db.GetBucketKeys("accounts")
	if err != nil {
		return nil, err
	}
	for _, uname := range unames {
		var passwd string
		err = db.Get("accounts", uname, &passwd)
		if err != nil || !isAccountPasswordHash(passwd) {
			continue
		}
		accounts = append(accounts, [2]string{uname, passwd})
	}
	return accounts, nil
}

func HasAnyAccounts() bool {
	accounts, err := GetAccounts()
	return err == nil && len(accounts) > 0
}

func isAccountPasswordHash(passwordHash string) bool {
	if len(passwordHash) == 32 {
		_, err := hex.DecodeString(passwordHash)
		return err == nil
	}
	return strings.HasPrefix(passwordHash, "$2a$") ||
		strings.HasPrefix(passwordHash, "$2b$") ||
		strings.HasPrefix(passwordHash, "$2y$")
}

func SetRunning(running bool) (err error) {
	return db.Set("system", "running", running)
}
func GetRunning() (running bool) {
	_ = db.Get("system", "running", &running)
	return running
}

const (
	// LastKernelExit status values.
	LastKernelExitStopped = "stopped"
	LastKernelExitRunning = "running"
	LastKernelExitCrashed = "crashed"
)

// SetLastKernelExitStatus records how the kernel last exited.
// Values: "stopped" (clean stop), "running" (currently running), "crashed" (unexpected exit).
func SetLastKernelExitStatus(status string) error {
	return db.Set("system", "lastKernelExit", status)
}

// GetLastKernelExitStatus returns the recorded last kernel exit status.
func GetLastKernelExitStatus() string {
	var s string
	_ = db.Get("system", "lastKernelExit", &s)
	return s
}

func CheckOutboundDependencies(outbound string) error {
	if outbound == GetPreferredOutbound() {
		return fmt.Errorf("switch the active proxy group before deleting %q", outbound)
	}
	for _, group := range GetOutbounds() {
		if GetOutboundSetting(group).PreProxy == outbound {
			return fmt.Errorf("group %q uses %q as its pre-proxy; remove that dependency first", group, outbound)
		}
	}
	return nil
}
