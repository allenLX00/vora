package core

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// mihomo releases are published on GitHub as versioned per-platform zips. The
// client keeps a known-good default so a fresh install can provision the core
// without the user hunting for a binary.
const (
	releasesAPI = "https://api.github.com/repos/MetaCubeX/mihomo/releases"
	// defaultVersion must match the core pack.ps1 bundles into the release ZIP.
	// A mismatch here used to let a first-run download silently replace a
	// working bundled core with an older build whose protocol support differs.
	defaultVersion = "v1.19.33"
	// mihomo switched from geoip.dat to geoip.metadb; accept both when a
	// downloaded archive happens to carry geodata alongside the executable.
	geoIPMetaName = "geoip.metadb"
)

// BundledCoreVersion is injected by pack.ps1 via -ldflags from the core it
// actually put in the ZIP. When set it takes precedence over defaultVersion,
// so reprovisioning can never install a core older than the shipped one.
// It stays empty for plain `go build` / `go test` builds.
var BundledCoreVersion = ""

// ostuple returns the mihomo release asset fragment for this platform.
func ostuple() (osPart, archPart, exeName string) {
	archPart = runtime.GOARCH
	switch archPart {
	case "amd64", "arm64":
	default:
		archPart = "amd64"
	}
	exeName = "mihomo"
	switch runtime.GOOS {
	case "windows":
		osPart = "windows"
		exeName = "mihomo.exe"
	case "linux":
		osPart = "linux"
	case "darwin":
		osPart = "darwin"
	default:
		osPart = runtime.GOOS
	}
	return osPart, archPart, exeName
}

// ExeName returns the core binary filename for this host.
func ExeName() string {
	_, _, n := ostuple()
	return n
}

// CoreInDir returns the expected core binary path inside dir.
func CoreInDir(dir string) string {
	return filepath.Join(dir, ExeName())
}

// release is the subset of the GitHub releases API we consume.
type release struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// EnsureBinary guarantees a working core binary in workDir. When one is
// already present it is kept; otherwise the caller may supply localPath, and
// failing that the client downloads a matching release.
func EnsureBinary(workDir, localPath string) (string, error) {
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", err
	}
	candidate := CoreInDir(workDir)
	if isExecutable(candidate) {
		return candidate, nil
	}
	if localPath != "" {
		if isExecutable(localPath) {
			return localPath, nil
		}
		return "", fmt.Errorf("core: %s is not an executable mihomo binary", localPath)
	}
	// No local core: download a release.
	if err := downloadRelease(workDir); err != nil {
		return "", fmt.Errorf("core: no mihomo binary and download failed: %w", err)
	}
	if !isExecutable(candidate) {
		return "", fmt.Errorf("core: download completed but %s is unusable", candidate)
	}
	// A security product can leave a perfectly valid PE on disk that Windows
	// refuses to execute (Smart App Control, quarantine, an execution policy).
	// Prove the child actually runs before the UI claims the core is ready.
	if _, err := BinaryVersion(candidate); err != nil {
		return "", fmt.Errorf("core: downloaded binary cannot be executed (check antivirus / Smart App Control): %w", err)
	}
	return candidate, nil
}

// isExecutable rejects the shapes a broken first run leaves behind: a 0-byte
// placeholder, a truncated download, or an HTML error page saved as an exe.
// Checking size and magic bytes is cheap and stops a partial file from being
// reported as "core ready" only to fail later at `mihomo -t`.
func isExecutable(p string) bool {
	return isExecutableForOS(p, runtime.GOOS)
}

func isExecutableForOS(p, goos string) bool {
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() || fi.Size() < 1<<20 {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return validBinaryMagic(magic[:], goos)
}

func validBinaryMagic(magic []byte, goos string) bool {
	if len(magic) < 4 {
		return false
	}
	switch goos {
	case "windows":
		return magic[0] == 'M' && magic[1] == 'Z'
	case "darwin":
		return (magic[0] == 0xcf && magic[1] == 0xfa && magic[2] == 0xed && magic[3] == 0xfe) ||
			(magic[0] == 0xfe && magic[1] == 0xed && magic[2] == 0xfa && magic[3] == 0xcf) ||
			(magic[0] == 0xca && magic[1] == 0xfe && magic[2] == 0xba && (magic[3] == 0xbe || magic[3] == 0xbf)) ||
			(magic[0] == 0xbe && magic[1] == 0xba && magic[2] == 0xfe && magic[3] == 0xca) ||
			(magic[0] == 0xbf && magic[1] == 0xba && magic[2] == 0xfe && magic[3] == 0xca)
	default:
		return magic[0] == 0x7f && magic[1] == 'E' && magic[2] == 'L' && magic[3] == 'F'
	}
}

// downloadRelease fetches the latest release (falling back to defaultVersion)
// and unpacks the archive that matches this host's OS+arch.
func downloadRelease(workDir string) error {
	client := httpClient(10 * time.Minute)
	_, assetURL, err := pickAsset(client)
	if err != nil {
		return err
	}
	resp, err := client.Get(assetURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("core: download %s: HTTP %d", assetURL, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return err
	}
	return unpackArchive(data, workDir)
}

func pickAsset(client *http.Client) (version, url string, err error) {
	tag := defaultVersion
	if BundledCoreVersion != "" {
		tag = BundledCoreVersion
	}
	if v, u, ok := releaseFor(client, tag); ok {
		return v, u, nil
	}
	// Fall back to listing latest when the pinned one 404s (e.g. removed).
	req, _ := http.NewRequest(http.MethodGet, releasesAPI+"/latest", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	var r release
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return "", "", err
	}
	return matchingAsset(r)
}

func releaseFor(client *http.Client, tag string) (string, string, bool) {
	req, _ := http.NewRequest(http.MethodGet, releasesAPI+"/tags/"+tag, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", false
	}
	var r release
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return "", "", false
	}
	v, u, err := matchingAsset(r)
	return v, u, err == nil
}

// matchingAsset finds the asset for <os>-<arch>.
// On Windows mihomo publishes .zip ("mihomo-windows-amd64-v1.19.34.zip");
// on macOS and Linux mihomo publishes .gz ("mihomo-darwin-arm64-v1.19.34.gz").
func matchingAsset(r release) (string, string, error) {
	osPart, archPart, _ := ostuple()
	return matchingAssetFor(r, osPart, archPart)
}

func matchingAssetFor(r release, osPart, archPart string) (string, string, error) {
	needle := osPart + "-" + archPart
	if osPart == "windows" {
		for _, a := range r.Assets {
			if strings.Contains(a.Name, needle) && strings.HasSuffix(a.Name, ".zip") && !strings.Contains(a.Name, "compatible") {
				return r.TagName, a.BrowserDownloadURL, nil
			}
		}
		for _, a := range r.Assets {
			if strings.Contains(a.Name, needle) && strings.HasSuffix(a.Name, ".zip") {
				return r.TagName, a.BrowserDownloadURL, nil
			}
		}
		return "", "", fmt.Errorf("core: no %s asset in release %s", needle, r.TagName)
	}
	isCleanVariant := func(name string) bool {
		return !strings.Contains(name, "-go120") &&
			!strings.Contains(name, "-go122") &&
			!strings.Contains(name, "-go124") &&
			!strings.Contains(name, "compatible")
	}
	for _, a := range r.Assets {
		if strings.Contains(a.Name, needle) && strings.HasSuffix(a.Name, ".gz") && isCleanVariant(a.Name) {
			return r.TagName, a.BrowserDownloadURL, nil
		}
	}
	for _, a := range r.Assets {
		if strings.Contains(a.Name, needle) && strings.HasSuffix(a.Name, ".gz") {
			return r.TagName, a.BrowserDownloadURL, nil
		}
	}
	for _, a := range r.Assets {
		if strings.Contains(a.Name, needle) && strings.HasSuffix(a.Name, ".zip") {
			return r.TagName, a.BrowserDownloadURL, nil
		}
	}
	return "", "", fmt.Errorf("core: no %s asset in release %s", needle, r.TagName)
}

// unpackArchive writes each file atomically. It supports both gzip single-binary
// releases (used by mihomo on macOS/Linux) and zip archives (Windows).
func unpackArchive(data []byte, workDir string) error {
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		gr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		defer gr.Close()
		dst := CoreInDir(workDir)
		tmp := dst + ".part"
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(gr, 512<<20))
		if copyErr == nil {
			copyErr = out.Sync()
		}
		out.Close()
		if copyErr != nil {
			_ = os.Remove(tmp)
			return copyErr
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		return nil
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		name := filepath.Base(f.Name)
		// Keep the exe plus the geodata mihomo needs for rule-based routing.
		if name != ExeName() && name != geoSiteName && name != geoIPName && name != geoIPMetaName {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		dst := filepath.Join(workDir, name)
		tmp := dst + ".part"
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		if copyErr == nil {
			copyErr = out.Sync()
		}
		out.Close()
		rc.Close()
		if copyErr != nil {
			_ = os.Remove(tmp)
			return copyErr
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

// LatestReleaseTag queries GitHub for the latest MetaCubeX/mihomo release tag.
func LatestReleaseTag() (string, error) {
	client := httpClient(12 * time.Second)
	req, err := http.NewRequest(http.MethodGet, releasesAPI+"/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var r release
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return "", err
	}
	if strings.TrimSpace(r.TagName) == "" {
		return "", fmt.Errorf("empty release tag")
	}
	return r.TagName, nil
}

// DownloadLatest fetches the latest MetaCubeX/mihomo release (falling back to
// pickAsset) and unpacks it atomically into workDir.
func DownloadLatest(workDir string) (string, error) {
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", err
	}
	client := httpClient(10 * time.Minute)
	var ver, assetURL string
	req, err := http.NewRequest(http.MethodGet, releasesAPI+"/latest", nil)
	if err == nil {
		req.Header.Set("Accept", "application/vnd.github+json")
		if resp, rerr := client.Do(req); rerr == nil {
			if resp.StatusCode == http.StatusOK {
				var r release
				if derr := json.NewDecoder(resp.Body).Decode(&r); derr == nil {
					if v, u, merr := matchingAsset(r); merr == nil {
						ver, assetURL = v, u
					}
				}
			}
			resp.Body.Close()
		}
	}
	if assetURL == "" {
		var perr error
		ver, assetURL, perr = pickAsset(client)
		if perr != nil {
			return "", perr
		}
	}
	resp, err := client.Get(assetURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("core: download %s: HTTP %d", assetURL, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return "", err
	}
	if err := unpackArchive(data, workDir); err != nil {
		return "", err
	}
	candidate := CoreInDir(workDir)
	if !isExecutable(candidate) {
		return "", fmt.Errorf("core: download completed but %s is unusable", candidate)
	}
	if _, err := BinaryVersion(candidate); err != nil {
		return "", fmt.Errorf("core: downloaded binary cannot be executed (check antivirus / Smart App Control): %w", err)
	}
	return ver, nil
}
