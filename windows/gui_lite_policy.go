package main

import "time"

const (
	liteAnimationInterval = 250 * time.Millisecond
	liteShareInterval     = 5 * time.Second
	liteSuccessDuration   = time.Second
	liteArcFrames         = 12
)

func liteAnimationFrame(visible, busy, testing bool) bool {
	return visible && (busy || testing)
}

// liteAnimationState belongs to the UI thread. A successful connection gets a
// single short accent; steady connected/disconnected and hidden pages do not
// need animation repaints. Time, not a frame count, bounds the success effect.
type liteAnimationState struct {
	seen, healthy bool
	until         time.Time
	pulse         float64
}

func (s *liteAnimationState) step(now time.Time, visible, home, busy, connected, proxyLost, testing bool) bool {
	healthy := connected && !busy && !proxyLost
	if s.seen && healthy && !s.healthy && visible && home {
		s.until = now.Add(liteSuccessDuration)
	}
	s.seen, s.healthy = true, healthy
	if !visible || !home || !healthy {
		s.until = time.Time{}
	}
	wasPulse := s.pulse > 0
	s.pulse = 0
	if now.Before(s.until) {
		s.pulse = float64(s.until.Sub(now)) / float64(liteSuccessDuration)
		if s.pulse > 1 {
			s.pulse = 1
		}
	}
	// One final paint clears the accent, but never repaint a hidden window.
	return liteAnimationFrame(visible, home && busy, testing) ||
		(visible && home && (s.pulse > 0 || wasPulse))
}

func liteArcStart(frame int) float64 {
	phase := frame % liteArcFrames
	if phase < 0 {
		phase += liteArcFrames
	}
	return -90 + 360*float64(phase)/liteArcFrames
}

// Rich animation restores the original visual motion while keeping idle pages
// and hidden windows from continuously repainting.
const (
	richAnimationInterval = 33 * time.Millisecond
	richIdleInterval      = 125 * time.Millisecond
	richPageDuration      = 240 * time.Millisecond
)

func richAnimationFrame(visible, home, busy, testing, transition bool, elapsed time.Duration) bool {
	return visible && (transition || testing || (home && (busy || elapsed >= richIdleInterval)))
}
