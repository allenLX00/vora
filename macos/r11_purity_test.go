package main

import (
	"fmt"
	"github.com/xhwarp/warp-client/internal/purity"
	"strings"
	"testing"
	"time"
)

// Full application tests: require the upstream Go toolchain and modules.
func TestR11PurityRouteRules(t *testing.T) {
	for _, mode := range []string{modeGlobal, modeBypass, modeBlacklist, modeCustom} {
		rules := routeRules(options{proxyMode: mode, domainDirect: []string{"my.ippure.com"}}, "EXIT")
		if len(rules) < 2 || rules[0] != "DOMAIN,api-ipv4.ip.sb,EXIT" || rules[1] != "DOMAIN,my.ippure.com,EXIT" {
			t.Fatalf("%s: %v", mode, rules)
		}
	}
	if len(routeRules(options{proxyMode: modeDirect}, "EXIT")) != 0 {
		t.Fatal("DIRECT must remain direct")
	}
}
func TestR11SampleSameCountryFreshTCP(t *testing.T) {
	var nodes []vpnGateNode
	for i := 0; i < 25; i++ {
		nodes = append(nodes, vpnGateNode{IP: fmt.Sprintf("192.0.2.%d", i+1), Port: 443, Proto: "tcp", CountryShort: "JP", Profile: "fixture", LatencyMS: 999, MeasuredBps: 99, Class: "residential"})
	}
	nodes = append(nodes, vpnGateNode{IP: "198.51.100.1", Port: 443, Proto: "tcp", CountryShort: "US", Profile: "fixture"})
	nodes = append(nodes, nodes[0])
	out := r11GateSample(nodes, "JP", nil, "", time.Now())
	if len(out) != purity.ProbePoolLimit {
		t.Fatal(len(out))
	}
	seen := map[string]bool{}
	for _, n := range out {
		if n.CountryShort != "JP" || n.LatencyMS != 0 || n.MeasuredBps != 0 || seen[n.id()] {
			t.Fatalf("%+v", n)
		}
		seen[n.id()] = true
	}
}
func TestR11LiveLabelRejectsOtherExit(t *testing.T) {
	v := 3
	s := clientState{Connected: true, ExitIP: "192.0.2.1", ExitPurity: &purity.Live{IP: "192.0.2.1", Score: &v}}
	if !strings.Contains(s.r11PurityLabel(), "3%") {
		t.Fatal(s.r11PurityLabel())
	}
	s.ExitIP = "192.0.2.2"
	if s.r11PurityLabel() != "IPPure 未测" {
		t.Fatal(s.r11PurityLabel())
	}
}

func TestR11CachedVetoAndDistinctTopUp(t *testing.T) {
	now := time.Now()
	var nodes []vpnGateNode
	for i := 1; i <= 30; i++ {
		nodes = append(nodes, vpnGateNode{
			IP: fmt.Sprintf("192.0.2.%d", i), Port: 443, Proto: "tcp", CountryShort: "JP", Profile: "fixture",
		})
	}
	cache := &purity.Cache{
		FFraud: map[string]purity.ScoreEntry{
			nodes[0].IP: {Score: purity.FFraudThreshold + 1, At: now},
			nodes[1].IP: {Score: purity.FFraudThreshold, At: now},
			nodes[2].IP: {Score: purity.FFraudThreshold + 1, At: now.Add(-purity.CacheTTL - time.Second)},
		},
		IPure: map[string]purity.LevelEntry{
			nodes[1].IP: {Level: "risky", At: now},
		},
	}
	nodes = append(nodes, nodes[3])
	pool := r11UntriedNodes(nodes, nil, cache, now)
	first := r11GateSample(pool, "JP", nil, nodes[0].id(), now)
	more := r11UntriedNodes(pool, first, cache, now)
	second := r11GateSample(more, "JP", nil, "", now)
	if len(first) != purity.ProbePoolLimit || len(second) != 28-purity.ProbePoolLimit {
		t.Fatalf("batches %d and %d", len(first), len(second))
	}
	seen := map[string]bool{}
	for _, n := range append(first, second...) {
		if seen[n.id()] || n.id() == nodes[0].id() || n.id() == nodes[1].id() {
			t.Fatalf("duplicate or cached veto: %s", n.id())
		}
		seen[n.id()] = true
	}
	if !seen[nodes[2].id()] {
		t.Fatal("expired score excluded a candidate")
	}
}

func TestR11HistoryAndCooldownBeforeLatency(t *testing.T) {
	now := time.Now()
	nodes := make([]vpnGateNode, 5)
	for i := range nodes {
		nodes[i] = vpnGateNode{IP: fmt.Sprintf("192.0.2.%d", i+1), Port: 443, LatencyMS: int64(i + 1)}
	}
	nodes[0].MeasuredBps = openvpnMinBps - 1
	nodes[2].MeasuredBps = openvpnMinBps * 2
	nodes[3].MeasuredBps = openvpnMinBps
	nodes[4].MeasuredBps = openvpnMinBps * 4
	last := nodes[3].id()
	failed := map[string]time.Time{nodes[4].id(): now.Add(-time.Minute)}
	r11RankRelays(nodes, failed, last, &purity.Cache{}, now)
	for i, want := range []int64{4, 3, 2, 1, 5} {
		if nodes[i].LatencyMS != want {
			t.Fatalf("index %d: got %d expected %d", i, nodes[i].LatencyMS, want)
		}
	}
}
