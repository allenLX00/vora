package core

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// GeoDataReady is the gate the settings page uses to offer the "bypass
// mainland" preset, so it has to reject a truncated download: a present but
// empty geosite.dat fails mihomo's config exactly like a missing one, only
// later and with a much worse message.
func TestGeoDataReady(t *testing.T) {
	dir := t.TempDir()

	if GeoDataReady(dir) {
		t.Fatal("empty dir reported ready")
	}

	write := func(name string, size int) {
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Both present but too small: a failed download that left .part content.
	write("geosite.dat", 1024)
	write("geoip.metadb", 1024)
	if GeoDataReady(dir) {
		t.Fatal("truncated files reported ready")
	}

	write("geosite.dat", 600*1024)
	if GeoDataReady(dir) {
		t.Fatal("ready with geoip.metadb still truncated")
	}

	write("geoip.metadb", 600*1024)
	if !GeoDataReady(dir) {
		t.Fatal("complete pair reported not ready")
	}

	// geoip.dat is the legacy name; the client accepts it, the core helper
	// only knows the metadb one.
	if err := os.Remove(filepath.Join(dir, "geoip.metadb")); err != nil {
		t.Fatal(err)
	}
	if GeoDataReady(dir) {
		t.Fatal("missing geoip.metadb reported ready")
	}
}

func makeFakeGeoIP(size int, tag byte) []byte {
	if size < 64 {
		size = 64
	}
	b := bytes.Repeat([]byte{tag}, size)
	marker := []byte("\xab\xcd\xefMaxMind.com\x00\x01\x02")
	copy(b[size-len(marker):], marker)
	return b
}

func TestFetchToFileContentLengthMismatch(t *testing.T) {
	const fullSize = 600 * 1024
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/truncated":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", fullSize))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bytes.Repeat([]byte{'x'}, 1024))
		case "/ok":
			payload := bytes.Repeat([]byte{'y'}, fullSize)
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	dstBad := filepath.Join(dir, "bad.dat")
	if _, err := fetchToFile(context.Background(), srv.Client(), srv.URL+"/truncated", dstBad, 512*1024); err == nil {
		t.Fatal("fetchToFile accepted truncated body with mismatched Content-Length")
	}
	if _, err := os.Stat(dstBad); !os.IsNotExist(err) {
		t.Fatalf("truncated fetch left destination file behind: %v", err)
	}

	dstOK := filepath.Join(dir, "ok.dat")
	n, err := fetchToFile(context.Background(), srv.Client(), srv.URL+"/ok", dstOK, 512*1024)
	if err != nil {
		t.Fatalf("fetchToFile full body: %v", err)
	}
	if n != fullSize {
		t.Fatalf("wrote %d bytes, want %d", n, fullSize)
	}
}

func TestValidateGeoIPFooter(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.metadb")
	if err := os.WriteFile(bad, bytes.Repeat([]byte{'a'}, 600*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateGeoIPFooter(bad); err == nil {
		t.Fatal("validateGeoIPFooter accepted payload without MaxMind metadata marker")
	}

	good := filepath.Join(dir, "good.metadb")
	if err := os.WriteFile(good, makeFakeGeoIP(600*1024, 'b'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateGeoIPFooter(good); err != nil {
		t.Fatalf("validateGeoIPFooter rejected valid MaxMind payload: %v", err)
	}
}

func TestDownloadGeoAssetsAtomicRollback(t *testing.T) {
	dir := t.TempDir()
	origSite := bytes.Repeat([]byte("ORIGSITE"), (600*1024)/8)
	origIP := makeFakeGeoIP(600*1024, 'O')
	if err := os.WriteFile(filepath.Join(dir, "geosite.dat"), origSite, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "geoip.metadb"), origIP, 0o644); err != nil {
		t.Fatal(err)
	}

	newSite := bytes.Repeat([]byte("NEWSITES"), (600*1024)/8)
	newIP := makeFakeGeoIP(600*1024, 'N')
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/geosite.dat":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(newSite)))
			_, _ = w.Write(newSite)
		case "/geoip.metadb":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(newIP)))
			_, _ = w.Write(newIP)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	prevValidator := geoValidator
	geoValidator = func(string) error {
		return fmt.Errorf("injected validator failure")
	}
	defer func() {
		geoValidator = prevValidator
		InvalidateGeoValidCache()
	}()

	mirrors := []geoMirror{{Label: "test-mirror", Base: srv.URL + "/"}}
	if _, err := downloadGeoAssetsFrom(context.Background(), dir, srv.Client(), mirrors, true, nil); err == nil {
		t.Fatal("downloadGeoAssetsFrom succeeded despite validator error")
	}

	gotSite, err := os.ReadFile(filepath.Join(dir, "geosite.dat"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotSite, origSite) {
		t.Fatal("geosite.dat was not rolled back after validation failure")
	}
	gotIP, err := os.ReadFile(filepath.Join(dir, "geoip.metadb"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotIP, origIP) {
		t.Fatal("geoip.metadb was not rolled back after validation failure")
	}
	for _, leftover := range []string{"geosite.dat.new", "geosite.dat.bak", "geoip.metadb.new", "geoip.metadb.bak"} {
		if _, err := os.Stat(filepath.Join(dir, leftover)); !os.IsNotExist(err) {
			t.Fatalf("leftover staging file remains: %s", leftover)
		}
	}
}

func TestEnsureGeoDataFreshCheckOnlyAndAutoUpdate(t *testing.T) {
	dir := t.TempDir()
	origSite := bytes.Repeat([]byte("V1SITE00"), (600*1024)/8)
	origIP := makeFakeGeoIP(600*1024, '1')
	if err := os.WriteFile(filepath.Join(dir, "geosite.dat"), origSite, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "geoip.metadb"), origIP, 0o644); err != nil {
		t.Fatal(err)
	}

	if !GeoAutoCheckDue(dir) {
		t.Fatal("empty dir without geo-auto.json should report GeoAutoCheckDue=true")
	}

	v2Site := bytes.Repeat([]byte("V2SITE00"), (600*1024)/8)
	v2IP := makeFakeGeoIP(600*1024, '2')
	var getCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && r.URL.Path == "/geoip.metadb" {
			w.Header().Set("ETag", `"v2"`)
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(v2IP)))
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method == http.MethodGet {
			getCount.Add(1)
			switch r.URL.Path {
			case "/geosite.dat":
				w.Header().Set("Content-Length", fmt.Sprintf("%d", len(v2Site)))
				_, _ = w.Write(v2Site)
				return
			case "/geoip.metadb":
				w.Header().Set("Content-Length", fmt.Sprintf("%d", len(v2IP)))
				_, _ = w.Write(v2IP)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	prevValidator := geoValidator
	geoValidator = func(string) error { return nil }
	defer func() {
		geoValidator = prevValidator
		InvalidateGeoValidCache()
	}()
	InvalidateGeoValidCache()

	mirrors := []geoMirror{{Label: "test-cdn", Base: srv.URL + "/"}}
	client := srv.Client()
	// Ensure our server URL is used through ensureGeoDataFreshWithMirrors with empty proxyAddr.
	_ = client

	updated, hasUpdate, err := ensureGeoDataFreshWithMirrors(context.Background(), dir, "", mirrors, true, nil)
	if err != nil {
		t.Fatalf("checkOnly update failed: %v", err)
	}
	if updated || !hasUpdate {
		t.Fatalf("checkOnly returned updated=%v hasUpdate=%v, want false/true", updated, hasUpdate)
	}
	if getCount.Load() != 0 {
		t.Fatalf("checkOnly unexpectedly issued %d GET requests", getCount.Load())
	}
	gotSite, _ := os.ReadFile(filepath.Join(dir, "geosite.dat"))
	if !bytes.Equal(gotSite, origSite) {
		t.Fatal("checkOnly modified geosite.dat while active session deferred update")
	}

	updated, hasUpdate, err = ensureGeoDataFreshWithMirrors(context.Background(), dir, "", mirrors, false, nil)
	if err != nil {
		t.Fatalf("apply update failed: %v", err)
	}
	if !updated || hasUpdate {
		t.Fatalf("apply update returned updated=%v hasUpdate=%v, want true/false", updated, hasUpdate)
	}
	if getCount.Load() != 2 {
		t.Fatalf("apply update issued %d GET requests, want 2", getCount.Load())
	}
	gotSite, _ = os.ReadFile(filepath.Join(dir, "geosite.dat"))
	gotIP, _ := os.ReadFile(filepath.Join(dir, "geoip.metadb"))
	if !bytes.Equal(gotSite, v2Site) || !bytes.Equal(gotIP, v2IP) {
		t.Fatal("applied update did not replace database contents")
	}
	if GeoAutoCheckDue(dir) {
		t.Fatal("GeoAutoCheckDue still true immediately after successful auto-update")
	}

	getCount.Store(0)
	updated, hasUpdate, err = ensureGeoDataFreshWithMirrors(context.Background(), dir, "", mirrors, false, nil)
	if err != nil {
		t.Fatalf("repeat check failed: %v", err)
	}
	if updated || hasUpdate {
		t.Fatalf("repeat check with same ETag returned updated=%v hasUpdate=%v, want false/false", updated, hasUpdate)
	}
	if getCount.Load() != 0 {
		t.Fatalf("repeat check with matching ETag issued %d GET requests, want 0", getCount.Load())
	}
}
