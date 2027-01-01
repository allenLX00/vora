//go:build !windows

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/macho"
	"encoding/hex"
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

const (
	psiphonArchiveMaxSize = 80 << 20
	psiphonBinaryMaxSize  = 64 << 20
)

// Set by the macOS native release build to the SHA-256 of the exact upstream
// ConsoleClient executable included in that release. This prevents an in-app
// repair from installing an arbitrary or mismatched binary.
var psiphonBinarySHA256 = ""
var psiphonClientConfigSHA256 = ""
var psiphonReleaseRepo = "hezhanleiok/xehn"

type psiphonGitHubRelease struct {
	Assets []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

func findPsiphonReleaseAsset(ctx context.Context, client *http.Client, wantName string) (string, error) {
	repo := strings.Trim(strings.TrimSpace(psiphonReleaseRepo), "/")
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.Contains(repo, "..") {
		return "", fmt.Errorf("XEHN 发布仓库配置无效")
	}
	apiURL := "https://api.github.com/repos/" + repo + "/releases?per_page=100"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "XEHN/"+shortVersion()+" (macOS Psiphon installer)")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("查询 XEHN 发布资产: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("查询 XEHN 发布页失败：HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	var releases []psiphonGitHubRelease
	if err := json.Unmarshal(raw, &releases); err != nil {
		return "", fmt.Errorf("解析 XEHN 发布列表: %w", err)
	}
	for _, release := range releases {
		for _, asset := range release.Assets {
			if asset.Name == wantName && strings.HasPrefix(asset.BrowserDownloadURL, "https://github.com/"+repo+"/releases/download/") {
				return asset.BrowserDownloadURL, nil
			}
		}
	}
	return "", fmt.Errorf("没有找到与当前版本 SHA-256 匹配的 Psiphon 组件（%s）；请安装最新 macOS Native 版本", wantName)
}

// downloadPsiphonBinary installs the macOS arm64 ConsoleClient sidecar from
// the XEHN release asset. The release build creates this asset from the
// upstream Psiphon staging-client source because Psiphon's official binary
// distribution does not publish a macOS ConsoleClient build.
func downloadPsiphonBinary(ctx context.Context, coreDir string) (string, error) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return "", fmt.Errorf("自动安装 Psiphon 目前仅支持 Apple Silicon macOS")
	}
	if psiphonBinarySHA256 == "" {
		return "", fmt.Errorf("当前 XEHN 构建没有嵌入 Psiphon 核心校验值，请升级 macOS Native 版本")
	}
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		return "", fmt.Errorf("创建核心目录: %w", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 3 * time.Minute}
	assetName := "psiphon-darwin-arm64-" + strings.ToLower(psiphonBinarySHA256) + ".zip"
	assetURL, err := findPsiphonReleaseAsset(reqCtx, client, assetName)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, assetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "XEHN/"+shortVersion()+" (macOS Psiphon installer)")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 Psiphon 发布资产: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载服务器返回 HTTP %d（对应版本的 Psiphon 资产可能已不可用）", resp.StatusCode)
	}
	archive, err := io.ReadAll(io.LimitReader(resp.Body, psiphonArchiveMaxSize+1))
	if err != nil {
		return "", fmt.Errorf("读取下载内容: %w", err)
	}
	if len(archive) == 0 || len(archive) > psiphonArchiveMaxSize {
		return "", fmt.Errorf("Psiphon 安装包为空或超过 %d MiB", psiphonArchiveMaxSize>>20)
	}

	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return "", fmt.Errorf("Psiphon 安装包不是有效 ZIP: %w", err)
	}
	var binaryData, sumsData []byte
	for _, f := range zr.File {
		switch filepath.Base(f.Name) {
		case "psiphon":
			if f.FileInfo().IsDir() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > psiphonBinaryMaxSize {
				return "", fmt.Errorf("Psiphon 核心文件大小异常")
			}
			rc, openErr := f.Open()
			if openErr != nil {
				return "", openErr
			}
			binaryData, err = io.ReadAll(io.LimitReader(rc, psiphonBinaryMaxSize+1))
			_ = rc.Close()
			if err != nil {
				return "", err
			}
		case "SHA256SUMS":
			rc, openErr := f.Open()
			if openErr != nil {
				return "", openErr
			}
			sumsData, err = io.ReadAll(io.LimitReader(rc, 64<<10))
			_ = rc.Close()
			if err != nil {
				return "", err
			}
		}
	}
	if len(binaryData) == 0 || len(sumsData) == 0 {
		return "", fmt.Errorf("安装包缺少 psiphon 或 SHA256SUMS")
	}

	sum := sha256.Sum256(binaryData)
	want := hex.EncodeToString(sum[:])
	if psiphonBinarySHA256 == "" || !strings.EqualFold(want, psiphonBinarySHA256) {
		return "", fmt.Errorf("Psiphon 核心 SHA-256 与当前 XEHN 版本不匹配")
	}
	verified := false
	for _, line := range strings.Split(string(sumsData), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], want) && filepath.Base(fields[len(fields)-1]) == "psiphon" {
			verified = true
			break
		}
	}
	if !verified {
		return "", fmt.Errorf("Psiphon 核心 SHA-256 校验失败")
	}

	mf, err := macho.NewFile(bytes.NewReader(binaryData))
	if err != nil {
		return "", fmt.Errorf("下载的 Psiphon 不是有效 macOS 可执行文件: %w", err)
	}
	if mf.Cpu != macho.CpuArm64 {
		_ = mf.Close()
		return "", fmt.Errorf("Psiphon 架构不匹配：需要 arm64，实际为 %s", mf.Cpu)
	}
	_ = mf.Close()

	dst := filepath.Join(coreDir, psiphonExeName())
	tmp, err := os.CreateTemp(coreDir, ".psiphon-*.part")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o700); err != nil {
		return "", err
	}
	if _, err := tmp.Write(binaryData); err != nil {
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return "", fmt.Errorf("安装 Psiphon 核心: %w", err)
	}
	ok = true
	return dst, nil
}

// downloadPsiphonClientConfig downloads the maintainer-provided official
// client.config only when the release explicitly packaged it. The expected
// digest is embedded in this XEHN build; no credentials or IDs are fabricated.
func downloadPsiphonClientConfig(ctx context.Context, coreDir string) (string, error) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return "", fmt.Errorf("自动安装 Psiphon 配置目前仅支持 Apple Silicon macOS")
	}
	if psiphonClientConfigSHA256 == "" {
		return "", fmt.Errorf("此发行版未包含官方 client.config 下载资产，请导入由 Psiphon 提供的配置文件")
	}
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		return "", fmt.Errorf("创建核心目录: %w", err)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 90 * time.Second}
	assetName := "psiphon-client-config-" + strings.ToLower(psiphonClientConfigSHA256) + ".zip"
	assetURL, err := findPsiphonReleaseAsset(reqCtx, client, assetName)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, assetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "XEHN/"+shortVersion()+" (Psiphon config installer)")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 Psiphon 配置: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 Psiphon 配置返回 HTTP %d", resp.StatusCode)
	}
	archive, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if err != nil {
		return "", err
	}
	if len(archive) == 0 || len(archive) > 2<<20 {
		return "", fmt.Errorf("Psiphon 配置安装包大小异常")
	}
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return "", fmt.Errorf("Psiphon 配置安装包不是有效 ZIP: %w", err)
	}
	var configData, sumsData []byte
	for _, f := range zr.File {
		switch filepath.Base(f.Name) {
		case "client.config":
			if f.FileInfo().IsDir() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > 1<<20 {
				return "", fmt.Errorf("client.config 文件大小异常")
			}
			rc, openErr := f.Open()
			if openErr != nil {
				return "", openErr
			}
			configData, err = io.ReadAll(io.LimitReader(rc, (1<<20)+1))
			_ = rc.Close()
			if err != nil {
				return "", err
			}
		case "SHA256SUMS":
			rc, openErr := f.Open()
			if openErr != nil {
				return "", openErr
			}
			sumsData, err = io.ReadAll(io.LimitReader(rc, 64<<10))
			_ = rc.Close()
			if err != nil {
				return "", err
			}
		}
	}
	if len(configData) == 0 || len(sumsData) == 0 {
		return "", fmt.Errorf("配置安装包缺少 client.config 或 SHA256SUMS")
	}
	sum := sha256.Sum256(configData)
	got := hex.EncodeToString(sum[:])
	if !strings.EqualFold(got, psiphonClientConfigSHA256) {
		return "", fmt.Errorf("官方 client.config SHA-256 与当前 XEHN 版本不匹配")
	}
	verified := false
	for _, line := range strings.Split(string(sumsData), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], got) && filepath.Base(fields[len(fields)-1]) == "client.config" {
			verified = true
			break
		}
	}
	if !verified {
		return "", fmt.Errorf("官方 client.config 校验失败")
	}
	if err := validatePsiphonClientConfig(configData); err != nil {
		return "", fmt.Errorf("官方 client.config 内容无效: %w", err)
	}
	dst := filepath.Join(coreDir, "client.config")
	tmp, err := os.CreateTemp(coreDir, ".client-config-*.part")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return "", err
	}
	if _, err := tmp.Write(configData); err != nil {
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return "", fmt.Errorf("安装 client.config: %w", err)
	}
	ok = true
	return dst, nil
}
