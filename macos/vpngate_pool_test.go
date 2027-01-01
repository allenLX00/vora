package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

func directoryFixture(i int) vpnGateNode {
	return vpnGateNode{
		IP: fmt.Sprintf("10.20.%d.%d", i/250, i%250+1), Port: 443, Proto: "tcp",
		Profile: "fixture", CountryShort: "JP", Score: i + 1,
	}
}

func TestVPNGateRetainsUniqueProfilesAcrossRefreshes(t *testing.T) {
	now := time.Now()
	old := vpnGateCacheFile{At: now.Add(-time.Hour)}
	for i := 0; i < 600; i++ {
		old.Nodes = append(old.Nodes, directoryFixture(i))
	}
	var incoming []vpnGateNode
	for i := 500; i < 1150; i++ {
		n := directoryFixture(i)
		n.Profile = "new"
		incoming = append(incoming, n, n)
	}
	nodes := mergeVPNGatePool(old, incoming, now, vpnGateMaxNodes)
	if len(nodes) != 1000 {
		t.Fatalf("got %d entries", len(nodes))
	}
	seen := map[string]bool{}
	fresh := 0
	for _, n := range nodes {
		if seen[n.dedupeKey()] {
			t.Fatal("duplicate profile")
		}
		seen[n.dedupeKey()] = true
		if n.Profile == "new" && n.ListedAt.Equal(now) {
			fresh++
		} else if !n.ListedAt.Equal(old.At) {
			t.Fatal("an old profile was renewed")
		}
	}
	if fresh != 650 {
		t.Fatalf("fresh profiles lost: %d", fresh)
	}
}

func TestVPNGateHistoryExpiresAndTransportIsDistinct(t *testing.T) {
	now := time.Now()
	a, b := directoryFixture(1), directoryFixture(2)
	udp := a
	udp.Proto = "udp"
	a.ListedAt = now.Add(-vpnGateCacheTTL)
	b.ListedAt = now.Add(-vpnGateCacheTTL + time.Minute)
	old := vpnGateCacheFile{At: now, Nodes: []vpnGateNode{a, b}}
	nodes := mergeVPNGatePool(old, []vpnGateNode{udp}, now, 10)
	if len(nodes) != 2 || nodes[0].Proto != "udp" || nodes[1].IP != b.IP {
		t.Fatalf("unexpected retention: %d", len(nodes))
	}
	next := vpnGateCacheFile{At: now, Nodes: nodes}
	nodes = mergeVPNGatePool(next, []vpnGateNode{a}, now.Add(time.Minute), 10)
	if len(nodes) != 2 || nodes[0].Proto != "tcp" || nodes[1].Proto != "udp" {
		t.Fatal("old entry renewed or different transports collapsed")
	}
}

func TestVPNGateCommitFailureDoesNotReplaceCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pool.json")
	ctx := context.Background()
	if _, err := commitVPNGatePool(ctx, path, []vpnGateNode{directoryFixture(1)}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = commitVPNGatePool(ctx, path, nil); err == nil {
		t.Fatal("accepted empty response")
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = commitVPNGatePool(stopped, path, []vpnGateNode{directoryFixture(2)}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel returned %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("cache changed after failure: %v", err)
	}
}

func TestVPNGateConcurrentWritersKeepBothBatches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pool.json")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 2)
	for i := 1; i <= 2; i++ {
		go func(id int) {
			_, err := commitVPNGatePool(ctx, path, []vpnGateNode{directoryFixture(id)})
			done <- err
		}(i)
	}
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	body, err := os.ReadFile(path)
	var f vpnGateCacheFile
	if err != nil || json.Unmarshal(body, &f) != nil || len(f.Nodes) != 2 {
		t.Fatalf("concurrent merge lost nodes: %v", err)
	}
}

func TestVPNGatePayloadBoundary(t *testing.T) {
	if b, err := readVPNGatePayloadLimit(strings.NewReader("abcd"), 4); err != nil || string(b) != "abcd" {
		t.Fatal("exact limit rejected")
	}
	if b, err := readVPNGatePayloadLimit(strings.NewReader("abcde"), 4); err == nil || len(b) != 0 {
		t.Fatal("partial CSV accepted")
	}
}

func TestVPNGateRefreshIntervalsAndCooldown(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		age, sinceAttempt      time.Duration
		failures               int
		connected, urgent, due bool
	}{
		{14 * time.Minute, time.Hour, 0, false, false, false},
		{15 * time.Minute, time.Hour, 0, false, false, true},
		{9 * time.Minute, time.Hour, 0, true, false, false},
		{10 * time.Minute, time.Hour, 0, true, false, true},
		{time.Minute, time.Hour, 0, true, true, true},
		{time.Hour, time.Minute, 0, true, true, false},
		{time.Hour, 2 * time.Minute, 0, false, false, true},
		{time.Hour, 2 * time.Minute, 1, false, false, true},
		{time.Hour, 3 * time.Minute, 2, false, false, false},
		{time.Hour, 4 * time.Minute, 2, false, true, true},
		{time.Hour, 14 * time.Minute, 4, true, false, false},
		{time.Hour, 15 * time.Minute, 9, true, false, true},
	} {
		got := vpnGateRefreshDue(now, now.Add(-tc.age), now.Add(-tc.sinceAttempt), tc.failures, tc.connected, tc.urgent)
		if got != tc.due {
			t.Errorf("schedule %+v got %t", tc, got)
		}
	}
	for failures, want := range []time.Duration{
		2 * time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute,
	} {
		if got := vpnGateRetryBackoff(failures); got != want {
			t.Errorf("backoff after %d failures: %s, want %s", failures, got, want)
		}
	}
	if got := vpnGateRetryBackoff(1000); got != vpnGateIdleRefresh {
		t.Errorf("backoff is not capped: %s", got)
	}
}

func TestR11ExpandedDirectoryKeepsMeasuredAndDistinctRelays(t *testing.T) {
	now := time.Now()
	cache := &purity.Cache{}
	var nodes []vpnGateNode
	for i := 0; i < 1000; i++ {
		nodes = append(nodes, directoryFixture(i))
	}
	fast := nodes[37].id()
	speeds := map[string]int64{fast: openvpnMinBps + 1}
	seen := map[string]bool{}
	for batch := 0; batch < 3; batch++ {
		group := r11SampleWithHistory(nodes, "JP", nil, "", now, speeds)
		if len(group) != purity.ProbePoolLimit {
			t.Fatalf("batch %d has %d candidates", batch, len(group))
		}
		if batch == 0 && group[0].id() != fast {
			t.Fatal("fast relay dropped by sampling")
		}
		for _, n := range group {
			if seen[n.id()] {
				t.Fatal("same relay sampled twice")
			}
			seen[n.id()] = true
		}
		nodes = r11UntriedNodes(nodes, group, cache, now)
	}
	if len(seen) != 60 {
		t.Fatalf("sampled %d", len(seen))
	}
}
