package core

// Stage 10: update checking. The client only *checks* and, after the
// user confirms, *downloads and verifies* an installer; it never
// installs silently or forces an upgrade. Any failure (offline, bad
// manifest, checksum mismatch) leaves the current version untouched
// and fully usable.
//
// The update source is a small JSON manifest hosted by the publisher:
//
//	{
//	  "version": "1.4.0",
//	  "url": "https://example.com/DocTrans-Setup-1.4.0.exe",
//	  "sha256": "<hex sha256 of the installer>",
//	  "notes": "更新说明…",
//	  "publishedAt": "2027-01-01"
//	}
//
// The manifest URL is configurable (dataDir/update.json, or the
// DOCTRANS_UPDATE_URL environment variable). No default source is
// baked in until the release channel is decided; with none configured
// the check reports that clearly instead of guessing a server.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// UpdateManifest is the publisher-hosted update description.
type UpdateManifest struct {
	Version     string `json:"version"`
	URL         string `json:"url"`
	SHA256      string `json:"sha256"`
	Notes       string `json:"notes,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
}

// UpdateInfo is the check result shown to the user.
type UpdateInfo struct {
	CurrentVersion string
	LatestVersion  string
	HasUpdate      bool
	URL            string
	SHA256         string
	Notes          string
	PublishedAt    string
	Message        string
}

// UpdateConfig is persisted in dataDir/update.json.
type UpdateConfig struct {
	ManifestURL string `json:"manifestUrl"`
}

func updateConfigPath(dataDir string) string {
	return filepath.Join(dataDir, "update.json")
}

// LoadUpdateConfig reads the configured manifest URL; the
// DOCTRANS_UPDATE_URL environment variable overrides the file.
func LoadUpdateConfig(dataDir string) UpdateConfig {
	if v := strings.TrimSpace(os.Getenv("DOCTRANS_UPDATE_URL")); v != "" {
		return UpdateConfig{ManifestURL: v}
	}
	var cfg UpdateConfig
	if b, err := os.ReadFile(updateConfigPath(dataDir)); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	return cfg
}

// SaveUpdateConfig validates and persists the manifest URL ("" clears).
func SaveUpdateConfig(dataDir string, cfg UpdateConfig) error {
	cfg.ManifestURL = strings.TrimSpace(cfg.ManifestURL)
	if cfg.ManifestURL != "" {
		if err := validateUpdateURL(cfg.ManifestURL); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	tmp := updateConfigPath(dataDir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, updateConfigPath(dataDir))
}

// validateUpdateURL requires HTTPS, except loopback (local testing /
// intranet mirrors explicitly configured by the user on this machine
// still need HTTPS — only 127.0.0.1/localhost may use HTTP).
func validateUpdateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("更新源地址不正确")
	}
	if u.Scheme == "https" {
		return nil
	}
	host := u.Hostname()
	if u.Scheme == "http" && (host == "127.0.0.1" || host == "localhost" || host == "::1") {
		return nil
	}
	return errors.New("更新源必须使用 HTTPS 地址")
}

// parseVersion splits a semantic version into numeric core and
// prerelease identifiers. A leading "v" and build metadata ("+…")
// are accepted and ignored for precedence, per semver.org.
func parseVersion(v string) (core [3]int, pre []string, err error) {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "v"))
	if i := strings.Index(v, "+"); i >= 0 {
		v = v[:i]
	}
	if i := strings.Index(v, "-"); i >= 0 {
		pre = strings.Split(v[i+1:], ".")
		v = v[:i]
		for _, id := range pre {
			if id == "" {
				return core, nil, fmt.Errorf("版本号不正确：%s", v)
			}
		}
	}
	parts := strings.Split(v, ".")
	if len(parts) > 3 {
		return core, nil, fmt.Errorf("版本号不正确：%s", v)
	}
	for i, p := range parts {
		n, convErr := strconv.Atoi(p)
		if convErr != nil || n < 0 || (len(p) > 1 && p[0] == '0') {
			return core, nil, fmt.Errorf("版本号不正确：%s", v)
		}
		core[i] = n
	}
	if len(parts) == 0 || parts[0] == "" {
		return core, nil, fmt.Errorf("版本号不正确：%s", v)
	}
	return core, pre, nil
}

// CompareVersions returns -1/0/1 for a <, =, > b by semver precedence
// (a prerelease such as 1.4.0-dev precedes 1.4.0).
func CompareVersions(a, b string) (int, error) {
	ca, pa, err := parseVersion(a)
	if err != nil {
		return 0, err
	}
	cb, pb, err := parseVersion(b)
	if err != nil {
		return 0, err
	}
	for i := 0; i < 3; i++ {
		if ca[i] != cb[i] {
			if ca[i] < cb[i] {
				return -1, nil
			}
			return 1, nil
		}
	}
	switch {
	case len(pa) == 0 && len(pb) == 0:
		return 0, nil
	case len(pa) == 0:
		return 1, nil // release > prerelease
	case len(pb) == 0:
		return -1, nil
	}
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, errA := strconv.Atoi(pa[i])
		nb, errB := strconv.Atoi(pb[i])
		switch {
		case errA == nil && errB == nil:
			if na < nb {
				return -1, nil
			}
			return 1, nil
		case errA == nil:
			return -1, nil // numeric < alphanumeric
		case errB == nil:
			return 1, nil
		default:
			if pa[i] < pb[i] {
				return -1, nil
			}
			return 1, nil
		}
	}
	switch {
	case len(pa) < len(pb):
		return -1, nil
	case len(pa) > len(pb):
		return 1, nil
	}
	return 0, nil
}

var updateHTTPClient = &http.Client{Timeout: 30 * time.Second}

// CheckUpdate fetches the manifest and compares versions. It never
// downloads the installer; that is DownloadUpdate, user-confirmed.
func CheckUpdate(ctx context.Context, manifestURL, currentVersion string) (UpdateInfo, error) {
	info := UpdateInfo{CurrentVersion: currentVersion}
	manifestURL = strings.TrimSpace(manifestURL)
	if manifestURL == "" {
		info.Message = "未配置更新源：在下方填入发布方提供的更新清单（update.json）HTTPS 地址后可检查更新。未配置不影响使用。"
		return info, nil
	}
	if err := validateUpdateURL(manifestURL); err != nil {
		return info, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("User-Agent", "DocTrans/"+currentVersion)
	resp, err := updateHTTPClient.Do(req)
	if err != nil {
		return info, fmt.Errorf("检查更新失败（不影响使用）：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("检查更新失败：更新源返回 %s（不影响使用）", resp.Status)
	}
	var manifest UpdateManifest
	dec := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if err := dec.Decode(&manifest); err != nil {
		return info, errors.New("更新清单无法解析（不影响使用）")
	}
	if err := validateUpdateURL(manifest.URL); err != nil {
		return info, errors.New("更新清单中的下载地址不正确（须为 HTTPS）")
	}
	if len(manifest.SHA256) != 64 {
		return info, errors.New("更新清单缺少有效的 SHA256 校验和，已拒绝")
	}
	if _, err := hex.DecodeString(manifest.SHA256); err != nil {
		return info, errors.New("更新清单缺少有效的 SHA256 校验和，已拒绝")
	}
	cmp, err := CompareVersions(manifest.Version, currentVersion)
	if err != nil {
		return info, errors.New("更新清单版本号不正确")
	}
	info.LatestVersion = manifest.Version
	info.URL = manifest.URL
	info.SHA256 = strings.ToLower(manifest.SHA256)
	info.Notes = manifest.Notes
	info.PublishedAt = manifest.PublishedAt
	info.HasUpdate = cmp > 0
	if info.HasUpdate {
		info.Message = fmt.Sprintf("发现新版本 %s（当前 %s）。下载后请核对校验和再运行安装程序；不会自动安装。", manifest.Version, currentVersion)
	} else {
		info.Message = fmt.Sprintf("已是最新版本（当前 %s，更新源最新 %s）。", currentVersion, manifest.Version)
	}
	return info, nil
}

// DownloadUpdate downloads the installer into destDir and verifies
// its SHA256 before keeping it. On any failure the partial file is
// removed. It does not execute the installer.
func DownloadUpdate(ctx context.Context, info UpdateInfo, destDir string) (string, error) {
	if !info.HasUpdate || info.URL == "" {
		return "", errors.New("没有可下载的更新")
	}
	if err := validateUpdateURL(info.URL); err != nil {
		return "", err
	}
	name := path.Base(mustParsePath(info.URL))
	if name == "" || name == "." || name == "/" || strings.ContainsAny(name, `\/:*?"<>|`) {
		name = "DocTrans-Setup-" + info.LatestVersion + ".exe"
	}
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "DocTrans/"+info.CurrentVersion)
	client := &http.Client{Timeout: 30 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载更新失败（不影响使用）：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载更新失败：服务器返回 %s（不影响使用）", resp.Status)
	}
	tmp, err := os.CreateTemp(destDir, ".doctrans-update-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	hash := sha256.New()
	// Installers with OCR models can be large; cap at 4 GiB.
	_, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(resp.Body, 4<<30))
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(tmpName)
		if copyErr != nil {
			return "", fmt.Errorf("下载更新失败（不影响使用）：%w", copyErr)
		}
		return "", closeErr
	}
	if got := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(got, info.SHA256) {
		os.Remove(tmpName)
		return "", errors.New("下载文件 SHA256 校验不通过，已删除。请重新下载或联系发布方。")
	}
	dest := filepath.Join(destDir, name)
	// Never overwrite an existing file silently.
	if _, err := os.Stat(dest); err == nil {
		ext := filepath.Ext(name)
		base := strings.TrimSuffix(name, ext)
		for i := 1; ; i++ {
			candidate := filepath.Join(destDir, fmt.Sprintf("%s (%d)%s", base, i, ext))
			if _, err := os.Stat(candidate); os.IsNotExist(err) {
				dest = candidate
				break
			}
		}
	}
	if err := os.Rename(tmpName, dest); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	return dest, nil
}

func mustParsePath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Path
}
