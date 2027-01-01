package main

import (
	"testing"
	"time"
)

func TestRichAnimationVisibilityAndTiming(t *testing.T) {
	cases := []struct {
		name                                     string
		visible, home, busy, testing, transition bool
		elapsed                                  time.Duration
		want                                     bool
	}{
		{"hidden", false, true, true, true, true, time.Second, false},
		{"home busy", true, true, true, false, false, 0, true},
		{"home quiet before budget", true, true, false, false, false, richIdleInterval - time.Millisecond, false},
		{"home quiet after budget", true, true, false, false, false, richIdleInterval, true},
		{"other page steady", true, false, false, false, false, time.Second, false},
		{"node test", true, false, false, true, false, 0, true},
		{"page transition", true, false, false, false, true, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := richAnimationFrame(c.visible, c.home, c.busy, c.testing, c.transition, c.elapsed); got != c.want {
				t.Fatalf("got %v want %v", got, c.want)
			}
		})
	}
	if richAnimationInterval != 33*time.Millisecond || richIdleInterval != 125*time.Millisecond || richPageDuration != 240*time.Millisecond {
		t.Fatal("wrong animation timing")
	}
}
