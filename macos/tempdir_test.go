package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTempDirUsableRejectsFile(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(bad, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if tempDirUsable(bad) {
		t.Fatalf("tempDirUsable(%q) = true, want false", bad)
	}
	if !tempDirUsable(dir) {
		t.Fatalf("tempDirUsable(%q) = false, want true", dir)
	}
}

func TestEnsureWritableTempDirFallsBackToAppHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)
	bad := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(bad, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMP", bad)
	t.Setenv("TEMP", bad)
	t.Setenv("TMPDIR", bad)
	got := ensureWritableTempDir()
	want := filepath.Join(home, "tmp")
	if got != want {
		t.Fatalf("ensureWritableTempDir() = %q, want %q", got, want)
	}
	if os.TempDir() != want {
		t.Fatalf("os.TempDir() = %q, want %q", os.TempDir(), want)
	}
	probe, err := os.MkdirTemp("", "xehn-temp-check-")
	if err != nil {
		t.Fatalf("fallback temp dir is not writable: %v", err)
	}
	_ = os.Remove(probe)
}
