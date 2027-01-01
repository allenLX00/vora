//go:build windows

package main

import (
	"time"

	"github.com/lxn/walk"
)

// The shell: a crisp Fluent-inspired sidebar on the left and the active page
// on the right. The sidebar always shows icon + text labels and adapts its
// width across breakpoints (240 -> 208).
const (
	shellPadX  = 24.0
	shellHeadH = 72.0

	shellBodyY = shellHeadH + 10
	shellBodyH = 700 - shellBodyY - 14
)

func (u *natUI) sidebarW() float64 {
	switch {
	case u.winW <= 1280:
		return 208
	default:
		return 236
	}
}

func (u *natUI) contentX() float64 { return u.sidebarW() + shellPadX }

func (u *natUI) contentW() float64 { return u.dw - u.contentX() - shellPadX }

type navItem struct {
	page, icon, label string
}

var navItems = []navItem{
	{pageHome, "home", "首页"},
	{pageNodes, "nodes", "模式"},
	{pageSettings, "settings", "设置"},
	{pageAbout, "info", "关于"},
	{pageLogs, "logs", "日志"},
}

func (u *natUI) paintShell(c *walk.Canvas) {
	u.paintSidebar(c)
	u.ay = 0
	if !u.pageAnimAt.IsZero() {
		if d := time.Since(u.pageAnimAt); d >= 0 && d < richPageDuration {
			t := float64(d) / float64(richPageDuration)
			e := 1 - (1-t)*(1-t)*(1-t)
			u.ay = int((1 - e) * 12 * u.k)
		}
	}
	if u.m.page != pageHome {
		u.paintPageHead(c)
	}
	switch u.m.page {
	case pageNodes:
		u.paintNodes(c)
	case pageSettings:
		u.paintSettings(c)
	case pageAbout:
		u.paintAbout(c, u.contentX(), shellBodyY, u.contentW())
	case pageLogs:
		u.paintLogs(c)
	default:
		u.paintHome(c)
	}
	u.ay = 0
	u.paintDropdownPopups(c)
	u.paintCaption(c, u.dw)
}

func (u *natUI) wallpaperAt(x, y float64) walk.Color { return th.window }

// navRowBg paints the active/hover backing for one nav row: Fluent soft accent
// pill with a crisp 3.5px vertical indicator bar on the left.
func (u *natUI) navRowBg(c *walk.Canvas, r walk.Rectangle, page string, x, y, w, h float64) {
	switch {
	case u.m.page == page:
		u.fillRound(c, th.accentSoft, r, navRadius)
		u.strokeRound(c, mix(th.accent, th.accentSoft, 0.72), r, navRadius)
		u.fillRound(c, th.accent, u.r(x+2, y+10, 3.5, h-20), 1.8)
	case u.m.hover == "nav:"+page:
		u.fillRound(c, th.cardHover, r, navRadius)
	}
}

func (u *natUI) paintSidebar(c *walk.Canvas) {
	h := u.mw.ClientBoundsPixels().Height
	if h < 10 {
		h = 700
	}
	sw := u.sidebarW()
	sep := u.sx(sw)

	// Full-height elevated rail with crisp 1px separator.
	u.fillRect(c, th.sidebar, pxRect(0, 0, sep, h))
	u.fillRect(c, th.line, pxRect(sep-1, 0, 1, h))

	// Compact horizontal brand header (logo on left, XEHN + live status pill on right).
	const (
		brandX = 18.0
		brandY = 18.0
		logoW  = 40.0
	)
	logoH := logoW * 321.0 / 512.0
	u.fillRound(c, th.inset, u.r(brandX-4, brandY-4, logoW+8, logoW+8), 12)
	u.strokeRound(c, th.line2, u.r(brandX-4, brandY-4, logoW+8, logoW+8), 12)
	u.drawLogo(c, brandX, brandY+(logoW-logoH)/2, logoW)

	tx := brandX + logoW + 14
	u.txt(c, tx, brandY-2, sw-tx-12, 24, "XEHN", u.f.f16b, th.text)

	// Live status pill directly beneath wordmark.
	st, col, soft := tr("未连接"), th.faint, th.inset
	switch {
	case u.m.connecting:
		st, col, soft = tr("连接中…"), th.warn, th.warnSoft
	case u.m.connected && u.m.proxyLost:
		st, col, soft = tr("直连中"), th.warn, th.warnSoft
	case u.m.connected:
		st, col, soft = tr("已连接"), th.ok, th.okSoft
	}
	stW := float64(u.measure(c, st, u.f.f8))/u.k + 22
	if stW > sw-tx-12 {
		stW = sw - tx - 12
	}
	pillR := u.r(tx, brandY+24, stW, 20)
	u.fillRound(c, soft, pillR, pillRad(20))
	u.statusDot(c, tx+9, brandY+34, 3.0, col)
	u.txt(c, tx+16, brandY+25, stW-20, 18, st, u.f.f8, col)

	// Subtle divider below brand header.
	divY := brandY + logoW + 22
	u.hline(c, 16, divY, sw-32, th.line2)

	// Navigation rows.
	navY := divY + 14
	for i, n := range navItems {
		y := navY + float64(i)*48
		r := u.r(14, y, sw-28, 42)
		u.navRowBg(c, r, n.page, 14, y, sw-28, 42)
		iconCol, txtCol := th.faint, th.dim
		font := u.f.f13
		switch {
		case u.m.page == n.page:
			iconCol, txtCol = th.accent, th.accent
			font = u.f.f13b
		case u.m.hover == "nav:"+n.page:
			iconCol, txtCol = th.text, th.text
		}
		u.icon(c, n.icon, 28, y+12, 18, iconCol)
		u.txt(c, 56, y+10, sw-72, 22, tr(n.label), font, txtCol)
		u.addSpot("nav:"+n.page, r, true)
	}

	// Bottom status card: takeover mode + mihomo core version.
	cardH := 56.0
	cardY := u.dh - cardH - 14
	if cardY > navY+float64(len(navItems))*48+12 {
		cr := u.r(14, cardY, sw-28, cardH)
		u.fillRound(c, th.inset, cr, 12)
		u.strokeRound(c, th.line2, cr, 12)

		modeTxt := tr("系统代理")
		if u.m.set.CaptureMode == captureTun {
			modeTxt = tr("TUN 全局")
		}
		if u.m.set.ConnMode == "subscription" {
			modeTxt += " · " + tr("订阅")
		} else {
			modeTxt += " · WARP"
		}
		u.txt(c, 24, cardY+10, sw-48, 18, modeTxt, u.f.f9, th.dim)

		coreVer := "mihomo " + orEmpty(u.m.coreVersion, tr("未探测"))
		u.txt(c, 24, cardY+31, sw-48, 16, coreVer, u.f.f8, th.faint)
	}
}

func (u *natUI) paintPageHead(c *walk.Canvas) {
	x := u.contentX()
	u.txt(c, x, 16, u.contentW()-40, 28, tr(u.pageTitle()), u.f.f16b, th.text)
	u.txt(c, x, 46, u.contentW()-40, 18, tr(u.pageSubtitle()), u.f.f9, th.faint)
	u.hline(c, x, shellHeadH-2, u.contentW(), th.line2)
}

// paintAppearancePills is the theme/language pair in Home's top-right corner.
func (u *natUI) paintAppearancePills(c *walk.Canvas, y float64) {
	themeIcon, themeLabel := "sun", tr("浅色")
	switch {
	case u.m.set.Theme == themeDark:
		themeIcon, themeLabel = "moon", tr("深色")
	case u.m.set.Theme == themeAuto:
		themeIcon, themeLabel = "monitor", tr("跟随系统")
	}
	lw := 72.0
	if u.m.set.Lang == langEN {
		lw = 96
	}
	langLabel := "中文"
	if u.m.set.Lang == langEN {
		langLabel = "English"
	}
	lx := u.dw - shellPadX - lw
	const themeW = 98.0
	tx := lx - 8 - themeW
	u.headPill(c, tx, y, themeW, themeIcon, themeLabel, "theme:cycle")
	u.headPill(c, lx, y, lw, "globe", langLabel, "lang:cycle")
}

// headPill is the bordered pill with an icon and a label used in the header.
func (u *natUI) headPill(c *walk.Canvas, x, y, w float64, icon, label, id string) {
	r := u.r(x, y, w, 28)
	bg := th.card
	border := th.line
	if u.m.hover == id {
		bg = th.cardHover
		border = th.accentLine
	}
	u.fillRound(c, bg, r, pillRad(28))
	u.strokeRound(c, border, r, pillRad(28))
	u.icon(c, icon, x+10, y+7, 14, th.dim)
	u.txt(c, x+29, y+4, w-34, 20, label, u.f.f9, th.text)
	u.addSpot(id, r, true)
}

func (u *natUI) pageTitle() string {
	switch u.m.page {
	case pageNodes:
		return "模式"
	case pageSettings:
		return "设置"
	case pageAbout:
		return "关于"
	case pageLogs:
		return "日志"
	default:
		return "首页"
	}
}

func (u *natUI) pageSubtitle() string {
	switch u.m.page {
	case pageNodes:
		return "切换连接模式 · 管理节点与分组"
	case pageSettings:
		return "连接与接管 · 分流规则 · 出口与启动"
	case pageAbout:
		return "本程序 · 开源许可 · 客户端更新 · 内核"
	case pageLogs:
		return "运行日志 · 连接记录 · 调试信息"
	default:
		return "快速概览 · 连接状态 · 节点信息"
	}
}
