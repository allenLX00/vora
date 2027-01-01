package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

func qclean(ip string) exitQuality {
	l := &purity.Live{IP: ip, Score: intPtr(7), Residential: boolPtr(true), Broadcast: boolPtr(false)}
	v := purity.Evaluate(l, intPtr(3), "clean", ip)
	return exitQuality{IP: ip, IPPure: l, FFraud: intPtr(3), IPure: "clean", Verdict: v}
}

func qdirty(ip string) exitQuality {
	l := &purity.Live{IP: ip, Score: intPtr(44), Residential: boolPtr(false), Broadcast: boolPtr(true)}
	v := purity.Evaluate(l, intPtr(44), "dangerous", ip)
	return exitQuality{IP: ip, IPPure: l, FFraud: intPtr(44), IPure: "dangerous", Verdict: v}
}

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

// scriptedLoop drives runPsiphonGateLoop with canned per-attempt behaviour.
type scriptedLoop struct {
	speeds      []int64 // per-attempt throughput; -1 = probe error
	qualities   []exitQuality
	restarts    []string // exit IP after each restart, in order
	restartsErr error
	measured    []string
	restarted   int
}

func (s *scriptedLoop) probeSpeed(_ context.Context) (int64, error) {
	i := s.restarted
	if i >= len(s.speeds) {
		return 200 * 1024, nil
	}
	if s.speeds[i] < 0 {
		return 0, errors.New("probe failed")
	}
	return s.speeds[i], nil
}

func (s *scriptedLoop) restart(_ context.Context) (string, error) {
	if s.restartsErr != nil {
		return "", s.restartsErr
	}
	s.restarted++
	if s.restarted-1 >= len(s.restarts) {
		return "", errors.New("no more scripted exits")
	}
	return s.restarts[s.restarted-1], nil
}

func (s *scriptedLoop) measure(_ context.Context, ip string) exitQuality {
	s.measured = append(s.measured, ip)
	i := s.restarted
	if i >= len(s.qualities) {
		return qclean(ip)
	}
	return s.qualities[i]
}

func TestGateLoopAcceptFirstTry(t *testing.T) {
	s := &scriptedLoop{speeds: []int64{300 * 1024}, qualities: []exitQuality{qclean("192.0.2.1")}}
	q, err := runPsiphonGateLoop(context.Background(), "192.0.2.1", gateLoopDeps{
		MinBps: 150 * 1024, MaxAttempts: 5, MaxSpeedRestarts: 1,
		Block: purity.NewBlocklist(10 * time.Minute), Logf: func(string) {},
		ProbeSpeed: s.probeSpeed, Restart: s.restart, Measure: s.measure,
	})
	if err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	if q.IP != "192.0.2.1" || !q.Verdict.Pass {
		t.Fatalf("wrong accepted quality: %+v", q)
	}
	if s.restarted != 0 {
		t.Fatalf("restarted %d times for a clean exit", s.restarted)
	}
}

func TestGateLoopDirtyThenCleanAcceptsSecond(t *testing.T) {
	s := &scriptedLoop{
		speeds:    []int64{300 * 1024, 300 * 1024},
		qualities: []exitQuality{qdirty("159.223.210.47"), qclean("192.0.2.9")},
		restarts:  []string{"192.0.2.9"},
	}
	q, err := runPsiphonGateLoop(context.Background(), "159.223.210.47", gateLoopDeps{
		MinBps: 150 * 1024, MaxAttempts: 5, MaxSpeedRestarts: 1,
		Block: purity.NewBlocklist(10 * time.Minute), Logf: func(string) {},
		ProbeSpeed: s.probeSpeed, Restart: s.restart, Measure: s.measure,
	})
	if err != nil {
		t.Fatalf("second-try accept failed: %v", err)
	}
	if q.IP != "192.0.2.9" || !q.Verdict.Pass {
		t.Fatalf("wrong accepted quality: %+v", q)
	}
	if len(s.measured) != 2 || s.measured[0] != "159.223.210.47" || s.measured[1] != "192.0.2.9" {
		t.Fatalf("measured = %v", s.measured)
	}
}

func TestGateLoopAllDirtyFailsWithUserMessage(t *testing.T) {
	s := &scriptedLoop{
		speeds:    []int64{300 * 1024, 300 * 1024, 300 * 1024},
		qualities: []exitQuality{qdirty("159.223.210.47"), qdirty("159.223.210.48"), qdirty("159.223.210.49")},
		restarts:  []string{"159.223.210.48", "159.223.210.49"},
	}
	_, err := runPsiphonGateLoop(context.Background(), "159.223.210.47", gateLoopDeps{
		MinBps: 150 * 1024, MaxAttempts: 3, MaxSpeedRestarts: 1,
		Block: purity.NewBlocklist(10 * time.Minute), Logf: func(string) {},
		ProbeSpeed: s.probeSpeed, Restart: s.restart, Measure: s.measure,
	})
	if err == nil {
		t.Fatal("all-dirty loop passed")
	}
	if !errors.Is(err, errGateExhausted) {
		t.Fatalf("error is not gate exhaustion: %v", err)
	}
	if !strings.Contains(err.Error(), gateAllFailedMessage) {
		t.Fatalf("error lacks the user-facing message: %v", err)
	}
}

func TestGateLoopSameDirtyIPNotReMeasured(t *testing.T) {
	s := &scriptedLoop{
		speeds:    []int64{300 * 1024, 300 * 1024, 300 * 1024},
		qualities: []exitQuality{qdirty("159.223.210.47")},
		restarts:  []string{"159.223.210.47", "159.223.210.47"},
	}
	_, err := runPsiphonGateLoop(context.Background(), "159.223.210.47", gateLoopDeps{
		MinBps: 150 * 1024, MaxAttempts: 3, MaxSpeedRestarts: 1,
		Block: purity.NewBlocklist(10 * time.Minute), Logf: func(string) {},
		ProbeSpeed: s.probeSpeed, Restart: s.restart, Measure: s.measure,
	})
	if !errors.Is(err, errGateExhausted) {
		t.Fatalf("expected gate exhaustion, got %v", err)
	}
	if len(s.measured) != 1 {
		t.Fatalf("same rejected IP measured %d times (want 1): %v", len(s.measured), s.measured)
	}
}

func TestGateLoopCancelStopsRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &scriptedLoop{
		speeds:    []int64{300 * 1024, 300 * 1024, 300 * 1024},
		qualities: []exitQuality{qdirty("159.223.210.47"), qdirty("159.223.210.48"), qdirty("159.223.210.49")},
		restarts:  []string{"159.223.210.48", "159.223.210.49"},
	}
	orig := s.restart
	restart := func(ctx context.Context) (string, error) {
		cancel()
		return orig(ctx)
	}
	_, err := runPsiphonGateLoop(ctx, "159.223.210.47", gateLoopDeps{
		MinBps: 150 * 1024, MaxAttempts: 5, MaxSpeedRestarts: 1,
		Block: purity.NewBlocklist(10 * time.Minute), Logf: func(string) {},
		ProbeSpeed: s.probeSpeed, Restart: restart, Measure: s.measure,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel did not stop the loop: %v", err)
	}
	if s.restarted != 1 {
		t.Fatalf("restarted %d times after cancel", s.restarted)
	}
}

func TestGateLoopSlowButCleanAcceptedAfterSpeedBudget(t *testing.T) {
	// A slow exit gets one speed restart; if the next exit is slow but
	// clean, the speed budget is spent and the clean exit is accepted.
	s := &scriptedLoop{
		speeds:    []int64{50 * 1024, 80 * 1024},
		qualities: []exitQuality{qclean("192.0.2.5")},
		restarts:  []string{"192.0.2.5"},
	}
	q, err := runPsiphonGateLoop(context.Background(), "192.0.2.1", gateLoopDeps{
		MinBps: 150 * 1024, MaxAttempts: 5, MaxSpeedRestarts: 1,
		Block: purity.NewBlocklist(10 * time.Minute), Logf: func(string) {},
		ProbeSpeed: s.probeSpeed, Restart: s.restart, Measure: s.measure,
	})
	if err != nil {
		t.Fatalf("slow-but-clean rejected: %v", err)
	}
	if q.IP != "192.0.2.5" || !q.Verdict.Pass {
		t.Fatalf("wrong accepted quality: %+v", q)
	}
	if s.restarted != 1 {
		t.Fatalf("speed restarts = %d, want 1", s.restarted)
	}
}

func TestGateLoopSpeedProbeErrorDoesNotBlock(t *testing.T) {
	s := &scriptedLoop{
		speeds:    []int64{-1},
		qualities: []exitQuality{qclean("192.0.2.1")},
	}
	q, err := runPsiphonGateLoop(context.Background(), "192.0.2.1", gateLoopDeps{
		MinBps: 150 * 1024, MaxAttempts: 5, MaxSpeedRestarts: 1,
		Block: purity.NewBlocklist(10 * time.Minute), Logf: func(string) {},
		ProbeSpeed: s.probeSpeed, Restart: s.restart, Measure: s.measure,
	})
	if err != nil {
		t.Fatalf("speed-probe error blocked a clean exit: %v", err)
	}
	if !q.Verdict.Pass {
		t.Fatalf("not accepted: %+v", q)
	}
}
