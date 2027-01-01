package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The "bypass mainland" preset emits GEOSITE,cn and GEOIP,CN rules, and mihomo
// refuses to start a config that references geodata it does not have. The
// databases are ~13 MB, so they are not embedded in the binary: the release
// ZIP carries them, and an install that lacks them fetches them here.
//
// meta-rules-dat publishes both files under a moving "latest" / "@release" tag.
// We require exact Content-Length matching (when declared), verify the MaxMind
// DB metadata trailer and run `mihomo -t` (when a core binary is present) inside
// an atomic backup-and-rollback transaction so a truncated or corrupt file can
// never replace a working database.

type geoMirror struct {
	Label string
	Base  string
}

// geoDataMirrors lists verified download origins in priority order. jsDelivr
// sits first so mainland China clients download directly without needing a
// tunnel or GitHub access; the remaining four are tested fallbacks.
var geoDataMirrors = []geoMirror{
	{"jsDelivr CDN", "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/"},
	{"jsDelivr Fastly", "https://fastly.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/"},
	{"GitHub", "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/"},
	{"ghproxy.net", "https://ghproxy.net/https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/"},
	{"gh-proxy.com", "https://gh-proxy.com/https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/"},
}

// geoAssets are the files mihomo needs, in download order.
var geoAssets = []struct {
	Name string
	Min  int64
}{
	{"geosite.dat", 512 * 1024},
	{"geoip.metadb", 512 * 1024},
}

// geoValidator is the validation hook invoked before committing downloaded
// geodata. Tests may override it to exercise atomic rollback.
var geoValidator = GeoDataValid

var (
	geoValidMu  sync.Mutex
	geoValidKey string
	geoValidErr error
	geoValidSet bool
)

// GeoDataNames lists the files GeoDataReady looks for.
func GeoDataNames() []string {
	out := make([]string, 0, len(geoAssets))
	for _, a := range geoAssets {
		out = append(out, a.Name)
	}
	return out
}

// GeoDataReady reports whether every database mihomo needs is on disk and looks
// complete (a 0-byte placeholder left by a failed download does not count).
func GeoDataReady(dir string) bool {
	for _, a := range geoAssets {
		fi, err := os.Stat(filepath.Join(dir, a.Name))
		if err != nil || fi.Size() < a.Min {
			return false
		}
	}
	return true
}

// InvalidateGeoValidCache clears the cached result of GeoDataValidCached.
func InvalidateGeoValidCache() {
	geoValidMu.Lock()
	geoValidKey = ""
	geoValidErr = nil
	geoValidSet = false
	geoValidMu.Unlock()
}

func geoCheckKey(dir string) string {
	var b strings.Builder
	for _, name := range []string{"geosite.dat", "geoip.metadb", ExeName()} {
		p := filepath.Join(dir, name)
		fi, err := os.Stat(p)
		if err != nil {
			fmt.Fprintf(&b, "%s=missing;", name)
			continue
		}
		fmt.Fprintf(&b, "%s=%d:%d;", name, fi.Size(), fi.ModTime().UnixNano())
	}
	return b.String()
}

// validateGeoIPFooter verifies the MaxMind DB metadata marker near the tail of
// geoip.metadb so a mid-stream truncation (e.g. 2 MB of an 8 MB file) is
// rejected immediately even when mihomo.exe is not installed yet.
func validateGeoIPFooter(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	size := fi.Size()
	const tailWindow = 128 * 1024
	start := int64(0)
	if size > tailWindow {
		start = size - tailWindow
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return err
	}
	buf, err := io.ReadAll(io.LimitReader(f, tailWindow+64))
	if err != nil {
		return err
	}
	marker := []byte("\xab\xcd\xefMaxMind.com")
	if !bytes.Contains(buf, marker) {
		return fmt.Errorf("geoip.metadb: unexpected EOF (missing MaxMind metadata)")
	}
	return nil
}

// GeoDataValid checks size floors, MMDB trailer integrity, and (when a core
// binary exists in dir) asks `mihomo -t` to parse both GeoSite and GeoIP rules.
func GeoDataValid(dir string) error {
	if !GeoDataReady(dir) {
		return fmt.Errorf("geo 数据缺失或文件过小")
	}
	if err := validateGeoIPFooter(filepath.Join(dir, "geoip.metadb")); err != nil {
		return err
	}
	bin := CoreInDir(dir)
	if !isExecutable(bin) {
		return nil
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = dir
	}
	probeFile, err := os.CreateTemp("", "xehn-geo-probe-*.yaml")
	if err != nil {
		return err
	}
	probePath := probeFile.Name()
	defer os.Remove(probePath)
	const probeYAML = `mixed-port: 0
mode: rule
log-level: silent
ipv6: false
proxies:
  - name: PROBE
    type: socks5
    server: 127.0.0.1
    port: 9
rules:
  - GEOSITE,cn,DIRECT
  - GEOSITE,geolocation-!cn,PROBE
  - GEOIP,CN,DIRECT
  - MATCH,DIRECT
`
	if _, err := probeFile.WriteString(probeYAML); err != nil {
		_ = probeFile.Close()
		return err
	}
	if err := probeFile.Close(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-t", "-d", absDir, "-f", probePath)
	hideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return fmt.Errorf("内核无法解析 Geo 数据: %w", err)
		}
		return fmt.Errorf("内核无法解析 Geo 数据: %w: %s", err, msg)
	}
	return nil
}

// GeoDataValidCached caches GeoDataValid by file sizes and mtimes.
func GeoDataValidCached(dir string) error {
	key := geoCheckKey(dir)
	geoValidMu.Lock()
	if geoValidSet && geoValidKey == key {
		err := geoValidErr
		geoValidMu.Unlock()
		return err
	}
	geoValidMu.Unlock()

	err := GeoDataValid(dir)
	geoValidMu.Lock()
	geoValidKey = key
	geoValidErr = err
	geoValidSet = true
	geoValidMu.Unlock()
	return err
}

// GeoHTTPClient returns an http.Client that routes through proxyAddr
// ("127.0.0.1:7890" or "http://...") when non-empty, avoiding Go's default
// http.Client blind spot on Windows system proxy settings.
func GeoHTTPClient(proxyAddr string, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	proxyAddr = strings.TrimSpace(proxyAddr)
	if proxyAddr == "" {
		return &http.Client{Timeout: timeout}
	}
	if !strings.Contains(proxyAddr, "://") {
		proxyAddr = "http://" + proxyAddr
	}
	u, err := url.Parse(proxyAddr)
	if err != nil {
		return &http.Client{Timeout: timeout}
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(u),
		},
	}
}

// DownloadGeoData fetches the missing databases into dir directly.
func DownloadGeoData(ctx context.Context, dir string, logf func(string)) error {
	return DownloadGeoDataVia(ctx, dir, "", logf)
}

// DownloadGeoDataVia fetches missing or invalid databases into dir, using
// proxyAddr when a tunnel session is already up.
func DownloadGeoDataVia(ctx context.Context, dir, proxyAddr string, logf func(string)) error {
	return downloadGeoDataVia(ctx, dir, proxyAddr, false, logf)
}

// ForceDownloadGeoDataVia unconditionally re-downloads both databases into dir,
// validating before commit and rolling back on failure.
func ForceDownloadGeoDataVia(ctx context.Context, dir, proxyAddr string, logf func(string)) error {
	return downloadGeoDataVia(ctx, dir, proxyAddr, true, logf)
}

func downloadGeoDataVia(ctx context.Context, dir, proxyAddr string, forceAll bool, logf func(string)) error {
	if logf == nil {
		logf = func(string) {}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if !forceAll && GeoDataValidCached(dir) == nil {
		return nil
	}
	if proxyAddr != "" {
		logf("规则下载经当前代理 " + proxyAddr)
	}
	client := GeoHTTPClient(proxyAddr, 5*time.Minute)
	defer client.CloseIdleConnections()
	_, err := downloadGeoAssetsFrom(ctx, dir, client, geoDataMirrors, forceAll, logf)
	return err
}

func downloadGeoAssetsFrom(ctx context.Context, dir string, client *http.Client, mirrors []geoMirror, forceAll bool, logf func(string)) (string, error) {
	if logf == nil {
		logf = func(string) {}
	}
	if len(mirrors) == 0 {
		return "", fmt.Errorf("没有可用的下载源")
	}

	var lastErr error
	for _, m := range mirrors {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		type stagedAsset struct {
			name     string
			dst      string
			newPath  string
			bakPath  string
			hadOrig  bool
			size     int64
			replaced bool
		}
		var staged []stagedAsset
		cleanupNew := func() {
			for _, s := range staged {
				_ = os.Remove(s.newPath)
			}
		}

		var mirrorErr error
		for _, a := range geoAssets {
			dst := filepath.Join(dir, a.Name)
			if !forceAll {
				if fi, err := os.Stat(dst); err == nil && fi.Size() >= a.Min {
					if a.Name != "geoip.metadb" || validateGeoIPFooter(dst) == nil {
						continue
					}
				}
			}
			u := strings.TrimRight(m.Base, "/") + "/" + a.Name
			logf(fmt.Sprintf("下载 %s（%s）…", a.Name, m.Label))
			newPath := dst + ".new"
			n, err := fetchToFile(ctx, client, u, newPath, a.Min)
			if err != nil {
				mirrorErr = fmt.Errorf("%s 经 %s: %w", a.Name, m.Label, err)
				break
			}
			staged = append(staged, stagedAsset{
				name:    a.Name,
				dst:     dst,
				newPath: newPath,
				bakPath: dst + ".bak",
				size:    n,
			})
		}
		if mirrorErr != nil {
			cleanupNew()
			lastErr = mirrorErr
			logf(mirrorErr.Error())
			continue
		}
		if len(staged) == 0 {
			return m.Label, nil
		}

		rollback := func() {
			for i := len(staged) - 1; i >= 0; i-- {
				s := staged[i]
				if s.replaced {
					_ = os.Remove(s.dst)
				}
				if s.hadOrig {
					_ = os.Rename(s.bakPath, s.dst)
				}
				_ = os.Remove(s.newPath)
			}
			InvalidateGeoValidCache()
		}

		// Backup existing files and swap staged replacements into place.
		swapErr := error(nil)
		for i := range staged {
			s := &staged[i]
			if _, err := os.Stat(s.dst); err == nil {
				_ = os.Remove(s.bakPath)
				if err := os.Rename(s.dst, s.bakPath); err != nil {
					swapErr = err
					break
				}
				s.hadOrig = true
			}
			if err := os.Rename(s.newPath, s.dst); err != nil {
				swapErr = err
				break
			}
			s.replaced = true
		}
		if swapErr != nil {
			rollback()
			lastErr = swapErr
			continue
		}

		InvalidateGeoValidCache()
		if verr := geoValidator(dir); verr != nil {
			rollback()
			lastErr = fmt.Errorf("%s 提供的数据无法被内核解析: %w", m.Label, verr)
			logf(lastErr.Error())
			continue
		}

		// Commit succeeded: remove backup copies and record completion.
		for _, s := range staged {
			if s.hadOrig {
				_ = os.Remove(s.bakPath)
			}
			logf(fmt.Sprintf("%s 完成（%.1f MB，%s）", s.name, float64(s.size)/(1024*1024), m.Label))
		}
		return m.Label, nil
	}
	if lastErr != nil {
		return "", fmt.Errorf("没有可用的下载源（最后一次错误: %v）", lastErr)
	}
	return "", fmt.Errorf("没有可用的下载源")
}

// fetchToFile streams url into dst through a .part file and requires exact
// Content-Length matching when the server declares it, so a truncated download
// never reaches dst.
func fetchToFile(ctx context.Context, client *http.Client, rawURL, dst string, min int64) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "xehn")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return n, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return n, closeErr
	}
	if resp.ContentLength > 0 && n != resp.ContentLength {
		_ = os.Remove(tmp)
		return n, fmt.Errorf("下载不完整：声明 %d 字节，实际 %d 字节", resp.ContentLength, n)
	}
	// A blocked network often answers with a small HTML page and status 200;
	// the size floor is what turns that into a visible failure instead of a
	// database mihomo chokes on at connect time.
	if n < min {
		_ = os.Remove(tmp)
		return n, fmt.Errorf("下载内容异常（只有 %d 字节）", n)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return n, err
	}
	return n, nil
}

// fileSHA256 is reserved for future checksum verification if a release feed
// begins publishing manifests.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func parseContentLengthHeader(h http.Header) int64 {
	v := strings.TrimSpace(h.Get("Content-Length"))
	if v == "" {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
