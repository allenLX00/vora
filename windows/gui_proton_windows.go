//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/lxn/walk"
)

const protonPopupRowsMax = 10

var defaultProtonFreeRegions = []string{"JP", "US", "NL", "SG", "CH", "CA", "NO", "PL", "RO", "MX"}

type protonPopupRow struct {
	kind  int // 0=auto, 1=refresh, 2=country
	cc    string
	count int
}

// protonRegionAnchor places the Proton VPN region dropdown at the third exit
// slot inside the Settings exit card (replacing the removed URnetwork slot).
func (u *natUI) protonRegionAnchor() (x, y, w, h float64) {
	if u.m.page == pageHome { r:=u.homeLayout().Exit; return r.X,r.Y,r.W,r.H }
	_, _, exit := u.settingsTops()
	return u.settingsFieldAnchor(exit, 258)
}

func (u *natUI) loadProtonLocalState() {
	if acct, err := loadProtonAccount(); err == nil && acct != nil {
		u.m.protonAcct = acct
	} else {
		u.m.protonAcct = nil
	}
	if servers, _ := loadProtonServersCache(); len(servers) > 0 {
		u.m.protonServers = servers
	}
}

func (u *natUI) protonProxyAddr() string {
	if u.m.connected && u.m.status.MixedPort > 0 {
		return fmt.Sprintf("127.0.0.1:%d", u.m.status.MixedPort)
	}
	return ""
}

// protonRunWithFallback executes fn using an active proxy if connected, then
// anti-censorship direct (DoH + Clean IP + TLS frag), and finally spins up a
// temporary WARP carrier tunnel automatically when direct access is blocked.
func (u *natUI) protonRunWithFallback(ctx context.Context, logf func(string), fn func(proxyAddr string) error) error {
	if addr := u.protonProxyAddr(); addr != "" {
		return fn(addr)
	}
	opts := defaultConnectOptions(u.m.proto, false, false)
	u.m.set.apply(&opts)
	opts.family = famV4
	opts.ipv6 = false
	carrier := func(mixedPort, apiPort int) []byte {
		if err := ensureAccount(ctx, opts); err != nil {
			return nil
		}
		results, run, err := runCachedScan(ctx, opts)
		if err != nil {
			return nil
		}
		for _, ce := range results {
			if ce.Working && ce.Endpoint != "" {
				return buildWARPProtonCarrier(opts, ce, run)(mixedPort, apiPort)
			}
		}
		return nil
	}
	return withProtonProxy(ctx, carrier, logf, fn)
}

func (u *natUI) refreshProtonServersAsync(force bool) {
	if u.m.protonBusy {
		return
	}
	if !force && len(u.m.protonServers) > 0 {
		return
	}
	u.m.protonBusy = true
	u.m.protonNote = tr("正在获取 Proton VPN 节点…")
	u.invalidate()
	go func() {
		ctx, cancel := context.WithTimeout(u.ctx, 180*time.Second)
		defer cancel()
		acct, _ := loadProtonAccount()
		var (
			servers []protonServer
			err     error
		)
		err = u.protonRunWithFallback(ctx, func(m string) {
			u.sync(func() {
				u.m.protonNote = m
				u.invalidate()
			})
		}, func(proxyAddr string) error {
			var e error
			if acct != nil && acct.Mode == "account" && acct.UID != "" {
				servers, e = refreshProtonServers(ctx, acct, proxyAddr)
			} else {
				acct, servers, e = loginProtonGuest(ctx, proxyAddr)
			}
			return e
		})
		u.sync(func() {
			u.m.protonBusy = false
			if err != nil {
				u.m.protonNote = trf("节点获取失败: %v", err)
				u.addLog("Proton VPN 节点获取失败: "+err.Error(), true)
			} else {
				u.m.protonAcct = acct
				u.m.protonServers = servers
				u.m.protonNote = trf("已获取 %d 个可用节点", len(servers))
				u.addLog(fmt.Sprintf("Proton VPN 节点已更新：%d 个可用节点", len(servers)), false)
			}
			u.invalidate()
		})
	}()
}

func (u *natUI) protonPopupRows() []protonPopupRow {
	rows := []protonPopupRow{
		{kind: 0}, // Auto
		{kind: 1}, // Refresh
	}
	counts := map[string]int{}
	for _, s := range u.m.protonServers {
		cc := strings.ToUpper(strings.TrimSpace(s.ExitCountry))
		if cc != "" {
			counts[cc]++
		}
	}
	regions := protonRegionsFromServers(u.m.protonServers)
	if len(regions) == 0 {
		regions = defaultProtonFreeRegions
	}
	for _, cc := range regions {
		rows = append(rows, protonPopupRow{
			kind:  2,
			cc:    cc,
			count: counts[cc],
		})
	}
	return rows
}

func (u *natUI) protonCountryLabel(cc string) string {
	cc = strings.ToUpper(strings.TrimSpace(cc))
	if cc == "" {
		return tr("自动选择（最低负载）")
	}
	return u.vpnCountryLabel(cc)
}

func (u *natUI) paintProtonRegionDropdownSmall(c *walk.Canvas, x, y, w, h float64, enabled bool) {
	box := u.r(x, y, w, h)
	u.fillRound(c, th.input, box, ctrlRadius)
	if u.m.hover == "drop:protonregion" && enabled {
		u.strokeRound(c, th.accentLine, box, ctrlRadius)
	}
	cc := strings.ToUpper(strings.TrimSpace(u.m.set.ProtonRegion))
	col := th.text
	if !enabled {
		col = th.faint
	}
	if cc == "" {
		u.icon(c, "globe", x+10, y+h/2-8, 16, col)
	} else {
		u.flagChip(c, x+10, y+(h-18)/2, 24, 18, cc)
	}
	label := tr("自动选择（最低负载）")
	if u.m.protonAcct != nil && u.m.protonAcct.Mode == "wgconf" && u.m.protonAcct.ImportedWG != nil {
		name := u.m.protonAcct.ImportedWG.ServerName
		if name == "" {
			name = u.m.protonAcct.ImportedWG.EntryIP
		}
		label = tr("已导入 .conf · ") + name
	} else if cc != "" {
		label = u.protonCountryLabel(cc)
	}
	u.textL(c, label, u.f.f10, col, u.r(x+42, y, w-60, h))
	u.icon(c, "chevron", x+w-22, y+h/2-6, 12, th.faint)
	u.addSpot("drop:protonregion", box, enabled)
}

func (u *natUI) paintProtonRegionPopup(c *walk.Canvas, ax, ay, aw, ah float64) {
	const (
		rowH = 34.0
		pad  = 6.0
	)
	rows := u.protonPopupRows()
	vis := len(rows)
	if vis > protonPopupRowsMax {
		vis = protonPopupRowsMax
	}
	maxScroll := len(rows) - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	if u.m.protonScroll > maxScroll {
		u.m.protonScroll = maxScroll
	}
	if u.m.protonScroll < 0 {
		u.m.protonScroll = 0
	}

	pw := aw
	if pw < 248 {
		pw = 248
	}
	ph := float64(vis)*rowH + pad*2
	px := ax + aw - pw
	if px < 12 {
		px = 12
	}
	py := ay + ah + 4
	if py+ph > u.dh-12 {
		py = ay - ph - 4
	}
	if py < 12 {
		py = 12
	}
	box := u.r(px, py, pw, ph)
	u.shadowRound(c, box, 12, shadowTint(), th.window)
	u.fillRound(c, th.card, box, 12)
	u.strokeRound(c, th.line, box, 12)

	curCC := strings.ToUpper(strings.TrimSpace(u.m.set.ProtonRegion))
	for i := 0; i < vis; i++ {
		row := rows[u.m.protonScroll+i]
		ry := py + pad + float64(i)*rowH
		rr := u.r(px+pad, ry, pw-pad*2, rowH-2)
		var id string
		selected := false
		switch row.kind {
		case 0:
			id = "pickprotonregion:"
			selected = curCC == ""
		case 1:
			id = "protonrefresh"
		case 2:
			id = "pickprotonregion:" + row.cc
			selected = curCC == row.cc
		}
		if selected {
			u.fillRound(c, th.accentSoft, rr, 8)
		} else if u.m.hover == id {
			u.fillRound(c, th.cardHover, rr, 8)
		}

		switch row.kind {
		case 0:
			u.icon(c, "globe", px+pad+10, ry+8, 16, th.accent)
			u.textL(c, tr("自动选择（最低负载）"), u.f.f10, th.text, u.r(px+pad+34, ry, pw-pad*2-42, rowH-2))
		case 1:
			u.icon(c, "refresh", px+pad+10, ry+8, 16, th.accent2)
			lbl := tr("刷新 Proton 节点列表")
			if u.m.protonBusy {
				lbl = tr("正在刷新 Proton 节点…")
			}
			u.textL(c, lbl, u.f.f10, th.accent2, u.r(px+pad+34, ry, pw-pad*2-42, rowH-2))
		case 2:
			u.flagChip(c, px+pad+10, ry+7, 24, 18, row.cc)
			u.textL(c, u.protonCountryLabel(row.cc), u.f.f10, th.text, u.r(px+pad+42, ry, pw-pad*2-96, rowH-2))
			if row.count > 0 {
				u.textR(c, fmt.Sprintf("%d", row.count), u.f.f9, th.dim, u.r(px+pw-pad-52, ry, 42, rowH-2))
			}
		}
		u.addSpot(id, rr, !(row.kind == 1 && u.m.protonBusy))
	}
}

// showProtonAuthDialog opens a native Windows dialog to manage Proton VPN
// guest mode, Proton account login, or WireGuard .conf import.
func (u *natUI) showProtonAuthDialog() bool {
	u.loadProtonLocalState()
	dlg, err := walk.NewDialogWithFixedSize(u.mw)
	if err != nil {
		u.addLog("Proton 对话框打开失败: "+err.Error(), true)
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
	_ = dlg.SetTitle(tr("Proton VPN 账号与配置"))
	vbox := walk.NewVBoxLayout()
	_ = vbox.SetMargins(walk.Margins{HNear: 20, VNear: 16, HFar: 20, VFar: 16})
	_ = vbox.SetSpacing(10)
	if err := dlg.SetLayout(vbox); err != nil {
		return false
	}

	statusText := tr("当前状态：免费游客模式（免登录，连接时自动获取免费节点）")
	if u.m.protonAcct != nil {
		switch {
		case u.m.protonAcct.Mode == "wgconf" && u.m.protonAcct.ImportedWG != nil:
			statusText = trf("当前状态：已导入 WireGuard .conf（%s · %s）",
				u.m.protonAcct.ImportedWG.ServerName, u.m.protonAcct.ImportedWG.EntryIP)
		case u.m.protonAcct.IsGuest:
			statusText = trf("当前状态：免费游客会话（%d 个免费节点可用）", len(u.m.protonServers))
		case u.m.protonAcct.Username != "":
			statusText = trf("当前状态：已登录 %s（Tier %d · %d 个节点）",
				u.m.protonAcct.Username, u.m.protonAcct.MaxTier, len(u.m.protonServers))
		}
	}
	statusLbl, _ := walk.NewLabel(dlg)
	if statusLbl != nil {
		_ = statusLbl.SetText(statusText)
		statusLbl.SetTextColor(rx(76, 86, 102))
	}

	addField := func(label string, password bool) *walk.LineEdit {
		row, _ := walk.NewComposite(dlg)
		h := walk.NewHBoxLayout()
		_ = h.SetMargins(walk.Margins{})
		_ = h.SetSpacing(8)
		_ = row.SetLayout(h)
		if l, _ := walk.NewLabel(row); l != nil {
			_ = l.SetText(label)
			_ = l.SetMinMaxSize(walk.Size{Width: 120}, walk.Size{Width: 120})
		}
		ed, _ := walk.NewLineEdit(row)
		if ed != nil && password {
			ed.SetPasswordMode(true)
		}
		return ed
	}
	userEd := addField(tr("Proton 用户名："), false)
	passEd := addField(tr("密码："), true)
	totpEd := addField(tr("2FA 验证码（可选）："), false)

	changed := false

	row1, _ := walk.NewComposite(dlg)
	h1 := walk.NewHBoxLayout()
	_ = h1.SetMargins(walk.Margins{})
	_ = h1.SetSpacing(8)
	_ = row1.SetLayout(h1)

	dlgCtx, dlgCancel := context.WithCancel(u.ctx)
	defer dlgCancel()
	var btnLogin, btnGuest *walk.PushButton
	setBusy := func(busy bool, msg string) {
		if btnLogin != nil {
			btnLogin.SetEnabled(!busy)
		}
		if btnGuest != nil {
			btnGuest.SetEnabled(!busy)
		}
		if statusLbl != nil && msg != "" {
			_ = statusLbl.SetText(msg)
		}
	}

	btnLogin, _ = walk.NewPushButton(row1)
	if btnLogin != nil {
		_ = btnLogin.SetText(tr("登录 Proton 账号"))
		btnLogin.Clicked().Attach(func() {
			user := strings.TrimSpace(userEd.Text())
			pass := passEd.Text()
			totp := strings.TrimSpace(totpEd.Text())
			if user == "" || pass == "" {
				walk.MsgBox(dlg, "Proton VPN", tr("请输入 Proton 用户名和密码"), walk.MsgBoxIconWarning)
				return
			}
			setBusy(true, tr("正在登录 Proton VPN（直连或自动隧道）…"))
			go func() {
				ctx, cancel := context.WithTimeout(dlgCtx, 180*time.Second)
				defer cancel()
				var acct *protonAccount
				var servers []protonServer
				lerr := u.protonRunWithFallback(ctx, func(m string) {
					dlg.Synchronize(func() {
						if dlgCtx.Err() == nil && statusLbl != nil {
							_ = statusLbl.SetText(m)
						}
					})
				}, func(proxyAddr string) error {
					var e error
					acct, servers, e = loginProton(ctx, user, pass, totp, proxyAddr)
					return e
				})
				dlg.Synchronize(func() {
					if dlgCtx.Err() != nil {
						return
					}
					if lerr != nil {
						setBusy(false, tr("登录失败：")+lerr.Error())
						walk.MsgBox(dlg, "Proton VPN", lerr.Error(), walk.MsgBoxIconError)
						return
					}
					u.m.protonAcct = acct
					u.m.protonServers = servers
					changed = true
					u.addLog(fmt.Sprintf("Proton VPN 已登录 %s（%d 个节点）", acct.Username, len(servers)), false)
					dlg.Accept()
				})
			}()
		})
	}
	btnGuest, _ = walk.NewPushButton(row1)
	if btnGuest != nil {
		_ = btnGuest.SetText(tr("免费游客刷新"))
		btnGuest.Clicked().Attach(func() {
			setBusy(true, tr("正在注册免费游客并拉取节点（直连或自动隧道）…"))
			go func() {
				ctx, cancel := context.WithTimeout(dlgCtx, 180*time.Second)
				defer cancel()
				var acct *protonAccount
				var servers []protonServer
				gerr := u.protonRunWithFallback(ctx, func(m string) {
					dlg.Synchronize(func() {
						if dlgCtx.Err() == nil && statusLbl != nil {
							_ = statusLbl.SetText(m)
						}
					})
				}, func(proxyAddr string) error {
					var e error
					acct, servers, e = loginProtonGuest(ctx, proxyAddr)
					return e
				})
				dlg.Synchronize(func() {
					if dlgCtx.Err() != nil {
						return
					}
					if gerr != nil {
						setBusy(false, tr("游客获取失败：")+gerr.Error())
						walk.MsgBox(dlg, "Proton VPN", gerr.Error(), walk.MsgBoxIconError)
						return
					}
					u.m.protonAcct = acct
					u.m.protonServers = servers
					changed = true
					u.addLog(fmt.Sprintf("Proton VPN 免费游客就绪（%d 个节点）", len(servers)), false)
					dlg.Accept()
				})
			}()
		})
	}

	row2, _ := walk.NewComposite(dlg)
	h2 := walk.NewHBoxLayout()
	_ = h2.SetMargins(walk.Margins{})
	_ = h2.SetSpacing(8)
	_ = row2.SetLayout(h2)

	if btnImport, _ := walk.NewPushButton(row2); btnImport != nil {
		_ = btnImport.SetText(tr("导入 WireGuard .conf…"))
		btnImport.Clicked().Attach(func() {
			fd := new(walk.FileDialog)
			fd.Title = tr("选择 Proton WireGuard 配置文件")
			fd.Filter = "WireGuard Config (*.conf)|*.conf|All Files (*.*)|*.*"
			ok, ferr := fd.ShowOpen(dlg)
			if ferr != nil || !ok {
				return
			}
			raw, rerr := os.ReadFile(fd.FilePath)
			if rerr != nil {
				walk.MsgBox(dlg, "Proton VPN", rerr.Error(), walk.MsgBoxIconError)
				return
			}
			acct, ierr := importProtonWGConf(string(raw))
			if ierr != nil {
				walk.MsgBox(dlg, "Proton VPN", ierr.Error(), walk.MsgBoxIconError)
				return
			}
			u.m.protonAcct = acct
			changed = true
			u.addLog("已导入 Proton WireGuard 配置: "+acct.ImportedWG.EntryIP, false)
			dlg.Accept()
		})
	}
	if btnLogout, _ := walk.NewPushButton(row2); btnLogout != nil {
		_ = btnLogout.SetText(tr("退出 / 恢复游客"))
		btnLogout.Clicked().Attach(func() {
			ctx, cancel := context.WithTimeout(u.ctx, 10*time.Second)
			defer cancel()
			_ = logoutProton(ctx, u.protonProxyAddr())
			u.m.protonAcct = nil
			changed = true
			u.addLog("已清除 Proton VPN 凭据，恢复免费游客模式", false)
			dlg.Accept()
		})
	}
	_, _ = walk.NewHSpacer(row2)
	if btnClose, _ := walk.NewPushButton(row2); btnClose != nil {
		_ = btnClose.SetText(tr("关闭"))
		btnClose.Clicked().Attach(func() { dlg.Cancel() })
	}

	_ = dlg.SetSize(walk.Size{Width: 460, Height: 290})
	dlg.Run()
	u.invalidate()
	return changed
}
