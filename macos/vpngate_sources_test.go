package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

func TestParseVPNGatePool(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	freshPayload, err := json.Marshal(vpnGateCacheFile{
		At: now.Add(-1 * time.Hour),
		Nodes: []vpnGateNode{
			{
				HostName:     "vpn-jp",
				IP:           "1.2.3.4",
				Port:         443,
				CountryLong:  "Japan",
				CountryShort: "JP",
				Profile:      "client\nproto tcp\nremote 1.2.3.4 443\n",
			},
			{
				HostName: "invalid-empty",
				IP:       "",
				Port:     443,
				Profile:  "client\n",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := parseVPNGatePool(freshPayload, now)
	if err != nil {
		t.Fatalf("parseVPNGatePool fresh: %v", err)
	}
	if len(nodes) != 1 || nodes[0].Proto != "tcp" {
		t.Fatalf("parsed nodes = %+v, want 1 node with Proto=tcp", nodes)
	}

	stalePayload, err := json.Marshal(vpnGateCacheFile{
		At: now.Add(-(vpnGateCloudPoolMaxAge + time.Minute)),
		Nodes: []vpnGateNode{
			{IP: "1.2.3.4", Port: 443, CountryShort: "JP", Profile: "proto tcp\n"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseVPNGatePool(stalePayload, now); err == nil {
		t.Fatal("parseVPNGatePool accepted pool older than 6h")
	}
}

func TestRaceVPNGateRoutes(t *testing.T) {
	now := time.Now()
	var (
		firstRoute    string
		firstCount    int
		slowCancelled atomic.Bool
	)
	routes := []vpnGateRoute{
		{
			Name: "fast",
			Fetch: func(context.Context) ([]vpnGateNode, error) {
				return []vpnGateNode{
					{HostName: "n1", IP: "1.1.1.10", Port: 443, CountryShort: "JP", Profile: "proto tcp\n", Score: 100, SeenAt: now.Add(-time.Minute)},
				}, nil
			},
		},
		{
			Name: "second",
			Fetch: func(context.Context) ([]vpnGateNode, error) {
				time.Sleep(40 * time.Millisecond)
				return []vpnGateNode{
					{HostName: "n1", IP: "1.1.1.10", Port: 443, CountryShort: "JP", Profile: "proto tcp\n", Score: 500, VerifiedClass: "residential", SeenAt: now},
					{HostName: "n2", IP: "2.2.2.20", Port: 443, CountryShort: "US", Profile: "proto tcp\n", Score: 200, SeenAt: now},
				}, nil
			},
		},
		{
			Name: "slow",
			Fetch: func(ctx context.Context) ([]vpnGateNode, error) {
				select {
				case <-ctx.Done():
					slowCancelled.Store(true)
					return nil, ctx.Err()
				case <-time.After(3 * time.Second):
					return []vpnGateNode{
						{HostName: "n3", IP: "3.3.3.30", Port: 443, CountryShort: "DE", Profile: "proto tcp\n"},
					}, nil
				}
			},
		},
	}

	merged, winners, err := raceVPNGateRoutes(context.Background(), routes, 120*time.Millisecond, func(first []vpnGateNode, route string) {
		firstCount = len(first)
		firstRoute = route
	})
	if err != nil {
		t.Fatalf("raceVPNGateRoutes: %v", err)
	}
	if firstRoute != "fast" || firstCount != 1 {
		t.Fatalf("onFirst got route=%q count=%d, want fast/1", firstRoute, firstCount)
	}
	// Give the cancelled slow goroutine a brief moment to observe ctx.Done().
	for i := 0; i < 20 && !slowCancelled.Load(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !slowCancelled.Load() {
		t.Fatal("slow route context was not cancelled after merge window")
	}
	if len(winners) != 2 {
		t.Fatalf("winners = %v, want 2 fast routes", winners)
	}
	if len(merged) != 2 {
		t.Fatalf("merged count = %d, want 2: %+v", len(merged), merged)
	}
	var gotN1 *vpnGateNode
	for i := range merged {
		if merged[i].IP == "1.1.1.10" {
			gotN1 = &merged[i]
		}
	}
	if gotN1 == nil || gotN1.Score != 500 || gotN1.VerifiedClass != "residential" {
		t.Fatalf("merged duplicate n1 = %+v, want richer Score=500 & VerifiedClass=residential", gotN1)
	}
}

func TestPortTierAndDemoteUDPRelays(t *testing.T) {
	tcp443 := vpnGateNode{IP: "1.1.1.1", Port: 443, Proto: "tcp", Profile: "proto tcp\n"}
	tcp80 := vpnGateNode{IP: "1.1.1.2", Port: 80, Proto: "tcp", Profile: "proto tcp\n"}
	tcp1234 := vpnGateNode{IP: "1.1.1.3", Port: 1234, Proto: "tcp", Profile: "proto tcp\n"}
	udp443 := vpnGateNode{IP: "1.1.1.4", Port: 443, Proto: "udp", Profile: "proto udp\n"}
	udp9999 := vpnGateNode{IP: "1.1.1.5", Port: 9999, Proto: "udp", Profile: "proto udp\n"}

	if !(vpnGatePortTier(tcp443) < vpnGatePortTier(tcp80) &&
		vpnGatePortTier(tcp80) < vpnGatePortTier(tcp1234) &&
		vpnGatePortTier(tcp1234) < vpnGatePortTier(udp443) &&
		udp9999.transport() == "udp" &&
		vpnGatePortTier(udp443) < vpnGatePortTier(udp9999)) {
		t.Fatalf("unexpected port tier ordering: %d %d %d %d %d",
			vpnGatePortTier(tcp443), vpnGatePortTier(tcp80), vpnGatePortTier(tcp1234),
			vpnGatePortTier(udp443), vpnGatePortTier(udp9999))
	}

	in := []vpnGateNode{udp443, tcp1234, udp9999, tcp443}
	got := demoteUDPRelays(in)
	gotIDs := []string{got[0].IP, got[1].IP, got[2].IP, got[3].IP}
	wantIDs := []string{"1.1.1.3", "1.1.1.1", "1.1.1.4", "1.1.1.5"}
	if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("demoteUDPRelays order = %v, want %v", gotIDs, wantIDs)
	}

	many := make([]vpnGateNode, 0, vpnGateMaxNodes+40)
	for i := 0; i < vpnGateMaxNodes+40; i++ {
		many = append(many, vpnGateNode{
			HostName:     fmt.Sprintf("vpn-%d", i),
			IP:           fmt.Sprintf("10.%d.%d.%d", (i>>16)&0xff, (i>>8)&0xff, i&0xff),
			Port:         443,
			Proto:        "tcp",
			CountryShort: "JP",
			Score:        i + 1,
			Profile:      "proto tcp\n",
		})
	}
	capped := capVPNGatePool(many, vpnGateMaxNodes)
	if len(capped) != vpnGateMaxNodes {
		t.Fatalf("capVPNGatePool len = %d, want %d (%d)", len(capped), vpnGateMaxNodes, vpnGateMaxNodes)
	}
}

func TestPinnedRelayRoundTrip(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	n := vpnGateNode{
		HostName:     "pinned-jp",
		IP:           "203.0.113.9",
		Port:         443,
		Proto:        "tcp",
		CountryLong:  "Japan",
		CountryShort: "JP",
		Profile:      "client\nproto tcp\nremote 203.0.113.9 443\n",
	}
	savePinnedRelay(n)

	got, ok := loadPinnedRelay()
	if !ok || got.id() != n.id() || got.Profile != n.Profile {
		t.Fatalf("loadPinnedRelay = (%+v, %v), want %s", got, ok, n.id())
	}

	other := []vpnGateNode{{HostName: "other", IP: "198.51.100.2", Port: 443, CountryShort: "US", Profile: "proto tcp\n"}}
	merged := withPinnedRelay(other, n.id())
	if len(merged) != 2 || merged[0].id() != n.id() {
		t.Fatalf("withPinnedRelay did not re-inject missing pinned relay at head: %+v", merged)
	}

	clearPinnedRelay()
	if _, ok := loadPinnedRelay(); ok {
		t.Fatal("clearPinnedRelay did not remove persisted pinned relay")
	}
}

func TestRicherVPNGateNodePreservesR11Purity(t *testing.T) {
	now := time.Now()
	ffScore := 5
	ppScore := 8
	obs := &purity.NodeObservation{
		RelayIP: "198.51.100.10",
		ExitIP:  "198.51.100.10",
		FFraud:  &ffScore,
		IPure:   purity.ParseLevel("clean"),
		IPPure:  &ppScore,
		At:      now.Add(-time.Minute),
	}
	a := vpnGateNode{
		IP:                "198.51.100.10",
		Port:              443,
		Proto:             "tcp",
		CountryShort:      "JP",
		Profile:           "proto tcp\n",
		Class:             "residential",
		VerifiedClass:     "residential",
		PurityObservation: obs,
		PurityView: purity.NodeView{
			FFraud: &purity.ScoreEntry{Score: 5, At: now.Add(-time.Minute)},
			IPure:  &purity.LevelEntry{Level: purity.ParseLevel("clean"), At: now.Add(-time.Minute)},
			IPPure: &purity.ScoreEntry{Score: 8, At: now.Add(-time.Minute)},
		},
		SeenAt: now.Add(-time.Minute),
	}
	b := vpnGateNode{
		IP:           "198.51.100.10",
		Port:         443,
		Proto:        "tcp",
		CountryShort: "JP",
		Profile:      "proto tcp\n",
		Score:        999,
		SeenAt:       now,
	}

	merged := richerVPNGateNode(a, b)
	if merged.VerifiedClass != "residential" {
		t.Fatalf("VerifiedClass = %q, want residential", merged.VerifiedClass)
	}
	if merged.PurityObservation != obs {
		t.Fatalf("PurityObservation was lost when merging fresher observation")
	}
	if merged.PurityView.FFraud == nil || merged.PurityView.IPure == nil || merged.PurityView.IPPure == nil {
		t.Fatalf("PurityView fields were lost on merge: %+v", merged.PurityView)
	}
	if merged.PurityView.FFraud.Score != 5 || merged.PurityView.IPure.Level != purity.ParseLevel("clean") || merged.PurityView.IPPure.Score != 8 {
		t.Fatalf("PurityView scores altered on merge: %+v", merged.PurityView)
	}
}
