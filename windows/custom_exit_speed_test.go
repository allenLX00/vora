package main

import (
	"testing"
	"time"
)

func TestOrderCustomExitBasesSpeedFirst(t *testing.T) {
	cands := []cachedEndpoint{
		{Endpoint: "base-b:2408"},
		{Endpoint: "base-c:2408"},
		{Endpoint: "base-a:2408"},
	}
	speeds := map[string]int64{
		"base-a:2408": 500 * 1024,
		"base-b:2408": 100 * 1024,
	}
	got := orderCustomExitBases(cands, speeds)
	want := []string{"base-a:2408", "base-b:2408", "base-c:2408"}
	for i, w := range want {
		if got[i].Endpoint != w {
			t.Fatalf("ordered[%d] = %q, want %q (all=%v)", i, got[i].Endpoint, w, got)
		}
	}
	// Input order must not be mutated.
	if cands[0].Endpoint != "base-b:2408" {
		t.Fatalf("orderCustomExitBases mutated input: %v", cands)
	}
}

func TestOrderCustomExitBasesRawWarpSpeedIsPrimary(t *testing.T) {
	cands := []cachedEndpoint{
		{Endpoint: "raw-slow:2408", Speed: 5},
		{Endpoint: "raw-unknown:2408", Speed: 0},
		{Endpoint: "raw-fast:2408", Speed: 10},
	}
	// The custom-exit history must not override a measured raw WARP ranking.
	exitSpeeds := map[string]int64{
		"raw-slow:2408":    9000 * 1024,
		"raw-unknown:2408": 8000 * 1024,
	}
	got := orderCustomExitBases(cands, exitSpeeds)
	want := []string{"raw-fast:2408", "raw-slow:2408", "raw-unknown:2408"}
	for i, w := range want {
		if got[i].Endpoint != w {
			t.Fatalf("ordered[%d] = %q, want %q (all=%v)", i, got[i].Endpoint, w, got)
		}
	}
}

func TestCustomExitBaseSpeedMemoryIsPerProxy(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	exit, err := parseCustomExitProxy("socks5://user:pass@198.51.100.7:1080")
	if err != nil {
		t.Fatal(err)
	}
	other, err := parseCustomExitProxy("http://user:pass@198.51.100.8:8080")
	if err != nil {
		t.Fatal(err)
	}
	recordCustomExitBaseSpeed(customExitBaseSpeedKey("base-a:2408", exit), 500*1024)
	recordCustomExitBaseSpeed(customExitBaseSpeedKey("base-b:2408", exit), 100*1024)
	recordCustomExitBaseSpeed(customExitBaseSpeedKey("base-a:2408", other), 900*1024)

	got := customExitBaseSpeedsForExit(exit, time.Now())
	if len(got) != 2 || got["base-a:2408"] != 500*1024 || got["base-b:2408"] != 100*1024 {
		t.Fatalf("speeds for exit = %v", got)
	}
	otherGot := customExitBaseSpeedsForExit(other, time.Now())
	if len(otherGot) != 1 || otherGot["base-a:2408"] != 900*1024 {
		t.Fatalf("speeds for other exit = %v", otherGot)
	}
}

func TestCustomExitSpeedProbeIsLargerThanPlainWarp(t *testing.T) {
	if customExitSpeedProbeBytes <= verifyPayloadBytes {
		t.Fatalf("custom exit probe bytes %d must exceed plain-WARP probe %d", customExitSpeedProbeBytes, verifyPayloadBytes)
	}
	if customExitSpeedProbeTimeout <= verifyPayloadTimeout {
		t.Fatalf("custom exit probe timeout %v must exceed plain-WARP timeout %v", customExitSpeedProbeTimeout, verifyPayloadTimeout)
	}
}

func TestCustomExitAttemptPlanRetriesFastestBase(t *testing.T) {
	one := []cachedEndpoint{{Endpoint: "a:2408"}}
	if plan := customExitAttemptPlan(one); len(plan) != customExitSpeedAttempts || plan[0].Endpoint != "a:2408" || plan[2].Endpoint != "a:2408" {
		t.Fatalf("one-base plan = %v", plan)
	}
	two := []cachedEndpoint{{Endpoint: "a:2408"}, {Endpoint: "b:2408"}}
	plan2 := customExitAttemptPlan(two)
	if len(plan2) != customExitSpeedAttempts || plan2[0].Endpoint != "a:2408" || plan2[1].Endpoint != "b:2408" || plan2[2].Endpoint != "a:2408" {
		t.Fatalf("two-base plan = %v", plan2)
	}
	many := []cachedEndpoint{{Endpoint: "a:2408"}, {Endpoint: "b:2408"}, {Endpoint: "c:2408"}, {Endpoint: "d:2408"}}
	plan3 := customExitAttemptPlan(many)
	if len(plan3) != customExitSpeedAttempts || plan3[2].Endpoint != "c:2408" {
		t.Fatalf("many-base plan = %v", plan3)
	}
}
