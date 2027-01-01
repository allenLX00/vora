//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/lxn/walk"
)

// uiPalette is every colour the dashboard paints. One struct, two values: a new
// colour is added here and filled in twice, so light and dark cannot drift
// apart, and no paint site invents a colour of its own. (The CLI's own colour
// helper is a different type — see palette in ui.go.)
//
// Nordic Fluent (light) & Obsidian Slate (dark) palette — inspired by modern
// open-source desktop VPN & proxy clients (FlClash, Clash Verge Rev, Tailscale).
type uiPalette struct {
	// Surfaces, from the window down to the smallest control.
	window, sidebar, card, cardHover, line, input walk.Color
	// inset is the recessed surface (stat tiles, sidebar, badge wells); overlay
	// is the raised popup surface; line2 the subtler inner border.
	inset, overlay, line2 walk.Color
	// Text: primary, secondary, and the faintest (hints, disabled).
	text, dim, faint walk.Color
	// Accent and status.
	accent, accentText, accentSoft, accentLine walk.Color
	ok, okSoft, warn, warnSoft, bad, badSoft   walk.Color
	// Data-viz accents: cyan secondary, bright-green download, indigo upload,
	// and the pink/violet used by the traffic-share categories.
	accent2, ok2, up, mag, vio walk.Color
	// Controls. Logs share the same card language as the rest of the client.
	chip, chipText, toggleOff walk.Color
	// Connect button gradient / ring states.
	connectFrom, connectTo walk.Color
	// Legacy hexagon gradient tokens retained for compatibility.
	hexFrom, hexTo walk.Color
}

// Nordic Alabaster & Electric Cobalt (Light)
var paletteLight = uiPalette{
	window:      rx(244, 246, 250), // #F4F6FA crisp cool canvas
	sidebar:     rx(255, 255, 255), // #FFFFFF clean elevated rail
	card:        rx(255, 255, 255), // #FFFFFF crisp surface
	cardHover:   rx(248, 250, 252), // #F8FAFC subtle hover lift
	line:        rx(226, 232, 240), // #E2E8F0 slate-200 border
	line2:       rx(235, 240, 246), // #EBF0F6 delicate inner hairline
	input:       rx(241, 245, 249), // #F1F5F9 recessed control well
	inset:       rx(241, 245, 249), // #F1F5F9 stat / pill well
	overlay:     rx(255, 255, 255), // #FFFFFF raised popup
	text:        rx(15, 23, 42),   // #0F172A slate-900 primary ink
	dim:         rx(71, 85, 105),  // #475569 slate-600 secondary ink
	faint:       rx(100, 116, 139), // #64748B slate-500 muted ink
	accent:      rx(37, 99, 235),  // #2563EB electric cobalt
	accentText:  rx(255, 255, 255),
	accentSoft:  rx(239, 246, 255), // #EFF6FF soft cobalt wash
	accentLine:  rx(147, 197, 253), // #93C5FD focus ring
	accent2:     rx(14, 165, 233), // #0EA5E9 sky-500 secondary accent
	ok:          rx(16, 185, 129), // #10B981 emerald-500 connected
	ok2:         rx(14, 165, 233), // #0EA5E9 sky-500 download
	okSoft:      rx(236, 253, 245), // #ECFDF5 emerald tint
	warn:        rx(245, 158, 11), // #F59E0B amber-500 connecting/warn
	warnSoft:    rx(255, 251, 235), // #FFFBEB amber tint
	bad:         rx(239, 68, 68),  // #EF4444 red-500 error/close
	badSoft:     rx(254, 242, 242), // #FEF2F2 red tint
	up:          rx(99, 102, 241), // #6366F1 indigo-500 upload
	mag:         rx(236, 72, 153), // #EC4899 pink-500 share
	vio:         rx(139, 92, 246), // #8B5CF6 violet-500 share
	chip:        rx(241, 245, 249),
	chipText:    rx(71, 85, 105),
	toggleOff:   rx(203, 213, 225), // #CBD5E1 slate-300
	connectFrom: rx(16, 185, 129),  // #10B981 emerald highlight
	connectTo:   rx(5, 150, 105),   // #059669 emerald deep
	hexFrom:     rx(59, 130, 246),  // #3B82F6 cobalt top
	hexTo:       rx(37, 99, 235),   // #2563EB cobalt foot
}

// Obsidian Slate & Luminous Cyan-Indigo (Dark)
var paletteDark = uiPalette{
	window:      rx(11, 15, 23),   // #0B0F17 deep obsidian canvas
	sidebar:     rx(15, 22, 34),   // #0F1622 elevated obsidian rail
	card:        rx(21, 30, 46),   // #151E2E slate glass card
	cardHover:   rx(28, 39, 59),   // #1C273B hover lift
	line:        rx(38, 52, 74),   // #26344A crisp dark border
	line2:       rx(30, 41, 59),   // #1E293B subtle inner hairline
	input:       rx(15, 22, 34),   // #0F1622 recessed input
	inset:       rx(15, 22, 34),   // #0F1622 stat well
	overlay:     rx(25, 36, 54),   // #192436 raised popup
	text:        rx(241, 245, 249), // #F1F5F9 slate-100 primary ink
	dim:         rx(148, 163, 184), // #94A3B8 slate-400 secondary ink
	faint:       rx(100, 116, 139), // #64748B slate-500 muted ink
	accent:      rx(59, 130, 246), // #3B82F6 luminous cobalt
	accentText:  rx(255, 255, 255),
	accentSoft:  rx(23, 37, 64),   // #172540 deep cobalt wash
	accentLine:  rx(56, 189, 248), // #38BDF8 sky focus ring
	accent2:     rx(56, 189, 248), // #38BDF8 luminous cyan
	ok:          rx(52, 211, 153), // #34D399 emerald-400 connected
	ok2:         rx(56, 189, 248), // #38BDF8 cyan download
	okSoft:      rx(16, 48, 42),   // #10302A dark emerald wash
	warn:        rx(251, 191, 36), // #FBBF24 amber-400
	warnSoft:    rx(50, 38, 16),   // #322610 dark amber wash
	bad:         rx(248, 113, 113), // #F87171 red-400
	badSoft:     rx(56, 26, 30),   // #381A1E dark red wash
	up:          rx(129, 140, 248), // #818CF8 indigo-400 upload
	mag:         rx(244, 114, 182), // #F472B6 pink-400
	vio:         rx(167, 139, 250), // #A78BFA violet-400
	chip:        rx(17, 25, 39),
	chipText:    rx(148, 163, 184),
	toggleOff:   rx(51, 65, 85),   // #334155 slate-700
	connectFrom: rx(52, 211, 153), // #34D399 emerald highlight
	connectTo:   rx(16, 185, 129), // #10B981 emerald deep
	hexFrom:     rx(59, 130, 246), // #3B82F6 cobalt top
	hexTo:       rx(37, 99, 235),  // #2563EB cobalt foot
}

func rx(r, g, b byte) walk.Color { return walk.RGB(r, g, b) }

// th is the active palette. The paint code reads it on every frame, so the
// theme is a global rather than a parameter; applyTheme is its only writer.
var th = paletteLight

// Shape constants: crisp Fluent/Nordic architectural radii.
const (
	cardRadius  = 14.0 // content cards and the large popups
	panelRadius = 16.0 // hero panel, selectors, popups
	ctrlRadius  = 10.0 // buttons, inputs, chips
)

// pillRad is the fully-round radius for a control of the given height.
func pillRad(h float64) float64 { return h / 2 }

// navRadius is the sidebar selection's corner radius.
const navRadius = 10.0

// darkNow reports whether the UI is currently dark. ThemeAuto defers to the
// system's app-theme preference; anything else is explicit.
func darkNow(set clientSettings) bool {
	switch set.Theme {
	case themeDark:
		return true
	case themeAuto:
		return systemDark()
	default:
		return false
	}
}

// systemDark reads Windows' "app mode" preference. A missing value (older
// builds, locked-down profile) means light, which is also the app default.
func systemDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return false
	}
	return v == 0
}

// applyTheme makes the palette match the settings, flushes stale GDI/glow
// caches, updates DWM frame chrome, and repaints.
func (u *natUI) applyTheme() {
	dark := darkNow(u.m.set)
	if dark {
		th = paletteDark
	} else {
		th = paletteLight
	}
	u.flushGDICache()
	u.freeGlowSprites()
	u.freeOrbitalSprites()
	setDarkTitleBar(u.mw, dark)
	u.setFrameColor()
	u.invalidate()
}

// setDarkTitleBar switches the non-client area between the light and dark
// title bars. DWMWA_USE_IMMERSIVE_DARK_MODE is 20 on current builds and 19 on
// the first ones that shipped it; both are tried, and a failure is ignored.
func setDarkTitleBar(mw *walk.MainWindow, dark bool) {
	if mw == nil {
		return
	}
	dwm := windows.NewLazySystemDLL("dwmapi.dll")
	proc := dwm.NewProc("DwmSetWindowAttribute")
	if err := proc.Find(); err != nil {
		return
	}
	v := int32(0)
	if dark {
		v = 1
	}
	for _, attr := range []uintptr{20, 19} {
		r, _, _ := proc.Call(uintptr(mw.Handle()), attr, uintptr(unsafe.Pointer(&v)), 4)
		if r == 0 {
			return
		}
	}
}
