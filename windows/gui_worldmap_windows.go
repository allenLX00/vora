//go:build windows

package main

import (
	"fmt"
	"math"
	"time"
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

// worldMapDIB is a rectangular 32-bit premultiplied-BGRA DIB section composited
// via Win32 AlphaBlend for smooth hardware-blended cartographic rendering.
type worldMapDIB struct {
	dc   win.HDC
	bmp  win.HBITMAP
	old  win.HGDIOBJ
	bits unsafe.Pointer
	w, h int32
}

func newWorldMapDIB(w, h int32) *worldMapDIB {
	if w < 16 || h < 16 {
		return nil
	}
	dc := win.CreateCompatibleDC(0)
	if dc == 0 {
		return nil
	}
	bi := win.BITMAPINFOHEADER{
		BiSize:        uint32(unsafe.Sizeof(win.BITMAPINFOHEADER{})),
		BiWidth:       w,
		BiHeight:      -h, // top-down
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
	return &worldMapDIB{dc: dc, bmp: bmp, old: old, bits: bits, w: w, h: h}
}

func (d *worldMapDIB) dispose() {
	if d == nil {
		return
	}
	win.SelectObject(d.dc, d.old)
	win.DeleteObject(win.HGDIOBJ(d.bmp))
	win.DeleteDC(d.dc)
}

func (d *worldMapDIB) pixels() []byte {
	n := int(d.w) * int(d.h) * 4
	return (*[1 << 28]byte)(d.bits)[:n:n]
}

func (d *worldMapDIB) blend(hdc win.HDC, x, y int32) {
	if d == nil {
		return
	}
	win.AlphaBlend(hdc, x, y, d.w, d.h, d.dc, 0, 0, d.w, d.h,
		win.BLENDFUNCTION{SourceConstantAlpha: 255, AlphaFormat: win.AC_SRC_ALPHA})
}

func (u *natUI) freeWorldMapDIBs() {
	if u.wmStatic != nil {
		u.wmStatic.dispose()
		u.wmStatic = nil
	}
	if u.wmOverlay != nil {
		u.wmOverlay.dispose()
		u.wmOverlay = nil
	}
	u.wmStaticKey = ""
	u.wmOverlayKey = ""
}

// paintHeroWorldMap renders the macOS-style Natural Earth world map + animated
// connection trajectory inside the Hero Card using cached Win32 AlphaBlend DIBs.
// Once the spring camera settles (idle or connected), both static and overlay
// layers are 100% cached — zero per-frame rasterization overhead!
func (u *natUI) paintHeroWorldMap(c *walk.Canvas, x, y, w, h, radius float64) {
	box := u.r(x, y, w, h)
	pw, ph := int32(box.Width), int32(box.Height)
	if pw < 32 || ph < 32 {
		return
	}
	dark := th.window.R() < 128

	// Determine map phase and exit country code.
	phase := "disconnected"
	exitCC := ""
	switch {
	case u.m.connecting || u.m.working:
		phase = "connecting"
	case u.m.connected && u.m.proxyLost:
		phase = "error"
	case u.m.connected:
		phase = "connected"
		cc, _ := u.displayGeo()
		exitCC = cc
	}

	u.wm.setTarget(phase, exitCC)
	nowSec := float64(time.Now().UnixNano()) / 1e9
	u.wm.step(nowSec)

	// 1. Static cartographic map layer (rebuilt only on resize/theme/phase/camera pan).
	staticKey := u.wm.landKey(int(pw), int(ph), dark)
	if u.wmStatic == nil || u.wmStatic.w != pw || u.wmStatic.h != ph {
		if u.wmStatic != nil {
			u.wmStatic.dispose()
		}
		u.wmStatic = newWorldMapDIB(pw, ph)
		u.wmStaticKey = ""
	}
	if u.wmStatic != nil {
		if u.wmStaticKey != staticKey {
			renderWorldMapStatic(u.wmStatic.pixels(), int(pw), int(ph), &u.wm, dark, radius*u.k)
			u.wmStaticKey = staticKey
		}
		u.wmStatic.blend(c.HDC(), int32(box.X), int32(box.Y))
	}

	// 2. Dynamic flight arc & radar pin layer:
	//    - Continuously animated ONLY while connecting or camera is panning.
	//    - Completely static (cached) once idle or connected & camera settled!
	needLiveOverlay := phase == "connecting" || !u.wm.camSettled()
	overlayKey := staticKey
	if needLiveOverlay {
		// Quantize animation timestamp to ~30fps key.
		overlayKey = fmt.Sprintf("%s|t=%d", staticKey, int64(math.Floor(u.wm.animT*30)))
	}
	if u.wmOverlay == nil || u.wmOverlay.w != pw || u.wmOverlay.h != ph {
		if u.wmOverlay != nil {
			u.wmOverlay.dispose()
		}
		u.wmOverlay = newWorldMapDIB(pw, ph)
		u.wmOverlayKey = ""
	}
	if u.wmOverlay != nil {
		if u.wmOverlayKey != overlayKey {
			renderWorldMapOverlay(u.wmOverlay.pixels(), int(pw), int(ph), &u.wm, dark, u.k)
			u.wmOverlayKey = overlayKey
		}
		u.wmOverlay.blend(c.HDC(), int32(box.X), int32(box.Y))
	}
}
