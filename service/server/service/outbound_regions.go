package service

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
)

const regionPresetVersion = "regions-v1"
const regionExclusion = `(?i)剩余|剩餘|过期|過期|到期|重置|remaining|expir|reset`
const regionExamples = 6

// Use ASCII-letter boundaries rather than word boundaries so JP01 and
// hk_02 match. Persist these expressions in each new group's member rule.
var regionPresets = []struct{ code, local, latin string }{
	{"JP", "日本|🇯🇵", "jp|japan"},
	{"US", "美国|美國|🇺🇸", `us|usa|united[ _-]*states`},
	{"HK", "香港|🇭🇰", `hk|hong[ _-]*kong`},
	{"TW", "台湾|台灣|臺灣|🇹🇼", "tw|taiwan"},
	{"KR", "韩国|韓國|🇰🇷", "kr|korea"},
	{"SG", "新加坡|狮城|獅城|🇸🇬", "sg|singapore"},
	{"DE", "德国|德國|🇩🇪", "de|germany"},
	{"FR", "法国|法國|🇫🇷", "fr|france"},
	{"GB", "英国|英國|🇬🇧", `gb|uk|united[ _-]*kingdom|britain`},
	{"CA", "加拿大|🇨🇦", "ca|canada"},
	{"AU", "澳大利亚|澳大利亞|澳洲|🇦🇺", "au|australia"},
	{"RU", "俄罗斯|俄羅斯|🇷🇺", "ru|russia"},
	{"BR", "巴西|🇧🇷", "br|brazil"},
	{"IN", `印度([^尼]|$)|🇮🇳`, "in|india"},
	{"VN", "越南|🇻🇳", "vn|vietnam"},
	{"ID", "印度尼西亚|印度尼西亞|印尼|🇮🇩", "id|indonesia"},
	{"MX", "墨西哥|🇲🇽", "mx|mexico"},
}

var ErrPreviewChanged = errors.New("preview_changed")

type RegionRequest struct {
	SubscriptionIDs []int64  `json:"subscriptionIDs"`
	Prefix          string   `json:"prefix"`
	Regions         []string `json:"regions"`
	Revision        string   `json:"revision"`
}

type RegionMatches struct {
	Count    int      `json:"count"`
	Examples []string `json:"examples"`
}

func (m *RegionMatches) add(name string) {
	m.Count++
	if len(m.Examples) < regionExamples {
		m.Examples = append(m.Examples, name)
	}
}

type RegionOption struct {
	Code     string   `json:"code"`
	Name     string   `json:"name"`
	Matched  int      `json:"matched"`
	Examples []string `json:"examples"`
	Conflict bool     `json:"conflict"`
	group    configure.NewOutboundGroup
}
type RegionPreview struct {
	Revision  string         `json:"revision"`
	Regions   []RegionOption `json:"regions"`
	Unmatched RegionMatches  `json:"unmatched"`
	Multiple  RegionMatches  `json:"multiple"`
	Excluded  RegionMatches  `json:"excluded"`
}
type RegionResult struct {
	Created []string `json:"created"`
	Skipped []string `json:"skipped"`
}

func selectedSources(ids []int64, subs []configure.SubscriptionRaw) (map[int64]int, error) {
	if len(ids) == 0 {
		return nil, errors.New("select at least one source subscription")
	}
	positions := make(map[int64]int, len(subs))
	for i, sub := range subs {
		positions[sub.DatabaseID] = i
	}
	selected := make(map[int64]int, len(ids))
	for _, id := range ids {
		pos, found := positions[id]
		if !found || id <= 0 {
			return nil, ErrPreviewChanged
		}
		if _, dup := selected[id]; dup {
			return nil, errors.New("duplicate subscription ID")
		}
		selected[id] = pos
	}
	return selected, nil
}

func PreviewRegionGroups(req RegionRequest) (RegionPreview, error) {
	// Read detached objects under the lock. The 17 regular expressions and
	// digest computation do not need to block updates or latency writeback.
	membershipMu.Lock()
	subs, err := configure.ReadSubscriptions()
	existing := configure.GetOutbounds()
	membershipMu.Unlock()
	if err != nil {
		return RegionPreview{}, err
	}
	return buildRegions(req, subs, existing)
}

func buildRegions(req RegionRequest, subs []configure.SubscriptionRaw, existing []string) (preview RegionPreview, err error) {
	prefix := strings.TrimSpace(req.Prefix)
	if utf8.RuneCountInString(prefix) > 64 || strings.IndexFunc(prefix, unicode.IsControl) != -1 {
		return preview, errors.New("invalid group name prefix")
	}
	ids := slices.Clone(req.SubscriptionIDs)
	slices.Sort(ids)
	selected, err := selectedSources(ids, subs)
	if err != nil {
		return preview, err
	}
	rev := common.NewPreviewRevision(regionPresetVersion)
	enc := json.NewEncoder(rev)
	_ = enc.Encode(ids)
	hits := map[memberPosition][]string{}
	for _, preset := range regionPresets {
		name := prefix + preset.code
		if err := configure.ValidateOutboundName(name); err != nil {
			return preview, err
		}
		exclusion := regionExclusion
		rule := &configure.OutboundMemberRule{SubscriptionIDs: ids, Mode: "regex", Pattern: `(?i)` + preset.local + `|(^|[^a-z])(` + preset.latin + `)([^a-z]|$)`, ExcludePattern: &exclusion}
		members, err := matchOutboundMembers(name, *rule, subs)
		if err != nil {
			return preview, err
		}
		setting := configure.DefaultOutboundSetting()
		setting.MemberRule = rule
		option := RegionOption{Code: preset.code, Name: name, Matched: len(members),
			Examples: memberNames(members[:min(regionExamples, len(members))], nil, subs, nil),
			Conflict: slices.ContainsFunc(existing, func(s string) bool { return strings.EqualFold(s, name) }),
			group:    configure.NewOutboundGroup{Name: name, Setting: setting, Members: configure.NewWhiches(members)}}
		preview.Regions = append(preview.Regions, option)
		_ = enc.Encode(option)
		for _, m := range members {
			key := memberPosition{m.TYPE, m.Sub, m.ID}
			hits[key] = append(hits[key], preset.code)
		}
	}
	excluded := regexp.MustCompile(regionExclusion)
	for i, sub := range subs {
		if _, ok := selected[sub.DatabaseID]; !ok {
			continue
		}
		_ = enc.Encode([]any{sub.DatabaseID, sub.Address, sub.Extra.EffectiveNodeDNS()})
		for j, node := range sub.Servers {
			if node.ServerObj == nil {
				continue
			}
			name := node.ServerObj.GetName()
			label := fmt.Sprintf("#%d · %s", sub.DatabaseID, name)
			key := memberPosition{configure.SubscriptionServerType, i, j + 1}
			codes := hits[key]
			digest, err := connectionDigest(node.ServerObj)
			if err != nil {
				return preview, err
			}
			skip := node.Retained || !enabledNode(&node, &sub.Extra) || excluded.MatchString(name)
			_ = enc.Encode([]any{name, skip, codes})
			rev.Write(digest[:])
			switch {
			case skip:
				preview.Excluded.add(label)
			case len(codes) == 0:
				preview.Unmatched.add(label)
			case len(codes) > 1:
				preview.Multiple.add(label + " (" + strings.Join(codes, ", ") + ")")
			}
		}
	}
	preview.Revision = hex.EncodeToString(rev.Sum(nil))
	return preview, nil
}

func CreateRegionGroups(req RegionRequest) (RegionResult, error) {
	membershipMu.Lock()
	defer membershipMu.Unlock()
	var reload func() error
	if v2ray.ProcessManager.Running() {
		reload = v2ray.UpdateV2RayConfig
	}
	return createRegions(req, reload)
}

// The caller holds membershipMu through the single optional reload.
func createRegions(req RegionRequest, reload func() error) (RegionResult, error) {
	result := RegionResult{Created: []string{}, Skipped: []string{}}
	if req.Revision == "" || len(req.Regions) == 0 {
		return result, errors.New("select at least one previewed region")
	}
	subs, err := configure.ReadSubscriptions()
	if err != nil {
		return result, err
	}
	preview, err := buildRegions(req, subs, configure.GetOutbounds())
	if err != nil {
		return result, err
	}
	if preview.Revision != req.Revision {
		return result, ErrPreviewChanged
	}
	var groups []configure.NewOutboundGroup
	for _, option := range preview.Regions {
		if !slices.Contains(req.Regions, option.Code) {
			continue
		}
		if option.Conflict || option.Matched == 0 {
			result.Skipped = append(result.Skipped, option.Name)
			continue
		}
		groups = append(groups, option.group)
	}
	if len(groups)+len(result.Skipped) != len(req.Regions) {
		return result, errors.New("unknown or duplicate region")
	}
	if len(groups) == 0 {
		return result, nil
	}
	// Legacy installations may implicitly use the first connected group in
	// name order. Adding a group must not change that selection.
	keepActive := ""
	if configure.GetPreferredOutbound() == "" {
		keepActive = configure.GetActiveOutbound()
	}
	if err = configure.InsertOutboundGroups(groups, keepActive); err != nil {
		return result, err
	}
	if reload != nil {
		if err = reload(); err != nil {
			if undo := configure.RollbackNewOutboundGroups(groups, keepActive); undo != nil {
				return result, errors.Join(err, fmt.Errorf("rolling back new groups: %w", undo))
			}
			if !v2ray.ProcessManager.Running() {
				err = errors.Join(err, reload())
			}
			return result, fmt.Errorf("reloading region groups: %w", err)
		}
	}
	for _, g := range groups {
		result.Created = append(result.Created, g.Name)
	}
	return result, nil
}
