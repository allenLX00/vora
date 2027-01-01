package main

import (
	"testing"
	"time"
)

// Guards the field-tuned probe/handshake budgets taken from the v4.6.6
// portable log (351 lines, 5 unwanted graded recoveries in ~35 minutes).
func TestV467HealthAndRelayBudgets(t *testing.T) {
	if healthInitialProbeBudget < 4*time.Second || healthInitialProbeBudget >= probeBudget {
		t.Fatalf("healthInitialProbeBudget=%v must be >=4s and < probeBudget=%v", healthInitialProbeBudget, probeBudget)
	}
	if healthConfirmProbeBudget < 3*time.Second || healthConfirmProbeBudget >= healthInitialProbeBudget {
		t.Fatalf("healthConfirmProbeBudget=%v must be >=3s and < initial=%v", healthConfirmProbeBudget, healthInitialProbeBudget)
	}
	if healthProbeHedge < 500*time.Millisecond {
		t.Fatalf("healthProbeHedge=%v races all probe sources on every check", healthProbeHedge)
	}
	if l1OpenVPNWarmupWindow < 12*time.Second || openvpnWarmupFastWindow < 12*time.Second {
		t.Fatalf("handshake windows below measured 7-10s relay handshake with headroom: l1=%v fast=%v",
			l1OpenVPNWarmupWindow, openvpnWarmupFastWindow)
	}
	if openvpnWarmupFastWindow > openvpnWarmupWindow || openvpnWarmupReqTimeout < openvpnWarmupFastWindow {
		t.Fatalf("warmup windows inconsistent: fast=%v cold=%v req=%v",
			openvpnWarmupFastWindow, openvpnWarmupWindow, openvpnWarmupReqTimeout)
	}
	if openvpnMinBps != 150*1024 {
		t.Fatalf("openvpnMinBps floor must stay at 150 KiB/s, got %d KiB/s", openvpnMinBps/1024)
	}
}
