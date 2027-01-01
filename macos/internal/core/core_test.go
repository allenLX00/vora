package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNewValidatesConfig(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("empty config should error")
	}
	if _, err := New(Config{BinaryPath: "x"}); err == nil {
		t.Fatal("missing WorkDir should error")
	}
}

func TestWriteConfigAtomic(t *testing.T) {
	dir := t.TempDir()
	c, err := New(Config{BinaryPath: filepath.Join(dir, "mihomo.exe"), WorkDir: dir})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	body := []byte("mixed-port: 7890\nrules:\n  - MATCH,DIRECT\n")
	if err := c.WriteConfig(body); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := os.ReadFile(c.ConfigPath())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != string(body) {
		t.Fatalf("config body mismatch")
	}
}

func TestRunningFalse(t *testing.T) {
	dir := t.TempDir()
	c, _ := New(Config{BinaryPath: filepath.Join(dir, "mihomo.exe"), WorkDir: dir})
	if c.Running() {
		t.Fatal("Running should be false before Start")
	}
}

func TestWaitReadyTimeout(t *testing.T) {
	dir := t.TempDir()
	c, _ := New(Config{BinaryPath: filepath.Join(dir, "mihomo.exe"), WorkDir: dir, APIPort: 1})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.WaitReady(ctx); err == nil {
		t.Fatal("WaitReady on dead controller should timeout")
	}
}

func TestValidBinaryMagic(t *testing.T) {
	if !validBinaryMagic([]byte{0xcf, 0xfa, 0xed, 0xfe}, "darwin") {
		t.Fatal("darwin should accept 64-bit Mach-O LE")
	}
	if !validBinaryMagic([]byte{0xca, 0xfe, 0xba, 0xbe}, "darwin") {
		t.Fatal("darwin should accept Universal Fat Mach-O")
	}
	if validBinaryMagic([]byte("MZ\x90\x00"), "darwin") {
		t.Fatal("darwin should reject PE")
	}
	if !validBinaryMagic([]byte("MZ\x90\x00"), "windows") {
		t.Fatal("windows should accept PE")
	}
	if !validBinaryMagic([]byte{0x7f, 'E', 'L', 'F'}, "linux") {
		t.Fatal("linux should accept ELF")
	}
}

func TestMatchingAssetForDarwinAndWindows(t *testing.T) {
	rel := release{
		TagName: "v1.19.34",
		Assets: []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		}{
			{Name: "mihomo-darwin-arm64-go120-v1.19.34.gz", BrowserDownloadURL: "https://example/go120.gz"},
			{Name: "mihomo-darwin-arm64-v1.19.34.gz", BrowserDownloadURL: "https://example/darwin-arm64.gz"},
			{Name: "mihomo-windows-amd64-compatible-v1.19.34.zip", BrowserDownloadURL: "https://example/win-compat.zip"},
			{Name: "mihomo-windows-amd64-v1.19.34.zip", BrowserDownloadURL: "https://example/win.zip"},
		},
	}
	_, u, err := matchingAssetFor(rel, "darwin", "arm64")
	if err != nil || u != "https://example/darwin-arm64.gz" {
		t.Fatalf("darwin pick = %q err=%v", u, err)
	}
	_, u, err = matchingAssetFor(rel, "windows", "amd64")
	if err != nil || u != "https://example/win.zip" {
		t.Fatalf("windows pick = %q err=%v", u, err)
	}
}

func TestUnpackGzipArchive(t *testing.T) {
	dir := t.TempDir()
	payload := append([]byte{0xcf, 0xfa, 0xed, 0xfe}, bytes.Repeat([]byte{0xaa}, 128)...)
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := unpackArchive(buf.Bytes(), dir); err != nil {
		t.Fatalf("unpackArchive gzip: %v", err)
	}
	got, err := os.ReadFile(CoreInDir(dir))
	if err != nil {
		t.Fatalf("read unpacked core: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("unpacked payload mismatch")
	}
}
