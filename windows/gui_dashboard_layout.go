package main

import "math"

// Dashboard geometry is deliberately independent of Win32 and render state;
// the same values are used for painting, popup anchors and animation dirties.
type dashRect struct { X, Y, W, H float64 }
func (r dashRect) Right() float64 { return r.X+r.W }
func (r dashRect) Bottom() float64 { return r.Y+r.H }

type dashboardGeo struct {
	Map, Control, Traffic dashRect
	Metrics [4]dashRect
	Protocol, Exit dashRect
	DiscX, DiscY, DiscR float64
	MetricCols int
	Chain bool
	Compact bool
}
func dashClamp(v,lo,hi float64) float64 {
	if hi<lo { return hi }
	return math.Max(lo,math.Min(v,hi))
}

// resolveDashboard allocates space bottom-up: fixed controls and metrics are
// protected first, the map receives the remaining height. Compact windows
// reflow the four metrics to two rows instead of crowding values or controls.
func resolveDashboard(x,w,h float64, chain bool) dashboardGeo {
	g:=dashboardGeo{Chain:chain}
	const gap=12.0
	const top=14.0
	bottom:=h-16
	leftW:=dashClamp(w*.285,236,320)
	rightX:=x+leftW+gap
	rightW:=w-leftW-gap
	g.MetricCols=4
	metricH:=74.0
	if rightW<650 { g.MetricCols=2;metricH=56 }
	g.Compact=rightW<650
	metricsH:=metricH
	if g.MetricCols==2 { metricsH=2*metricH+8 }
	minBottom:=math.Max(322,metricsH+gap+160)
	if chain {minBottom=math.Max(minBottom,352)}
	// 52% map at the reference size; cap it to protect the entire lower deck.
	maxMap:=bottom-top-gap-minBottom
	mapH:=dashClamp((bottom-top-gap)*.52,145,maxMap)
	if mapH<60 {mapH=math.Max(60,maxMap)}
	g.Map=dashRect{x,top,w,mapH}
	lowerY:=g.Map.Bottom()+gap
	lowerH:=bottom-lowerY
	g.Control=dashRect{x,lowerY,leftW,lowerH}
	g.Traffic=dashRect{rightX,lowerY+metricsH+gap,rightW,lowerH-metricsH-gap}
	if g.MetricCols==4 {
		// The IP tile is the widest and retains a fixed right-hand copy icon.
		avail:=rightW-3*8
		widths:=[4]float64{avail*.31,avail*.21,avail*.24,avail*.24}
		px:=rightX
		for i,mw:=range widths {g.Metrics[i]=dashRect{px,lowerY,mw,metricH};px+=mw+8}
	} else {
		mw:=(rightW-8)/2
		for i:=range g.Metrics { g.Metrics[i]=dashRect{rightX+float64(i%2)*(mw+8),lowerY+float64(i/2)*(metricH+8),mw,metricH} }
	}
	fieldH:=36.0
	eh:=fieldH
	if chain {eh=62}
	ex:=x+16
	ew:=leftW-32
	g.Exit=dashRect{ex,bottom-29-eh,ew,eh}
	g.Protocol=dashRect{ex,g.Exit.Y-8-fieldH,ew,fieldH}
	g.DiscX=x+leftW/2
	discTop:=lowerY+40
	discBottom:=g.Protocol.Y-6
	g.DiscY=(discTop+discBottom)/2
	// Full animated halo/ring must fit even in the compact branch.
	half:=math.Min((discBottom-discTop)/2,(leftW-18)/2)
	g.DiscR=math.Max(23,math.Min(68,math.Min((half-26)/1.03,half/(1.44*1.03))))
	return g
}

// Popup rectangles can open upward or downward, then clamp to the viewport.
// Large home pickers may extend to the right of a narrow selector.
func dashboardPopupBounds(viewW,viewH float64, a dashRect, pw,ph,gap float64, alignRight bool) dashRect {
	pw=math.Min(pw,viewW-16)
	ph=math.Min(ph,viewH-16)
	x:=a.X
	if alignRight {x=a.Right()-pw}
	x=dashClamp(x,8,viewW-8-pw)
	y:=a.Bottom()+gap
	if y+ph>viewH-8 {y=a.Y-gap-ph}
	y=dashClamp(y,8,viewH-8-ph)
	return dashRect{x,y,pw,ph}
}
