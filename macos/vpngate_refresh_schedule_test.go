package main

import (
	"testing"
	"time"
)

func TestVPNGateScheduleAndFailureReset(t *testing.T) {
	now := time.Now()
	a := vpnGateRefreshSchedule{urgent: true}
	if a.due(now, now, false, false, false, false) || a.due(now, now, true, false, true, false) || a.due(now, now, true, true, false, true) {
		t.Fatal("automatic fetch while disabled, subscription offline or foreground active")
	}
	if !a.due(now, now, true, true, true, false) {
		t.Fatal("lost early request after connection")
	}
	for i, minutes := range []int{2, 4, 8, 15, 15} {
		if a.failed(now) != (i == 0) {
			t.Fatalf("failure log %d", i)
		}
		next := now.Add(time.Duration(minutes) * time.Minute)
		if a.due(next.Add(-time.Millisecond), now, true, true, false, false) || !a.due(next, now, true, true, false, false) {
			t.Fatalf("wrong retry interval %d", minutes)
		}
		now = next
	}
	a.succeeded()
	if a.urgent || a.failures != 0 || a.due(now.Add(9*time.Minute), now, true, true, false, false) || !a.due(now.Add(10*time.Minute), now, true, true, false, false) || !a.failed(now) {
		t.Fatal("success did not restore regular refresh and logging")
	}
	for _, port := range []int{-1, 0, 65536} {
		if _, ok := vpnGateDirectoryPort(true, port); ok {
			t.Fatalf("accepted unsafe connected port %d", port)
		}
	}
	if port, ok := vpnGateDirectoryPort(true, 7890); !ok || port != 7890 {
		t.Fatal("missing proxy")
	}
	if port, ok := vpnGateDirectoryPort(false, 7890); !ok || port != 0 {
		t.Fatal("stale port reused offline")
	}
}

