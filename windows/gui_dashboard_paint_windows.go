//go:build windows

package main

import (
	"github.com/lxn/walk"
	"github.com/lxn/win"
)

type textMetricKey struct {
	font *walk.Font
	text string
}

func rectInside(outer,inner walk.Rectangle) bool {
	return inner.Width>0 && inner.Height>0 && outer.Width>0 && outer.Height>0 &&
		inner.X>=outer.X && inner.Y>=outer.Y &&
		inner.X+inner.Width<=outer.X+outer.Width &&
		inner.Y+inner.Height<=outer.Y+outer.Height
}
func rectIntersects(a,b walk.Rectangle) bool {
	return a.Width>0 && a.Height>0 && b.Width>0 && b.Height>0 &&
		a.X<b.X+b.Width && b.X<a.X+a.Width &&
		a.Y<b.Y+b.Height && b.Y<a.Y+a.Height
}
func rectUnion(a,b walk.Rectangle) walk.Rectangle {
	if a.Width<=0 || a.Height<=0 {return b}
	if b.Width<=0 || b.Height<=0 {return a}
	x,y:=min(a.X,b.X),min(a.Y,b.Y)
	return pxRect(x,y,max(a.X+a.Width,b.X+b.Width)-x,max(a.Y+a.Height,b.Y+b.Height)-y)
}

func (u *natUI) resetDashboardPaint() {
	u.homePaintReady=false
	u.animationDirty=walk.Rectangle{}
}

func (u *natUI) canPaintHomeAnimation(bounds walk.Rectangle,w,h,dpi int) bool {
	return u.homePaintReady && u.m.page==pageHome && u.m.dropOpen=="" && u.pageAnimAt.IsZero() &&
		w==u.paintW && h==u.paintH && dpi==u.paintDPI && rectInside(u.animationDirty,bounds)
}

// Walk's existing bufferedPaint allocates its bitmap to RcPaint rather than
// the entire window. Invalidating just the lower deck therefore also reduces
// pixel allocation/upload, while retaining the same timer cadence and curve
// scroll animation. During a live map pan/radar scan, include the map too.
func (u *natUI) invalidateAnimation(mapLive bool) {
	if u.cw==nil || u.windowHidden() {return}
	if !u.homePaintReady || u.m.page!=pageHome || u.m.dropOpen!="" || !u.pageAnimAt.IsZero() {
		u.invalidate()
		return
	}
	b:=u.mw.ClientBoundsPixels()
	if b.Width!=u.paintW || b.Height!=u.paintH {u.invalidate();return}
	g:=u.homeLayout()
	start:=g.Control.Y
	if mapLive {start=g.Map.Y}
	// No card shadow in the new theme; small margin includes rounded rims.
	r:=u.r(g.Map.X-2,start-2,g.Map.W+4,g.Control.Bottom()-start+4)
	u.animationDirty=rectUnion(u.animationDirty,r)
	rc:=win.RECT{Left:int32(r.X),Top:int32(r.Y),Right:int32(r.X+r.Width),Bottom:int32(r.Y+r.Height)}
	if !win.InvalidateRect(u.cw.Handle(),&rc,false) {u.invalidate()}
}

func (u *natUI) paintHomeAnimation(c *walk.Canvas,bounds walk.Rectangle) {
	g:=u.homeLayout()
	m:=u.r(g.Map.X,g.Map.Y,g.Map.W,g.Map.H)
	if rectIntersects(bounds,m) {u.paintDashboardMap(c,g)}
	lower:=u.r(g.Control.X,g.Control.Y,g.Map.W,g.Control.H)
	if rectIntersects(bounds,lower) {u.paintDashboardLower(c,g)}
}
