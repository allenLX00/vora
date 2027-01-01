package cache

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultPathUsesPortableHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)
	got, err := DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "cache.json")
	if got != want {
		t.Fatalf("DefaultPath() = %q, want %q", got, want)
	}
	if err := os.WriteFile(got, []byte("{}"), 0o600); err != nil {
		t.Fatalf("portable cache path is not writable: %v", err)
	}
}
