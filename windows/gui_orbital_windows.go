//go:build windows

package main

import (
	"fmt"
	"math"
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

// orbitalDIB is a 32-bit premultiplied-BGRA DIB section composited via
// Win32 AlphaBlend for true sub-pixel anti-aliased vector rendering.
type orbitalDIB struct {
	dc   win.HDC
	bmp  win.HBITMAP
	old  win.HGDIOBJ
	bits unsafe.Pointer
	size int32
}

func newOrbitalDIB(px int32) *orbitalDIB {
	if px < 8 {
		return nil
	}
	dc := win.CreateCompatibleDC(0)
	if dc == 0 {
		return nil
	}
	bi := win.BITMAPINFOHEADER{
		BiSize:        uint32(unsafe.Sizeof(win.BITMAPINFOHEADER{})),
		BiWidth:       px,
		BiHeight:      -px, // top-down
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: win.BI_RGB,
	}
	var bits unsafe.Pointer
	bmp := win.CreateDIBSection(dc, &bi, win.DIB_RGB_COLORS, &bits, 0, 0)
	if bmp == 0 || bits == nil {
		win.DeleteDC(dc)
		return nil
	}
	old := win.SelectObject(dc, win.HGDIOBJ(bmp))
	return &orbitalDIB{dc: dc, bmp: bmp, old: old, bits: bits, size: px}
}

func (d *orbitalDIB) dispose() {
	if d == nil {
		return
	}
	win.SelectObject(d.dc, d.old)
	win.DeleteObject(win.HGDIOBJ(d.bmp))
	win.DeleteDC(d.dc)
}

func (d *orbitalDIB) pixels() []byte {
	n := int(d.size) * int(d.size) * 4
	return (*[1 << 28]byte)(d.bits)[:n:n]
}

func (d *orbitalDIB) blend(hdc win.HDC, x, y int32) {
	if d == nil {
		return
	}
	win.AlphaBlend(hdc, x, y, d.size, d.size, d.dc, 0, 0, d.size, d.size,
		win.BLENDFUNCTION{SourceConstantAlpha: 255, AlphaFormat: win.AC_SRC_ALPHA})
}

func (u *natUI) freeOrbitalSprites() {
	for _, s := range u.orbitalStatic {
		s.dispose()
	}
	u.orbitalStatic = nil
	if u.orbitalRing != nil {
		u.orbitalRing.dispose()
		u.orbitalRing = nil
	}
	u.freeWorldMapDIBs()
}

// Analytical SDF helpers for sub-pixel anti-aliasing.
func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// aaCov converts a signed distance (negative = inside) to [0,1] alpha coverage.
func aaCov(sd float64) float64 {
	return clamp01(0.5 - sd/1.15)
}

// sdSegment returns Euclidean distance from point (px,py) to line segment (ax,ay)-(bx,by).
func sdSegment(px, py, ax, ay, bx, by float64) float64 {
	pax, pay := px-ax, py-ay
	bax, bay := bx-ax, by-ay
	den := bax*bax + bay*bay
	h := 0.0
	if den > 1e-9 {
		h = clamp01((pax*bax + pay*bay) / den)
	}
	dx := pax - bax*h
	dy := pay - bay*h
	return math.Sqrt(dx*dx + dy*dy)
}

// premulOver composites non-premultiplied (r,g,b,a) over premultiplied (dr,dg,db,da).
func premulOver(dr, dg, db, da, r, g, b, a float64) (float64, float64, float64, float64) {
	if a <= 0 {
		return dr, dg, db, da
	}
	inv := 1 - a
	return r*a + dr*inv, g*a + dg*inv, b*a + db*inv, a + da*inv
}

// orbitalStaticFor bakes the tactile radial-gradient orb + drop shadow + glass
// specular rim + smooth anti-aliased white glyph (check or power) ONCE per
// (size, colour, icon, dark). Zero per-frame rebuild during animation.
func (u *natUI) orbitalStaticFor(px int32, coreCol walk.Color, radPx float64, isCheck, light bool) *orbitalDIB {
	key := fmt.Sprintf("%d/%06x/%v/%v", px, uint32(coreCol.R())<<16|uint32(coreCol.G())<<8|uint32(coreCol.B()), isCheck, light)
	if s := u.orbitalStatic[key]; s != nil {
		return s
	}
	if len(u.orbitalStatic) > 8 {
		for k, s := range u.orbitalStatic {
			s.dispose()
			delete(u.orbitalStatic, k)
		}
	}
	d := newOrbitalDIB(px)
	if d == nil {
		return nil
	}
	pix := d.pixels()
	half := float64(px) / 2.0

	// Gradient colours: brighter top-left highlight to richer deep bottom-right.
	topCol := mix(coreCol, rx(255, 255, 255), 0.16)
	botCol := mix(coreCol, rx(0, 0, 0), 0.18)
	tr, tg, tb := float64(topCol.R()), float64(topCol.G()), float64(topCol.B())
	br, bg, bb := float64(botCol.R()), float64(botCol.G()), float64(botCol.B())

	// Icon geometry in local pixel coordinates (centred slightly above disc centre).
	gy := -radPx * 0.15
	gs := radPx * 0.56
	strokeHalf := math.Max(1.6, gs*0.075)

	// Checkmark vertices.
	c1x, c1y := -0.30*gs, gy+0.02*gs
	c2x, c2y := -0.07*gs, gy+0.25*gs
	c3x, c3y := 0.34*gs, gy-0.21*gs

	// Power glyph geometry (300° open arc + vertical stem).
	pRad := gs * 0.35
	pHalfW := math.Max(1.5, gs*0.068)
	pStemTop := gy - pRad - pHalfW*0.35
	pStemBot := gy - pRad*0.05
	gapCos := math.Cos(32 * math.Pi / 180) // open +/-32° around top (-90°)
	endSin := math.Sin(32 * math.Pi / 180)
	pEnd1x, pEnd1y := -endSin*pRad, gy-gapCos*pRad
	pEnd2x, pEnd2y := endSin*pRad, gy-gapCos*pRad

	shadowOffY := radPx * 0.08
	shadowMax := radPx * 1.18
	shadowAlpha := 0.24
	if !light {
		shadowAlpha = 0.42
	}

	idx := 0
	for y := int32(0); y < px; y++ {
		ly := float64(y) + 0.5 - half
		for x := int32(0); x < px; x++ {
			lx := float64(x) + 0.5 - half
			var dr, dg, db, da float64

			// 1. Soft drop shadow beneath the disc.
			sdy := ly - shadowOffY
			sDist := math.Sqrt(lx*lx + sdy*sdy)
			if sDist < shadowMax {
				t := clamp01((sDist - radPx*0.86) / (shadowMax - radPx*0.86))
				sa := shadowAlpha * (1 - t) * (1 - t)
				dr, dg, db, da = premulOver(dr, dg, db, da, 0, 0, 0, sa)
			}

			// 2. Main tactile gradient orb.
			dist := math.Sqrt(lx*lx + ly*ly)
			discCov := aaCov(dist - radPx)
			if discCov > 0 {
				// Diagonal gradient from top-left (-0.7,-0.7) to bottom-right (+0.7,+0.7).
				gt := clamp01(0.5 + (lx*0.35+ly*0.85)/(2.0*radPx))
				cr := tr + (br-tr)*gt
				cg := tg + (bg-tg)*gt
				cb := tb + (bb-tb)*gt

				// Subtle top-left specular sheen inside the upper half.
				hx, hy := lx+radPx*0.22, ly+radPx*0.36
				hd := math.Sqrt(hx*hx+hy*hy) / (radPx * 0.95)
				if hd < 1 {
					sh := 0.16 * (1 - hd) * (1 - hd)
					cr = cr + (255-cr)*sh
					cg = cg + (255-cg)*sh
					cb = cb + (255-cb)*sh
				}

				dr, dg, db, da = premulOver(dr, dg, db, da, cr, cg, cb, discCov)

				// 3. Crisp anti-aliased inner glass rim (brighter at top).
				rimDist := math.Abs(dist-(radPx-1.1)) - 0.65
				rimCov := aaCov(rimDist) * discCov
				if rimCov > 0 {
					topBoost := clamp01(0.5 - ly/(radPx*1.6))
					ra := (0.14 + 0.24*topBoost) * rimCov
					dr, dg, db, da = premulOver(dr, dg, db, da, 255, 255, 255, ra)
				}

				// 4. Crisp anti-aliased white glyph (rounded caps & joins).
				var gDist float64
				if isCheck {
					d1 := sdSegment(lx, ly, c1x, c1y, c2x, c2y)
					d2 := sdSegment(lx, ly, c2x, c2y, c3x, c3y)
					gDist = math.Min(d1, d2) - strokeHalf
				} else {
					// Stem
					dStem := sdSegment(lx, ly, 0, pStemTop, 0, pStemBot) - pHalfW
					// Open circle arc
					pdx, pdy := lx, ly-gy
					pr := math.Sqrt(pdx*pdx + pdy*pdy)
					// Inside the top opening if pdy < 0 and (-pdy)/pr > gapCos
					var dArc float64
					if pr > 1e-6 && -pdy/pr > gapCos {
						e1 := math.Hypot(lx-pEnd1x, ly-pEnd1y)
						e2 := math.Hypot(lx-pEnd2x, ly-pEnd2y)
						dArc = math.Min(e1, e2) - pHalfW
					} else {
						dArc = math.Abs(pr-pRad) - pHalfW
					}
					gDist = math.Min(dStem, dArc)
				}
				if gCov := aaCov(gDist); gCov > 0 {
					dr, dg, db, da = premulOver(dr, dg, db, da, 255, 255, 255, gCov)
				}
			}

			if da > 0 {
				pix[idx] = byte(clamp01(db/255.0)*255 + 0.5)
				pix[idx+1] = byte(clamp01(dg/255.0)*255 + 0.5)
				pix[idx+2] = byte(clamp01(dr/255.0)*255 + 0.5)
				pix[idx+3] = byte(clamp01(da)*255 + 0.5)
			}
			idx += 4
		}
	}

	if u.orbitalStatic == nil {
		u.orbitalStatic = make(map[string]*orbitalDIB, 4)
	}
	u.orbitalStatic[key] = d
	return d
}

// paintOrbitalRingLayer renders the silky anti-aliased outer orbital track,
// expanding pulse ring(s), and comet-tail rotating arc directly into a single
// reusable 32-bit BGRA DIB, skipping the interior and corners for <0.1ms speed.
func (u *natUI) paintOrbitalRingLayer(hdc win.HDC, dstX, dstY, px int32, radPx float64, ringCol walk.Color, t float64, connecting, connected bool) {
	if px < 16 {
		return
	}
	if u.orbitalRing == nil || u.orbitalRing.size != px {
		if u.orbitalRing != nil {
			u.orbitalRing.dispose()
		}
		u.orbitalRing = newOrbitalDIB(px)
	}
	d := u.orbitalRing
	if d == nil {
		return
	}

	pix := d.pixels()
	clear(pix)

	half := float64(px) / 2.0
	rr, rg, rb := float64(ringCol.R()), float64(ringCol.G()), float64(ringCol.B())
	// Bright tip colour for comet-tail head.
	hr := rr + (255-rr)*0.38
	hg := rg + (255-rg)*0.38
	hb := rb + (255-rb)*0.38

	trackR := radPx * 1.14
	trackHalfW := math.Max(0.8, radPx*0.017)
	arcHalfW := math.Max(1.4, radPx*0.032)

	// Bounds of the annulus we actually need to evaluate.
	minR := radPx * 0.99
	maxR := radPx * 1.40
	minR2 := minR * minR
	maxR2 := maxR * maxR

	// Animation parameters.
	var headAng, arcLen float64
	var p1R, p1A, p2R, p2A float64
	trackBaseAlpha := 0.22
	if connecting {
		headAng = math.Mod(t*4.4, 2*math.Pi) // smooth ~0.7 rev/s
		arcLen = 2.35                         // ~135° comet tail
		ph1 := math.Mod(t, 1.8) / 1.8
		p1R = radPx * (1.06 + 0.30*ph1)
		p1A = 0.60 * (1 - ph1) * (1 - ph1)
		ph2 := math.Mod(t+0.9, 1.8) / 1.8
		p2R = radPx * (1.06 + 0.30*ph2)
		p2A = 0.60 * (1 - ph2) * (1 - ph2)
		trackBaseAlpha = 0.26
	} else if connected {
		headAng = math.Mod(t*0.85, 2*math.Pi) // calm silky drift
		arcLen = 1.45                          // ~83° glowing arc
		ph1 := math.Mod(t, 3.4) / 3.4
		p1R = radPx * (1.06 + 0.24*ph1)
		p1A = 0.45 * (1 - ph1) * (1 - ph1)
		trackBaseAlpha = 0.24
	} else {
		// Idle: calm breathing orbital ring with subtle glint.
		headAng = math.Mod(t*0.45, 2*math.Pi)
		arcLen = 0.95
		trackBaseAlpha = 0.16 + 0.08*(0.5+0.5*math.Sin(2*math.Pi*t/3.6))
	}

	headX := math.Cos(headAng) * trackR
	headY := math.Sin(headAng) * trackR
	pulseHalfW := math.Max(0.9, radPx*0.019)

	for y := int32(0); y < px; y++ {
		ly := float64(y) + 0.5 - half
		ly2 := ly * ly
		if ly2 > maxR2 {
			continue
		}
		rowOff := int(y) * int(px) * 4
		for x := int32(0); x < px; x++ {
			lx := float64(x) + 0.5 - half
			r2 := lx*lx + ly2
			if r2 < minR2 || r2 > maxR2 {
				continue
			}
			r := math.Sqrt(r2)

			var dr, dg, db, da float64

			// 1. Subtle continuous orbital track.
			if tc := aaCov(math.Abs(r-trackR) - trackHalfW); tc > 0 {
				dr, dg, db, da = premulOver(dr, dg, db, da, rr, rg, rb, trackBaseAlpha*tc)
			}

			// 2. Expanding pulse ring 1.
			if p1A > 0.005 {
				if pc := aaCov(math.Abs(r-p1R) - pulseHalfW); pc > 0 {
					dr, dg, db, da = premulOver(dr, dg, db, da, rr, rg, rb, p1A*pc)
				}
			}

			// 3. Expanding pulse ring 2 (while connecting).
			if p2A > 0.005 {
				if pc := aaCov(math.Abs(r-p2R) - pulseHalfW); pc > 0 {
					dr, dg, db, da = premulOver(dr, dg, db, da, rr, rg, rb, p2A*pc)
				}
			}

			// 4. Silky comet-tail arc along trackR with rounded leading cap.
			if math.Abs(r-trackR) < arcHalfW+2.0 {
				ang := math.Atan2(ly, lx)
				delta := math.Mod(headAng-ang+4*math.Pi, 2*math.Pi)
				if delta <= arcLen {
					// Smooth fade from 1.0 at head (delta=0) to 0.0 at tail (delta=arcLen).
					frac := 1.0 - delta/arcLen
					// Taper thickness slightly along the tail for an organic comet look.
					hw := arcHalfW * (0.45 + 0.55*frac)
					ac := aaCov(math.Abs(r-trackR) - hw)
					if ac > 0 {
						a := frac * frac * ac
						if !connecting && !connected {
							a *= 0.45 // gentler glint in idle
						}
						cr := rr + (hr-rr)*frac
						cg := rg + (hg-rg)*frac
						cb := rb + (hb-rb)*frac
						dr, dg, db, da = premulOver(dr, dg, db, da, cr, cg, cb, a)
					}
				} else {
					// Rounded leading cap at headAng.
					capDist := math.Hypot(lx-headX, ly-headY) - arcHalfW
					if cc := aaCov(capDist); cc > 0 {
						a := cc
						if !connecting && !connected {
							a *= 0.45
						}
						dr, dg, db, da = premulOver(dr, dg, db, da, hr, hg, hb, a)
					}
				}
			}

			if da > 0 {
				i := rowOff + int(x)*4
				pix[i] = byte(clamp01(db/255.0)*255 + 0.5)
				pix[i+1] = byte(clamp01(dg/255.0)*255 + 0.5)
				pix[i+2] = byte(clamp01(dr/255.0)*255 + 0.5)
				pix[i+3] = byte(clamp01(da)*255 + 0.5)
			}
		}
	}

	d.blend(hdc, dstX, dstY)
}
