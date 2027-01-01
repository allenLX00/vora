//go:build windows

package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/lxn/walk"
	"github.com/xhwarp/warp-client/internal/purity"
)

// Compatibility adapter for the existing protocol/front-node picker and
// traffic renderer. Dashboard rectangles are owned by resolveDashboard.
type homeGeo struct {
	dashboardGeo
	ddX, ddY, ddW, ddH float64
	compactH bool
}

func (u *natUI) homeLayout() homeGeo {
	chain := u.m.set.ConnMode != "subscription" && u.m.proto == protoWWarp
	g := resolveDashboard(u.contentX(), u.contentW(), u.dh, chain)
	return homeGeo{dashboardGeo:g, ddX:g.Protocol.X, ddY:g.Protocol.Y, ddW:g.Protocol.W, ddH:g.Protocol.H, compactH:g.Compact}
}

// ---------------------------------------------------------------------------
// Orbital Ring Power Button (restored smooth animation, zero GDI-thrash)
// ---------------------------------------------------------------------------

// paintConnectButton renders a crisp, animated orbital power button using
// pre-baked AlphaBlend halo sprites and cached GDI handles — keeping full
// breathing, expanding-ring, and scanning-arc animations at minimal CPU cost.
func (u *natUI) paintConnectButton(c *walk.Canvas, cx, cy, r float64) {
	connecting := u.m.connecting || u.m.working
	connected := u.m.connected && !connecting
	winding := connecting && (!u.m.connecting || u.m.cancelling)
	light := th.window.R() >= 128
	t := float64(time.Now().UnixNano()) / 1e9

	coreCol, ringCol := th.accent, th.accent
	switch {
	case connected && (u.m.proxyLost || u.m.healthPhase != ""):
		coreCol, ringCol = th.warn, th.warn
	case connected:
		coreCol, ringCol = th.ok, th.ok
	case winding:
		coreCol, ringCol = th.warn, th.warn
	case connecting:
		coreCol, ringCol = th.accent2, th.accent2
	}

	clickable := (!u.m.working || u.m.connecting) && !u.m.cancelling
	R := r
	if u.m.hover == "connect" && clickable {
		R = r * 1.03
		coreCol = mix(coreCol, rx(255, 255, 255), 0.08)
	}

	// 1. Breathing ambient halo (pre-baked AlphaBlend DIB sprite).
	glowStr, period, amp := 0.14, 3.6, 0.03
	switch {
	case connected:
		glowStr, amp = 0.22, 0.04
	case connecting:
		glowStr, period, amp = 0.24, 1.8, 0.06
	}
	if !light {
		glowStr += 0.08
	}
	glowStr += amp * (0.5 + 0.5*math.Sin(2*math.Pi*t/period))
	u.glowAlpha(c, cx, cy, R+26, R+26, ringCol, glowStr, 0)

	// 2. Silky sub-pixel anti-aliased dynamic orbital ring + comet-tail arc + pulse rings.
	boxR := R * 1.44
	boxRect := u.r(cx-boxR, cy-boxR, 2*boxR, 2*boxR)
	px := int32(boxRect.Width)
	radPx := R * u.k
	hdc := c.HDC()
	u.paintOrbitalRingLayer(hdc, int32(boxRect.X), int32(boxRect.Y), px, radPx, ringCol, t, connecting, connected)

	// 3. Cached sub-pixel anti-aliased tactile gradient orb + white vector glyph.
	isCheck := connected && !u.m.proxyLost && u.m.healthPhase == ""
	if orb := u.orbitalStaticFor(px, coreCol, radPx, isCheck, light); orb != nil {
		orb.blend(hdc, int32(boxRect.X), int32(boxRect.Y))
	}

	// 4. Crisp action label inside the orb.
	label := tr("连接")
	switch {
	case connected && u.m.proxyLost:
		label = tr("直连")
	case connected:
		label = tr("断开")
	case winding:
		label = tr("取消")
	case connecting:
		label = tr("连接中")
	}
	lf := u.f.f12b
	if R < 58 {
		lf = u.f.f10b
	}
	u.textC(c, label, lf, rx(255, 255, 255), u.r(cx-R*0.82, cy+R*0.27, R*1.64, 22))

	u.addSpot("connect", u.r(cx-r-10, cy-r-10, (r+10)*2, (r+10)*2), clickable)
}

// ---------------------------------------------------------------------------
// Protocol selector
// ---------------------------------------------------------------------------

// paintHomeDropdown is the wide selector under the disc. In subscription mode it
// is the front-node picker — flag (or the auto bolt) + name + measured latency,
// opening the latency-sorted node list; in WARP mode it is the protocol picker —
// shield + protocol name, opening the six-protocol list. One pill, two meanings,
// both wired to the same business actions the node page already uses.
func (u *natUI) paintHomeDropdown(c *walk.Canvas, x, y, w, h float64) {
	box := u.r(x, y, w, h)
	u.fillRound(c, th.input, box, ctrlRadius)
	u.strokeRound(c, th.line, box, ctrlRadius)
	enabled := !u.m.working && !u.m.connecting && !u.m.cancelling
	sub := u.m.set.ConnMode == "subscription"
	hoverID := "drop:proto"
	if sub {
		hoverID = "drop:homenode"
	}
	if u.m.hover == hoverID && enabled {
		u.strokeRound(c, th.accentLine, box, ctrlRadius)
	}

	const padX = 16.0
	if sub {
		name, cc, ms, hasMS := u.homeActiveProxy()
		lx := x + padX
		switch {
		case u.m.set.SubAutoSelect:
			bs := h - 16
			u.fillRound(c, mix(th.accent2, th.card, 0.82), u.r(lx, y+8, bs, bs), 8)
			u.icon(c, "bolt", lx+bs*0.24, y+8+bs*0.24, bs*0.52, th.accent2)
			lx += bs + 10
		case cc != "":
			u.flagChip(c, lx, y+(h-16)/2, 24, 16, cc)
			lx += 24 + 10
		default:
			u.icon(c, "globe", lx, y+h/2-9, 18, th.accent)
			lx += 18 + 10
		}
		label := tr("自动选择")
		switch {
		case name != "" && u.m.set.SubAutoSelect:
			label = tr("自动 · ") + clipName(name)
		case name != "":
			label = clipName(name)
		case len(u.m.set.CustomProxies) == 0:
			label = tr("订阅节点 · 未导入")
		}
		latW := 0.0
		if hasMS {
			latW = u.textW(itoa(int64(ms))+"ms", 11) + 14
		}
		labelW := w - (lx - x) - latW - 34
		u.textL(c, label, u.f.f13b, th.text, u.r(lx, y, labelW, h))
		if hasMS {
			u.textR(c, itoa(int64(ms))+"ms", u.f.f10b, homeLatColor(ms), u.r(x+w-latW-30, y, latW, h))
		}
		u.icon(c, "chevron", x+w-28, y+h/2-6.5, 13, th.faint)
		u.addSpot("drop:homenode", box, enabled)
		return
	}
	label := tr("协议")
	lw := float64(u.measure(c,label,u.f.f9))/u.k + 14
	u.txt(c,x+10,y,lw,h,label,u.f.f9,th.dim)
	u.textL(c, protoDisplayName(u.m.proto), u.f.f11b, th.text, u.r(x+10+lw, y, w-10-lw-32, h))
	u.icon(c, "chevron", x+w-28, y+h/2-6.5, 13, th.faint)
	u.addSpot("drop:proto", box, enabled)
}

// paintTrafficChart is the smoothed down/up area chart with a labelled gridline
// axis, mirroring the reference: green download beneath blue upload, a bright
// endpoint dot on each, and round-number MB/s / KB/s gridlines. The window is the
// last 30 samples (≈60s at the 2s poll cadence), so the "最近 60 秒" chip is honest.
func (u *natUI) paintTrafficChart(c *walk.Canvas, x, y, w, h float64, g homeGeo) {
	dS := lastN(u.m.downRates, 31)
	uS := lastN(u.m.upRates, 31)
	targetPeak := nicePeak(maxSeries(dS, uS))
	if u.m.trafficPeakSmooth <= 0 {
		u.m.trafficPeakSmooth = float64(targetPeak)
	} else {
		diff := float64(targetPeak) - u.m.trafficPeakSmooth
		if math.Abs(diff) < float64(targetPeak)*0.01 {
			u.m.trafficPeakSmooth = float64(targetPeak)
		} else {
			u.m.trafficPeakSmooth += diff * 0.22
		}
	}
	smoothPeak := u.m.trafficPeakSmooth
	labelPeak := targetPeak

	padL, padR, padT, padB := 48.0, 8.0, 6.0, 4.0
	if g.compactH {
		padL = 40
	}
	// A fixed gutter clips wide axis labels; size it to the widest one.
	for _, f := range []float64{0, 0.5, 1} {
		if lw := float64(u.measure(c, axisRate(labelPeak, f), u.f.fmono))/u.k + 12; lw > padL {
			padL = lw
		}
	}
	plotX := x + padL
	plotW := w - padL - padR
	plotY := y + padT
	plotH := h - padT - padB
	if plotW < 24 || plotH < 24 {
		return
	}

	// Gridlines at 0 / ½ / 1 of the peak, with a right-aligned axis label.
	for _, f := range []float64{0, 0.5, 1} {
		gy := plotY + plotH*(1-f)
		u.hline(c, plotX, gy, plotW, th.line2)
		u.textR(c, axisRate(labelPeak, f), u.f.fmono, th.faint, u.r(x, gy-8, padL-8, 16))
	}

	base := plotY + plotH
	if len(dS) < 2 && len(uS) < 2 {
		u.textC(c, tr("等待数据"), u.f.f9, th.faint, u.r(plotX, plotY, plotW, plotH))
		return
	}

	scrollFrac := 0.0
	if u.m.connected && !u.m.trafficAt.IsZero() && (len(dS) >= 3 || len(uS) >= 3) {
		step := u.m.trafficStep
		if step <= 0 {
			step = 2 * time.Second
		}
		scrollFrac = float64(time.Since(u.m.trafficAt)) / float64(step)
		if scrollFrac < 0 {
			scrollFrac = 0
		} else if scrollFrac > 1 {
			scrollFrac = 1
		}
	}

	// Clip curve & polygon fill to the plot box so sub-sample horizontal
	// scrolling never bleeds over the Y-axis labels.
	var dLast, uLast walk.Point
	var hasD, hasU bool
	u.clipCanvas(c, u.r(plotX, plotY-2, plotW+1, plotH+4), func() {
		if len(dS) > 1 {
			pts := u.curveSamplesSmoothScratch(plotX, plotY, plotW, plotH, dS, smoothPeak, 6, scrollFrac)
			u.curveFill(c, pts, base, mix(th.card, th.ok2, 0.20), 0)
			u.polylineW(c, th.ok2, pts, 2.2)
			dLast, hasD = pts[len(pts)-1], true
		}
		if len(uS) > 1 {
			pts := u.curveSamplesSmoothScratch(plotX, plotY, plotW, plotH, uS, smoothPeak, 6, scrollFrac)
			u.curveFill(c, pts, base, mix(th.card, th.up, 0.18), 0)
			u.polylineW(c, th.up, pts, 2.0)
			uLast, hasU = pts[len(pts)-1], true
		}
	})
	// Paint endpoint glow dots outside the tight clip so their outer halo isn't cropped.
	if hasD {
		ex, ey := u.ux(dLast.X), u.uy(dLast.Y)
		if ex > plotX+plotW {
			ex = plotX + plotW
		}
		u.circleFill(c, mix(th.ok2, th.card, 0.70), ex, ey, 7)
		u.circleFill(c, th.ok2, ex, ey, 3.6)
	}
	if hasU {
		ex, ey := u.ux(uLast.X), u.uy(uLast.Y)
		if ex > plotX+plotW {
			ex = plotX + plotW
		}
		u.circleFill(c, mix(th.up, th.card, 0.70), ex, ey, 6)
		u.circleFill(c, th.up, ex, ey, 3.2)
	}
}

// shareCat is one application category's label, colour and classified bytes.
type shareCat struct {
	label string
	col   walk.Color
	bytes int64
}

// shareCats pairs the five category slots with their display label and colour.
// The order and hues match the reference legend so the donut, bars and chart
// read as one system.
func (u *natUI) shareCats() []shareCat {
	return []shareCat{
		{tr("流媒体视频"), th.ok2, u.m.shareBytes[shareStream]},
		{tr("网页浏览"), th.up, u.m.shareBytes[shareWeb]},
		{tr("文件传输"), th.accent2, u.m.shareBytes[shareFile]},
		{tr("游戏加速"), th.warn, u.m.shareBytes[shareGame]},
		{tr("其他"), th.mag, u.m.shareBytes[shareOther]},
	}
}

// dashedHLine is the reference's dashed separator (4 on, 5 off), drawn as short
// fills because GDI+ has no dash style on a cosmetic pen here.
func (u *natUI) dashedHLine(c *walk.Canvas, x, y, w float64, col walk.Color) {
	for dx := 0.0; dx < w; dx += 9 {
		seg := 4.0
		if dx+seg > w {
			seg = w - dx
		}
		u.fillRect(c, col, u.r(x+dx, y, seg, 1))
	}
}

// ---------------------------------------------------------------------------
// Open popups (painted above the pages by the shell)
// ---------------------------------------------------------------------------

func (u *natUI) paintDropdownPopups(c *walk.Canvas) {
	switch u.m.dropOpen {
	case "region":
		ax, ay, aw, ah := u.regionAnchor()
		u.paintRegionPopup(c, ax, ay, aw, ah)
	case "vpnregion":
		ax, ay, aw, ah := u.openvpnRegionAnchor()
		u.paintVPNRegionPopup(c, ax, ay, aw, ah)
	case "protonregion":
		ax, ay, aw, ah := u.protonRegionAnchor()
		u.paintProtonRegionPopup(c, ax, ay, aw, ah)
	case "family":
		ax, ay, aw, ah := u.familyAnchor()
		u.paintFamilyPopup(c, ax, ay, aw, ah)
	case "cc":
		ax, ay, aw, ah := u.ccAnchor()
		u.paintCCPopup(c, ax, ay, aw, ah)
	case "preset":
		ax, ay, aw, ah := u.presetAnchor()
		u.paintPresetPopup(c, ax, ay, aw, ah)
	case "capture":
		ax, ay, aw, ah := u.captureAnchor()
		u.paintCapturePopup(c, ax, ay, aw, ah)
	case "proto":
		g := u.homeLayout()
		u.paintProtoPopup(c, g.ddX, g.ddY, g.ddW, g.ddH)
	case "homenode":
		g := u.homeLayout()
		u.paintHomeNodePopup(c, g.ddX, g.ddY, g.ddW, g.ddH)
	case "connmode":
		ax, ay, aw, ah := u.modeConnAnchor()
		u.paintConnModePopup(c, ax, ay, aw, ah)
	case "addmenu":
		ax, ay, aw, ah := u.modeAddAnchor()
		u.paintAddMenuPopup(c, ax, ay, aw, ah)
	case "submgr":
		ax, ay, aw, ah := u.modeSubAnchor(u.contentX(), u.contentW())
		u.paintSubMgrPopup(c, ax, ay, aw, ah)
	}
}

// paintHomeNodePopup is the subscription front-node picker opened from the home
// pill: a header, an auto-select row (lowest measured latency), the latency-sorted
// node list with flag + name + delay + tick, and a footer link to the mode page.
// It flips above the pill when below would clip, and the wheel scrolls the list.
func (u *natUI) paintHomeNodePopup(c *walk.Canvas, ax, ay, aw, ah float64) {
	rows := u.homeNodeRows()
	visible := u.homeNodeVisible()
	const (
		headH = 30.0
		autoH = 44.0
		rowH  = 36.0
		footH = 32.0
		pad   = 8.0
	)
	listH := float64(visible) * rowH
	ph := pad*2 + headH + autoH + listH + footH
	pw := aw
	if pw < 320 {
		pw = 320
	}
	px := ax
	if px+pw > u.dw-8 {
		px = u.dw - 8 - pw
	}
	if px < 8 {
		px = 8
	}
	py := ay + ah + 8
	if py+ph > u.dh-8 {
		py = ay - 8 - ph
	}
	if py < 8 {
		py = 8
	}
	box := u.r(px, py, pw, ph)
	u.shadowRound(c, box, panelRadius, shadowTint(), th.window)
	u.fillRound(c, th.overlay, box, panelRadius)
	u.strokeRound(c, th.line, box, panelRadius)

	// Header.
	u.txt(c, px+16, py+pad, pw-140, headH, tr("选择节点 · 按延迟排序"), u.f.f9, th.faint)
	u.textR(c, trf("%d 个节点", len(rows)), u.f.f8, th.faint, u.r(px+pw-118, py+pad, 102, headH))

	// Auto-select row.
	autoY := py + pad + headH
	u.hline(c, px+12, autoY, pw-24, th.line2)
	autoR := u.r(px+8, autoY+4, pw-16, autoH-8)
	if u.m.hover == "subauto" {
		u.fillRound(c, th.cardHover, autoR, ctrlRadius)
	}
	bs := 30.0
	bx := px + 16
	by := autoY + (autoH-bs)/2
	u.fillRound(c, mix(th.accent2, th.card, 0.82), u.r(bx, by, bs, bs), 9)
	u.icon(c, "bolt", bx+bs*0.24, by+bs*0.24, bs*0.52, th.accent2)
	tx := bx + bs + 12
	u.txt(c, tx, autoY+6, pw-(tx-px)-50, 18, tr("自动选择"), u.f.f10b, th.text)
	sub := tr("当前最低延迟") + " · " + tr("未测")
	if best := bestMeasuredProxy(rows); best != "" {
		sub = tr("当前最低延迟") + " · " + clipName(best)
	}
	u.txt(c, tx, autoY+24, pw-(tx-px)-50, 14, sub, u.f.f8, th.dim)
	if u.m.set.SubAutoSelect {
		u.textC(c, "✓", u.f.f12b, th.accent2, u.r(px+pw-44, autoY, 32, autoH))
	}
	u.addSpot("subauto", autoR, true)

	// Node list (scrollable).
	listY := autoY + autoH
	maxScroll := len(rows) - visible
	if maxScroll < 0 {
		maxScroll = 0
	}
	if u.m.homeNodeScroll > maxScroll {
		u.m.homeNodeScroll = maxScroll
	}
	if u.m.homeNodeScroll < 0 {
		u.m.homeNodeScroll = 0
	}
	activeName, _, _, _ := u.homeActiveProxy()
	for i := 0; i < visible; i++ {
		idx := u.m.homeNodeScroll + i
		if idx >= len(rows) {
			break
		}
		p := rows[idx]
		ry := listY + float64(i)*rowH
		id := "subpick:" + p.Name
		rr := u.r(px+8, ry+2, pw-16, rowH-4)
		if p.Name == activeName {
			u.fillRound(c, mix(th.accent2, th.card, 0.90), rr, ctrlRadius)
		} else if u.m.hover == id {
			u.fillRound(c, th.cardHover, rr, ctrlRadius)
		}
		fx := px + 16
		if p.CC != "" {
			u.flagChip(c, fx, ry+(rowH-16)/2, 24, 16, p.CC)
		} else {
			u.icon(c, "globe", fx+2, ry+(rowH-16)/2, 16, th.faint)
		}
		nx := fx + 34
		msW := 64.0
		u.textL(c, clipName(p.Name), u.f.f10, th.text, u.r(nx, ry, pw-(nx-px)-msW-40, rowH))
		latTxt, latCol := tr("未测"), th.faint
		if p.DelayMS > 0 {
			latTxt = itoa(int64(p.DelayMS)) + "ms"
			latCol = homeLatColor(p.DelayMS)
		} else if p.DelayErr {
			latTxt, latCol = tr("超时"), th.bad
		}
		u.textR(c, latTxt, u.f.f9, latCol, u.r(px+pw-msW-30, ry, msW, rowH))
		if p.Name == activeName {
			u.textC(c, "✓", u.f.f10, th.accent2, u.r(px+pw-30, ry, 24, rowH))
		}
		u.addSpot(id, rr, true)
	}
	if maxScroll > 0 {
		thumbH := listH * float64(visible) / float64(len(rows))
		if thumbH < 20 {
			thumbH = 20
		}
		thumbY := listY + (listH-thumbH)*float64(u.m.homeNodeScroll)/float64(maxScroll)
		u.fillRound(c, th.line, u.r(px+pw-7, listY, 3, listH), 2)
		u.fillRound(c, th.faint, u.r(px+pw-7, thumbY, 3, thumbH), 2)
	}

	// Footer link to the mode page.
	footY := listY + listH
	u.hline(c, px+12, footY, pw-24, th.line2)
	u.txt(c, px+16, footY, pw-32, footH, tr("管理节点与分组 → 模式页"), u.f.f9, th.accent2)
	u.addSpot("subnodes", u.r(px+8, footY, pw-16, footH), true)
}

func (u *natUI) paintProtoPopup(c *walk.Canvas, ax, ay, aw, ah float64) {
	const (
		rowH = 40.0
		pad  = 6.0
	)
	protos := []string{protoWG, protoAWG, protoWWarp, protoMASQUE, protoMASQUEH2, protoMASQUEMASQUE}
	ph := pad*2 + float64(len(protos))*rowH
	pr := dashboardPopupBounds(u.dw,u.dh,dashRect{ax,ay,aw,ah},math.Max(aw,300),ph,6,false)
	px,py,aw := pr.X,pr.Y,pr.W
	box := u.r(px, py, aw, ph)
	u.shadowRound(c, box, panelRadius, shadowTint(), th.window)
	u.fillRound(c, th.card, box, panelRadius)
	u.strokeRound(c, th.line, box, panelRadius)

	for i, p := range protos {
		ry := py + pad + float64(i)*rowH
		id := "proto:" + p
		r := u.r(px+6, ry, aw-12, rowH)
		if u.m.hover == id {
			u.fillRound(c, th.cardHover, r, ctrlRadius)
		}
		col := th.text
		if u.m.proto == p {
			col = th.accent
		}
		u.txt(c, px+16, ry+10, aw-120, 20, protoDisplayName(p), u.f.f10, col)
		// Core capability, so a protocol the installed mihomo cannot parse is
		// visibly marked before it is picked.
		state, stCol := tr("不可用"), th.bad
		if u.m.capab == nil {
			state, stCol = tr("未探测"), th.faint
		} else if u.protoOK(p) {
			state, stCol = tr("可用"), th.ok
		}
		u.statusDot(c, px+aw-74, ry+rowH/2, 3, stCol)
		u.txt(c, px+aw-64, ry+10, 50, 20, state, u.f.f8, th.dim)
		u.addSpot(id, r, !u.m.working && !u.m.connecting)
	}
}

// ---------------------------------------------------------------------------
// Region popup (settings proxy tab) and the region table
// ---------------------------------------------------------------------------

// settingsFieldAnchor is the right-hand field box on a settings card: every
// dropdown on that page is 228 wide and 30 tall, aligned to the card's right
// padding, so one helper keeps the popups over the control that opened them
// even while the single column is scrolled.
func (u *natUI) settingsFieldAnchor(cardY, rowOff float64) (x, y, w, h float64) {
	return u.contentX() + u.contentW() - 16 - 228, cardY + 40 + rowOff, 228, 30
}

// regionAnchor is the Psiphon egress dropdown in the exit/startup card.
func (u *natUI) regionAnchor() (x, y, w, h float64) {
	if u.m.page == pageHome { r:=u.homeLayout().Exit; return r.X,r.Y,r.W,r.H }
	_, _, exit := u.settingsTops()
	return u.settingsFieldAnchor(exit, 50)
}

// openvpnRegionAnchor is the VPN Gate egress dropdown, one exit-toggle below
// the Psiphon one in the same card.
func (u *natUI) openvpnRegionAnchor() (x, y, w, h float64) {
	if u.m.page == pageHome { r:=u.homeLayout().Exit; return r.X,r.Y,r.W,r.H }
	_, _, exit := u.settingsTops()
	return u.settingsFieldAnchor(exit, 154)
}

// familyAnchor is the address-family box in the connection card.
func (u *natUI) familyAnchor() (x, y, w, h float64) {
	conn, _, _ := u.settingsTops()
	return u.settingsFieldAnchor(conn, 162)
}

// presetAnchor is the routing-preset dropdown in the split-rules card.
func (u *natUI) presetAnchor() (x, y, w, h float64) {
	_, routing, _ := u.settingsTops()
	return u.settingsFieldAnchor(routing, 4)
}

// captureAnchor is the capture-mode dropdown at the top of the connection card.
func (u *natUI) captureAnchor() (x, y, w, h float64) {
	conn, _, _ := u.settingsTops()
	return u.settingsFieldAnchor(conn, 4)
}

// regionPopupRows is how many rows the Psiphon region popup shows at once; the
// wheel scrolls the rest (the live egress set can exceed 30 countries).
const regionPopupRows = 13

func (u *natUI) paintRegionPopup(c *walk.Canvas, ax, ay, aw, ah float64) {
	const (
		rowH = 34.0
		pad  = 6.0
		pw   = 300.0
	)
	regions := currentPsiphonRegions()
	items := 1 + len(regions) // automatic + countries
	visible := items
	if visible > regionPopupRows {
		visible = regionPopupRows
	}
	ph := pad*2 + float64(visible)*rowH
	pr := dashboardPopupBounds(u.dw,u.dh,dashRect{ax,ay,aw,ah},pw,ph,pad,true)
	px,py := pr.X,pr.Y
	box := u.r(px, py, pr.W, ph)
	u.shadowRound(c, box, panelRadius, shadowTint(), th.window)
	u.fillRound(c, th.card, box, panelRadius)
	u.strokeRound(c, th.line, box, panelRadius)

	maxScroll := items - visible
	if u.m.regionScroll > maxScroll {
		u.m.regionScroll = maxScroll
	}
	if u.m.regionScroll < 0 {
		u.m.regionScroll = 0
	}
	cur := u.m.set.PsiphonRegion
	ry := py + pad
	for i := u.m.regionScroll; i < u.m.regionScroll+visible; i++ {
		cc := ""
		if i > 0 {
			cc = regions[i-1].cc
		}
		u.regionPopupRow(c, px, ry, pw, rowH, cc, cur == cc)
		ry += rowH
	}
}

// regionEnsureSelectedVisible scrolls the popup just enough to show the saved
// region when it opens (row 0 is automatic).
func (u *natUI) regionEnsureSelectedVisible() {
	cur := u.m.set.PsiphonRegion
	if cur == "" {
		return
	}
	for i, r := range currentPsiphonRegions() {
		if r.cc != cur {
			continue
		}
		idx := i + 1
		if idx < u.m.regionScroll {
			u.m.regionScroll = idx
		}
		if idx >= u.m.regionScroll+regionPopupRows {
			u.m.regionScroll = idx - regionPopupRows + 1
		}
		return
	}
}

func (u *natUI) regionPopupRow(c *walk.Canvas, x, y, w, h float64, cc string, cur bool) {
	id := "pickregion:" + cc
	r := u.r(x+6, y, w-12, h)
	if u.m.hover == id {
		u.fillRound(c, th.cardHover, r, ctrlRadius)
	}
	if cc == "" {
		u.icon(c, "globe", x+16, y+h/2-8, 16, th.dim)
	} else {
		u.flagChip(c, x+16, y+(h-18)/2, 26, 18, cc)
	}
	col := th.text
	if cur {
		col = th.accent
	}
	u.txt(c, x+54, y+(h-20)/2, w-190, 20, regionName(cc), u.f.f10, col)
	u.textR(c, regionSubName(cc), u.f.f8, th.faint, u.r(x+w-140, y+(h-18)/2, 124, 18))
	u.addSpot(id, r, true)
}

// paintRegionDropdownSmall is the settings-page region control: a compact
// edit-box-sized dropdown on one line.
func (u *natUI) paintRegionDropdownSmall(c *walk.Canvas, x, y, w, h float64, enabled bool) {
	box := u.r(x, y, w, h)
	u.fillRound(c, th.input, box, ctrlRadius)
	if u.m.hover == "drop:region" && enabled {
		u.strokeRound(c, th.accentLine, box, ctrlRadius)
	}
	cc := u.m.set.PsiphonRegion
	col := th.text
	if !enabled {
		col = th.faint
	}
	if cc == "" {
		u.icon(c, "globe", x+10, y+h/2-8, 16, col)
	} else {
		u.flagChip(c, x+10, y+(h-18)/2, 24, 18, cc)
	}
	u.textL(c, regionName(cc), u.f.f10, col, u.r(x+42, y, w-60, h))
	u.icon(c, "chevron", x+w-22, y+h/2-6, 12, th.faint)
	u.addSpot("drop:region", box, enabled)
}

// ---------------------------------------------------------------------------
// OpenVPN / VPN Gate region control
// ---------------------------------------------------------------------------

// vpnRegionPopupRows is how many rows the country popup shows at once; the
// wheel scrolls the rest (VPN Gate can expose 30+ countries).
const vpnRegionPopupRows = 9

func (u *natUI) paintOpenVPNRegionDropdownSmall(c *walk.Canvas, x, y, w, h float64, enabled bool) {
	box := u.r(x, y, w, h)
	u.fillRound(c, th.input, box, ctrlRadius)
	if u.m.hover == "drop:vpnregion" && enabled {
		u.strokeRound(c, th.accentLine, box, ctrlRadius)
	}
	cc := u.m.set.OpenVPNRegion
	col := th.text
	if !enabled {
		col = th.faint
	}
	if cc == "" {
		u.icon(c, "globe", x+10, y+h/2-8, 16, col)
	} else {
		u.flagChip(c, x+10, y+(h-18)/2, 24, 18, cc)
	}
	label := tr("自动选择（延迟最低）")
	if cc != "" {
		label = u.vpnCountryLabel(cc)
		if pin := u.m.set.OpenVPNNode; pin != "" {
			if n, ok := u.vpnNodeByID(pin); ok {
				label = u.vpnCountryLabel(n.CountryShort) + " · " + u.vpnNodeSlot(n)
			}
		}
	}
	u.textL(c, label, u.f.f10, col, u.r(x+42, y, w-60, h))
	u.icon(c, "chevron", x+w-22, y+h/2-6, 12, th.faint)
	u.addSpot("drop:vpnregion", box, enabled)
}

// VPN Gate picker rows. The popup is a small tree, not a flat list: a country
// collapses to one row, and expanding it adds an "auto" row plus every relay in
// that country with its measured latency — the same shape as the phone client's
// picker.
const (
	vpnRowAuto = iota
	vpnRowCountry
	vpnRowCountryAuto
	vpnRowNode
)

type vpnPopupRow struct {
	kind    int
	cc      string
	country vpnGateCountry
	node    vpnGateNode
	slot    string
}

func (u *natUI) vpnPopupRows() []vpnPopupRow {
	rows := make([]vpnPopupRow, 0, 1+len(u.m.vpnCountries))
	rows = append(rows, vpnPopupRow{kind: vpnRowAuto})
	for _, co := range u.m.vpnCountries {
		rows = append(rows, vpnPopupRow{kind: vpnRowCountry, cc: co.CC, country: co})
		if !strings.EqualFold(u.m.vpnExpanded, co.CC) {
			continue
		}
		rows = append(rows, vpnPopupRow{kind: vpnRowCountryAuto, cc: co.CC, country: co})
		counts := map[string]int{}
		for _, n := range u.vpnNodesIn(co.CC) {
			counts[n.classKey()]++
			slot := fmt.Sprintf("%s%s%02d", strings.ToUpper(n.CountryShort), n.classTag(), counts[n.classKey()])
			rows = append(rows, vpnPopupRow{kind: vpnRowNode, cc: co.CC, node: n, slot: slot})
		}
	}
	return rows
}

// vpnNodesIn is the per-country node list in the phone client's order: class
// (residential before datacenter), then measured latency, then the API's
// self-reported ping. The slice is a copy — the popup must not reorder the pool.
func (u *natUI) vpnNodesIn(cc string) []vpnGateNode {
	var out []vpnGateNode
	for _, n := range u.m.vpnNodes {
		if strings.EqualFold(n.CountryShort, cc) {
			out = append(out, u.withProbeResult(n))
		}
	}
	sortVPNGateNodesByLatency(out)
	return out
}

// withProbeResult overlays this session's measured state onto a pool node.
// A pool refresh rebuilds every vpnGateNode with empty probe fields, so the
// list would fall back to 未检测 while the results still existed — reading them
// from the id-keyed table keeps the rows truthful across rebuilds.
func (u *natUI) withProbeResult(n vpnGateNode) vpnGateNode {
	r, ok := u.m.probeResults[n.id()]
	if !ok {
		return n
	}
	n.ProbeState = r.State
	n.ProbeMS = r.MS
	n.MeasuredBps = r.Bps
	n.ProbeErr = r.Err
	n.PurityObservation = r.Purity
	if r.State == "ok" {
		n.LatencyMS = r.MS
	}
	return n
}

// Expire displayed automatic candidates as well as disk-cache candidates.
// Preserve the existing explicit pin separately (pinned-relay.json).
func (u *natUI) pruneVPNGateDirectory() {
	kept := filterUsableVPNGateNodes(u.m.vpnNodes, time.Now())
	if len(kept) != len(u.m.vpnNodes) {
		u.m.vpnNodes = kept
		u.m.vpnCountries = vpnGateCountries(kept)
		u.invalidate()
	}
}

func (u *natUI) vpnNodeByID(id string) (vpnGateNode, bool) {
	for _, n := range u.m.vpnNodes {
		if n.id() == id {
			return n, true
		}
	}
	return vpnGateNode{}, false
}

// vpnEnsureRowVisible scrolls the popup just enough to keep idx on screen.
func (u *natUI) vpnEnsureRowVisible(idx int) {
	if idx < 0 {
		return
	}
	if idx < u.m.vpnScroll {
		u.m.vpnScroll = idx
	}
	if idx >= u.m.vpnScroll+vpnRegionPopupRows {
		u.m.vpnScroll = idx - vpnRegionPopupRows + 1
	}
	if u.m.vpnScroll < 0 {
		u.m.vpnScroll = 0
	}
}

// vpnNodeSlot numbers a relay inside its country and class, in the order the
// expanded list shows it: JP家宽01, JP家宽02, JP机房01… The phone client's
// reasoning applies verbatim: the class tag is part of the name because that is
// what the user picks between, and numbering each block separately keeps the
// number stable when a different class sorts above it.
func (u *natUI) vpnNodeSlot(n vpnGateNode) string {
	key := n.classKey()
	var same []vpnGateNode
	for _, x := range u.vpnNodesIn(n.CountryShort) {
		if x.classKey() == key {
			same = append(same, x)
		}
	}
	idx := -1
	for i := range same {
		if same[i].id() == n.id() {
			idx = i
			break
		}
	}
	label := strings.ToUpper(n.CountryShort) + n.classTag()
	if idx >= 0 {
		return fmt.Sprintf("%s%02d", label, idx+1)
	}
	return label
}

// vpnNodeLatencyLabel is the node row's right-hand label: measured latency
// and real download speed from the MANUAL OpenVPN handshake test only
// ("ok"), 超时 on failure, 未检测 before any test. Self-reported Ping/Score
// are deliberately never shown here — they are not measurements. The class
// tag is not repeated here: the slot name already carries it (JP家宽01).
func vpnNodeLatencyLabel(n vpnGateNode) string {
	switch n.ProbeState {
	case "fail":
		// The user asked for one word here: 超时, in red. The stage detail
		// (端口不可达 / 握手超时 / 下载中断) stays in the log where it is
		// actionable, instead of widening a 96px column.
		return tr("超时")
	case "ok":
		return trf("%dms·%s", n.ProbeMS, vpnProbeSpeedText(n.MeasuredBps))
	default:
		return tr("未检测")
	}
}

func vpnProbeSpeedText(bps int64) string {
	switch {
	case bps >= 1<<20:
		return trf("%.1fMB/s", float64(bps)/(1<<20))
	case bps > 0:
		return trf("%dKB/s", bps/1024)
	default:
		return "0KB/s"
	}
}

// vpnCountrySub is the country row's right-hand line, matching the phone
// client: the pool size and how many of its relays answered the probe.
func vpnCountrySub(c vpnGateCountry) string {
	if c.Responded > 0 {
		return trf("%d 个 · %d 有响应", c.Count, c.Responded)
	}
	return trf("%d 个", c.Count)
}

// vpnPopupWidth computes the picker width from measured font metrics and the
// available window space, instead of a fixed 520. The widest plausible line-1
// (longest slot name, a full IPv4 address, both scores with cache markers)
// is measured with the real fonts; the result is clamped to [420, 560] and
// to the viewport width, with a 320 floor. The value is cached by
// content key and recomputed only when the pool, the expanded country, or
// the longest slot changes — never per frame.
func (u *natUI) vpnPopupWidth(c *walk.Canvas, rows []vpnPopupRow, ax, aw float64) float64 {
	longest := ""
	for _, row := range rows {
		if row.kind == vpnRowNode && len([]rune(row.slot)) > len([]rune(longest)) {
			longest = row.slot
		}
	}
	key := fmt.Sprintf("%s|%d|%d|%s", u.m.vpnExpanded, len(u.m.vpnCountries), len(u.m.vpnNodes), longest)
	if u.vpnPopupWKey != key {
		sample := longest + "  192.0.2.15  FFraud 100（缓存 00:00）  IPPure 100%（缓存 00:00）"
		need := float64(u.measure(c, sample, u.f.f10))/u.k + 34 + 56 + 16
		pw := need
		if pw < 420 {
			pw = 420
		}
		if pw > 560 {
			pw = 560
		}
		u.vpnPopupW, u.vpnPopupWKey = pw, key
	}
	pw := u.vpnPopupW
	return math.Min(math.Max(pw,320),u.dw-16)
}

func (u *natUI) paintVPNRegionPopup(c *walk.Canvas, ax, ay, aw, ah float64) {
	const (
		rowH      = nodeRowHeight
		pad       = 6.0
		headerH   = 36.0
		progressH = 28.0 // 延迟测试按钮下方的进度行
	)
	// Rows are separated by the node spacing; the pitch (not just the row
	// height) lays them out, so the gap shows the card surface between rows.
	pitch := rowH + nodeRowSpacing
	empty := len(u.m.vpnCountries) == 0
	rows := u.vpnPopupRows()
	pw := u.vpnPopupWidth(c, rows, ax, aw)
	visible := len(rows)
	if visible > vpnRegionPopupRows {
		visible = vpnRegionPopupRows
	}
	bodyRows := visible
	if empty {
		// The empty state keeps a note row under the header: the refresh button
		// is the one control that must stay reachable when there is no list.
		bodyRows = 1
	}
	ph := pad*2 + headerH + progressH + float64(bodyRows)*pitch
	pr := dashboardPopupBounds(u.dw,u.dh,dashRect{ax,ay,aw,ah},pw,ph,pad,true)
	px,py := pr.X,pr.Y
	box := u.r(px, py, pr.W, ph)
	u.shadowRound(c, box, panelRadius, shadowTint(), th.window)
	u.fillRound(c, th.card, box, panelRadius)
	u.strokeRound(c, th.line, box, panelRadius)

	u.vpnPickerHeader(c, px, py+pad, pw, headerH)
	u.vpnProbeProgressRow(c, px, py+pad+headerH, pw, progressH)
	if empty {
		note := u.m.vpnPoolNote
		if note == "" {
			note = tr("暂无 VPN Gate 节点，点右上角刷新获取")
		}
		col := th.faint
		if !u.m.vpnPoolBusy {
			col = th.accent
		}
		u.txt(c, px+16, py+pad+headerH+progressH+(rowH-20)/2, pw-32, 20, note, u.f.f9, col)
		return
	}

	maxScroll := len(rows) - visible
	if u.m.vpnScroll > maxScroll {
		u.m.vpnScroll = maxScroll
	}
	if u.m.vpnScroll < 0 {
		u.m.vpnScroll = 0
	}
	cur := u.m.set.OpenVPNRegion
	pin := u.m.set.OpenVPNNode
	top := py + pad + headerH + progressH
	for i := u.m.vpnScroll; i < u.m.vpnScroll+visible && i < len(rows); i++ {
		ry := top + float64(i-u.m.vpnScroll)*pitch
		row := rows[i]
		switch row.kind {
		case vpnRowAuto:
			u.vpnRegionPopupRow(c, px, ry, pw, rowH, "", tr("自动选择（按延迟/可用性）"), "", cur == "" && pin == "")
		case vpnRowCountry:
			u.vpnCountryPopupRow(c, px, ry, pw, rowH, row.country, cur == row.cc, strings.EqualFold(u.m.vpnExpanded, row.cc))
		case vpnRowCountryAuto:
			u.vpnRegionPopupRow(c, px, ry, pw, rowH, row.cc,
				// "自动选 X 里的节点" read as "automatic, all nodes" and made a
				// 46-of-99 run look like the scope was broken. Say what it filters.
				trf("只在 %s 国内自动选节点", vpnCountryName(row.country)),
				vpnCountrySub(row.country), cur == row.cc && pin == "")
		case vpnRowNode:
			u.vpnNodePopupRow(c, px, ry, pw, rowH, row.node, row.slot)
		}
	}
}

// vpnProbeProgressRow sits directly under the 延迟测试 button. It shows the
// scope (全部 / 指定国家 / 指定节点), the done/total counter, the node currently
// being tested and a thin progress bar. Nothing here runs automatically: the
// counters are only set by a manual button press.
func (u *natUI) vpnProbeProgressRow(c *walk.Canvas, x, y, w, h float64) {
	bar := u.r(x+16, y+2, w-32, h-6)
	u.fillRound(c, th.chip, bar, 6)
	text := ""
	switch {
	case u.m.vpnProbeBusy:
		text = trf("延迟测试 %d/%d · %s · %s", u.m.vpnProbeDone, u.m.vpnProbeTotal,
			u.m.vpnProbeNote, u.m.vpnProbeCurrent)
	case u.m.vpnProbeTotal > 0:
		text = trf("延迟测试完成 %d/%d · %s · 成功 %d / 失败 %d",
			u.m.vpnProbeDone, u.m.vpnProbeTotal, u.m.vpnProbeNote, u.m.vpnProbeOK, u.m.vpnProbeFail)
	default:
		text = tr("延迟测试：真实握手、下载及 IP 纯净度检测；-- 表示未测或不可用")
	}
	// Hovering a node exposes its directory source and original collection
	// timestamp in the existing status row; the purity/latency row stays
	// unchanged and compact.
	if !u.m.vpnProbeBusy && strings.HasPrefix(u.m.hover, "pickvpnnode:") {
		if n, ok := u.vpnNodeByID(strings.TrimPrefix(u.m.hover, "pickvpnnode:")); ok {
			text = n.IP + " · " + vpnGateSourceDetail(n)
		}
	}
	u.txt(c, x+24, y+2, w-48, h-10, text, u.f.f9, th.text)
	if u.m.vpnProbeTotal > 0 {
		ratio := float64(u.m.vpnProbeDone) / float64(u.m.vpnProbeTotal)
		if ratio > 1 {
			ratio = 1
		}
		if ratio < 0 {
			ratio = 0
		}
		u.fillRound(c, th.accent, u.r(x+16, y+h-7, (w-32)*ratio, 3), 2)
	}
}

// vpnPickerHeader 是出口地区弹窗的标题行：固定的「出口地区」标签，加两枚
// 常驻按钮——「延迟测试」(vpnprobe) 与「刷新」(vpnrefresh)。弹窗宽度已放大
// 到 440，两枚按钮并排各 76px、间隔 8px，与标题文字互不相交。
func (u *natUI) vpnPickerHeader(c *walk.Canvas, x, y, w, h float64) {
	const (
		bw  = 76.0
		bh  = 26.0
		gap = 8.0
	)
	// 标题给右侧两枚按钮让出空间：2*bw + gap + 左右各 16 padding。
	u.txt(c, x+16, y+(h-20)/2, w-32-2*bw-gap-8, 20, tr("出口地区"), u.f.f10b, th.text)
	by := y + (h-bh)/2
	probeR := u.r(x+w-16-2*bw-gap, by, bw, bh)
	refreshR := u.r(x+w-16-bw, by, bw, bh)

	// A manual run can be cancelled even while provider requests are pending.
	plabel := tr("延迟测试")
	pcol := th.accent
	pbg := th.accentSoft
	if u.m.vpnProbeBusy {
		plabel = tr("取消测试")
		pcol = th.warn
		pbg = th.chip
	}
	u.fillRound(c, pbg, probeR, ctrlRadius)
	u.textC(c, plabel, u.f.f9, pcol, probeR)
	u.addSpot("vpnprobe", probeR, true)

	// 刷新：保持原有样式与 busy 处理。
	label := tr("刷新")
	col := th.accent
	bg := th.accentSoft
	if u.m.vpnPoolBusy {
		label = tr("刷新中…")
		col = th.faint
		bg = th.chip
	}
	u.fillRound(c, bg, refreshR, ctrlRadius)
	u.textC(c, label, u.f.f9, col, refreshR)
	if !u.m.vpnPoolBusy {
		u.addSpot("vpnrefresh", refreshR, true)
	}
}

// vpnProbeCancelFn 保存当前在飞的测速取消函数。它只在 GUI 线程被读写
// （runVPNProbe 入口、经 u.sync 回投的完成回调、重复点击入口），无需加锁。
// 窗口退出时 u.cancel() 取消 u.ctx，由此派生的 ctx 会随之结束。
var vpnProbeCancelFn context.CancelFunc

// vpnProbeCandidates 决定这一轮测速测哪些节点：
//   - 指定节点 → 只测那一个；
//   - 选了国家（或弹窗里展开了某国）→ 该国全部节点；
//   - 都没选 → 整个池子的全部节点，不再截断。
//
// 数据源是 picker 现有的 u.m.vpnNodes（model 里并无名为 vpnPool 的字段）。
func (u *natUI) vpnProbeCandidates() ([]vpnGateNode, string) {
	// 1) A pinned node wins: test exactly that one.
	if id := u.m.set.OpenVPNNode; id != "" {
		for i := range u.m.vpnNodes {
			if u.m.vpnNodes[i].id() == id {
				return []vpnGateNode{u.m.vpnNodes[i]}, tr("指定节点")
			}
		}
	}
	// 2) A chosen country (or the country row currently expanded in the
	//    picker) restricts the test to that country only.
	cc := u.m.set.OpenVPNRegion
	if cc == "" {
		cc = u.m.vpnExpanded
	}
	var nodes []vpnGateNode
	if cc != "" {
		nodes = u.vpnNodesIn(cc) // 已按延迟/测速排序
	}
	if len(nodes) == 0 {
		nodes = append([]vpnGateNode(nil), u.m.vpnNodes...)
		sortVPNGateNodesByLatency(nodes)
	}
	// 3) Nothing selected = every node in the pool. Truncating here is what made
	//    「全部」 look broken: only the first N were probed, every other row kept
	//    未检测, and the user read that as "整批测试失败".
	if cc != "" {
		return nodes, trf("指定国家 %s · 共 %d 个", strings.ToUpper(cc), len(nodes))
	}
	return nodes, trf("全部节点 · 共 %d 个", len(nodes))
}

// probeCarrier is the WARP base an OpenVPN probe dials through: the same
// outbound a real session uses, resolved once per run.
type probeCarrier struct {
	opts options
	ce   cachedEndpoint
	run  protoRun
}

// prepareProbeCarrier resolves a WARP endpoint + account for the probe. It runs
// off the GUI thread (account registration / a scan can take seconds).
func normalizedProbeProto(proto string) string {
	if protoChained(proto) {
		proto = protoAWG
	}
	switch proto {
	case protoWG, protoAWG, protoMASQUE, protoMASQUEH2:
	default:
		proto = protoAWG
	}
	return proto
}

func prepareProbeCarrier(ctx context.Context, o options, prefer string) (*probeCarrier, error) {
	proto := o.proto
	if err := ensureAccount(ctx, o); err != nil {
		return nil, err
	}
	var results []cachedEndpoint
	// The cache key is the *scan* family, not the tunnel's ip_family. Reading it
	// with o.ipv6 while every writer uses scanFamilyV6() meant a user who had
	// once selected "IPv6 only" never found the cached endpoints: the probe then
	// fell back to direct dials, where VPN Gate relays are unreachable, and a
	// 46-node run reported 1/46 or 0/46.
	if cs, ok := cachedScanFor(proto, scanFamilyV6()); ok {
		results = cs.Results
	}
	if st, err := loadState(); err == nil && st.Endpoint != "" && prefer == "" && st.Proto == proto {
		prefer = st.Endpoint
	}
	if prefer != "" {
		if ce, ok := pickForced(results, prefer); ok {
			return &probeCarrier{opts: o, ce: ce, run: mustParseProto(proto)}, nil
		}
	}
	best, ok := pickBest(results)
	if !ok {
		return nil, fmt.Errorf("缓存里没有可用的 WARP 端点")
	}
	return &probeCarrier{opts: o, ce: best, run: mustParseProto(proto)}, nil
}

// probeRenderConfig renders one immutable node/settings snapshot into a real
// isolated OpenVPN proxy. Workers never read the live GUI model.
func probeRenderConfig(node vpnGateNode, o options, carrier *probeCarrier) ([]byte, error) {
	cfg := DefaultProbeConfig()
	profile, err := parseOVPNProfile(node.Profile)
	if err != nil {
		return nil, fmt.Errorf("节点 %s 的 OpenVPN 配置无效: %w", node.id(), err)
	}
	if o.connMode == "subscription" {
		return probeSubscriptionExitConfig(o, profile, cfg.MixedPort, cfg.APIPort)
	}
	if carrier != nil {
		return probeCarrierExitConfig(carrier.opts, carrier.ce, carrier.run, profile, cfg.MixedPort, cfg.APIPort)
	}
	// Preserve the original explicitly logged relay-direct test fallback. The
	// HTTP requests still go through this relay's isolated OpenVPN outbound.
	var b strings.Builder
	fmt.Fprintf(&b, "mixed-port: %d\n", cfg.MixedPort)
	b.WriteString("allow-lan: false\nbind-address: 127.0.0.1\n")
	fmt.Fprintf(&b, "external-controller: 127.0.0.1:%d\n", cfg.APIPort)
	b.WriteString("mode: rule\nlog-level: info\nproxies:\n")
	writeYAML(&b, mihomoOpenVPNProxy(profile, 0), "  ", "- ")
	fmt.Fprintf(&b, "rules:\n  - MATCH,%s\n", mihomoOpenVPNName)
	return []byte(b.String()), nil
}

// runVPNProbe 对当前地区 Top 8 节点做真实 OpenVPN 测速。异步范式与
// refreshVPNGatePool 一致：置 busy → goroutine → u.sync 回投 → invalidate。
// ctx 由 u.ctx 派生，窗口退出自动取消；busy 时再次触发则取消上一次测速。
func (u *natUI) runVPNProbe() {
	if u.m.vpnProbeBusy {
		// 重复点击（或重绘前命中的旧热区）：取消上一次，不启动新的测速。
		if vpnProbeCancelFn != nil {
			vpnProbeCancelFn()
		}
		u.addLog(tr("延迟测试已取消"), false)
		u.invalidate()
		return
	}
	u.interruptVPNGateRefresh()
	nodes, scope := u.vpnProbeCandidates()
	if len(nodes) == 0 {
		u.addLog(tr("暂无可测速节点，请先点「刷新」获取节点"), true)
		return
	}
	u.m.vpnProbeBusy = true
	u.m.vpnProbeDone = 0
	u.m.vpnProbeOK = 0
	u.m.vpnProbeFail = 0
	u.m.vpnProbeTotal = len(nodes)
	u.m.vpnProbeCurrent = tr("准备中")
	u.m.vpnProbeNote = scope
	u.addLog(trf("开始延迟测试：%s，共 %d 个节点（真实 OpenVPN 握手 + 下载）", scope, len(nodes)), false)
	u.invalidate()

	ctx, cancel := context.WithCancel(u.ctx)
	vpnProbeCancelFn = cancel

	cfg := DefaultProbeConfig() // Top 8 / 单节点 2MiB / 总 16MiB / 独立端口
	cfg.MeasurePurity = true
	cfg.Log = func(s string) {
		u.sync(func() { u.addLog(s, false) })
	}
	// Live progress for the row under the button; marshalled back to the GUI
	// thread because the probe workers run concurrently.
	cfg.Progress = func(done, total int, current string) {
		u.sync(func() {
			u.m.vpnProbeDone = done
			u.m.vpnProbeTotal = total
			u.m.vpnProbeCurrent = current
			u.invalidate()
		})
	}
	// 在 GUI 线程把候选快照成 []ProbeNode，goroutine 只读，避免并发触碰 model。
	pnodes := make([]ProbeNode, 0, len(nodes))
	byID := make(map[string]vpnGateNode, len(nodes))
	for _, n := range nodes {
		byID[n.id()] = n
		pnodes = append(pnodes, ProbeNode{
			ID:     n.id(),
			Region: strings.ToUpper(n.CountryShort),
			// The relay's own endpoint, so the probe can drop a silent port in
			// three seconds instead of spending the whole node budget on it.
			Server: n.IP,
			Port:   n.Port,
			Proto:  n.Proto,
		})
	}
	// Snapshot the mode before leaving the GUI thread: settings can be edited
	// while the probe runs, and reading u.m.set from a worker is a data race.
	o := defaultConnectOptions(normalizedProbeProto(u.m.proto), false, false)
	u.m.set.apply(&o)
	o.customProxies = append([]ProxySpec(nil), o.customProxies...)
	prefer := u.m.pin
	subMode := o.connMode == "subscription"
	go func() {
		var carrier *probeCarrier
		// Probe through the same carrier the session will use. Dialling the
		// relay directly is what made a 94-node list look 90% dead: most of
		// these relays are only reachable through the tunnel.
		if subMode {
			cfg.SkipReachCheck = true
		} else if c, cerr := prepareProbeCarrier(ctx, o, prefer); cerr == nil {
			carrier = c
			cfg.SkipReachCheck = true
			u.sync(func() {
				u.addLog(trf("测速经 WARP 底座 %s（与真实连接同一条路径）", c.ce.Endpoint), false)
			})
		} else {
			u.sync(func() {
				u.addLog(tr("未找到可用 WARP 端点，本次按直连测速："+cerr.Error()), true)
			})
		}
		cfg.Render = func(nodeID string) ([]byte, error) {
			n, ok := byID[nodeID]
			if !ok {
				return nil, fmt.Errorf("测速找不到节点 %s", nodeID)
			}
			return probeRenderConfig(n, o, carrier)
		}
		outcomes := RunOpenVPNProbe(ctx, cfg, pnodes)
		cache := r11PurityCache()
		now := time.Now()
		observed := false
		for _, o := range outcomes {
			if o.Purity != nil {
				cache.RememberNode(o.Purity, now)
				observed = true
			}
		}
		if observed {
			r11SavePurity(cache)
		}
		cache = r11PurityCache()
		u.sync(func() {
			cancelled := ctx.Err() != nil
			cancel()
			vpnProbeCancelFn = nil
			u.m.vpnProbeBusy = false
			u.m.vpnProbeDone = len(outcomes)
			u.m.vpnProbeCurrent = ""
			r11AttachPurityCache(u.m.vpnNodes, cache, time.Now())
			okN, failN := 0, 0
			for _, o := range outcomes {
				// Publish 类型 / 延迟 / 速度 (or 失败) straight into the pool so
				// the picker rows update immediately, not on the next reload.
				class := ""
				for i := range u.m.vpnNodes {
					if u.m.vpnNodes[i].id() != o.NodeID {
						continue
					}
					class = u.m.vpnNodes[i].classTag()
					if u.m.probeResults == nil {
						u.m.probeResults = map[string]probeResult{}
					}
					if o.Err == nil && o.Bps > 0 {
						okN++
						rememberVPNGateSpeed(o.NodeID, o.Bps)
						u.m.probeResults[o.NodeID] = probeResult{State: "ok", MS: o.HandshakeMS, Bps: o.Bps, Purity: o.Purity}
						u.m.vpnNodes[i].ProbeState = "ok"
						u.m.vpnNodes[i].ProbeMS = o.HandshakeMS
						u.m.vpnNodes[i].LatencyMS = o.HandshakeMS
						u.m.vpnNodes[i].MeasuredBps = o.Bps
						u.m.vpnNodes[i].ProbeErr = ""
					} else {
						failN++
						u.m.probeResults[o.NodeID] = probeResult{State: "fail", Err: probeFailReason(o), Purity: o.Purity}
						u.m.vpnNodes[i].ProbeState = "fail"
						u.m.vpnNodes[i].ProbeMS = 0
						u.m.vpnNodes[i].MeasuredBps = 0
						u.m.vpnNodes[i].ProbeErr = probeFailReason(o)
					}
					break
				}
				prefix := o.NodeID
				if class != "" {
					prefix += "[" + class + "]"
				}
				u.addLog(prefix+" "+o.Summary(), o.Err != nil)
			}
			u.m.vpnProbeOK = okN
			u.m.vpnProbeFail = failN
			u.m.vpnMeasured = true
			if !cancelled {
				u.addLog(trf("延迟测试完成：成功 %d / 失败 %d（共 %d 个节点）", okN, failN, len(outcomes)), false)
			}
			u.invalidate()
		})
	}()
}

func (u *natUI) vpnCountryPopupRow(c *walk.Canvas, x, y, w, h float64, co vpnGateCountry, cur, expanded bool) {
	id := "vpncountry:" + co.CC
	r := u.r(x+6, y, w-12, h)
	if u.m.hover == id {
		u.fillRound(c, th.cardHover, r, ctrlRadius)
	}
	u.flagChip(c, x+16, y+(h-18)/2, 26, 18, co.CC)
	if expanded {
		u.icon(c, "chevron", x+48, y+h/2-6, 12, th.accent)
	} else {
		u.icon(c, "chevron", x+48, y+h/2-6, 12, th.faint)
	}
	col := th.text
	if cur {
		col = th.accent
	}
	u.txt(c, x+68, y+(h-20)/2, w-68-134, 20, vpnCountryName(co), u.f.f10, col)
	u.textR(c, vpnCountrySub(co), u.f.f8, th.faint, u.r(x+w-128, y+(h-18)/2, 112, 18))
	u.addSpot(id, r, true)
}

// vpnClassColor is the phone client's slot colour: residential green, the
// datacenter fleet gold. Dark mode lightens the two accents; the light values
// are the phone's own #1B7F3B / #8A6D3B.
func (u *natUI) vpnClassColor(class string) walk.Color {
	dark := darkNow(u.m.set)
	switch class {
	case "residential":
		if dark {
			return rx(110, 205, 150)
		}
		return rx(27, 127, 59)
	case "datacenter":
		if dark {
			return rx(205, 170, 105)
		}
		return rx(138, 109, 59)
	}
	return th.text
}

// toneColor maps a GUI-independent purity verdict to a palette colour.
// The thresholds live in the purity package; this switch only renders them.
func toneColor(t purityTone) walk.Color {
	switch t {
	case tonePass:
		return th.ok
	case toneOver:
		return th.bad
	case toneNeutral:
		return th.dim
	case toneWarn:
		return th.warn
	default:
		return th.faint
	}
}

// drawRun draws one left-aligned text run at (x, y) and returns the x just
// past it plus gap. Widths come from the canvas, so fields never overlap; a
// run that would pass limitX is ellipsised inside the remaining space
// instead of running over its neighbour.
func (u *natUI) drawRun(c *walk.Canvas, x, y, h float64, s string, f *walk.Font, col walk.Color, gap, limitX float64) float64 {
	w := float64(u.measure(c, s, f)) / u.k
	if x+w > limitX {
		if limitX-x < 8 {
			return limitX
		}
		u.txt(c, x, y, limitX-x, h, s, f, col)
		return limitX + gap
	}
	u.txt(c, x, y, w+2, h, s, f, col)
	return x + w + gap
}

// drawCacheMark draws the cache marker after a cached field. The first cached
// field in the row carries the newest measurement time ("（缓存 11:20）");
// later ones just say cached.
func (u *natUI) drawCacheMark(c *walk.Canvas, x, y, h float64, withTime bool, fields purity.NodeFieldSet, gap, limitX float64) float64 {
	mark := "（缓存）"
	if withTime && !fields.NewestCacheAt.IsZero() {
		mark = "（缓存 " + cacheTimeLabel(fields.NewestCacheAt) + "）"
	}
	return u.drawRun(c, x, y, h, mark, u.f.f9, th.faint, gap, limitX)
}

// vpnNodePopupRow draws one VPN Gate node in the compact two-row layout.
// Line 1: slot name, server IP, FFraud, IPPure. Line 2: IPure, the observed
// exit IP when it differs from the server IP, the cache marker with the
// newest measurement time, and the measured latency/speed on the right.
// Every purity value comes from the structured NodeFields, never from a
// parsed display string, and each system is coloured by its own thresholds.
// The row's right-hand marker distinguishes the four real states: only a
// node confirmed from live connection state shows 已连接 with a green
// background; a pinned node only ever shows the tick.
func (u *natUI) vpnNodePopupRow(c *walk.Canvas, x, y, w, h float64, n vpnGateNode, slot string) {
	id := "pickvpnnode:" + n.id()
	r := u.r(x+6, y, w-12, h)
	status := nodeRowStatusFor(u.m.connected, u.m.connecting, liveOpenVPNNodeID(u.m.status), u.m.set.OpenVPNNode, n.id())
	if status == rowStatusConnected {
		u.fillRound(c, th.okSoft, r, ctrlRadius)
	} else if u.m.hover == id {
		u.fillRound(c, th.cardHover, r, ctrlRadius)
	}
	u.circleFill(c, th.faint, x+20, y+h/2, 3)

	// Right-hand reserve, kept clear on both lines: the marker text or tick.
	reserve := 16.0
	switch status {
	case rowStatusSelected:
		reserve = 46.0
	case rowStatusConnecting, rowStatusConnected:
		reserve = 56.0
	}
	left := x + 34
	limit1 := x + w - reserve
	// Line 2 also reserves the right-aligned latency/speed zone.
	limit2 := limit1 - 128

	now := time.Now()
	fields := purity.NodeFields(n.IP, n.PurityView, n.PurityObservation, now)
	timeShown := false
	markCached := func(cx, cy, ch float64, cached bool, limitX float64) float64 {
		if !cached {
			return cx
		}
		ncx := u.drawCacheMark(c, cx, cy, ch, !timeShown, fields, 8, limitX)
		timeShown = true
		return ncx
	}

	// Line 1: slot name, server IP, FFraud, IPPure — with the scores wrapping
	// to line 2 when the measured widths do not fit, never truncated.
	l1y, l1h := y+5, 20.0
	l2y, l2h := y+30, 16.0
	slotW := float64(u.measure(c, slot, u.f.f10)) / u.k
	ipW := float64(u.measure(c, n.IP, u.f.f10)) / u.k
	ffW := float64(u.measure(c, fields.FFraud.Text, u.f.f10)) / u.k
	// A cached field is wider than its text: account for the marker so the
	// fit check is honest.
	if fields.FFraud.Cached {
		ffW += float64(u.measure(c, "（缓存 00:00）", u.f.f9)) / u.k
	}
	ppW := float64(u.measure(c, fields.IPPure.Text, u.f.f10)) / u.k
	if fields.IPPure.Cached {
		ppW += float64(u.measure(c, "（缓存 00:00）", u.f.f9)) / u.k
	}
	lay := layoutNodeRowLine1(limit1-left, slotW, ipW, ffW, ppW, 8)
	cx := u.drawRun(c, left+lay.nameX, l1y, l1h, slot, u.f.f10, u.vpnClassColor(n.classKey()), 8, limit1)
	// The relay IP is always visible, even before any measurements.
	cx = u.drawRun(c, left+lay.ipX, l1y, l1h, n.IP, u.f.f10, th.text, 8, limit1)
	// Line 2 starts here, or after the wrapped scores.
	lx := left
	if lay.wrapScores {
		// Scores on line 2, ahead of the IPure field.
		lx = u.drawRun(c, lx, l2y, l2h, fields.FFraud.Text, u.f.f10, toneColor(ffraudTone(fields.FFraud)), 8, limit2)
		lx = markCached(lx, l2y, l2h, fields.FFraud.Cached, limit2)
		lx = u.drawRun(c, lx, l2y, l2h, fields.IPPure.Text, u.f.f10, toneColor(ippureTone(fields.IPPure)), 8, limit2)
		lx = markCached(lx, l2y, l2h, fields.IPPure.Cached, limit2)
	} else {
		cx = u.drawRun(c, left+lay.ffraudX, l1y, l1h, fields.FFraud.Text, u.f.f10, toneColor(ffraudTone(fields.FFraud)), 8, limit1)
		cx = markCached(cx, l1y, l1h, fields.FFraud.Cached, limit1)
		cx = u.drawRun(c, left+lay.ippureX, l1y, l1h, fields.IPPure.Text, u.f.f10, toneColor(ippureTone(fields.IPPure)), 8, limit1)
		_ = markCached(cx, l1y, l1h, fields.IPPure.Cached, limit1)
	}

	// Line 2: IPure level, the observed exit IP when it differs from the
	// server IP, and the measured latency/speed on the right.
	lx = u.drawRun(c, lx, l2y, l2h, fields.IPure.Text, u.f.f9, toneColor(ipureTone(fields.IPure)), 8, limit2)
	lx = markCached(lx, l2y, l2h, fields.IPure.Cached, limit2)
	if fields.ExitIP != "" && fields.ExitIP != n.IP {
		lx = u.drawRun(c, lx, l2y, l2h, tr("出口IP ")+fields.ExitIP, u.f.f9, th.dim, 8, limit2)
	}
	// The full timestamp is always available on hover in the status row.
	label := vpnGateSourceLabel(n)
	if lx+float64(u.measure(c, label, u.f.f9))/u.k <= limit2 {
		u.drawRun(c, lx, l2y, l2h, label, u.f.f9, th.dim, 8, limit2)
	}
	latCol := th.faint
	switch n.ProbeState {
	case "ok":
		latCol = th.ok
	case "fail":
		latCol = rx(214, 69, 69)
	}
	u.textR(c, vpnNodeLatencyLabel(n), u.f.f9, latCol, u.r(limit1-120, l2y, 120, l2h))

	// Right-hand marker: only the live connection state may claim connected.
	switch status {
	case rowStatusConnected:
		u.textR(c, tr("已连接"), u.f.f10, th.ok, u.r(x+w-56, y, 48, h))
	case rowStatusConnecting:
		u.textR(c, tr("连接中…"), u.f.f10, th.warn, u.r(x+w-56, y, 48, h))
	case rowStatusSelected:
		u.textC(c, "✓", u.f.f10, th.accent, u.r(x+w-46, y, 28, h))
	}
	u.addSpot(id, r, true)
}

func (u *natUI) vpnRegionPopupRow(c *walk.Canvas, x, y, w, h float64, cc, name, sub string, cur bool) {
	id := "pickvpnregion:" + cc
	r := u.r(x+6, y, w-12, h)
	if u.m.hover == id {
		u.fillRound(c, th.cardHover, r, ctrlRadius)
	}
	if cc == "" {
		u.icon(c, "globe", x+16, y+h/2-8, 16, th.dim)
	} else {
		u.icon(c, "globe", x+30, y+h/2-7, 14, th.dim)
	}
	col := th.text
	if cur {
		col = th.accent
	}
	if sub == "" {
		// Phone parity: the top auto row is one full-width label with only a
		// tick on the right, so it never gets truncated by a side note.
		u.txt(c, x+54, y+(h-20)/2, w-54-54, 20, name, u.f.f10, col)
		if cur {
			u.textC(c, "✓", u.f.f10, th.accent, u.r(x+w-46, y, 28, h))
		}
	} else {
		u.txt(c, x+54, y+(h-20)/2, w-54-134, 20, name, u.f.f10, col)
		u.textR(c, sub, u.f.f8, th.faint, u.r(x+w-128, y+(h-18)/2, 112, 18))
	}
	u.addSpot(id, r, true)
}

// vpnRegionNames covers the countries VPN Gate actually serves, in the same
// Chinese the rest of the UI uses. The pool's own CountryLong is the fallback:
// a country outside this table still gets a usable row instead of a bare code.
var vpnRegionNames = map[string]string{
	"JP": "日本", "KR": "韩国", "US": "美国", "GB": "英国", "DE": "德国",
	"FR": "法国", "CA": "加拿大", "NL": "荷兰", "RU": "俄罗斯", "SG": "新加坡",
	"HK": "中国香港", "TW": "中国台湾", "TH": "泰国", "VN": "越南", "IN": "印度",
	"AU": "澳大利亚", "BR": "巴西", "TR": "土耳其", "PL": "波兰", "SE": "瑞典",
	"CH": "瑞士", "IT": "意大利", "ES": "西班牙", "MY": "马来西亚", "ID": "印度尼西亚",
	"PH": "菲律宾", "UA": "乌克兰", "RO": "罗马尼亚", "CZ": "捷克", "AT": "奥地利",
	"BE": "比利时", "DK": "丹麦", "NO": "挪威", "FI": "芬兰", "IE": "爱尔兰",
	"PT": "葡萄牙", "MX": "墨西哥", "AR": "阿根廷", "CL": "智利", "ZA": "南非",
	"EG": "埃及", "AE": "阿联酋", "IL": "以色列", "SA": "沙特阿拉伯", "KZ": "哈萨克斯坦",
	"GE": "格鲁吉亚", "MD": "摩尔多瓦", "BG": "保加利亚", "HU": "匈牙利", "GR": "希腊",
	"RS": "塞尔维亚", "HR": "克罗地亚", "SK": "斯洛伐克", "SI": "斯洛文尼亚", "LT": "立陶宛",
	"LV": "拉脱维亚", "EE": "爱沙尼亚", "IS": "冰岛", "NZ": "新西兰", "CO": "哥伦比亚",
	"PE": "秘鲁", "IR": "伊朗", "IQ": "伊拉克", "JO": "约旦", "LB": "黎巴嫩",
	"CY": "塞浦路斯", "MT": "马耳他", "LU": "卢森堡", "MO": "中国澳门", "KH": "柬埔寨",
	"MM": "缅甸", "NP": "尼泊尔", "BD": "孟加拉国", "PK": "巴基斯坦", "LK": "斯里兰卡",
	"MN": "蒙古",
}

// vpnRegionName is the dropdown label for a VPN Gate country: the Chinese name
// when known, otherwise the pool's English country name, otherwise the code.
func vpnRegionName(cc string) string {
	cc = strings.ToUpper(cc)
	if zh, ok := vpnRegionNames[cc]; ok {
		return tr(zh)
	}
	return cc
}

// vpnCountryName names one pool entry, using its CountryLong when the Chinese
// table does not know the code.
func vpnCountryName(c vpnGateCountry) string {
	if zh, ok := vpnRegionNames[c.CC]; ok {
		return tr(zh)
	}
	if c.Name != "" {
		return c.Name
	}
	return c.CC
}

// vpnCountryLabel is vpnCountryName for a code whose pool entry may not be
// loaded right now (the dropdown redraws before the first pool refresh).
func (u *natUI) vpnCountryLabel(cc string) string {
	for _, c := range u.m.vpnCountries {
		if c.CC == cc {
			return vpnCountryName(c)
		}
	}
	return vpnRegionName(cc)
}

// regionOption is one Psiphon egress country. The Chinese name is the i18n
// key; the English name doubles as the popup's second line.
type regionOption struct{ cc, zh, en string }

// psiphonRegionsFallback is the built-in egress table shown before the first
// successful Psiphon run. Afterwards the dropdown uses the live list Psiphon
// itself reports (see currentPsiphonRegions).
var psiphonRegionsFallback = []regionOption{
	{"US", "美国", "United States"},
	{"GB", "英国", "United Kingdom"},
	{"DE", "德国", "Germany"},
	{"FR", "法国", "France"},
	{"NL", "荷兰", "Netherlands"},
	{"CA", "加拿大", "Canada"},
	{"JP", "日本", "Japan"},
	{"KR", "韩国", "South Korea"},
	{"SG", "新加坡", "Singapore"},
	{"HK", "中国香港", "Hong Kong"},
	{"IN", "印度", "India"},
	{"AU", "澳大利亚", "Australia"},
}

// regionEnglishNames is the popup's second line for every country the shared
// Chinese table knows; codes outside it fall back to the code itself.
var regionEnglishNames = map[string]string{
	"JP": "Japan", "KR": "South Korea", "US": "United States", "GB": "United Kingdom", "DE": "Germany",
	"FR": "France", "CA": "Canada", "NL": "Netherlands", "RU": "Russia", "SG": "Singapore",
	"HK": "Hong Kong", "TW": "Taiwan, China", "TH": "Thailand", "VN": "Vietnam", "IN": "India",
	"AU": "Australia", "BR": "Brazil", "TR": "Turkey", "PL": "Poland", "SE": "Sweden",
	"CH": "Switzerland", "IT": "Italy", "ES": "Spain", "MY": "Malaysia", "ID": "Indonesia",
	"PH": "Philippines", "UA": "Ukraine", "RO": "Romania", "CZ": "Czechia", "AT": "Austria",
	"BE": "Belgium", "DK": "Denmark", "NO": "Norway", "FI": "Finland", "IE": "Ireland",
	"PT": "Portugal", "MX": "Mexico", "AR": "Argentina", "CL": "Chile", "ZA": "South Africa",
	"EG": "Egypt", "AE": "United Arab Emirates", "IL": "Israel", "SA": "Saudi Arabia", "KZ": "Kazakhstan",
	"GE": "Georgia", "MD": "Moldova", "BG": "Bulgaria", "HU": "Hungary", "GR": "Greece",
	"RS": "Serbia", "HR": "Croatia", "SK": "Slovakia", "SI": "Slovenia", "LT": "Lithuania",
	"LV": "Latvia", "EE": "Estonia", "IS": "Iceland", "NZ": "New Zealand", "CO": "Colombia",
	"PE": "Peru", "IR": "Iran", "IQ": "Iraq", "JO": "Jordan", "LB": "Lebanon",
	"CY": "Cyprus", "MT": "Malta", "LU": "Luxembourg", "MO": "Macao, China", "KH": "Cambodia",
	"MM": "Myanmar", "NP": "Nepal", "BD": "Bangladesh", "PK": "Pakistan", "LK": "Sri Lanka",
	"MN": "Mongolia",
}

// psiphonRegionOption names one live region code: Chinese from the shared
// country table, English from the English table, otherwise the code itself.
func psiphonRegionOption(cc string) regionOption {
	zh, en := cc, cc
	if name, ok := vpnRegionNames[cc]; ok {
		zh = name
	}
	if name, ok := regionEnglishNames[cc]; ok {
		en = name
	}
	return regionOption{cc: cc, zh: zh, en: en}
}

// currentPsiphonRegions is the dropdown's live list: the latest egress set
// Psiphon reported (cached in psiphon-regions.json, refreshed on every run),
// falling back to the built-in table before the first successful run. Memoized
// by file mtime so repaints do not re-read the file; all callers run on the UI
// thread, so no lock is needed.
var (
	regionCacheMTime time.Time
	regionCacheList  []regionOption
	regionCacheInit  bool
)

func currentPsiphonRegions() []regionOption {
	var mt time.Time
	if p := psiphonRegionsPath(); p != "" {
		if fi, err := os.Stat(p); err == nil {
			mt = fi.ModTime()
		}
	}
	if regionCacheInit && mt.Equal(regionCacheMTime) {
		return regionCacheList
	}
	regionCacheInit = true
	regionCacheMTime = mt
	codes := loadPsiphonRegions()
	if len(codes) == 0 {
		regionCacheList = psiphonRegionsFallback
		return regionCacheList
	}
	list := make([]regionOption, 0, len(codes))
	for _, cc := range codes {
		list = append(list, psiphonRegionOption(cc))
	}
	regionCacheList = list
	return list
}

// displayRegions covers codes shown on the home geo tile that are not
// selectable Psiphon egress options (the exit table must not offer the local
// country, but the tile still has to name it).
var displayRegions = map[string]regionOption{
	"CN": {"CN", "中国", "China"},
}

func regionOptionByCC(cc string) (regionOption, bool) {
	for _, r := range currentPsiphonRegions() {
		if r.cc == cc {
			return r, true
		}
	}
	if r, ok := displayRegions[cc]; ok {
		return r, true
	}
	// A saved region Psiphon no longer offers still deserves a real name.
	if _, ok := vpnRegionNames[cc]; ok {
		return psiphonRegionOption(cc), true
	}
	return regionOption{}, false
}

// regionName is the main display name: automatic, the translated country
// name, or the raw code when it is not in the table.
func regionName(cc string) string {
	if cc == "" {
		return tr("自动选择")
	}
	if r, ok := regionOptionByCC(cc); ok {
		return tr(r.zh)
	}
	return cc
}

// regionLabel is the info card's country line: the Chinese name plus the ISO
// code, so the row identifies the country in either language ("中国 · CN").
func regionLabel(cc string) string {
	if cc == "" {
		return tr("自动选择")
	}
	return regionName(cc) + " · " + strings.ToUpper(cc)
}

// regionSubName is the popup's second line: the English name, always in
// English — it is a proper noun.
func regionSubName(cc string) string {
	if cc == "" {
		return "Automatic"
	}
	if r, ok := regionOptionByCC(cc); ok {
		return r.en
	}
	return ""
}

// protoDisplayName is the human protocol name used by the dropdown: the names
// the user asked for — WireGuard / AWG / GOOL / MASQUE H2 / MASQUE H3.
func protoDisplayName(p string) string {
	switch p {
	case protoWG:
		return "WireGuard"
	case protoAWG:
		return "AWG"
	case protoMASQUE:
		return "MASQUE H3"
	case protoMASQUEH2:
		return "MASQUE H2"
	case protoWWarp:
		return "GOOL"
	case protoMASQUEMASQUE:
		return "MASQUE in MASQUE"
	default:
		return strings.ToUpper(p)
	}
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

// textW estimates a string's rendered width in design units for a given font
// size in points. MeasureTextPixels answers in device pixels and a canvas is
// not always at hand at layout time, so the estimate is character-class based,
// same as chipWidth.
func (u *natUI) textW(s string, pt float64) float64 {
	w := 0.0
	for _, r := range s {
		switch {
		case r > 0x2E80: // CJK and fullwidth forms
			w += pt * 1.0
		case r >= 'A' && r <= 'Z':
			w += pt * 0.62
		case r >= '0' && r <= '9':
			w += pt * 0.58
		default:
			w += pt * 0.52
		}
	}
	return w
}

// sessionUptime is how long the recorded session has been up, from the state
// file's start stamp.
func sessionUptime(st clientState) time.Duration {
	if !st.Connected || st.StartedAt == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, st.StartedAt)
	if err != nil {
		return 0
	}
	return time.Since(t)
}

func clockText(d time.Duration) string {
	if d <= 0 {
		return "00:00:00"
	}
	s := int64(d.Seconds())
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, (s/60)%60, s%60)
}

func lastOf(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	return v[len(v)-1]
}

// splitRate separates "12.4 KB/s" into the number and its unit, so the card can
// draw the number large and the unit a size smaller (the mock's treatment).
func splitRate(s string) (string, string) {
	if i := strings.LastIndexByte(s, ' '); i > 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// probeFailReason turns a probe outcome into the three words a row can show.
// The stage is the most useful part: it tells the user whether the relay was
// dead on arrival (端口不可达), never linked (握手超时) or linked but could not
// carry bytes (下载中断) — the difference between "this node is dead" and
// "this node is slow", which a bare 失败 cannot express.
func probeFailReason(o ProbeOutcome) string {
	msg := ""
	if o.Err != nil {
		msg = o.Err.Error()
	}
	switch o.Stage {
	case "start":
		if strings.Contains(msg, "不可达") {
			return tr("端口不可达")
		}
		return tr("启动失败")
	case "handshake":
		if strings.Contains(msg, "deadline") || strings.Contains(msg, "超时") {
			return tr("握手超时")
		}
		return tr("握手失败")
	case "download":
		if strings.Contains(msg, "deadline") || strings.Contains(msg, "超时") {
			return tr("下载超时")
		}
		return tr("下载中断")
	}
	return tr("失败")
}
