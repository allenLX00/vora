package main

import (
	"math"
	"testing"
)

func dashContains(outer, inner dashRect) bool {
	const epsilon = 1e-6
	return inner.W > 0 && inner.H > 0 &&
		inner.X >= outer.X-epsilon && inner.Y >= outer.Y-epsilon &&
		inner.Right() <= outer.Right()+epsilon && inner.Bottom() <= outer.Bottom()+epsilon
}

func dashOverlaps(a, b dashRect) bool {
	const epsilon = 1e-6
	return a.X < b.Right()-epsilon && b.X < a.Right()-epsilon &&
		a.Y < b.Bottom()-epsilon && b.Y < a.Bottom()-epsilon
}

func TestDashboardGeometry(t *testing.T) {
	// These are logical page dimensions after caption and DPI scaling.
	// The renderer enlarges the logical grid to 700 high on short screens.
	for _, tc := range []struct {
		name string
		w, h float64
		compact bool
	}{
		{"default", 1280, 826, false},
		{"wide", 1920, 1046, false},
		{"minimum-width", 880, 826, true},
		{"short", 880, 700, true},
		{"breakpoint", 1000, 700, true},
		{"wide-short", 1360, 700, false},
	} {
		for _, chain := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				x := 194.0
				if tc.w <= 1000 {
					x = 168
				}
				w := tc.w - x - 18
				g := resolveDashboard(x, w, tc.h, chain)
				view := dashRect{x, 0, w, tc.h}
				if g.Compact != tc.compact || g.Chain != chain {
					t.Fatalf("wrong layout mode: %+v", g)
				}
				cards := []dashRect{g.Map, g.Control, g.Traffic}
				cards = append(cards, g.Metrics[:]...)
				for i, card := range cards {
					if !dashContains(view, card) {
						t.Fatalf("card %d outside canvas: %+v", i, card)
					}
					for j := 0; j < i; j++ {
						if dashOverlaps(cards[j], card) {
							t.Fatalf("cards %d and %d overlap", j, i)
						}
					}
				}
				if math.Abs(g.Map.W-w) > 1e-6 || g.Control.Y <= g.Map.Bottom() {
					t.Fatal("map is not full-width and above the lower deck")
				}
				if g.Traffic.H < 159 || !dashContains(g.Control, g.Protocol) ||
					!dashContains(g.Control, g.Exit) || dashOverlaps(g.Protocol, g.Exit) {
					t.Fatal("control/chart clipping")
				}
				discr := math.Max(g.DiscR*1.03+26, g.DiscR*1.03*1.44)
				halo := dashRect{g.DiscX-discr, g.DiscY-discr, 2*discr, 2*discr}
				if !dashContains(g.Control, halo) || dashOverlaps(halo, g.Protocol) ||
					halo.Y < g.Control.Y+39.9 {
					t.Fatalf("animated disc and hover halo exceed reserved area: %+v", halo)
				}
				if chain && g.Exit.H < 62 {
					t.Fatal("two GOOL protocol rows no longer fit")
				}
			})
		}
	}
}

func TestDashboardPopupBounds(t *testing.T) {
	for _, alignRight := range []bool{false, true} {
		for _, a := range []dashRect{
			{180, 580, 210, 36}, // bottom home control
			{920, 40, 170, 36}, // top-right settings control
			{10, 10, 120, 30}, // left edge
		} {
			for _, wh := range [][2]float64{{300, 270}, {560, 650}, {1600, 1000}} {
				r := dashboardPopupBounds(1100, 700, a, wh[0], wh[1], 6, alignRight)
				if !dashContains(dashRect{8, 8, 1084, 684}, r) {
					t.Fatalf("popup outside viewport: %+v", r)
				}
			}
		}
	}
}
