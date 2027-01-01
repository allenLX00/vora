package main

import "testing"

func TestNextAlternateBasePrefersUnprovenBase(t *testing.T) {
	cands := []cachedEndpoint{
		{Endpoint: "base-a:2408"},
		{Endpoint: "base-b:2408"},
		{Endpoint: "base-c:2408"},
	}
	proven := map[string]bool{"base-a:2408": true, "base-b:2408": true}
	got, ok := nextAlternateBase(cands, "base-a:2408", map[string]bool{}, proven)
	if !ok || got.Endpoint != "base-c:2408" {
		t.Fatalf("nextAlternateBase = (%q, %v), want base-c:2408", got.Endpoint, ok)
	}
}

func TestNextAlternateBaseFallsBackToProvenAndSkipsDead(t *testing.T) {
	cands := []cachedEndpoint{
		{Endpoint: "base-a:2408"},
		{Endpoint: "base-b:2408"},
		{Endpoint: "base-c:2408"},
	}
	proven := map[string]bool{"base-a:2408": true, "base-b:2408": true}
	dead := map[string]bool{"base-c:2408": true}
	got, ok := nextAlternateBase(cands, "base-a:2408", dead, proven)
	if !ok || got.Endpoint != "base-b:2408" {
		t.Fatalf("nextAlternateBase = (%q, %v), want base-b:2408", got.Endpoint, ok)
	}
}

func TestMoveBaseToFrontKeepsOtherOrder(t *testing.T) {
	cands := []cachedEndpoint{
		{Endpoint: "base-a:2408"},
		{Endpoint: "base-b:2408"},
		{Endpoint: "base-c:2408"},
	}
	moveBaseToFront(cands, "base-c:2408")
	want := []string{"base-c:2408", "base-a:2408", "base-b:2408"}
	for i, w := range want {
		if cands[i].Endpoint != w {
			t.Fatalf("cands[%d] = %q, want %q", i, cands[i].Endpoint, w)
		}
	}
}

func TestOpenVPNConnectAttemptsCoverSeveralBases(t *testing.T) {
	if openvpnMaxAttempts < 8 {
		t.Fatalf("openvpnMaxAttempts = %d, want at least 8", openvpnMaxAttempts)
	}
	if openvpnBaseRotateAfter < 2 || openvpnBaseRotateAfter > openvpnMaxAttempts {
		t.Fatalf("openvpnBaseRotateAfter = %d out of range", openvpnBaseRotateAfter)
	}
}
