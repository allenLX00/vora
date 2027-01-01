package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	geoAutoFileName      = "geo-auto.json"
	geoAutoCheckInterval = 60 * time.Hour
	geoAutoSchemaVersion = 1
)

type geoAutoState struct {
	ETag         string    `json:"etag"`
	LastModified string    `json:"last_modified"`
	Size         int64     `json:"size,omitempty"`
	CheckedAt    time.Time `json:"checked_at"`
	Version      int       `json:"version"`
	Mirror       string    `json:"mirror,omitempty"`
}

func revLabel(etag, lastMod string, size int64) string {
	if s := strings.Trim(strings.TrimSpace(etag), `"`); s != "" {
		return s
	}
	if s := strings.TrimSpace(lastMod); s != "" {
		return s
	}
	if size > 0 {
		return fmt.Sprintf("%d 字节", size)
	}
	return "未知版本"
}

// GeoAutoCheckDue reports whether the 60-hour geo database update check is due.
func GeoAutoCheckDue(dir string) bool {
	st, err := loadGeoAutoState(dir)
	if err != nil || st.CheckedAt.IsZero() {
		return true
	}
	return time.Since(st.CheckedAt) >= geoAutoCheckInterval
}

func loadGeoAutoState(dir string) (geoAutoState, error) {
	var st geoAutoState
	raw, err := os.ReadFile(filepath.Join(dir, geoAutoFileName))
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return geoAutoState{}, err
	}
	return st, nil
}

func saveGeoAutoState(dir string, st geoAutoState) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, geoAutoFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func geoRemoteRevision(ctx context.Context, client *http.Client, mirrors []geoMirror) (etag, lastMod string, size int64, mirrorLabel string, err error) {
	var lastErr error
	for _, m := range mirrors {
		u := strings.TrimRight(m.Base, "/") + "/geoip.metadb"
		et, lm, sz, rerr := geoRevisionAt(ctx, client, u)
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if et != "" || lm != "" || sz > 0 {
			return et, lm, sz, m.Label, nil
		}
	}
	return "", "", 0, "", lastErr
}

func geoRevisionAt(ctx context.Context, client *http.Client, rawURL string) (etag, lastMod string, size int64, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("User-Agent", "xehn")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", 0, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", 0, fmt.Errorf("HEAD %s: HTTP %d", rawURL, resp.StatusCode)
	}
	etag = strings.TrimSpace(resp.Header.Get("ETag"))
	lastMod = strings.TrimSpace(resp.Header.Get("Last-Modified"))
	size = resp.ContentLength
	if size <= 0 {
		size = parseContentLengthHeader(resp.Header)
	}
	return etag, lastMod, size, nil
}

func geoSetVersion(dir string, st *geoAutoState) {
	st.Version = geoAutoSchemaVersion
	if st.Size <= 0 {
		if fi, err := os.Stat(filepath.Join(dir, "geoip.metadb")); err == nil {
			st.Size = fi.Size()
		}
	}
}

func sameGeoRevision(saved geoAutoState, etag, lastMod string, size int64) bool {
	if saved.ETag != "" && etag != "" {
		return saved.ETag == etag
	}
	if saved.LastModified != "" && lastMod != "" {
		return saved.LastModified == lastMod
	}
	if saved.Size > 0 && size > 0 {
		return saved.Size == size
	}
	return false
}

// EnsureGeoDataFreshVia checks whether newer Geo databases exist upstream and
// updates them atomically. When checkOnly is true (e.g. a tunnel session is
// currently running), files are never replaced underneath mihomo: it returns
// hasUpdate=true so the caller can perform the replacement after disconnect.
func EnsureGeoDataFreshVia(ctx context.Context, dir, proxyAddr string, checkOnly bool, logf func(string)) (updated bool, hasUpdate bool, err error) {
	return ensureGeoDataFreshWithMirrors(ctx, dir, proxyAddr, geoDataMirrors, checkOnly, logf)
}

func ensureGeoDataFreshWithMirrors(ctx context.Context, dir, proxyAddr string, mirrors []geoMirror, checkOnly bool, logf func(string)) (updated bool, hasUpdate bool, err error) {
	if logf == nil {
		logf = func(string) {}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, false, err
	}
	validErr := GeoDataValidCached(dir)
	if validErr != nil && checkOnly {
		logf("规则自动更新：现有数据未通过校验，交由手动更新处理，本次不替换")
		return false, false, nil
	}

	headCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	headClient := GeoHTTPClient(proxyAddr, 20*time.Second)
	defer headClient.CloseIdleConnections()

	etag, lastMod, size, mirrorLabel, rerr := geoRemoteRevision(headCtx, headClient, mirrors)
	if rerr != nil && etag == "" && lastMod == "" && size <= 0 {
		logf(fmt.Sprintf("规则自动更新：检查失败（%v），保留现有数据", rerr))
		return false, false, rerr
	}
	if etag == "" && lastMod == "" && size <= 0 {
		logf("规则自动更新：发布端未提供版本标识，跳过本次检查")
		return false, false, nil
	}

	saved, serr := loadGeoAutoState(dir)
	if serr == nil && validErr == nil && sameGeoRevision(saved, etag, lastMod, size) {
		saved.CheckedAt = time.Now()
		if saved.Mirror == "" {
			saved.Mirror = mirrorLabel
		}
		geoSetVersion(dir, &saved)
		_ = saveGeoAutoState(dir, saved)
		logf(fmt.Sprintf("规则自动更新：已是最新（%s），无需下载", revLabel(etag, lastMod, size)))
		return false, false, nil
	}

	if checkOnly {
		logf("规则自动更新：会话进行中，本次只检查不替换")
		return false, true, nil
	}

	if proxyAddr != "" {
		logf("规则下载经当前代理 " + proxyAddr)
	}
	dlClient := GeoHTTPClient(proxyAddr, 5*time.Minute)
	defer dlClient.CloseIdleConnections()
	usedMirror, derr := downloadGeoAssetsFrom(ctx, dir, dlClient, mirrors, true, logf)
	if derr != nil {
		return false, true, derr
	}
	next := geoAutoState{
		ETag:         etag,
		LastModified: lastMod,
		Size:         size,
		CheckedAt:    time.Now(),
		Version:      geoAutoSchemaVersion,
		Mirror:       usedMirror,
	}
	geoSetVersion(dir, &next)
	_ = saveGeoAutoState(dir, next)
	return true, false, nil
}
