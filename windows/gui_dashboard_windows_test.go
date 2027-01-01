//go:build windows

package main

import (
	"testing"
	"time"

	"github.com/lxn/walk"
)

func TestDashboardPartialFrameGuard(t *testing.T) {
	dirty := walk.Rectangle{X: 180, Y: 420, Width: 1080, Height: 400}
	u := &natUI{
		m: &natModel{page: pageHome},
		homePaintReady: true,
		animationDirty: dirty,
		paintW: 1280, paintH: 860, paintDPI: 96,
	}
	if !u.canPaintHomeAnimation(dirty, 1280, 860, 96) {
		t.Fatal("valid home animation frame rejected")
	}
	if u.canPaintHomeAnimation(dirty, 1280, 860, 144) ||
		u.canPaintHomeAnimation(dirty, 1281, 860, 96) ||
		u.canPaintHomeAnimation(walk.Rectangle{Width: 1280, Height: 860}, 1280, 860, 96) {
		t.Fatal("partial frame accepted resize, DPI shift, or unrelated invalidation")
	}
	u.m.dropOpen = "vpnregion"
	if u.canPaintHomeAnimation(dirty, 1280, 860, 96) {
		t.Fatal("partial frame would overwrite popup")
	}
	u.m.dropOpen = ""
	u.m.page = pageNodes
	if u.canPaintHomeAnimation(dirty, 1280, 860, 96) {
		t.Fatal("partial frame used off home")
	}
	u.m.page = pageHome
	u.pageAnimAt = time.Now()
	if u.canPaintHomeAnimation(dirty, 1280, 860, 96) {
		t.Fatal("partial frame used during page transition")
	}
	u.pageAnimAt = time.Time{}
	u.resetDashboardPaint()
	if u.canPaintHomeAnimation(dirty, 1280, 860, 96) {
		t.Fatal("partial frame used after reset")
	}
}

func TestDashboardMapCardWidthFitsContent(t *testing.T) {
	if got := dashboardMapCardWidth(120, 425); got != 168 {
		t.Fatalf("short content should clamp to the compact minimum, got %v", got)
	}
	if got := dashboardMapCardWidth(246, 425); got != 246 {
		t.Fatalf("box width should follow measured content, got %v", got)
	}
	if got := dashboardMapCardWidth(700, 425); got != 425 {
		t.Fatalf("long content should clamp to the reserved maximum, got %v", got)
	}
	if got := dashboardMapCardWidth(246, 100); got != 168 {
		t.Fatalf("compact minimum should win when maximum is below it, got %v", got)
	}
}
