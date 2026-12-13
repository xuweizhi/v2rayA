package v2ray

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/muhammadmuzzammil1998/jsonc"
	"github.com/pelletier/go-toml/v2"
	"github.com/v2rayA/RoutingA"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"github.com/v2rayA/v2rayA/kernel/v2ray/where"
	"gopkg.in/yaml.v3"
)

// No runtime links or collectors are installed during template construction.
type sitePreview struct {
	candidate    *asset.SiteCandidate
	dependencies map[string]string
	referenced   bool
}

func (t *Template) hasAsset(name string) bool {
	if t.preview == nil {
		return asset.DoesV2rayAssetExist(name)
	}
	if name == asset.SiteFile {
		return true
	}
	path, err := asset.Lookup(name)
	if err != nil {
		return false
	}
	if _, err = os.Stat(path); err != nil {
		return false
	}
	t.preview.dependencies[name] = path
	return true
}

func (v *sitePreview) checkReference(value string) error {
	// Match Xray's three geosite prefixes. The filename is case-sensitive
	// on Unix, category codes are case-insensitive and may have attributes.
	prefix, rest, _ := strings.Cut(value, ":")
	switch prefix {
	case "ext", "ext-domain", "ext-site":
	default:
		return nil
	}
	file, code, ok := strings.Cut(rest, ":")
	if !ok || filepath.Clean(file) != asset.SiteFile {
		return nil
	}
	v.referenced = true
	code, _, _ = strings.Cut(code, "@")
	if !v.candidate.Codes[strings.ToLower(code)] {
		return fmt.Errorf("missing rule category %q", code)
	}
	return nil
}

// Only inspect domain entries in effective rules, not labels, comments or secrets.
func (v *sitePreview) checkDomains(domains []string) error {
	for _, domain := range domains {
		if err := v.checkReference(domain); err != nil {
			return err
		}
	}
	return nil
}

func (v *sitePreview) checkRoutingA(text string) error {
	program, err := parseRoutingAProgram(text)
	if err != nil {
		// Parse errors may contain expanded credentials.
		return errors.New("cannot check configured RoutingA rules")
	}
	for _, stmt := range program {
		rule, ok := stmt.(RoutingA.Routing)
		if !ok {
			continue
		}
		for _, f := range rule.And {
			if f.Name != "domain" && f.Name != "domains" {
				continue
			}
			domains, err := appendRoutingADomains(nil, f, nil)
			if err != nil {
				return err
			}
			if err := v.checkDomains(domains); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *sitePreview) checkStopped(s *configure.Setting) error {
	// With no connected nodes a full template may be unavailable.
	if s.RulePortMode == configure.GfwlistMode || s.Transparent == configure.TransparentGfwlist {
		if err := v.checkDomains([]string{"ext:" + asset.SiteFile + ":gfw", "ext:" + asset.SiteFile + ":greatfire"}); err != nil {
			return err
		}
	}
	if s.RulePortMode == configure.WhitelistMode || s.Transparent == configure.TransparentWhitelist {
		if err := v.checkReference("ext:" + asset.SiteFile + ":geolocation-!cn"); err != nil {
			return err
		}
	}
	if s.RulePortMode == configure.RoutingAMode {
		if err := v.checkRoutingA(configure.GetRoutingA()); err != nil {
			return err
		}
	}
	for _, ci := range configure.GetCustomInbounds() {
		if customInboundEnabled(ci) && ci.OutboundType == "routingA" && ci.RoutingARules != "" {
			if err := v.checkRoutingA(ci.RoutingARules); err != nil {
				return err
			}
		}
	}
	if s.InboundSniffing != configure.InboundSniffingDisable && s.InboundSniffing != "" {
		if err := v.checkDomains(splitNonEmptyLines(configure.GetDomainsExcluded())); err != nil {
			return err
		}
	}
	for _, r := range s.RoutingRules {
		if r.Active() {
			if err := v.checkDomains(r.Domain); err != nil {
				return err
			}
		}
	}
	return nil
}

func coreFragmentDir(workDir string) string {
	env, ok := os.LookupEnv("xray.location.confdir")
	if !ok {
		env = os.Getenv("XRAY_LOCATION_CONFDIR")
	}
	for _, dir := range []string{asset.GetV2rayConfigDirPath(), env} {
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(workDir, dir)
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	return ""
}

// Snapshot the inputs to detect an external config edit while -test runs.
// The core still consumes the original confdir, including all merge semantics.
func (v *sitePreview) fragments(workDir string) ([32]byte, error) {
	var digest [32]byte
	dir := coreFragmentDir(workDir)
	if dir == "" {
		return digest, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return digest, err
	}
	sum := sha256.New()
	for _, entry := range entries {
		name := entry.Name()
		var doc map[string]any
		ext := filepath.Ext(name)
		switch ext {
		case ".json", ".jsonc", ".toml", ".yaml", ".yml":
		default:
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return digest, err
		}
		fmt.Fprintf(sum, "%s\x00%d\x00", name, len(b))
		sum.Write(b)
		switch ext {
		case ".json", ".jsonc":
			err = json.Unmarshal(jsonc.ToJSON(b), &doc)
		case ".toml":
			err = toml.Unmarshal(b, &doc)
		default:
			err = yaml.Unmarshal(b, &doc)
		}
		if err != nil {
			if strings.Contains(string(b), asset.SiteFile) {
				return digest, fmt.Errorf("invalid configuration fragment %q", name)
			}
			continue
		}
		if err = v.checkFragment(doc); err != nil {
			return digest, err
		}
	}
	sum.Sum(digest[:0])
	return digest, nil
}

// Field names are matched case-insensitively like encoding/json. A DNS hosts
// key, on the other hand, is a rule and must keep the filename's exact case.
func configField(node any, key string) any {
	obj, _ := node.(map[string]any)
	if child, ok := obj[key]; ok {
		return child
	}
	for k, child := range obj {
		if strings.EqualFold(k, key) {
			return child
		}
	}
	return nil
}

func configArray(node any, key string) []any {
	items, _ := configField(node, key).([]any)
	return items
}

func (v *sitePreview) checkDomainList(value any) error {
	switch list := value.(type) {
	case string:
		// Xray StringList splits a scalar, but not the elements of an array.
		return v.checkDomains(strings.Split(list, ","))
	case []any:
		for _, item := range list {
			if domain, ok := item.(string); ok {
				if err := v.checkReference(domain); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Follow only fields consumed by Xray's geosite parser. Looking for a
// filename anywhere in the JSON would treat labels and credentials as rules.
func (v *sitePreview) checkFragment(doc map[string]any) error {
	for _, rule := range configArray(configField(doc, "routing"), "rules") {
		for _, key := range []string{"domain", "domains"} {
			if err := v.checkDomainList(configField(rule, key)); err != nil {
				return err
			}
		}
	}
	dns := configField(doc, "dns")
	hosts, _ := configField(dns, "hosts").(map[string]any)
	for key := range hosts {
		if err := v.checkReference(key); err != nil {
			return err
		}
	}
	for _, server := range configArray(dns, "servers") {
		if err := v.checkDomainList(configField(server, "domains")); err != nil {
			return err
		}
	}
	for _, inbound := range configArray(doc, "inbounds") {
		sniffing := configField(inbound, "sniffing")
		if err := v.checkDomainList(configField(sniffing, "domainsExcluded")); err != nil {
			return err
		}
	}
	for _, outbound := range configArray(doc, "outbounds") {
		protocol, _ := configField(outbound, "protocol").(string)
		if !strings.EqualFold(protocol, "dns") {
			continue
		}
		for _, rule := range configArray(configField(outbound, "settings"), "rules") {
			if err := v.checkDomainList(configField(rule, "domain")); err != nil {
				return err
			}
		}
	}
	return nil
}

func stageDependency(from, to string) error {
	path, err := filepath.Abs(from)
	if err != nil {
		return err
	}
	if err = os.Symlink(path, to); err == nil {
		return nil
	}
	if err = os.Link(path, to); err == nil {
		return nil
	}
	// Windows may disallow symlinks, and the temp dir may be on another volume.
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = dst.ReadFrom(src)
	return errors.Join(err, dst.Close())
}

func (v *sitePreview) test(ctx context.Context, tmpl *Template) error {
	bin, err := where.GetV2rayBinPath()
	if err != nil {
		return err
	}
	// Inspect exactly the serialized configuration that -test will consume,
	// including internal routes, sniffing exclusions and DNS host keys.
	content := tmpl.ToConfigBytes()
	var doc map[string]any
	if err = json.Unmarshal(content, &doc); err != nil {
		return errors.New("invalid generated configuration")
	}
	if err = v.checkFragment(doc); err != nil {
		return err
	}
	work := filepath.Dir(bin)
	before, err := v.fragments(work)
	if err != nil || !v.referenced {
		return err
	}
	dir, err := os.MkdirTemp("", "v2raya-rule-test-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	assets := asset.GetV2rayLocationAssetOverride()
	if !filepath.IsAbs(assets) {
		assets = filepath.Join(work, assets)
	}
	entries, err := os.ReadDir(assets)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".dat") || entry.IsDir() {
			continue
		}
		path := filepath.Join(assets, name)
		if _, err := os.Stat(path); err == nil {
			v.dependencies[name] = path
		}
	}
	for _, name := range []string{"geoip.dat", "geosite.dat"} {
		if v.dependencies[name] == "" {
			tmpl.hasAsset(name)
		}
	}
	v.dependencies[asset.SiteFile] = v.candidate.Path
	for name, path := range v.dependencies {
		if filepath.Base(name) != name {
			return errors.New("unsupported nested asset path")
		}
		if err := stageDependency(path, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	config := filepath.Join(dir, "config.json")
	if err = os.WriteFile(config, content, 0600); err != nil {
		return err
	}
	args, env := coreArgs(bin, config, asset.GetV2rayConfigDirPath(), dir, false)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(args[1:], "-test")...)
	cmd.Dir, cmd.Env = work, env
	// Never copy child output (which can contain credentials) into error responses.
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("core rejected candidate: %w", err)
	}
	after, err := v.fragments(work)
	if err != nil {
		return err
	}
	if after != before {
		return errors.New("configuration fragments changed during preflight")
	}
	return ctx.Err()
}
