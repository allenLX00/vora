//go:build windows

package main

import (
	"time"

	"github.com/lxn/walk"
)

// The shell: a compact macOS-inspired sidebar on the left and the active page
// on the right. The sidebar always shows icon + text labels and adapts its
// width across breakpoints (176 -> 150).
const (
	shellPadX  = 18.0
	shellHeadH = 72.0

	shellBodyY = shellHeadH + 10
	shellBodyH = 700 - shellBodyY - 14
)

func (u *natUI) sidebarW() float64 {
	switch {
	case u.winW <= 1000:
		return 150
	default:
		return 176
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
	{pageLogs, "logs", "日志"},
	{pageAbout, "info", "关于"},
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
		u.fillRound(c, th.accent, u.r(x+2, y+10, 3, h-20), 1.5)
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

	// Brand is separate from the bottom session indicator.
	const brandX, brandY, logoW = 18.0, 20.0, 34.0
	logoH := logoW * logoAspect
	u.drawLogo(c, brandX, brandY+(logoW-logoH)/2, logoW)
	tx := brandX + logoW + 12
	u.txt(c, tx, brandY+1, sw-tx-12, 32, productName, u.f.f16b, th.text)
	divY := brandY + logoW + 17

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
			iconCol, txtCol = th.accent, th.text
			font = u.f.f13b
		case u.m.hover == "nav:"+n.page:
			iconCol, txtCol = th.text, th.text
		}
		u.icon(c, n.icon, 28, y+12, 18, iconCol)
		u.txt(c, 56, y+10, sw-72, 22, tr(n.label), font, txtCol)
		u.addSpot("nav:"+n.page, r, true)
	}

	// Quiet footer: a session state and version, plus the active capture/core.
	cardY:=u.dh-65
	if cardY>navY+float64(len(navItems))*48+12 {
		u.hline(c,18,cardY,sw-36,th.line2)
		st,col:=tr("未连接"),th.faint
		switch {
		case u.m.connecting || u.m.working: st,col=tr("连接中…"),th.warn
		case u.m.connected && u.m.proxyLost: st,col=tr("代理异常"),th.warn
		case u.m.connected: st,col=tr("已连接"),th.ok
		}
		u.statusDot(c,22,cardY+17,3.5,col)
		u.txt(c,32,cardY+5,sw-90,24,st,u.f.f9,col)
		u.textR(c,shortVersion(),u.f.f8,th.faint,u.r(sw-70,cardY+5,52,24))
		capture:=tr("系统代理")
		if u.m.set.CaptureMode==captureTun {capture="TUN"}
		u.txt(c,18,cardY+31,sw-36,23,"mihomo · "+capture,u.f.f8,th.dim)
	}
}

func (u *natUI) paintPageHead(c *walk.Canvas) {
	x := u.contentX()
	u.txt(c, x, 16, u.contentW()-40, 28, tr(u.pageTitle()), u.f.f16b, th.text)
	u.txt(c, x, 46, u.contentW()-40, 18, tr(u.pageSubtitle()), u.f.f9, th.faint)
	u.hline(c, x, shellHeadH-2, u.contentW(), th.line2)
}

// paintAppearancePills is the theme/language pair in Home's top-right corner.
func (u *natUI) paintAppearancePills(c *walk.Canvas, y,right float64) {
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
	lx := right - lw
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
	u.fillRound(c, bg, r, ctrlRadius)
	u.strokeRound(c, border, r, ctrlRadius)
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
