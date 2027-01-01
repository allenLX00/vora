package main

import (
	"testing"
	"time"
)

func TestLiteAnimationFrame(t *testing.T) {
	for _, visible := range []bool{false, true} {
		for _, busy := range []bool{false, true} {
			for _, testing := range []bool{false, true} {
				want := visible && (busy || testing)
				if got := liteAnimationFrame(visible, busy, testing); got != want {
					t.Fatalf("visible=%v busy=%v testing=%v got=%v", visible, busy, testing, got)
				}
			}
		}
	}
}
func TestLiteIntervals(t *testing.T) {
	if liteAnimationInterval != 250*time.Millisecond || liteShareInterval != 5*time.Second {
		t.Fatal("unexpected polling intervals")
	}
}

func TestLiteSuccessPulseStops(t *testing.T) {
	var s liteAnimationState
	now := time.Unix(100, 0)
	if s.step(now, true, true, false, false, false, false) {
		t.Fatal("idle repaints")
	}
	if !s.step(now.Add(liteAnimationInterval), true, true, true, false, false, false) {
		t.Fatal("missing connecting frame")
	}
	start := now.Add(2 * liteAnimationInterval)
	if !s.step(start, true, true, false, true, false, false) || s.pulse != 1 {
		t.Fatal("success pulse missing")
	}
	if !s.step(start.Add(500*time.Millisecond), true, true, false, true, false, false) || s.pulse != .5 {
		t.Fatal("success pulse not fading")
	}
	if !s.step(start.Add(liteSuccessDuration), true, true, false, true, false, false) || s.pulse != 0 {
		t.Fatal("missing final clearing frame")
	}
	if s.step(start.Add(2*liteSuccessDuration), true, true, false, true, false, false) {
		t.Fatal("steady connection repaints")
	}
}

func TestLitePulseCancellation(t *testing.T) {
	for _, tc := range []struct {
		name                                      string
		visible, home, busy, connected, proxyLost bool
	}{
		{"hidden", false, true, false, true, false},
		{"other page", true, false, false, true, false},
		{"proxy lost", true, true, false, true, true},
		{"disconnected", true, true, false, false, false},
		{"disconnecting", true, true, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s liteAnimationState
			now := time.Unix(100, 0)
			s.step(now, true, true, false, false, false, false)
			s.step(now.Add(liteAnimationInterval), true, true, false, true, false, false)
			got := s.step(now.Add(2*liteAnimationInterval), tc.visible, tc.home, tc.busy, tc.connected, tc.proxyLost, false)
			if s.pulse != 0 || !s.until.IsZero() {
				t.Fatal("stale success pulse")
			}
			if !tc.visible || !tc.home {
				if got {
					t.Fatal("hidden or off-page animation repaint")
				}
			}
		})
	}
}

func TestLiteNoPulseOnInitialOrHiddenConnection(t *testing.T) {
	now := time.Unix(100, 0)
	var s liteAnimationState
	if s.step(now, true, true, false, true, false, false) || s.pulse != 0 {
		t.Fatal("animated existing connection")
	}
	s.step(now.Add(liteAnimationInterval), false, true, false, false, false, false)
	if s.step(now.Add(2*liteAnimationInterval), false, true, false, true, false, false) {
		t.Fatal("animated hidden connection")
	}
	if s.step(now.Add(3*liteAnimationInterval), true, true, false, true, false, false) || s.pulse != 0 {
		t.Fatal("replayed hidden animation")
	}
}

func TestLiteOperationsOnlyOnVisibleRelevantPage(t *testing.T) {
	for _, visible := range []bool{false, true} {
		for _, home := range []bool{false, true} {
			for _, busy := range []bool{false, true} {
				for _, testing := range []bool{false, true} {
					var s liteAnimationState
					want := visible && (home && busy || testing)
					got := s.step(time.Unix(100, 0), visible, home, busy, false, false, testing)
					if got != want {
						t.Fatalf("visible=%v home=%v busy=%v testing=%v got=%v want=%v", visible, home, busy, testing, got, want)
					}
				}
			}
		}
	}
}

func TestLiteArcFrames(t *testing.T) {
	for i := 0; i < liteArcFrames; i++ {
		if got := liteArcStart(i); got != -90+float64(i*30) {
			t.Fatalf("frame %d angle %f", i, got)
		}
		if liteArcStart(i+60) != liteArcStart(i) {
			t.Fatal("phase does not wrap")
		}
	}
	if liteArcStart(-1) != liteArcStart(11) {
		t.Fatal("negative phase does not wrap")
	}
}
