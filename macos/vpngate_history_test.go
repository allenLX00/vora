package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

func TestPurityRejectionPersistsAcrossLoadAndMapsRelay(t *testing.T) {
	now := time.Now().UTC()
	c := &purity.Cache{}
	c.RememberVerdict("198.51.100.1", purity.Verdict{Reasons: []string{purity.ReasonNotResidential}}, now)
	c.RememberVerdict("198.51.100.2", purity.Verdict{Reasons: []string{purity.ReasonIPPureMissing}}, now)
	c.RememberVerdict("198.51.100.3", purity.Verdict{Reasons: []string{purity.ReasonIPMismatch, purity.ReasonIPPureScore}}, now)
	path := filepath.Join(t.TempDir(), "purity.json")
	if err := c.Save(path, now); err != nil {
		t.Fatal(err)
	}
	c = purity.Load(path, now.Add(time.Second))
	if !c.RejectedIP("198.51.100.1", now.Add(time.Second)) {
		t.Fatal("explicit rejection lost across file load")
	}
	for _, ip := range []string{"198.51.100.2", "198.51.100.3"} {
		if c.RejectedIP(ip, now.Add(time.Second)) {
			t.Fatal("missing or mismatched evidence persisted as rejection")
		}
	}
	n := vpnGateNode{IP: "203.0.113.1", Port: 443, Proto: "tcp", CountryShort: "JP", Profile: "p"}
	history := map[string]vpnGateHistoryEntry{n.id(): {LastExitIP: "198.51.100.1", LastExitAt: now}}
	if !knownBadRelay(c, history, n, now.Add(time.Second)) {
		t.Fatal("relay's actual rejected exit not recognized")
	}
	if c.RejectedIP("198.51.100.1", now.Add(purity.RejectionTTL+time.Second)) {
		t.Fatal("rejection did not expire")
	}
}

func TestVPNGateHistoryRecordAndReliability(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	recordVPNGateSuccess("JP-192.0.2.1-443", 3200)
	recordVPNGateSuccess("JP-192.0.2.1-443", 2800)
	rememberVPNGateExit("JP-192.0.2.1-443", "198.51.100.42")
	recordVPNGateFailure("JP-192.0.2.2-443")

	snap := vpnGateHistorySnapshot()
	good := snap["JP-192.0.2.1-443"]
	bad := snap["JP-192.0.2.2-443"]
	if good.Successes != 2 || good.LastConnectMS != 2800 || good.LastExitIP != "198.51.100.42" {
		t.Fatalf("unexpected good history entry: %+v", good)
	}
	if bad.Failures != 1 {
		t.Fatalf("unexpected bad history entry: %+v", bad)
	}
	now := time.Now()
	if vpnGateReliabilityScore(good, now) <= vpnGateReliabilityScore(bad, now) {
		t.Fatalf("expected reliable relay score > failing relay score")
	}
}

func TestHealthProbeAndRelayBudgets(t *testing.T) {
	if healthInitialProbeBudget < 4*time.Second || healthInitialProbeBudget >= probeBudget {
		t.Fatalf("healthInitialProbeBudget=%v out of bounds vs probeBudget=%v", healthInitialProbeBudget, probeBudget)
	}
	if healthConfirmProbeBudget < 3*time.Second || healthConfirmProbeBudget >= healthInitialProbeBudget {
		t.Fatalf("healthConfirmProbeBudget=%v out of bounds", healthConfirmProbeBudget)
	}
	if healthProbeHedge < 500*time.Millisecond {
		t.Fatalf("healthProbeHedge=%v too aggressive", healthProbeHedge)
	}
	if l1OpenVPNWarmupWindow < 12*time.Second || openvpnWarmupFastWindow < 12*time.Second {
		t.Fatalf("handshake windows too short: l1=%v fast=%v", l1OpenVPNWarmupWindow, openvpnWarmupFastWindow)
	}
	if openvpnMinBps != 150*1024 {
		t.Fatalf("openvpnMinBps=%d, want %d", openvpnMinBps, 150*1024)
	}
}
