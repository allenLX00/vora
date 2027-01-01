//go:build windows

package main

import (
	"github.com/lxn/walk"
)

// gdiPenKey identifies a cached thick geometric pen by colour and rounded pixel width.
type gdiPenKey struct {
	col walk.Color
	w   int
}

const (
	maxCachedBrushes = 256
	maxCachedPens    = 128
	maxCachedPenWs   = 128
)

// cachedBrush returns a UI-thread-owned solid brush for col, creating it once
// and reusing the GDI HBRUSH across frames. Callers must NOT Dispose the
// returned brush; flushGDICache releases all cached handles on theme switch,
// hide-to-tray, or shutdown.
func (u *natUI) cachedBrush(col walk.Color) *walk.SolidColorBrush {
	if u.brushCache == nil {
		u.brushCache = make(map[walk.Color]*walk.SolidColorBrush, 64)
	}
	if b, ok := u.brushCache[col]; ok && b != nil {
		return b
	}
	if len(u.brushCache) >= maxCachedBrushes {
		u.flushBrushCache()
	}
	b, err := walk.NewSolidColorBrush(col)
	if err != nil {
		return nil
	}
	u.brushCache[col] = b
	return b
}

// cachedPen returns a UI-thread-owned 1px cosmetic pen for col. Callers must
// NOT Dispose the returned pen.
func (u *natUI) cachedPen(col walk.Color) *walk.CosmeticPen {
	if u.penCache == nil {
		u.penCache = make(map[walk.Color]*walk.CosmeticPen, 48)
	}
	if p, ok := u.penCache[col]; ok && p != nil {
		return p
	}
	if len(u.penCache) >= maxCachedPens {
		u.flushPenCache()
	}
	p, err := walk.NewCosmeticPen(walk.PenSolid, col)
	if err != nil {
		return nil
	}
	u.penCache[col] = p
	return p
}

// cachedPenW returns a UI-thread-owned geometric pen for (col, width). Callers
// must NOT Dispose the returned pen.
func (u *natUI) cachedPenW(col walk.Color, w float64) *walk.GeometricPen {
	wi := int(w + 0.5)
	if wi < 1 {
		wi = 1
	}
	key := gdiPenKey{col: col, w: wi}
	if u.penWCache == nil {
		u.penWCache = make(map[gdiPenKey]*walk.GeometricPen, 48)
	}
	if p, ok := u.penWCache[key]; ok && p != nil {
		return p
	}
	if len(u.penWCache) >= maxCachedPenWs {
		u.flushPenWCache()
	}
	// NewGeometricPen copies the colour into LOGBRUSH without retaining the
	// brush handle, so a temporary brush is disposed immediately.
	b, err := walk.NewSolidColorBrush(col)
	if err != nil {
		return nil
	}
	p, perr := walk.NewGeometricPen(walk.PenSolid, wi, b)
	b.Dispose()
	if perr != nil {
		return nil
	}
	u.penWCache[key] = p
	return p
}

func (u *natUI) flushBrushCache() {
	for k, b := range u.brushCache {
		if b != nil {
			b.Dispose()
		}
		delete(u.brushCache, k)
	}
}

func (u *natUI) flushPenCache() {
	for k, p := range u.penCache {
		if p != nil {
			p.Dispose()
		}
		delete(u.penCache, k)
	}
}

func (u *natUI) flushPenWCache() {
	for k, p := range u.penWCache {
		if p != nil {
			p.Dispose()
		}
		delete(u.penWCache, k)
	}
}

// flushGDICache releases every cached GDI brush and pen handle. Safe to call
// repeatedly on the UI thread (theme switch, hide-to-tray, shutdown).
func (u *natUI) flushGDICache() {
	u.flushBrushCache()
	u.flushPenCache()
	u.flushPenWCache()
}
