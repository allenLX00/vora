package main

import (
	"os"
	"path/filepath"
	"strings"
)

// tempDirUsable verifies that the directory can actually create entries.
// Checking os.Stat is not enough: a directory can exist and still deny writes
// (ACL, security software, or a redirected TEMP from a restricted launcher).
func tempDirUsable(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	probe, err := os.MkdirTemp(dir, "xehn-temp-check-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(probe)
	f, err := os.CreateTemp(probe, "probe-*.tmp")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// ensureWritableTempDir keeps the normal system TEMP when it works. If it is
// not writable, it points TMP/TEMP/TMPDIR at an app-local directory before any
// core capability probe, Geo validation or OpenVPN probe creates temp files.
// Without this, a broken TEMP ACL produced misleading errors such as
// "core exists but cannot run" and disabled Geo routing.
func ensureWritableTempDir() string {
	current := os.TempDir()
	if tempDirUsable(current) {
		return current
	}
	var candidates []string
	if home, err := appDir(); err == nil && strings.TrimSpace(home) != "" {
		candidates = append(candidates, filepath.Join(home, "tmp"))
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "tmp"))
	}
	if cache, err := os.UserCacheDir(); err == nil && strings.TrimSpace(cache) != "" {
		candidates = append(candidates, filepath.Join(cache, appName, "tmp"))
	}
	seen := map[string]bool{}
	for _, dir := range candidates {
		clean := filepath.Clean(dir)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		if err := os.MkdirAll(clean, 0o755); err != nil {
			continue
		}
		if !tempDirUsable(clean) {
			continue
		}
		_ = os.Setenv("TMP", clean)
		_ = os.Setenv("TEMP", clean)
		_ = os.Setenv("TMPDIR", clean)
		return clean
	}
	return current
}
