//go:build windows

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/lxn/walk"
)

const urnetPopupRows = 11

type urNetPopupRow struct {
	kind  int // 0=section/info, 1=proxy, 2=auto-region, 3=country
	proxy urNetProxy
	loc   urNetLocation
}

const (
	urnetRowAuto = iota
	urnetRowProxy
	urnetRowCountry
)

func (u *natUI) urnetRegionAnchor() (x, y, w, h float64) {
	_, _, exit := u.settingsTops()
	return u.settingsFieldAnchor(exit, 258)
}

func (u *natUI) loadURNetLocalState() {
	acct, err := loadURNetAccount()
	if err == nil {
		u.m.urnetAcct = acct
	} else {
		u.m.urnetAcct = nil
	}
	if locs, _ := loadURNetLocationsCache(); len(locs) > 0 {
		u.m.urnetLocs = locs
	}
}

func (u *natUI) urnetProxyByID(id string) (urNetProxy, bool) {
	for _, p := range u.m.urnetStatus.Proxies {
		if p.ClientID == id {
			return p, true
		}
	}
	managed := loadURNetManaged()
	if p, ok := managed[id]; ok {
		return p, true
	}
	return urNetProxy{}, false
}

func (u *natUI) urnetPopupRows() []urNetPopupRow {
	rows := make([]urNetPopupRow, 0, 1+len(u.m.urnetStatus.Proxies)+len(u.m.urnetLocs))
	rows = append(rows, urNetPopupRow{kind: urnetRowAuto})
	for _, p := range u.m.urnetStatus.Proxies {
		rows = append(rows, urNetPopupRow{kind: urnetRowProxy, proxy: p})
	}
	for _, l := range u.m.urnetLocs {
		rows = append(rows, urNetPopupRow{kind: urnetRowCountry, loc: l})
	}
	return rows
}

func (u *natUI) paintURNetRegionDropdownSmall(c *walk.Canvas, x, y, w, h float64, enabled bool) {
	box := u.r(x, y, w, h)
	u.fillRound(c, th.input, box, ctrlRadius)
	if u.m.hover == "drop:urnetregion" && enabled {
		u.strokeRound(c, th.accentLine, box, ctrlRadius)
	}
	cc := u.m.set.URNetRegion
	pin := u.m.set.URNetProxyID
	col := th.text
	if !enabled {
		col = th.faint
	}

	label := tr("自动优选 / 复用现有")
	if pin != "" {
		if px, ok := u.urnetProxyByID(pin); ok {
			if px.Country != "" {
				cc = px.Country
			}
			if px.ExitIP != "" {
				label = fmt.Sprintf("%s (%s)", px.ExitIP, px.endpoint())
			} else {
				label = px.endpoint()
			}
		} else {
			label = tr("固定代理 ") + urNetBatchKey(pin)
		}
	} else if cc != "" {
		label = regionName(cc)
	}

	if cc == "" {
		u.icon(c, "globe", x+10, y+h/2-8, 16, col)
	} else {
		u.flagChip(c, x+10, y+(h-18)/2, 24, 18, cc)
	}
	u.textL(c, label, u.f.f10, col, u.r(x+42, y, w-60, h))
	u.icon(c, "chevron", x+w-22, y+h/2-6, 12, th.faint)
	u.addSpot("drop:urnetregion", box, enabled)
}

func (u *natUI) paintURNetRegionPopup(c *walk.Canvas, ax, ay, aw, ah float64) {
	const (
		rowH    = 34.0
		pad     = 6.0
		headerH = 36.0
		pw      = 420.0
	)
	rows := u.urnetPopupRows()
	empty := u.m.urnetAcct == nil
	visible := len(rows)
	if visible > urnetPopupRows {
		visible = urnetPopupRows
	}
	if empty {
		visible = 1
	}
	ph := pad*2 + headerH + float64(visible)*rowH
	px := ax + aw - pw
	if px < 8 {
		px = 8
	}
	py := ay + ah + pad
	if py+ph > 686 {
		py = ay - pad - ph
	}
	if py < 4 {
		py = 4
	}
	box := u.r(px, py, pw, ph)
	u.shadowRound(c, box, panelRadius, shadowTint(), th.window)
	u.fillRound(c, th.card, box, panelRadius)
	u.strokeRound(c, mix(th.card, rx(255, 255, 255), 0.55), box, panelRadius)

	// Header row: title + "优选新 IP" (urnetrepin) + "刷新列表" (urnetrefresh)
	const (
		bw  = 84.0
		bh  = 26.0
		gap = 8.0
	)
	hy := py + pad
	u.txt(c, px+16, hy+(headerH-20)/2, pw-32-2*bw-gap-8, 20, tr("URnetwork 出口 / 代理"), u.f.f10b, th.text)
	by := hy + (headerH-bh)/2
	repinR := u.r(px+pw-16-2*bw-gap, by, bw, bh)
	refreshR := u.r(px+pw-16-bw, by, bw, bh)

	u.fillRound(c, th.accentSoft, repinR, ctrlRadius)
	u.textC(c, tr("优选新 IP"), u.f.f9, th.accent, repinR)
	u.addSpot("urnetrepin", repinR, u.m.urnetAcct != nil)

	rLabel := tr("刷新列表")
	rCol, rBg := th.accent, th.accentSoft
	if u.m.urnetBusy {
		rLabel = tr("刷新中…")
		rCol, rBg = th.faint, th.chip
	}
	u.fillRound(c, rBg, refreshR, ctrlRadius)
	u.textC(c, rLabel, u.f.f9, rCol, refreshR)
	if !u.m.urnetBusy {
		u.addSpot("urnetrefresh", refreshR, true)
	}

	if empty {
		note := tr("尚未授权登录 URnetwork 账号，请点击「授权 / 管理」登录")
		if u.m.urnetNote != "" {
			note = u.m.urnetNote
		}
		u.txt(c, px+16, hy+headerH+(rowH-20)/2, pw-32, 20, note, u.f.f9, th.warn)
		return
	}

	maxScroll := len(rows) - visible
	if u.m.urnetScroll > maxScroll {
		u.m.urnetScroll = maxScroll
	}
	if u.m.urnetScroll < 0 {
		u.m.urnetScroll = 0
	}
	curRegion := u.m.set.URNetRegion
	curPin := u.m.set.URNetProxyID
	top := hy + headerH
	for i := u.m.urnetScroll; i < u.m.urnetScroll+visible && i < len(rows); i++ {
		ry := top + float64(i-u.m.urnetScroll)*rowH
		row := rows[i]
		switch row.kind {
		case urnetRowAuto:
			id := "pickurnetregion:"
			r := u.r(px+6, ry, pw-12, rowH)
			if u.m.hover == id {
				u.fillRound(c, th.cardHover, r, ctrlRadius)
			}
			u.icon(c, "globe", px+16, ry+rowH/2-8, 16, th.dim)
			col := th.text
			if curRegion == "" && curPin == "" {
				col = th.accent
			}
			u.txt(c, px+46, ry+(rowH-20)/2, pw-160, 20, tr("自动优选 / 复用现有代理"), u.f.f10, col)
			u.textR(c, tr("AUTO"), u.f.f8, th.faint, u.r(px+pw-110, ry+(rowH-18)/2, 94, 18))
			u.addSpot(id, r, true)
		case urnetRowProxy:
			pxItem := row.proxy
			id := "pickurnetproxy:" + pxItem.ClientID
			delID := "delurnetproxy:" + pxItem.ClientID
			rowBox := u.r(px+6, ry, pw-52, rowH)
			delBox := u.r(px+pw-42, ry+4, 30, rowH-8)
			if u.m.hover == id {
				u.fillRound(c, th.cardHover, rowBox, ctrlRadius)
			}
			if pxItem.Country != "" {
				u.flagChip(c, px+16, ry+(rowH-18)/2, 24, 18, pxItem.Country)
			} else {
				u.statusDot(c, px+26, ry+rowH/2, 4, th.accent)
			}
			col := th.text
			if curPin == pxItem.ClientID {
				col = th.accent
			}
			txt := pxItem.endpoint()
			if pxItem.ExitIP != "" {
				txt = pxItem.ExitIP + " · " + pxItem.endpoint()
			}
			tag := tr("已有")
			if pxItem.OwnedByXEHN {
				tag = tr("XEHN")
			}
			u.txt(c, px+46, ry+(rowH-20)/2, pw-165, 20, txt, u.f.f10, col)
			u.textR(c, tag, u.f.f8, th.faint, u.r(px+pw-118, ry+(rowH-18)/2, 70, 18))
			u.addSpot(id, rowBox, true)

			delBg := th.chip
			delCol := th.bad
			if u.m.hover == delID {
				delBg = th.cardHover
			}
			u.fillRound(c, delBg, delBox, ctrlRadius)
			u.textC(c, "×", u.f.f10b, delCol, delBox)
			u.addSpot(delID, delBox, true)
		case urnetRowCountry:
			loc := row.loc
			id := "pickurnetregion:" + loc.CountryCode
			r := u.r(px+6, ry, pw-12, rowH)
			if u.m.hover == id {
				u.fillRound(c, th.cardHover, r, ctrlRadius)
			}
			u.flagChip(c, px+16, ry+(rowH-18)/2, 24, 18, loc.CountryCode)
			col := th.text
			if curRegion == loc.CountryCode && curPin == "" {
				col = th.accent
			}
			name := regionName(loc.CountryCode)
			if name == loc.CountryCode && loc.Name != "" {
				name = loc.Name
			}
			u.txt(c, px+46, ry+(rowH-20)/2, pw-165, 20, name, u.f.f10, col)
			sub := fmt.Sprintf("%s · %d", loc.CountryCode, loc.ProviderCount)
			u.textR(c, sub, u.f.f8, th.faint, u.r(px+pw-118, ry+(rowH-18)/2, 102, 18))
			u.addSpot(id, r, true)
		}
	}
}

func (u *natUI) refreshURNetMeta(force bool) {
	acct, err := loadURNetAccount()
	if err != nil {
		u.m.urnetAcct = nil
		u.invalidate()
		return
	}
	u.m.urnetAcct = acct
	if u.m.urnetBusy {
		return
	}
	if !force {
		if locs, at := loadURNetLocationsCache(); len(locs) > 0 && time.Since(at) < urNetLocCacheTTL && len(u.m.urnetStatus.Proxies) > 0 {
			u.m.urnetLocs = locs
			u.invalidate()
			return
		}
	}
	u.m.urnetBusy = true
	u.m.urnetNote = tr("正在刷新 URnetwork 地区与代理槽位…")
	u.invalidate()
	go func() {
		reqCtx, cancel := context.WithTimeout(u.ctx, 25*time.Second)
		defer cancel()
		api := newURNetAPI(acct.APIKey, geoProxyAddr(), 20*time.Second)
		status, serr := api.ListProxies(reqCtx)
		locs, lerr := api.Locations(reqCtx)
		if lerr == nil && len(locs) > 0 {
			saveURNetLocationsCache(locs)
		}
		if serr == nil {
			acct.Pro = status.Pro
			acct.SlotLimit = status.SlotLimit
			acct.CreatePerMin = status.CreatePerMin
			_ = saveURNetAccount(acct)
		}
		u.sync(func() {
			u.m.urnetBusy = false
			if serr != nil {
				u.m.urnetNote = trf("刷新失败：%s", serr.Error())
				u.addLog(tr("URnetwork 刷新失败: ")+serr.Error(), true)
			} else {
				u.m.urnetAcct = acct
				u.m.urnetStatus = status
				u.m.urnetNote = ""
				if len(locs) > 0 {
					u.m.urnetLocs = locs
				}
				u.addLog(trf("URnetwork 刷新成功：槽位 %d/%d，%d 个地区",
					len(status.Proxies), status.SlotLimit, len(u.m.urnetLocs)), false)
			}
			u.invalidate()
		})
	}()
}

func (u *natUI) deleteURNetProxyAsync(clientID string) {
	acct, err := loadURNetAccount()
	if err != nil {
		u.addLog(tr("请先登录 URnetwork 账号"), true)
		return
	}
	u.addLog(tr("正在删除 URnetwork 代理…"), false)
	go func() {
		reqCtx, cancel := context.WithTimeout(u.ctx, 20*time.Second)
		defer cancel()
		api := newURNetAPI(acct.APIKey, geoProxyAddr(), 20*time.Second)
		rerr := api.RemoveProxy(reqCtx, clientID)
		var status urNetAccountStatus
		if rerr == nil {
			status, _ = api.ListProxies(reqCtx)
		}
		u.sync(func() {
			if rerr != nil {
				u.addLog(tr("删除 URnetwork 代理失败: ")+rerr.Error(), true)
				return
			}
			u.m.urnetStatus = status
			if u.m.set.URNetProxyID == clientID {
				u.mutateSettings(func(s *clientSettings) { s.URNetProxyID = "" })
			}
			u.addLog(tr("已删除 URnetwork 代理 ")+urNetBatchKey(clientID), false)
			u.invalidate()
		})
	}()
}

func (u *natUI) showURNetAuthDialog() bool {
	u.loadURNetLocalState()
	dlg, err := walk.NewDialogWithFixedSize(u.mw)
	if err != nil {
		u.addLog(tr("打开授权窗口失败")+": "+err.Error(), true)
		return false
	}
	bg, _ := walk.NewSolidColorBrush(dialogSurface())
	if bg != nil {
		dlg.SetBackground(bg)
	}
	icon := styleDialog(dlg)
	defer func() {
		dlg.Dispose()
		if icon != nil {
			icon.Dispose()
		}
		if bg != nil {
			bg.Dispose()
		}
	}()
	dlg.SetTitle(tr("URnetwork 账号授权与管理"))

	vbox := walk.NewVBoxLayout()
	_ = vbox.SetMargins(walk.Margins{HNear: 24, VNear: 18, HFar: 24, VFar: 16})
	_ = vbox.SetSpacing(8)
	if err := dlg.SetLayout(vbox); err != nil {
		return false
	}

	statusLbl, _ := walk.NewLabel(dlg)
	updateStatusLabel := func() {
		if statusLbl == nil {
			return
		}
		if u.m.urnetAcct != nil {
			plan := tr("免费版")
			if u.m.urnetAcct.Pro {
				plan = "Pro"
			}
			_ = statusLbl.SetText(trf("当前已登录：%s（%s · 槽位 %d/%d）",
				maskURNetLabel(u.m.urnetAcct.Label), plan, len(u.m.urnetStatus.Proxies), u.m.urnetAcct.SlotLimit))
		} else {
			_ = statusLbl.SetText(tr("当前未登录。请打开 ur.io 获取 5 分钟授权码或粘贴 API Key。"))
		}
		statusLbl.SetTextColor(rx(55, 65, 81))
	}
	updateStatusLabel()

	topRow, _ := walk.NewComposite(dlg)
	if topRow != nil {
		hb := walk.NewHBoxLayout()
		_ = hb.SetMargins(walk.Margins{})
		_ = hb.SetSpacing(8)
		_ = topRow.SetLayout(hb)
		openBtn, _ := walk.NewPushButton(topRow)
		if openBtn != nil {
			_ = openBtn.SetText(tr("打开 ur.io 授权页"))
			_ = openBtn.SetMinMaxSize(walk.Size{Width: 160, Height: 28}, walk.Size{Width: 160, Height: 28})
			openBtn.Clicked().Attach(func() { openURL(urNetSettingsWebURL) })
		}
		_, _ = walk.NewHSpacer(topRow)
	}

	le, err := walk.NewLineEdit(dlg)
	if err != nil {
		return false
	}
	le.SetMaxLength(512)
	le.SetTextColor(rx(28, 32, 40))
	_ = le.SetMinMaxSize(walk.Size{Width: 440, Height: 26}, walk.Size{Width: 440, Height: 26})

	msgLbl, _ := walk.NewLabel(dlg)
	if msgLbl != nil {
		_ = msgLbl.SetText(" ")
		msgLbl.SetTextColor(rx(198, 60, 60))
	}

	btnRow, _ := walk.NewComposite(dlg)
	if btnRow == nil {
		return false
	}
	hb2 := walk.NewHBoxLayout()
	_ = hb2.SetMargins(walk.Margins{})
	_ = hb2.SetSpacing(8)
	_ = btnRow.SetLayout(hb2)

	codeBtn, _ := walk.NewPushButton(btnRow)
	keyBtn, _ := walk.NewPushButton(btnRow)
	logoutBtn, _ := walk.NewPushButton(btnRow)
	_, _ = walk.NewHSpacer(btnRow)
	closeBtn, _ := walk.NewPushButton(btnRow)

	_ = codeBtn.SetText(tr("授权码登录"))
	_ = keyBtn.SetText(tr("API Key 登录"))
	_ = logoutBtn.SetText(tr("退出登录"))
	_ = closeBtn.SetText(tr("关闭"))
	logoutBtn.SetEnabled(u.m.urnetAcct != nil)

	_ = codeBtn.SetMinMaxSize(walk.Size{Width: 96, Height: 30}, walk.Size{Width: 96, Height: 30})
	_ = keyBtn.SetMinMaxSize(walk.Size{Width: 100, Height: 30}, walk.Size{Width: 100, Height: 30})
	_ = logoutBtn.SetMinMaxSize(walk.Size{Width: 84, Height: 30}, walk.Size{Width: 84, Height: 30})
	_ = closeBtn.SetMinMaxSize(walk.Size{Width: 76, Height: 30}, walk.Size{Width: 76, Height: 30})

	loggedSuccess := false
	doLogin := func(byCode bool) {
		val := strings.TrimSpace(le.Text())
		if val == "" {
			if msgLbl != nil {
				msgLbl.SetTextColor(rx(198, 60, 60))
				_ = msgLbl.SetText(tr("⚠ 请先粘贴授权码或 API Key"))
			}
			le.SetFocus()
			return
		}
		codeBtn.SetEnabled(false)
		keyBtn.SetEnabled(false)
		logoutBtn.SetEnabled(false)
		if msgLbl != nil {
			msgLbl.SetTextColor(rx(59, 130, 246))
			_ = msgLbl.SetText(tr("正在连接 URnetwork 验证…"))
		}
		proxyAddr := geoProxyAddr()
		go func() {
			reqCtx, cancel := context.WithTimeout(u.ctx, 20*time.Second)
			defer cancel()
			var (
				acct   *urNetAccount
				status urNetAccountStatus
				lerr   error
			)
			if byCode {
				acct, status, lerr = loginURNetWithCode(reqCtx, val, proxyAddr)
			} else {
				acct, status, lerr = loginURNetWithKey(reqCtx, val, proxyAddr)
			}
			var locs []urNetLocation
			if lerr == nil {
				api := newURNetAPI(acct.APIKey, proxyAddr, 15*time.Second)
				if freshLocs, ferr := api.Locations(reqCtx); ferr == nil && len(freshLocs) > 0 {
					locs = freshLocs
					saveURNetLocationsCache(locs)
				}
			}
			u.mw.Synchronize(func() {
				codeBtn.SetEnabled(true)
				keyBtn.SetEnabled(true)
				if lerr != nil {
					logoutBtn.SetEnabled(u.m.urnetAcct != nil)
					if msgLbl != nil {
						msgLbl.SetTextColor(rx(198, 60, 60))
						_ = msgLbl.SetText("⚠ " + lerr.Error())
					}
					return
				}
				u.m.urnetAcct = acct
				u.m.urnetStatus = status
				if len(locs) > 0 {
					u.m.urnetLocs = locs
				}
				logoutBtn.SetEnabled(true)
				loggedSuccess = true
				u.addLog(trf("URnetwork 登录成功：%s（槽位 %d/%d）",
					maskURNetLabel(acct.Label), len(status.Proxies), acct.SlotLimit), false)
				dlg.Accept()
			})
		}()
	}

	codeBtn.Clicked().Attach(func() { doLogin(true) })
	keyBtn.Clicked().Attach(func() { doLogin(false) })
	logoutBtn.Clicked().Attach(func() {
		_ = clearURNetAccount()
		u.m.urnetAcct = nil
		u.m.urnetStatus = urNetAccountStatus{}
		u.mutateSettings(func(s *clientSettings) {
			s.URNet = false
			s.URNetProxyID = ""
		})
		u.m.urnet = false
		logoutBtn.SetEnabled(false)
		updateStatusLabel()
		if msgLbl != nil {
			msgLbl.SetTextColor(rx(22, 163, 74))
			_ = msgLbl.SetText(tr("已退出 URnetwork 账号"))
		}
		u.invalidate()
	})
	closeBtn.Clicked().Attach(func() { dlg.Cancel() })
	_ = dlg.SetDefaultButton(codeBtn)
	_ = dlg.SetCancelButton(closeBtn)
	le.SetFocus()

	dlg.Run()
	u.loadURNetLocalState()
	u.invalidate()
	return loggedSuccess || u.m.urnetAcct != nil
}
