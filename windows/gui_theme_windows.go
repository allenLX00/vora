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

// VORA Light (Warm Alabaster & Calm Emerald — v4.6.18 Eye-Friendly)
var paletteLight = uiPalette{
	window:      rx(245, 244, 241), // #F5F4F1 warm alabaster canvas
	sidebar:     rx(236, 234, 228), // #ECEAE4 soft elevated rail
	card:        rx(255, 255, 255), // #FFFFFF crisp surface
	cardHover:   rx(242, 240, 235), // #F2F0EB subtle hover lift
	line:        rx(226, 223, 215), // #E2DFD7 hairline border
	line2:       rx(235, 232, 224), // #EBE8E0 inner hairline
	input:       rx(249, 248, 245), // #F9F8F5 recessed input well
	inset:       rx(249, 248, 245), // #F9F8F5 stat / pill well
	overlay:     rx(255, 255, 255), // #FFFFFF raised popup
	text:        rx(20, 23, 31),   // #14171F primary ink
	dim:         rx(71, 80, 97),   // #475061 secondary ink
	faint:       rx(110, 119, 135), // #6E7787 muted ink
	accent:      rx(5, 150, 105),  // #059669 VORA calm emerald
	accentText:  rx(255, 255, 255),
	accentSoft:  rx(236, 253, 245), // #ECFDF5 soft emerald wash
	accentLine:  rx(110, 231, 183), // #6EE7B7 focus ring
	accent2:     rx(37, 99, 235),  // #2563EB calm cobalt secondary
	ok:          rx(5, 150, 105),  // #059669 emerald-600 connected
	ok2:         rx(16, 185, 129), // #10B981 emerald download
	okSoft:      rx(236, 253, 245), // #ECFDF5 emerald tint
	warn:        rx(194, 120, 3),  // #C27803 amber connecting/warn
	warnSoft:    rx(255, 251, 235), // #FFFBEB amber tint
	bad:         rx(220, 38, 38),  // #DC2626 red-600 error/close
	badSoft:     rx(254, 242, 242), // #FEF2F2 red tint
	up:          rx(59, 130, 246), // #3B82F6 calm blue upload
	mag:         rx(236, 72, 153), // #EC4899 pink share
	vio:         rx(139, 92, 246), // #8B5CF6 violet share
	chip:        rx(242, 240, 235),
	chipText:    rx(71, 80, 97),
	toggleOff:   rx(206, 201, 190), // #CEC9BE
	connectFrom: rx(16, 185, 129),  // #10B981 VORA emerald highlight
	connectTo:   rx(13, 148, 136),  // #0D9488 deep teal
	hexFrom:     rx(16, 185, 129),  // #10B981 VORA emerald
	hexTo:       rx(13, 148, 136),  // #0D9488 deep teal
}

// VORA Dark (Obsidian Slate & Calm Emerald — v4.6.18 Eye-Friendly)
var paletteDark = uiPalette{
	window:      rx(11, 13, 18),   // #0B0D12 deep obsidian canvas
	sidebar:     rx(17, 20, 27),   // #11141B elevated dark rail
	card:        rx(18, 22, 32),   // #121620 calm slate card
	cardHover:   rx(24, 30, 43),   // #181E2B hover lift
	line:        rx(30, 36, 48),   // #1E2430 1px hairline
	line2:       rx(24, 30, 42),   // #181E2A inner hairline
	input:       rx(15, 19, 27),   // #0F131B recessed input
	inset:       rx(15, 19, 27),   // #0F131B stat well
	overlay:     rx(18, 22, 32),   // #121620 popup
	text:        rx(241, 245, 249), // #F1F5F9 primary ink
	dim:         rx(198, 208, 223), // #C6D0DF secondary ink
	faint:       rx(130, 143, 163), // #828FA3 muted ink
	accent:      rx(16, 185, 129), // #10B981 VORA calm emerald
	accentText:  rx(255, 255, 255),
	accentSoft:  rx(14, 42, 36),   // #0E2A24 soft emerald active wash
	accentLine:  rx(52, 211, 153), // #34D399 emerald focus ring
	accent2:     rx(59, 130, 246), // #3B82F6 calm blue (first hop)
	ok:          rx(52, 211, 153), // #34D399 emerald-400 connected
	ok2:         rx(52, 211, 153), // #34D399 emerald download
	okSoft:      rx(14, 42, 36),   // #0E2A24 dark emerald wash
	warn:        rx(251, 191, 36), // #FBBF24 amber-400
	warnSoft:    rx(46, 34, 16),   // #2E2210 dark amber wash
	bad:         rx(248, 113, 113), // #F87171 red-400
	badSoft:     rx(50, 22, 26),   // #32161A dark red wash
	up:          rx(96, 165, 250), // #60A5FA soft blue upload
	mag:         rx(244, 114, 182), // #F472B6 pink-400
	vio:         rx(167, 139, 250), // #A78BFA violet-400
	chip:        rx(18, 22, 32),
	chipText:    rx(148, 163, 184),
	toggleOff:   rx(43, 51, 68),   // #2B3344
	connectFrom: rx(16, 185, 129), // #10B981 VORA emerald highlight
	connectTo:   rx(13, 148, 136), // #0D9488 deep teal
	hexFrom:     rx(16, 185, 129), // #10B981 VORA emerald
	hexTo:       rx(13, 148, 136), // #0D9488 deep teal
}

func rx(r, g, b byte) walk.Color { return walk.RGB(r, g, b) }

// th is the active palette. The paint code reads it on every frame, so the
// theme is a global rather than a parameter; applyTheme is its only writer.
var th = paletteLight

// Shape constants: crisp Fluent/Nordic architectural radii.
const (
	cardRadius  = 12.0 // content cards and the large popups
	panelRadius = 16.0 // hero panel, selectors, popups
	ctrlRadius  = 8.0 // buttons, inputs, chips
)

// pillRad is the fully-round radius for a control of the given height.
func pillRad(h float64) float64 { return h / 2 }

// navRadius is the sidebar selection's corner radius.
const navRadius = 8.0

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
	u.textMetrics=nil
	u.vpnPopupWKey=""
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
