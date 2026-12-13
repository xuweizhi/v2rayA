package asset

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"time"

	"github.com/adrg/xdg"
	"github.com/muhammadmuzzammil1998/jsonc"
	"github.com/v2rayA/v2rayA/common/files"
	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

func getAssetLocationOverride() string {
	if assetDir := conf.GetEnvironmentConfig().V2rayAssetsDirectory; assetDir != "" {
		return assetDir
	}
	if assetDir := os.Getenv("XRAY_LOCATION_ASSET"); assetDir != "" {
		return assetDir
	}
	if assetDir := os.Getenv("V2RAY_LOCATION_ASSET"); assetDir != "" {
		return assetDir
	}
	return ""
}

func GetV2rayLocationAssetOverride() string {
	if assetDir := getAssetLocationOverride(); assetDir != "" {
		// The main and probe cores have different working directories.
		// Resolve a relative override against the service just as downloads do.
		if absolute, err := filepath.Abs(assetDir); err == nil {
			return absolute
		}
		return assetDir
	}
	if runtime.GOOS != "windows" {
		return filepath.Join(xdg.RuntimeDir, "v2raya")
	} else {
		return conf.GetEnvironmentConfig().Config
	}
}

func GetV2rayLocationAsset(filename string) (string, error) {
	return resolveAsset(filename, true)
}

// Lookup finds an asset without publishing or altering runtime links.
func Lookup(filename string) (string, error) { return resolveAsset(filename, false) }

// DownloadTarget always writes to an explicitly selected resource directory,
// even if a read-only distribution copy exists further down the search path.
func DownloadTarget(filename string) (string, error) {
	if dir := getAssetLocationOverride(); dir != "" {
		return filepath.Join(dir, filename), nil
	}
	return Lookup(filename)
}

func resolveAsset(filename string, publish bool) (string, error) {
	// Honor V2rayAssetsDirectory, XRAY_LOCATION_ASSET, and V2RAY_LOCATION_ASSET
	// consistently with GetV2rayLocationAssetOverride; dat files are stored under
	// v2raya's own XDG data subdirectory ("v2raya/"), not under "xray/".
	const folder = "v2raya"

	location := getAssetLocationOverride()
	// check if an explicit asset location override is set
	if location != "" {
		// The core cannot see a distribution copy in /usr/share/v2raya
		// when given a separate asset directory. For the managed site file,
		// check existence and version at the same path we update and delete.
		if filename == SiteFile {
			return filepath.Join(location, filename), nil
		}
		// add override location to search path
		searchPaths := []string{
			filepath.Join(location, filename),
		}
		// additional paths for non windows platforms
		if runtime.GOOS != "windows" {
			searchPaths = append(
				searchPaths,
				filepath.Join("/usr/local/share", folder, filename),
				filepath.Join("/usr/share", folder, filename),
			)
		}
		for _, searchPath := range searchPaths {
			if _, err := os.Stat(searchPath); err != nil && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			// return the first path that exists
			return searchPath, nil
		}
		// or download asset into the override location
		return searchPaths[0], nil
	} else {
		if runtime.GOOS != "windows" {
			// search XDG data directories on non windows platform
			// symlink all assets into XDG_RUNTIME_DIR so xray-core can find them
			relpath := filepath.Join(folder, filename)
			fullpath, err := xdg.SearchDataFile(relpath)
			if err != nil {
				fullpath, err = xdg.DataFile(relpath)
				if err != nil {
					return "", err
				}
			}
			if !publish {
				return fullpath, nil
			}
			runtimepath, err := xdg.RuntimeFile(filepath.Join("v2raya", filename))
			if err != nil {
				return "", err
			}
			if runtimepath == fullpath {
				return fullpath, nil
			}
			if link, readErr := os.Readlink(runtimepath); readErr == nil && link == fullpath {
				return fullpath, nil
			}
			// A lookup must never unlink an unrelated regular file.
			if st, e := os.Lstat(runtimepath); e == nil && st.Mode()&os.ModeSymlink == 0 {
				return "", fmt.Errorf("asset runtime path already exists: %s", runtimepath)
			}
			tmp, e := os.MkdirTemp(filepath.Dir(runtimepath), ".link-")
			if e != nil {
				return "", e
			}
			defer os.RemoveAll(tmp)
			linkPath := filepath.Join(tmp, "link")
			err = os.Symlink(fullpath, linkPath)
			if err == nil {
				err = os.Rename(linkPath, runtimepath)
			}
			if err != nil {
				return "", err
			}
			return fullpath, err
		} else {
			// fallback to the old behavior of using only config dir on windows
			return filepath.Join(conf.GetEnvironmentConfig().Config, filename), nil
		}
	}
}

func DoesV2rayAssetExist(filename string) bool {
	fullpath, err := GetV2rayLocationAsset(filename)
	if err != nil {
		return false
	}
	_, err = os.Stat(fullpath)
	if err != nil {
		return false
	}
	return true
}

func GetGFWListModTime() (time.Time, error) {
	fullpath, err := DownloadTarget(SiteFile)
	if err != nil {
		return time.Now(), err
	}
	return files.GetFileModTime(fullpath)
}

func GetConfigBytes() (b []byte, err error) {
	b, err = os.ReadFile(GetV2rayConfigPath())
	if err != nil {
		log.Warn("failed to get config: %v", err)
		return
	}
	b = jsonc.ToJSON(b)
	return
}

func GetV2rayConfigPath() (p string) {
	return path.Join(conf.GetEnvironmentConfig().Config, "config.json")
}

func GetV2rayConfigDirPath() (p string) {
	return conf.GetEnvironmentConfig().V2rayConfigDirectory
}

func GetNftablesConfigPath() (p string) {
	return path.Join(conf.GetEnvironmentConfig().Config, "v2raya.nft")
}

func Download(url string, to string) (err error) {
	log.Info("Downloading %v to %v", url, to)
	c := http.Client{Timeout: 90 * time.Second}
	resp, err := c.Get(url)
	if err != nil || resp.StatusCode != 200 {
		if err == nil {
			defer resp.Body.Close()
			err = fmt.Errorf("code: %v %v", resp.StatusCode, resp.Status)
		}
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0644)
}
