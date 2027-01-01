package main

import (
	"testing"
)

func TestWorldMapFeaturesDecode(t *testing.T) {
	feats := getWorldMapFeatures()
	if len(feats) < 150 {
		t.Fatalf("expected >=150 Natural Earth country features, got %d", len(feats))
	}
	found := map[string]bool{}
	for _, f := range feats {
		if f.a2 != "" {
			found[f.a2] = true
		}
	}
	for _, cc := range []string{"CN", "JP", "US", "NL", "DE", "CH"} {
		if !found[cc] {
			t.Fatalf("expected country %s in decoded TopoJSON features", cc)
		}
	}
}

func TestWorldMapCameraAndRender(t *testing.T) {
	var st wmState
	st.setTarget("disconnected", "")
	if !st.camSettled() {
		t.Fatal("initial disconnected camera should be settled")
	}

	st.setTarget("connected", "US")
	if st.camSettled() {
		t.Fatal("camera should start panning when connecting to US")
	}
	// Step spring camera for ~2.5s (at 33ms/frame -> 75 frames)
	now := 1000.0
	for i := 0; i < 80; i++ {
		st.step(now)
		now += 0.033
	}
	if !st.camSettled() {
		t.Fatalf("camera did not settle after 2.6s: cam=%+v target=%+v", st.cam, st.targetCam)
	}

	// Render static + overlay into premultiplied BGRA buffer (both themes)
	const w, h = 640, 220
	buf := make([]byte, w*h*4)
	for _, dark := range []bool{false, true} {
		renderWorldMapStatic(buf, w, h, &st, dark, 14)
		nonZero := 0
		for i := 3; i < len(buf); i += 4 {
			if buf[i] > 0 {
				nonZero++
			}
		}
		if nonZero < w*h/4 {
			t.Fatalf("dark=%v static map looks too empty: nonZero=%d", dark, nonZero)
		}

		renderWorldMapOverlay(buf, w, h, &st, dark, 1.0)
		nonZero = 0
		for i := 3; i < len(buf); i += 4 {
			if buf[i] > 0 {
				nonZero++
			}
		}
		if nonZero < 50 {
			t.Fatalf("dark=%v overlay flight arc/pins too empty: nonZero=%d", dark, nonZero)
		}
	}
}
