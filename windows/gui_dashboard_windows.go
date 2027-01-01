//go:build windows

package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/lxn/walk"
)

// The approved map-first layout uses exactly the same map, orbital and chart
// animation functions. State, probes, core control and recovery stay outside
// the renderer. These sections can also be drawn independently for animation.
func (u *natUI) paintHome(c *walk.Canvas) {
	g := u.homeLayout()
	u.paintDashboardMap(c,g)
	u.paintDashboardLower(c,g)
}

func (u *natUI) paintDashboardMap(c *walk.Canvas,g homeGeo) {
	r:=g.Map
	u.cardPlain(c,r.X,r.Y,r.W,r.H)
	u.paintHeroWorldMap(c,r.X+1,r.Y+1,r.W-2,r.H-2,cardRadius-1)

	// Map status is derived from the existing session model, not the
	// selected-but-unconnected relay or the screenshot's example values.
	cc,_:=u.displayGeo()
	heading:=tr("本机")
	if cc!="" {heading=regionLabel(cc)}
	if u.m.connected && cc=="" {heading=tr("未知地区")}
	px,py:=r.X+14,r.Y+14
	purityLabel:=""
	purityCol:=th.dim
	if u.m.connected && !u.m.proxyLost && !u.m.connecting && !u.m.working {
		purityLabel=u.m.status.r11PurityLabel()
		p:=u.m.status.ExitPurity
		if p!=nil && p.Matches(u.m.status.ExitIP) && p.Score!=nil {
			purityCol=th.ok
			if p.Impure() {purityCol=th.bad}
		}
	}
	// The overlay only carries the region heading and the optional purity
	// line; protocol/source/latency already live in the cards below, so the
	// box shrinks to fit its measured content instead of a fixed wide panel.
	maxW:=math.Min(425,r.W-240)
	need:=51+float64(u.measure(c,heading,u.f.f15b))/u.k+14
	if purityLabel!="" {
		if pw:=float64(u.measure(c,purityLabel,u.f.f9))/u.k+26; pw>need {need=pw}
	}
	boxW:=dashboardMapCardWidth(need,maxW)
	ph:=44.0
	if purityLabel!="" {ph=64}
	u.fillRound(c,th.overlay,u.r(px,py,boxW,ph),ctrlRadius)
	u.strokeRound(c,th.line,u.r(px,py,boxW,ph),ctrlRadius)
	if cc!="" {u.flagChip(c,px+12,py+11,28,19,cc)} else {u.icon(c,"globe",px+16,py+11,19,th.dim)}
	u.txt(c,px+51,py+9,boxW-61,24,heading,u.f.f15b,th.text)
	if purityLabel!="" {
		u.txt(c,px+12,py+35,boxW-24,20,purityLabel,u.f.f9,purityCol)
	}

	// These remain the existing theme and language actions; they float
	// inside the map instead of consuming a separate dashboard title row.
	u.paintAppearancePills(c, r.Y+14, r.Right()-14)
}

// dashboardMapCardWidth fits the map status overlay to its measured content,
// keeping a compact minimum and respecting the space kept free for the
// top-right appearance pills.
func dashboardMapCardWidth(need,maxW float64) float64 {
	const minW=168.0
	if maxW<minW {maxW=minW}
	if need<minW {need=minW}
	if need>maxW {need=maxW}
	return need
}

func dashboardStatus(m *natModel) (string,walk.Color) {
	switch {
	case m.cancelling: return tr("正在取消…"),th.warn
	case m.connecting: return tr("正在建立隧道…"),th.warn
	case m.working: return tr("正在断开连接…"),th.warn
	case m.connected && m.healthPhase==healthRepairing: return tr("正在自动恢复"),th.warn
	case m.connected && m.proxyLost: return tr("系统代理异常"),th.warn
	case m.connected && m.healthPhase==healthSuspect: return tr("正在确认连接异常"),th.warn
	case m.connected && m.healthPhase==healthPaused: return tr("自动恢复已暂停"),th.warn
	case m.connected: return tr("已安全连接"),th.ok
	default: return tr("准备就绪"),th.dim
	}
}

func (u *natUI) paintDashboardLower(c *walk.Canvas,g homeGeo) {
	r:=g.Control
	u.cardPlain(c,r.X,r.Y,r.W,r.H)
	head,col:=dashboardStatus(u.m)
	u.statusDot(c,r.X+18,r.Y+22,3.5,col)
	u.txt(c,r.X+30,r.Y+8,r.W-42,28,head,u.f.f11b,col)
	u.paintConnectButton(c,g.DiscX,g.DiscY,g.DiscR)
	u.paintHomeDropdown(c,g.Protocol.X,g.Protocol.Y,g.Protocol.W,g.Protocol.H)
	if g.Chain {u.paintDashboardChains(c,g.Exit)} else {u.paintDashboardExit(c,g.Exit)}
	mode:= "WARP"
	if u.m.set.ConnMode=="subscription" {mode=tr("订阅")}
	capture:=tr("系统代理")
	if u.m.set.CaptureMode==captureTun {capture="TUN"}
	route:=tr("规则分流")
	switch u.m.set.ProxyMode {
	case modeGlobal: route=tr("全局")
	case modeDirect: route=tr("直连")
	}
	u.textC(c,mode+" · "+route+" · "+capture,u.f.f8,th.dim,u.r(r.X+8,r.Bottom()-24,r.W-16,18))

	u.paintDashboardMetrics(c,g)
	u.paintDashboardTraffic(c,g)
}

// The home exit selector reuses the exact settings-page drop IDs. All
// capability and IPv6 restrictions are kept; choosing a region/node is still
// handled by the original action switch, including live doSwitch().
func (u *natUI) paintDashboardExit(c *walk.Canvas,r dashRect) {
	m:=u.m
	id,cc,label:="", "",tr("直连")
	enabled:=!m.working && !m.connecting && !m.cancelling && u.exitOK() && u.exitV6OK()
	switch {
	case m.openvpn:
		id="drop:vpnregion";cc=m.set.OpenVPNRegion
		label="VPN Gate · "+tr("自动选择")
		if cc!="" {label="VPN Gate · "+u.vpnCountryLabel(cc)}
		if m.set.OpenVPNNode!="" {label+=" · "+tr("固定节点")}
		enabled=enabled && u.protoOK(probeOpenVPNProto)
	case m.proton:
		id="drop:protonregion";cc=strings.ToUpper(strings.TrimSpace(m.set.ProtonRegion))
		label="Proton VPN · "+tr("自动选择")
		if cc!="" {label="Proton VPN · "+u.protonCountryLabel(cc)}
		if m.protonAcct!=nil && m.protonAcct.Mode=="wgconf" && m.protonAcct.ImportedWG!=nil {
			label="Proton VPN · "+tr("已导入 .conf")
		}
	case m.customExit:
		// No region picker: the user supplied one exact proxy URL. The label
		// deliberately spells out the mandatory WARP front and never shows the
		// credentials.
		disp:=customExitDisplay(m.set.CustomExitURL)
		if disp=="" {disp=tr("未配置")}
		label="WARP → "+disp
		if m.connected && m.status.CustomExitMode {
			cc=strings.ToUpper(strings.TrimSpace(m.status.Country))
		}
	case m.psiphon:
		id="drop:region";cc=m.set.PsiphonRegion
		label="Psiphon · "+tr("自动选择")
		if cc!="" {label="Psiphon · "+regionName(cc)}
	}
	// Direct mode is an honest summary, not an inert dropdown arrow.
	br:=u.r(r.X,r.Y,r.W,r.H)
	u.fillRound(c,th.input,br,ctrlRadius)
	border:=th.line
	if enabled && id!="" && m.hover==id {border=th.accentLine}
	u.strokeRound(c,border,br,ctrlRadius)
	exitLabel:=tr("出口方式")
	labelW:=float64(u.measure(c,exitLabel,u.f.f9))/u.k+12
	u.txt(c,r.X+10,r.Y,labelW,r.H,exitLabel,u.f.f9,th.dim)
	lx:=r.X+10+labelW
	if cc!="" {u.flagChip(c,lx,r.Y+(r.H-16)/2,24,16,cc);lx+=33} else {u.icon(c,"globe",lx+1,r.Y+r.H/2-8,16,th.dim);lx+=24}
	textCol:=th.text
	if id!="" && !enabled {textCol=th.faint}
	end:=r.Right()-10
	if id!="" {end-=20;u.icon(c,"chevron",r.Right()-22,r.Y+r.H/2-6,12,th.faint)}
	font:=u.f.f10
	if float64(u.measure(c,label,font))/u.k>end-lx {font=u.f.f9}
	u.textL(c,label,font,textCol,u.r(lx,r.Y,end-lx,r.H))
	if id!="" {u.addSpot(id,br,enabled)}
}

// GOOL (WARP-in-WARP) retains both interactive outer and inner choices,
// reflowed into two rows to fit the lower-left control column.
func (u *natUI) paintDashboardChains(c *walk.Canvas,r dashRect) {
	for i,entry:=range []struct {label,prefix,current string}{
		{tr("外层"),"outer:",u.m.outerProto},{tr("内层"),"inner:",u.m.innerProto},
	} {
		y:=r.Y+float64(i)*32
		u.txt(c,r.X+3,y,44,28,entry.label,u.f.f9,th.dim)
		for j,p:=range []string{protoWG,protoAWG} {
			u.chipAt(c,entry.prefix+p,strings.ToUpper(p),r.X+52+float64(j)*60,y,entry.current==p,!u.m.working&&!u.m.connecting&&!u.m.cancelling)
		}
	}
}

func (u *natUI) paintDashboardMetrics(c *walk.Canvas,g homeGeo) {
	m:=u.m
	ipLabel:=tr("本机IP")
	if m.connected {ipLabel=tr("出口IP")}
	ip:=u.displayIP()
	if ip=="" {ip="—"}
	lat:="—";latCol:=th.dim
	if m.connected && !m.proxyLost && m.latency>0 {
		lat=fmt.Sprintf("%d ms",m.latency);latCol=th.ok
		if m.latency>=220 {latCol=th.bad} else if m.latency>=110 {latCol=th.warn}
	} else if m.connected && !m.proxyLost {lat=tr("检测中…")}
	uptime:="—"
	if m.connected {uptime=clockText(sessionUptime(m.status))} else if (m.connecting||m.working)&&!m.connectAt.IsZero() {uptime=clockText(time.Since(m.connectAt))}
	total:=byteText(m.sessionDown+m.sessionUp)
	labels:=[4]string{ipLabel,tr("节点延迟"),tr("连接时长"),tr("本次会话总流量")}
	vals:=[4]string{ip,lat,uptime,total}
	cols:=[4]walk.Color{th.text,latCol,th.text,th.text}
	for i,r:=range g.Metrics {
		u.cardPlain(c,r.X,r.Y,r.W,r.H)
		pad:=12.0
		labelH:=20.0
		u.txt(c,r.X+pad,r.Y+5,r.W-2*pad,labelH,labels[i],u.f.f9,th.dim)
		w:=r.W-2*pad
		if i==0 && ip!="—" {w-=25}
		font:=u.f.f17b
		if g.Compact {font=u.f.f15b}
		// IPv6 addresses or long totals must not spill into the next card.
		if float64(u.measure(c,vals[i],font))/u.k>w {font=u.f.f10b}
		u.txt(c,r.X+pad,r.Y+labelH+5,w,r.H-labelH-11,vals[i],font,cols[i])
		if i==0 && ip!="—" {u.iconButton(c,r.Right()-31,r.Bottom()-29,22,"copyip","copy",true)}
	}
}

func (u *natUI) paintDashboardTraffic(c *walk.Canvas,g homeGeo) {
	r:=g.Traffic
	u.cardPlain(c,r.X,r.Y,r.W,r.H)
	const pad=12.0
	x,y,w:=r.X+pad,r.Y+8,r.W-2*pad
	u.txt(c,x,y,120,24,tr("实时流量"),u.f.f11b,th.text)
	if u.m.connected && w>=500 {u.statusDot(c,x+92,y+12,3,th.ok)}
	down:="↓ "+speedText(lastOf(u.m.downRates))
	up:="↑ "+speedText(lastOf(u.m.upRates))
	uw:=float64(u.measure(c,up,u.f.f10b))/u.k+8
	dw:=float64(u.measure(c,down,u.f.f10b))/u.k+8
	if w>=120+uw+dw+8 {
		u.textR(c,up,u.f.f10b,th.up,u.r(x+w-uw,y,uw,24))
		u.textR(c,down,u.f.f10b,th.ok2,u.r(x+w-uw-dw-8,y,dw,24))
	} else {
		// Compact fallback retains both current rates with a smaller face.
		u.textR(c,down+"   "+up,u.f.f8,th.dim,u.r(x+80,y,w-80,24))
	}
	top:=y+32
	bottom:=r.Bottom()-10
	// Category share is intentionally not rendered: the space below the
	// header belongs to the live traffic chart and the totals line.
	statsH:=20.0
	if w<620 {statsH=34}
	chartH:=bottom-top-statsH-14
	if chartH>=35 {u.paintTrafficChart(c,x,top,w,chartH,g)}
	windowLabel:=tr("最近 60 秒")
	u.textR(c,windowLabel,u.f.f8,th.faint,u.r(x,top+chartH,w,14))
	sy:=top+chartH+14
	ds:=tr("下载")+" "+byteText(u.m.sessionDown)+" · "+tr("峰值")+" "+speedText(u.m.peakDown)
	us:=tr("上传")+" "+byteText(u.m.sessionUp)+" · "+tr("峰值")+" "+speedText(u.m.peakUp)
	if w<620 {
		u.txt(c,x,sy,w,16,ds,u.f.f8,th.dim);u.txt(c,x,sy+16,w,16,us,u.f.f8,th.dim)
	} else {
		u.txt(c,x,sy,w/2-4,18,ds,u.f.f8,th.dim);u.textR(c,us,u.f.f8,th.dim,u.r(x+w/2,sy,w/2,18))
	}
}
