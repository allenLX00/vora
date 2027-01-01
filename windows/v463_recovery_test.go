package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
	"github.com/xhwarp/warp-client/internal/purity"
)

func TestPurityCachePersistsFFraudAndIPure(t *testing.T) {
	now := time.Now()
	c := &purity.Cache{}
	score := 40
	c.RememberFFraud("118.241.5.212", &score, now)
	c.RememberIPure("198.51.100.7", purity.Level("risky"), now)
	if !purityCacheRejectsIP(c, "118.241.5.212", now) {
		t.Fatal("expected FFraud 40 exit to be rejected by purityCacheRejectsIP")
	}
	if !purityCacheRejectsIP(c, "198.51.100.7", now) {
		t.Fatal("expected high-risk IPure exit to be rejected by purityCacheRejectsIP")
	}
	clean := 3
	c.RememberFFraud("203.0.113.10", &clean, now)
	if purityCacheRejectsIP(c, "203.0.113.10", now) {
		t.Fatal("clean exit was unexpectedly rejected")
	}
}

func TestRankVPNGateRecoveryFiltersAndPrioritizes(t *testing.T) {
	now := time.Now()
	dirty := vpnGateNode{IP: "198.51.100.1", Port: 443, Proto: "tcp", CountryShort: "JP", Profile: "p"}
	udpNode := vpnGateNode{IP: "198.51.100.2", Port: 1194, Proto: "udp", CountryShort: "JP", Profile: "p"}
	flaky := vpnGateNode{IP: "198.51.100.3", Port: 443, Proto: "tcp", CountryShort: "JP", Profile: "p"}
	reliable := vpnGateNode{IP: "198.51.100.4", Port: 443, Proto: "tcp", CountryShort: "JP", Profile: "p"}
	excluded := vpnGateNode{IP: "198.51.100.5", Port: 443, Proto: "tcp", CountryShort: "JP", Profile: "p"}
	abroad := vpnGateNode{IP: "198.51.100.6", Port: 443, Proto: "tcp", CountryShort: "US", Profile: "p"}

	cache := &purity.Cache{
		FFraud: map[string]purity.ScoreEntry{
			dirty.IP:    {Score: 40, At: now},
			reliable.IP: {Score: 2, At: now},
			flaky.IP:    {Score: 2, At: now},
		},
	}
	history := map[string]vpnGateHistoryEntry{
		reliable.id(): {Successes: 5, Failures: 0, LastSuccessAt: now.Add(-5 * time.Minute)},
		flaky.id():    {Successes: 1, Failures: 4, LastFailAt: now.Add(-20 * time.Minute)},
	}
	speeds := map[string]int64{
		reliable.id(): openvpnMinBps + 50*1024,
		flaky.id():    openvpnMinBps + 50*1024,
	}

	got, fellBack := rankVPNGateRecovery(
		[]vpnGateNode{abroad, dirty, udpNode, flaky, excluded, reliable},
		"JP", "", excluded.id(), nil, cache, speeds, history, now, 10,
	)
	if fellBack {
		t.Fatal("unexpected abroad fallback while JP candidates exist")
	}
	for _, n := range got {
		if n.id() == dirty.id() {
			t.Fatal("dirty node leaked into recovery candidates")
		}
		if n.id() == excluded.id() {
			t.Fatal("excluded L1 node was not skipped")
		}
		if n.CountryShort != "JP" {
			t.Fatalf("unexpected non-JP relay %s", n.id())
		}
	}
	if len(got) < 3 || got[0].id() != reliable.id() || got[len(got)-1].id() != udpNode.id() {
		t.Fatalf("unexpected recovery order: %+v", got)
	}
}

func TestNextRecoveryPairSticksToProvenBase(t *testing.T) {
	bases := []cachedEndpoint{{Endpoint: "base-a:2408"}, {Endpoint: "base-b:2408"}}
	relays := []vpnGateNode{
		{IP: "198.51.100.1", Port: 443, CountryShort: "JP", Profile: "p"},
		{IP: "198.51.100.2", Port: 443, CountryShort: "JP", Profile: "p"},
		{IP: "198.51.100.3", Port: 443, CountryShort: "JP", Profile: "p"},
		{IP: "198.51.100.4", Port: 443, CountryShort: "JP", Profile: "p"},
	}
	proven := map[string]bool{"base-a:2408": true}
	deadBases := map[string]bool{}
	deadRelays := map[string]bool{relays[0].id(): true, relays[1].id(): true, relays[2].id(): true}
	tried := map[string]bool{}

	ce, idx, ok := nextRecoveryPair(bases, relays, proven, deadBases, deadRelays, tried)
	if !ok || ce.Endpoint != "base-a:2408" || idx != 3 {
		t.Fatalf("expected proven base-a with relay 3, got (%s, %d, %v)", ce.Endpoint, idx, ok)
	}
}

func TestHealthProbeUsesFastConfirmIntervals(t *testing.T) {
	if healthInitialProbeBudget >= probeBudget {
		t.Fatalf("expected healthInitialProbeBudget (%v) < probeBudget (%v)", healthInitialProbeBudget, probeBudget)
	}
	if healthConfirmProbeBudget >= healthInitialProbeBudget {
		t.Fatalf("expected healthConfirmProbeBudget (%v) < healthInitialProbeBudget (%v)", healthConfirmProbeBudget, healthInitialProbeBudget)
	}
	confirmWindow := 2 * (healthRetryInterval + healthConfirmProbeBudget)
	if confirmWindow > 10*time.Second {
		t.Fatalf("two confirmation probes exceed 10s target: %v", confirmWindow)
	}
}

func TestDiagLogWritesMillisecondTimestamp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", dir)
	appendDiagLog("stage", "hello ms")
	raw, err := os.ReadFile(filepath.Join(dir, "xehn.log"))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(raw))
	if !strings.Contains(line, "[stage] hello ms") || !strings.Contains(line, ".") {
		t.Fatalf("unexpected diag line: %q", line)
	}
}

func TestCoreReloadAndCloseConnections(t *testing.T) {
	var gotPath string
	var closed bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/configs" && r.URL.Query().Get("force") == "true":
			var body struct {
				Path string `json:"path"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotPath = body.Path
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/connections":
			closed = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	if err := core.ReloadConfigContext(context.Background(), port, cfg); err != nil {
		t.Fatalf("ReloadConfigContext failed: %v", err)
	}
	if gotPath != cfg {
		t.Fatalf("reload path = %q, want %q", gotPath, cfg)
	}
	if err := core.CloseAllConnectionsContext(context.Background(), port); err != nil {
		t.Fatalf("CloseAllConnectionsContext failed: %v", err)
	}
	if !closed {
		t.Fatal("expected DELETE /connections to be called")
	}
}
