//go:build windows

package main

import (
	"strconv"
	"strings"

	"github.com/lxn/walk"
)

// ---------------------------------------------------------------------------
// 手动添加 / 编辑节点
//
// 节点页以前只能「导入」（分享链接 / 订阅 / YAML），不能手填一个节点，也不能
// 改已导入节点的服务器、UUID、WS 路径这些字段。promptNodeEditor 就是这个表单：
// 编辑时用 ProxySpec 回填，提交后按与分享链接解析器相同的字段形状写入（含
// ws-opts 折叠），渲染、测延迟与链式连接都按普通节点对待。
// ---------------------------------------------------------------------------

// promptNodeEditor 弹出节点表单。isNew 决定标题/默认值语义（vmess 的默认
// cipher/alterId 只在空值时补）。返回编辑后的 ProxySpec（保留 seed 的 SubID）。
func (u *natUI) promptNodeEditor(title string, seed ProxySpec, isNew bool) (ProxySpec, bool) {
	dlg, err := walk.NewDialogWithFixedSize(u.mw)
	if err != nil {
		u.addLog(tr("打开输入框失败")+": "+err.Error(), true)
		return ProxySpec{}, false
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
	dlg.SetTitle(title)

	vbox := walk.NewVBoxLayout()
	_ = vbox.SetMargins(walk.Margins{HNear: 24, VNear: 18, HFar: 24, VFar: 16})
	_ = vbox.SetSpacing(6)
	if err := dlg.SetLayout(vbox); err != nil {
		u.addLog(tr("输入框布局失败")+": "+err.Error(), true)
		return ProxySpec{}, false
	}

	newRow := func() walk.Container {
		row, rerr := walk.NewComposite(dlg)
		if rerr != nil {
			return nil
		}
		hbox := walk.NewHBoxLayout()
		_ = hbox.SetMargins(walk.Margins{})
		_ = hbox.SetSpacing(8)
		_ = row.SetLayout(hbox)
		return row
	}
	addCell := func(parent walk.Container, label, value string, labelW, editW int) *walk.LineEdit {
		if parent == nil {
			return nil
		}
		if lbl, lerr := walk.NewLabel(parent); lerr == nil {
			_ = lbl.SetText(label)
			lbl.SetTextColor(rx(96, 104, 120))
			_ = lbl.SetMinMaxSize(walk.Size{Width: labelW, Height: 20}, walk.Size{Width: labelW})
		}
		le, lerr := walk.NewLineEdit(parent)
		if lerr != nil {
			return nil
		}
		_ = le.SetText(value)
		le.SetMaxLength(512)
		le.SetTextColor(rx(28, 32, 40))
		_ = le.SetMinMaxSize(walk.Size{Width: editW, Height: 26}, walk.Size{Width: editW})
		return le
	}

	// ---- seed 回填 ----
	f := seed.Fields
	str := func(k string) string { return fieldString(f[k]) }
	typ0 := seed.Type
	if typ0 == "" {
		typ0 = "vmess"
	}
	cred0 := str("uuid")
	if cred0 == "" {
		cred0 = str("password")
	}
	if cred0 == "" {
		cred0 = str("username")
	}
	port0 := str("port")
	if port0 == "" {
		port0 = "443"
	}
	aid0 := str("alterId")
	if aid0 == "" {
		aid0 = str("alterid")
	}
	if aid0 == "" && typ0 == "vmess" && isNew {
		aid0 = "0"
	}
	cipher0 := str("cipher")
	if cipher0 == "" && typ0 == "vmess" && isNew {
		cipher0 = "auto"
	}
	net0 := strings.ToLower(str("network"))
	path0 := str("path")
	host0 := str("host")
	if opts, ok := f["ws-opts"].(map[string]any); ok {
		if pv := fieldString(opts["path"]); pv != "" {
			path0 = pv
		}
		if hd, ok := opts["headers"].(map[string]any); ok {
			for k, v := range hd {
				if strings.EqualFold(k, "host") && fieldString(v) != "" {
					host0 = fieldString(v)
				}
			}
		}
	}
	if opts, ok := f["h2-opts"].(map[string]any); ok {
		if path0 == "" {
			path0 = fieldString(opts["path"])
		}
		if host0 == "" {
			if hs, ok := opts["host"].([]any); ok && len(hs) > 0 {
				host0 = fieldString(hs[0])
			}
		}
	}
	if path0 == "" && net0 == "grpc" {
		path0 = str("grpc-service-name")
	}
	tls0 := ""
	if b, ok := f["tls"].(bool); ok && b {
		tls0 = "tls"
	}
	sni0 := str("servername")
	if sni0 == "" {
		sni0 = str("sni")
	}
	fp0 := str("client-fingerprint")

	// ---- 表单 ----
	r1 := newRow()
	nameLE := addCell(r1, tr("名称"), seed.Name, 56, 404)

	r2 := newRow()
	typeLE := addCell(r2, tr("类型"), typ0, 56, 120)
	portLE := addCell(r2, tr("端口"), port0, 44, 110)

	r3 := newRow()
	srvLE := addCell(r3, tr("服务器"), str("server"), 56, 404)

	r4 := newRow()
	credLE := addCell(r4, tr("UUID / 密码"), cred0, 84, 376)

	r5 := newRow()
	cipherLE := addCell(r5, tr("加密 cipher"), cipher0, 84, 110)
	aidLE := addCell(r5, tr("alterId"), aid0, 52, 80)

	r6 := newRow()
	netLE := addCell(r6, tr("传输 network"), net0, 98, 110)
	tlsLE := addCell(r6, tr("TLS"), tls0, 32, 120)

	r7 := newRow()
	pathLE := addCell(r7, tr("路径 / gRPC 服务名"), path0, 152, 308)

	r8 := newRow()
	hostLE := addCell(r8, tr("Host 头"), host0, 84, 376)

	r9 := newRow()
	sniLE := addCell(r9, tr("SNI servername"), sni0, 108, 352)

	r10 := newRow()
	fpLE := addCell(r10, tr("指纹 fp"), fp0, 84, 376)

	if nameLE == nil || typeLE == nil || portLE == nil || srvLE == nil || credLE == nil ||
		cipherLE == nil || aidLE == nil || netLE == nil || tlsLE == nil || pathLE == nil ||
		hostLE == nil || sniLE == nil || fpLE == nil {
		u.addLog(tr("输入框创建失败"), true)
		return ProxySpec{}, false
	}

	hintLbl, _ := walk.NewLabel(dlg)
	if hintLbl != nil {
		_ = hintLbl.SetText(tr("传输：ws / tcp / grpc / h2；TLS 填 tls 或留空；WS 路径可带 ?ed= 查询串"))
		hintLbl.SetTextColor(rx(128, 136, 150))
	}
	errLabel, _ := walk.NewLabel(dlg)
	if errLabel != nil {
		_ = errLabel.SetText(" ")
		errLabel.SetTextColor(rx(198, 60, 60))
	}

	row, err := walk.NewComposite(dlg)
	if err != nil {
		u.addLog(tr("输入框创建失败")+": "+err.Error(), true)
		return ProxySpec{}, false
	}
	hbox := walk.NewHBoxLayout()
	_ = hbox.SetMargins(walk.Margins{})
	_ = hbox.SetSpacing(8)
	_ = row.SetLayout(hbox)
	if sp, serr := walk.NewHSpacer(row); serr == nil {
		_ = sp
	}
	okBtn, err := walk.NewPushButton(row)
	if err != nil {
		u.addLog(tr("输入框创建失败")+": "+err.Error(), true)
		return ProxySpec{}, false
	}
	_ = okBtn.SetText(tr("确定"))
	_ = okBtn.SetMinMaxSize(walk.Size{Width: 92, Height: 30}, walk.Size{Width: 92, Height: 30})
	cancelBtn, err := walk.NewPushButton(row)
	if err != nil {
		u.addLog(tr("输入框创建失败")+": "+err.Error(), true)
		return ProxySpec{}, false
	}
	_ = cancelBtn.SetText(tr("取消"))
	_ = cancelBtn.SetMinMaxSize(walk.Size{Width: 92, Height: 30}, walk.Size{Width: 92, Height: 30})
	_ = dlg.SetDefaultButton(okBtn)
	_ = dlg.SetCancelButton(cancelBtn)

	accepted := seed
	fail := func(msg string, focus *walk.LineEdit) {
		if errLabel != nil {
			_ = errLabel.SetText("⚠ " + msg)
		}
		if focus != nil {
			focus.SetFocus()
		}
	}
	submit := func() {
		name := strings.TrimSpace(normalizeFieldInput(nameLE.Text()))
		typ := strings.ToLower(strings.TrimSpace(normalizeFieldInput(typeLE.Text())))
		server := strings.TrimSpace(normalizeFieldInput(srvLE.Text()))
		portStr := strings.TrimSpace(normalizeFieldInput(portLE.Text()))
		cred := strings.TrimSpace(normalizeFieldInput(credLE.Text()))
		cipherVal := strings.TrimSpace(normalizeFieldInput(cipherLE.Text()))
		aidStr := strings.TrimSpace(normalizeFieldInput(aidLE.Text()))
		netStr := strings.ToLower(strings.TrimSpace(normalizeFieldInput(netLE.Text())))
		tlsStr := strings.ToLower(strings.TrimSpace(normalizeFieldInput(tlsLE.Text())))
		pathVal := strings.TrimSpace(normalizeFieldInput(pathLE.Text()))
		hostVal := strings.TrimSpace(normalizeFieldInput(hostLE.Text()))
		sniVal := strings.TrimSpace(normalizeFieldInput(sniLE.Text()))
		fpVal := strings.TrimSpace(normalizeFieldInput(fpLE.Text()))

		switch typ {
		case "vmess", "vless", "trojan", "ss", "socks5", "http":
		default:
			fail(tr("类型仅支持 vmess / vless / trojan / ss / socks5 / http"), typeLE)
			return
		}
		if server == "" {
			fail(tr("请输入服务器地址"), srvLE)
			return
		}
		portN, perr := strconv.Atoi(portStr)
		if perr != nil || portN < 1 || portN > 65535 {
			fail(tr("端口需为 1-65535 的数字"), portLE)
			return
		}
		if typ != "socks5" && typ != "http" && cred == "" {
			fail(tr("请输入 UUID 或密码"), credLE)
			return
		}
		aidN := 0
		if aidStr != "" {
			n, aerr := strconv.Atoi(aidStr)
			if aerr != nil || n < 0 {
				fail(tr("alterId 需为非负整数"), aidLE)
				return
			}
			aidN = n
		}
		switch netStr {
		case "", "tcp", "ws", "websocket", "grpc", "h2", "http":
		default:
			fail(tr("传输仅支持 tcp / ws / grpc / h2"), netLE)
			return
		}
		if netStr == "websocket" {
			netStr = "ws"
		}
		tlsOn := false
		switch tlsStr {
		case "tls", "true", "1", "yes", "on", "是", "开":
			tlsOn = true
		case "", "none", "false", "0", "no", "off", "否", "关":
		default:
			fail(tr("TLS 填 tls 或留空"), tlsLE)
			return
		}
		if typ == "ss" && cipherVal == "" {
			fail(tr("SS 需要填写加密方法（如 aes-256-gcm）"), cipherLE)
			return
		}
		if typ == "vmess" && cipherVal == "" {
			cipherVal = "auto"
		}

		nf := map[string]any{}
		putField(nf, "server", server, false)
		putField(nf, "port", portN, false)
		switch typ {
		case "vmess":
			putField(nf, "uuid", cred, false)
			putField(nf, "alterId", aidN, false)
			putField(nf, "cipher", cipherVal, false)
		case "vless":
			putField(nf, "uuid", cred, false)
		case "trojan":
			putField(nf, "password", cred, false)
		case "ss":
			putField(nf, "cipher", cipherVal, false)
			putField(nf, "password", cred, false)
		case "socks5", "http":
			if cred != "" {
				putField(nf, "username", cred, false)
			}
		}
		if netStr != "" && netStr != "tcp" {
			putField(nf, "network", netStr, false)
		}
		if tlsOn {
			putField(nf, "tls", true, false)
		}
		if sniVal != "" {
			putField(nf, "servername", sniVal, false)
		}
		if fpVal != "" {
			putField(nf, "client-fingerprint", fpVal, false)
		}
		switch netStr {
		case "ws":
			opts := map[string]any{}
			if pathVal != "" {
				opts["path"] = pathVal
			}
			if hostVal != "" {
				opts["headers"] = map[string]any{"Host": hostVal}
			}
			if len(opts) > 0 {
				putField(nf, "ws-opts", opts, false)
			}
		case "grpc":
			if pathVal != "" {
				putField(nf, "grpc-service-name", pathVal, false)
			}
		case "h2", "http":
			opts := map[string]any{}
			if pathVal != "" {
				opts["path"] = pathVal
			}
			if hostVal != "" {
				opts["host"] = []any{hostVal}
			}
			if len(opts) > 0 {
				putField(nf, "h2-opts", opts, false)
			}
		}

		if name == "" {
			name = server
		}
		sp := seed
		sp.Name = name
		sp.Type = typ
		sp.Fields = nf
		sp.DelayMS = 0
		sp.DelayErr = false
		accepted = sp
		dlg.Accept()
	}
	okBtn.Clicked().Attach(submit)
	cancelBtn.Clicked().Attach(func() { dlg.Cancel() })
	nameLE.SetFocus()
	nameLE.SetTextSelection(0, len([]rune(seed.Name)))

	if dlg.Run() != walk.DlgCmdOK {
		return ProxySpec{}, false
	}
	return accepted, true
}

// addManualNode 打开「手动添加节点」表单并把它追加进 CustomProxies。
// 手动节点没有订阅来源（SubID 为空，显示在「全部订阅」），因此顺手把节点页的
// 订阅筛选清掉，否则刚添加的节点可能被当前的订阅筛选藏起来。
func (u *natUI) addManualNode() {
	seed := ProxySpec{Type: "vmess", Fields: map[string]any{}}
	sp, ok := u.promptNodeEditor(tr("手动添加节点"), seed, true)
	if !ok {
		return
	}
	used := map[string]bool{}
	for _, p := range u.m.set.CustomProxies {
		used[p.Name] = true
	}
	sp.Name = SafeProxyName("", sp.Name, used)
	sp.SubID = ""
	u.m.set.CustomProxies = append(u.m.set.CustomProxies, sp)
	u.m.set.ActiveSub = ""
	if err := saveSettings(u.m.set); err != nil {
		u.addLog(tr("设置保存失败: ")+err.Error(), true)
	}
	u.addLog(tr("已添加节点")+": "+sp.Name, false)
	u.invalidate()
}

// editNodeByName 打开节点编辑框修改指定节点（按名字匹配 CustomProxies）。
// 改名时同步更新 ActiveProxy / Pin / Starred 里的引用，保持选中状态。
func (u *natUI) editNodeByName(name string) {
	idx := -1
	for i, p := range u.m.set.CustomProxies {
		if p.Name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		u.addLog(tr("未找到节点")+": "+name, true)
		return
	}
	old := u.m.set.CustomProxies[idx]
	sp, ok := u.promptNodeEditor(tr("编辑节点"), old, false)
	if !ok {
		return
	}
	if sp.Name != old.Name {
		used := map[string]bool{}
		for i, p := range u.m.set.CustomProxies {
			if i != idx {
				used[p.Name] = true
			}
		}
		sp.Name = SafeProxyName("", sp.Name, used)
	}
	sp.SubID = old.SubID
	u.m.set.CustomProxies[idx] = sp
	if sp.Name != old.Name {
		if u.m.set.ActiveProxy == old.Name {
			u.m.set.ActiveProxy = sp.Name
		}
		if u.m.set.Pin == old.Name {
			u.m.set.Pin = sp.Name
		}
		for i, n := range u.m.set.Starred {
			if n == old.Name {
				u.m.set.Starred[i] = sp.Name
			}
		}
	}
	if err := saveSettings(u.m.set); err != nil {
		u.addLog(tr("设置保存失败: ")+err.Error(), true)
	}
	u.addLog(tr("已保存节点")+": "+sp.Name+tr("（重新连接后生效）"), false)
	u.invalidate()
}
