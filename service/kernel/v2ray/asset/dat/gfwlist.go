package dat

import (
	"context"
	libSha256 "crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"github.com/v2rayA/v2rayA/common/httpClient"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

type GFWList struct {
	UpdateTime time.Time
	Tag        string
}

const gfwListCacheTTL = 5 * time.Minute

var (
	g              GFWList
	gCachedAt      time.Time
	gMutex         sync.Mutex
	gfwListTagsURL = "https://api.github.com/repos/v2rayA/dist-v2ray-rules-dat/tags"
	gfwListNow     = time.Now
)

func GetRemoteGFWListUpdateTime(c *http.Client) (GFWList, error) {
	return remoteGFWList(context.Background(), c)
}

func remoteGFWList(ctx context.Context, c *http.Client) (gfwlist GFWList, err error) {
	gMutex.Lock()
	defer gMutex.Unlock()
	if !g.UpdateTime.IsZero() && gfwListNow().Sub(gCachedAt) < gfwListCacheTTL {
		return g, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gfwListTagsURL, nil)
	if err != nil {
		return gfwlist, err
	}
	resp, err := c.Do(req)
	if err != nil {
		err = fmt.Errorf("failed to get latest version of GFWList: %w", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("failed to get latest version of GFWList: unexpected status %s", resp.Status)
		return
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		err = fmt.Errorf("failed to get latest version of GFWList: %w", err)
		return
	}
	tag := gjson.GetBytes(b, "0.name").Str
	t, err := time.Parse("200601021504", tag)
	if err != nil {
		err = fmt.Errorf("failed to get latest version of GFWList: fail in getting commit date of latest tag: %w", err)
		return
	}
	g.Tag = tag
	g.UpdateTime = t
	gCachedAt = gfwListNow()
	return g, nil
}
func IsGFWListUpdate() (update bool, remoteTime time.Time, err error) {
	gfwlist, err := GetRemoteGFWListUpdateTime(http.DefaultClient)
	if err != nil {
		return
	}
	remoteTime = gfwlist.UpdateTime
	if !asset.DoesV2rayAssetExist("LoyalsoldierSite.dat") {
		//本地文件不存在，那远端必定比本地新
		return false, remoteTime, nil
	}
	//本地文件存在，检查本地版本是否比远端还新
	t, err := asset.GetGFWListModTime()
	if err != nil {
		return
	}
	if !t.Before(remoteTime) {
		//那确实新
		update = true
		return
	}
	return
}

func checkSha256(p string, sha256 string) (bool, string) {
	if b, err := os.ReadFile(p); err == nil {
		hash := libSha256.Sum256(b)
		actual := hex.EncodeToString(hash[:])
		return actual == sha256, actual
	}
	return false, ""
}

var (
	FailCheckSha = fmt.Errorf("failed to check sum256sum of GFWList file")
	DamagedFile  = fmt.Errorf("damaged GFWList file, update it again please")
)

func httpGet(url string) (data string, err error) {
	resp, err := httpClient.GetHttpClientAutomatically().Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("http get %s: unexpected status %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

const SiteFile = "LoyalsoldierSite.dat"

var siteUpdate sync.Mutex
var ErrSiteBusy = errors.New("a rules update is already in progress")

// SiteCandidate is only valid during the publish callback. It has been synced,
// checked against the upstream checksum (when available), and decoded.
type SiteCandidate struct {
	Path, Target string
	Codes        map[string]bool
}

func (c *SiteCandidate) Replace() error {
	return os.Rename(c.Path, c.Target)
}

// WithSiteUpdate serializes manual and timer downloads, including publishing
// and any recovery. No membership lock is needed during network I/O.
func WithSiteUpdate(ctx context.Context, link string, checkVersion bool, publish func(*SiteCandidate) error) (string, error) {
	if !siteUpdate.TryLock() {
		return "", ErrSiteBusy
	}
	defer siteUpdate.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var version time.Time
	var checksum string
	if link == "" {
		g, err := remoteGFWList(ctx, http.DefaultClient)
		if err != nil {
			return "", err
		}
		version = g.UpdateTime
		if checkVersion && asset.DoesV2rayAssetExist(SiteFile) {
			current, err := asset.GetGFWListModTime()
			if err != nil {
				return "", err
			}
			if !current.Before(version) {
				return "", fmt.Errorf("latest version is %v. GFWList is up to date", version.Local().Format("2006-01-02"))
			}
		}
		link = fmt.Sprintf("https://github.com/v2rayA/dist-v2ray-rules-dat/raw/%s/geosite.dat", g.Tag)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link+".sha256sum", nil)
		if err != nil {
			return "", FailCheckSha
		}
		resp, err := httpClient.GetHttpClientAutomatically().Do(req)
		if err != nil {
			return "", fmt.Errorf("%w: %v", FailCheckSha, err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		fields := strings.Fields(string(body))
		if resp.StatusCode != http.StatusOK || err != nil || len(fields) == 0 || len(fields[0]) != 64 {
			return "", FailCheckSha
		}
		checksum = strings.ToLower(fields[0])
	}
	target, err := asset.GetV2rayLocationAsset(SiteFile)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(target), "."+SiteFile+"-*.new")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if err := downloadSite(ctx, f, link, checksum); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	codes, err := validateSiteFile(ctx, f.Name())
	if err != nil {
		return "", fmt.Errorf("validating rules: %w", err)
	}
	if !version.IsZero() {
		if err = os.Chtimes(f.Name(), version, version); err != nil {
			return "", err
		}
	}
	info, err := os.Stat(f.Name())
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = publish(&SiteCandidate{Path: f.Name(), Target: target, Codes: codes}); err != nil {
		return "", err
	}
	log.Info("Updated %s (%d bytes)", SiteFile, info.Size())
	return info.ModTime().Local().Format("2006-01-02"), nil
}

func UpdateLocalGFWListByCustomLink(link string) (string, error) {
	if link == "" {
		return "", errors.New("empty rules URL")
	}
	return WithSiteUpdate(context.Background(), link, false, (*SiteCandidate).Replace)
}
func UpdateLocalGFWList() (string, error) {
	return WithSiteUpdate(context.Background(), "", false, (*SiteCandidate).Replace)
}

func CheckAndUpdateGFWList(downloadLink string) (string, error) {
	return WithSiteUpdate(context.Background(), downloadLink, true, func(c *SiteCandidate) error {
		if err := c.Replace(); err != nil {
			return err
		}
		setting := configure.GetSettingNotNil()
		if v2ray.ProcessManager.Running() && (setting.Transparent == configure.TransparentGfwlist || !v2ray.IsTransparentOn(setting) && setting.RulePortMode == configure.GfwlistMode) {
			return v2ray.UpdateV2RayConfig()
		}
		return nil
	})
}

func DeleteGFWList() error {
	if !siteUpdate.TryLock() {
		return ErrSiteBusy
	}
	defer siteUpdate.Unlock()
	path, err := asset.GetV2rayLocationAsset(SiteFile)
	if err != nil {
		return err
	}
	return os.Remove(path)
}
