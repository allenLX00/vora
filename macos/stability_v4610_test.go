package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

func TestHealthLivenessProbeAccepts204WithoutExitIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	st, err := raceHealthProbe(context.Background(), &http.Client{Timeout: time.Second}, []string{srv.URL}, 0, time.Second)
	if err != nil {
		t.Fatalf("raceHealthProbe(204) error = %v", err)
	}
	if st.ExitIP != "" {
		t.Fatalf("204 probe unexpectedly returned exit IP %q", st.ExitIP)
	}
}

func TestHealthLivenessSourcesStartWithLightweightEndpoints(t *testing.T) {
	if len(healthLivenessSources) < 3 {
		t.Fatalf("healthLivenessSources = %v, want at least three sources", healthLivenessSources)
	}
	if healthLivenessSources[0] != "http://api.ipify.org" {
		t.Fatalf("first health source = %q, want plain HTTP IP echo", healthLivenessSources[0])
	}
	if healthLivenessSources[1] != "https://speed.cloudflare.com/meta" {
		t.Fatalf("second health source = %q, want HTTPS metadata IP fallback", healthLivenessSources[1])
	}
	if healthLivenessSources[2] != "http://www.gstatic.com/generate_204" {
		t.Fatalf("third health source = %q, want lightweight generate_204 last resort", healthLivenessSources[2])
	}
}

func TestR11SampleWithEvidenceReservesRecentSuccess(t *testing.T) {
	now := time.Now()
	nodes := make([]vpnGateNode, 0, 40)
	for i := 1; i <= 40; i++ {
		nodes = append(nodes, vpnGateNode{
			HostName:     fmt.Sprintf("volunteer-%d", i),
			IP:           fmt.Sprintf("198.51.100.%d", i),
			Port:         443,
			Proto:        "tcp",
			CountryShort: "JP",
			Profile:      "client\ndev tun\nproto tcp\n",
		})
	}
	target := nodes[35]
	history := map[string]vpnGateHistoryEntry{
		target.id(): {Successes: 1, LastSuccessAt: now.Add(-10 * time.Minute)},
	}
	pool := r11SampleWithEvidence(nodes, "JP", nil, "", now, nil, history)
	if len(pool) > purity.ProbePoolLimit {
		t.Fatalf("pool length = %d, want <= %d", len(pool), purity.ProbePoolLimit)
	}
	for _, n := range pool {
		if n.id() == target.id() {
			return
		}
	}
	t.Fatalf("recently successful relay %s was not reserved in the probe pool", target.id())
}
