package main

import "testing"

func TestBuildOpenVPNAttemptPairsAutomaticBalancesUnderlayAndRelay(t *testing.T) {
	cands := []cachedEndpoint{{Endpoint: "warp-a"}, {Endpoint: "warp-b"}, {Endpoint: "warp-c"}}
	got := buildOpenVPNAttemptPairs(cands, 4, false)
	want := []struct {
		endpoint string
		relay    int
	}{
		{"warp-a", 0}, {"warp-a", 1}, {"warp-a", 2}, {"warp-b", 3},
		{"warp-b", 0}, {"warp-b", 1}, {"warp-b", 2}, {"warp-c", 3},
		{"warp-c", 0}, {"warp-c", 1}, {"warp-c", 2}, {"warp-a", 3},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d pairs, want %d", len(got), len(want))
	}
	for i, pair := range got {
		if pair.ce.Endpoint != want[i].endpoint || pair.idx != want[i].relay {
			t.Fatalf("pair[%d] = (%s,%d), want (%s,%d)", i, pair.ce.Endpoint, pair.idx, want[i].endpoint, want[i].relay)
		}
	}
}

func TestBuildOpenVPNAttemptPairsPinnedTriesPinnedRelayAcrossAllUnderlaysFirst(t *testing.T) {
	cands := []cachedEndpoint{{Endpoint: "warp-a"}, {Endpoint: "warp-b"}}
	got := buildOpenVPNAttemptPairs(cands, 3, true)
	want := []struct {
		endpoint string
		relay    int
	}{
		{"warp-a", 0}, {"warp-b", 0},
		{"warp-a", 1}, {"warp-b", 1},
		{"warp-a", 2}, {"warp-b", 2},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d pairs, want %d", len(got), len(want))
	}
	for i, pair := range got {
		if pair.ce.Endpoint != want[i].endpoint || pair.idx != want[i].relay {
			t.Fatalf("pair[%d] = (%s,%d), want (%s,%d)", i, pair.ce.Endpoint, pair.idx, want[i].endpoint, want[i].relay)
		}
	}
}

func TestOpenVPNAutoSpendsFirstRoundOnDistinctRelays(t *testing.T) {
	bases := []cachedEndpoint{{Endpoint: "a"}, {Endpoint: "b"}, {Endpoint: "c"}}
	for count := 1; count <= 16; count++ {
		got := buildOpenVPNAttemptPairs(bases, count, false)
		seen := map[string]map[int]bool{}
		for i, p := range got {
			if i < count && p.idx != i {
				t.Fatalf("count %d, first pass at %d tried %d", count, i, p.idx)
			}
			if seen[p.ce.Endpoint] == nil {
				seen[p.ce.Endpoint] = map[int]bool{}
			}
			if seen[p.ce.Endpoint][p.idx] || p.idx < 0 || p.idx >= count {
				t.Fatalf("invalid pair %v", p)
			}
			seen[p.ce.Endpoint][p.idx] = true
		}
		for _, b := range bases {
			if len(seen[b.Endpoint]) != count {
				t.Fatalf("missing fallback on %s", b.Endpoint)
			}
		}
	}
}
