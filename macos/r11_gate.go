package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"runtime"
	"sync"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
	"github.com/xhwarp/warp-client/internal/purity"
)

// Purity gate (R11): a Psiphon or VPN Gate exit is not connected until its
// live quality evidence passes the strict AND gate. An unmeasured exit is
// not a clean exit.

const (
	// gateMaxAttempts bounds Psiphon tunnel establishments in one connect
	// run, including the first one and every speed/purity restart. Speed
	// retries, purity retries and WARP endpoint rotation share this budget
	// through runConnectPsiphon's shared counter (see gateBudget below).
	gateMaxAttempts = 5
	// gateMaxSpeedRestarts bounds slow-exit restarts inside one gate loop;
	// a still-slow exit is accepted once the budget is spent (a slow network
	// must still connect).
	gateMaxSpeedRestarts = 1
	// gateBlockTTL is how long a refused exit IP stays refused in the
	// session-scoped blocklist. Matches vpnGateFailTTL.
	gateBlockTTL = 10 * time.Minute
	// gateTotalTimeout bounds one connect run's whole gate phase.
	gateTotalTimeout = 6 * time.Minute
	// gateMeasureTimeout bounds one full quality measurement (IPv4 + IPPure
	// + FFraud + IPure + Ping0, each with bounded retries).
	gateMeasureTimeout = 90 * time.Second
)

// gateAllFailedMessage is the exact user-facing message when no exit in the
// chosen region passes the gate. The per-attempt reasons live in the log.
const gateAllFailedMessage = "当前地区未找到 IPPure 低于 10% 且 Ping0 低共享的可用出口，请更换地区或稍后重试。"

var errGateExhausted = errors.New(gateAllFailedMessage)

// gateRejectError marks a single exit refused by the gate. Callers use it to
// tell a purity refusal (rotate the relay, never the WARP underlay) from a
// dead endpoint.
type gateRejectError struct {
	ip      string
	verdict purity.Verdict
}

func (e *gateRejectError) Error() string {
	return fmt.Sprintf("纯净度门禁拒绝出口 %s：%s", e.ip, e.verdict.Detail)
}

// gateBlocklist is the session-scoped rejection cache. In-memory only; a new
// process starts clean, and entries expire after gateBlockTTL.
var gateBlocklist = purity.NewBlocklist(gateBlockTTL)

// gateBudget is the shared Psiphon tunnel budget for one connect run. The
// outer runConnectPsiphon loop owns it; every connectPsiphonOn call draws
// from the same counter, so a purity failure cannot restart the budget by
// rotating the WARP underlay.
type gateBudget struct {
	used     int
	deadline time.Time
}

func newGateBudget() *gateBudget {
	return &gateBudget{deadline: time.Now().Add(gateTotalTimeout)}
}

func (b *gateBudget) left() int {
	if b == nil {
		return gateMaxAttempts
	}
	if time.Now().After(b.deadline) {
		return 0
	}
	return gateMaxAttempts - b.used
}

func (b *gateBudget) take() bool {
	if b == nil {
		return true
	}
	if b.left() <= 0 {
		return false
	}
	b.used++
	return true
}

// exitQuality is the full live quality evidence for one exit IP.
type exitQuality struct {
	IP       string
	IPPure   *purity.Live
	FFraud   *int
	IPure    purity.Level
	Ping0    *purity.Ping0Result
	Verdict  purity.Verdict
	Diag     string
	SpeedBps int64
}

// r11MeasureExitQuality measures the full quality evidence for one exit IP
// through the live tunnel (mixed port). IPPure, FFraud, IPure, and Ping0
// are queried in parallel; recoverable failures get bounded retries (Ping0
// never retries CAPTCHA/mismatch). An unmeasured base exit fails the gate; Ping0
// only vetoes when shared users > 10 (neutral if CAPTCHA/unavailable).
func r11MeasureExitQuality(ctx context.Context, opts options, exitIP string) exitQuality {
	return r11MeasureWithEcho(ctx, opts, exitIP, nil)
}

// VPN Gate can start the independent IPv4 lookup while HTTPS metadata
// is in flight. Its result belongs exclusively to this attempt. An empty
// result or a mismatch is still a rejection, even if the transfer succeeds.
func r11MeasureWithEcho(ctx context.Context, opts options, exitIP string, echo <-chan string) exitQuality {
	q := exitQuality{IP: exitIP}
	if opts.proxyMode == modeDirect || opts.ipFamily() == famV6 || opts.mixedPort < 1 || opts.mixedPort > 65535 {
		q.Diag = "测量跳过（direct 模式 / IPv6 / 端口无效）"
		q.Verdict = purity.Evaluate(nil, nil, "", exitIP)
		return q
	}
	a, e := netip.ParseAddr(exitIP)
	if e != nil || !a.Is4() {
		q.Diag = "出口 IP 不是 IPv4，无法测量"
		q.Verdict = purity.Evaluate(nil, nil, "", exitIP)
		return q
	}
	h := privateHTTPClient(ctx, opts.mixedPort, purity.RequestTimeout)
	defer h.CloseIdleConnections()
	c := purity.NewClient(h)
	ctx, cancel := context.WithTimeout(ctx, gateMeasureTimeout)
	defer cancel()

	// The IPv4 echo proves the measurement actually went through this exit:
	// an IPPure record for a different address is never evidence.
	var actual string
	if echo == nil {
		actual = c.IPv4(ctx)
	} else {
		select {
		case actual = <-echo:
		case <-ctx.Done():
		}
	}
	if actual != a.String() {
		if actual == "" {
			q.Diag = "出口 IP 探测失败（IPv4 echo 无响应）"
		} else {
			q.Diag = fmt.Sprintf("出口 IP 不一致（探测到 %s，期望 %s）", actual, a.String())
		}
		q.Verdict = purity.Evaluate(nil, nil, "", exitIP)
		return q
	}
	retryOnce := func(wait time.Duration, f func() bool) bool {
		if ctx.Err() != nil {
			return false
		}
		if f() {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
		}
		return f()
	}

	var wg sync.WaitGroup
	var (
		live    *purity.Live
		ippDiag purity.DiagKind
		ff      *int
		ffDiag  purity.DiagKind
		lvl     purity.Level
		p0Res   *purity.Ping0Result
		p0Diag  purity.DiagKind
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		live, ippDiag = c.IPPureDiag(ctx, actual)
		if live == nil {
			retryOnce(time.Second, func() bool {
				live, ippDiag = c.IPPureDiag(ctx, actual)
				return live != nil
			})
		}
		if echo != nil && (live == nil || !live.Matches(actual) || live.Score == nil || live.Impure() ||
			live.Residential == nil || !*live.Residential || live.Broadcast == nil || *live.Broadcast) {
			cancel()
		}
	}()
	go func() {
		defer wg.Done()
		ff, ffDiag = c.FFraudDiag(ctx, actual)
		if ff == nil {
			retryOnce(time.Second, func() bool {
				ff, ffDiag = c.FFraudDiag(ctx, actual)
				return ff != nil
			})
		}
		if echo != nil && (ff == nil || *ff > purity.FFraudThreshold) {
			cancel()
		}
	}()
	go func() {
		defer wg.Done()
		lvl = c.IPure(ctx, actual)
		if lvl == "" {
			retryOnce(time.Second, func() bool {
				lvl = c.IPure(ctx, actual)
				return lvl != ""
			})
		}
		if echo != nil && lvl.Vetoes() {
			cancel()
		}
	}()
	go func() {
		defer wg.Done()
		p0Res, p0Diag = c.Ping0Diag(ctx, actual)
		if p0Res == nil && (p0Diag == purity.DiagTimeout || p0Diag == purity.DiagTransport) {
			retryOnce(time.Second, func() bool {
				p0Res, p0Diag = c.Ping0Diag(ctx, actual)
				return p0Res != nil
			})
		}
		if echo != nil && p0Res != nil && p0Res.SharedUpper != nil && *p0Res.SharedUpper > purity.Ping0SharedUpperMax {
			cancel()
		}
	}()
	wg.Wait()

	q.IPPure = live
	q.FFraud = ff
	q.IPure = lvl
	q.Ping0 = p0Res
	if live != nil && p0Res != nil {
		live.Ping0Shared = p0Res.SharedUsers
		live.Ping0SharedUpper = p0Res.SharedUpper
	}

	q.Verdict = purity.ApplyPing0(purity.Evaluate(live, ff, lvl, actual), p0Res)
	diagText := func(d purity.DiagKind) string {
		if d == "" {
			return "ok"
		}
		return string(d)
	}
	q.Diag = fmt.Sprintf(
		"IPPure 诊断 %s；FFraud 诊断 %s；IPure %s；Ping0 诊断 %s",
		diagText(ippDiag), diagText(ffDiag), ipureLevelText(lvl), diagText(p0Diag),
	)
	if ctx.Err() != nil {
		q.Diag += "（测量被取消）"
	}
	if (live != nil && live.Score != nil) || ff != nil || lvl != "" || p0Res != nil {
		now := time.Now()
		cache := r11PurityCache()
		if live != nil && live.Score != nil {
			cache.RememberLive(live, now)
		}
		if ff != nil {
			cache.RememberFFraud(actual, ff, now)
		}
		if lvl != "" {
			cache.RememberIPure(actual, lvl, now)
		}
		cache.RememberVerdict(actual, q.Verdict, now)
		r11SavePurity(cache)
	}
	return q
}

func ipureLevelText(l purity.Level) string {
	if l == "" {
		return "未测（中性）"
	}
	return string(l)
}

// gateLoopDeps wires runPsiphonGateLoop to one tunnel. Production passes
// closures over the live Psiphon sidecar; tests pass a script.
type gateLoopDeps struct {
	MinBps           int64
	MaxAttempts      int
	MaxSpeedRestarts int
	Block            *purity.Blocklist
	Budget           *gateBudget
	Logf             func(string)
	ProbeSpeed       func(ctx context.Context) (int64, error)
	Restart          func(ctx context.Context) (string, error)
	Measure          func(ctx context.Context, exitIP string) exitQuality
}

// runPsiphonGateLoop runs the shared speed + purity verification over one
// live Psiphon tunnel, restarting it (bounded) until an exit passes both
// gates. A restart consumes one attempt from the shared budget. A rejected
// IP that comes back is not re-measured and never counts as a new node.
func runPsiphonGateLoop(ctx context.Context, firstExitIP string, d gateLoopDeps) (exitQuality, error) {
	if d.MaxAttempts < 1 {
		d.MaxAttempts = gateMaxAttempts
	}
	if d.MaxSpeedRestarts < 0 {
		d.MaxSpeedRestarts = gateMaxSpeedRestarts
	}
	if d.Block == nil {
		d.Block = gateBlocklist
	}
	if d.Logf == nil {
		d.Logf = func(string) {}
	}
	exitIP := firstExitIP
	speedRestarts := 0
	var lastBps int64
	for attempt := 1; attempt <= d.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return exitQuality{}, err
		}
		// Each iteration is one tunnel establishment; draw it from the
		// shared connect budget when one is present.
		if d.Budget != nil && !d.Budget.take() {
			return exitQuality{}, fmt.Errorf("%w（连接预算已耗尽）", errGateExhausted)
		}
		// Speed gate: a slow exit earns one restart. A failed probe is not
		// a verdict — the quality gate still decides.
		if bps, err := d.ProbeSpeed(ctx); err == nil {
			lastBps = bps
			if bps < d.MinBps && speedRestarts < d.MaxSpeedRestarts && attempt < d.MaxAttempts {
				speedRestarts++
				d.Logf(fmt.Sprintf("出口偏慢（≈%d KB/s），尝试同地区重连（第 %d/%d 次）", bps/1024, attempt, d.MaxAttempts))
				next, rerr := d.Restart(ctx)
				if rerr != nil {
					return exitQuality{}, rerr
				}
				exitIP = next
				continue
			}
		}
		// A previously rejected IP is not a new node: skip re-measurement.
		if bv, blocked := d.Block.Blocked(exitIP, time.Now()); blocked {
			d.Logf(fmt.Sprintf("出口 %s 已在淘汰缓存中（%s），换下一个…", exitIP, bv.Detail))
			if attempt >= d.MaxAttempts {
				return exitQuality{}, fmt.Errorf("%w（最后拒绝：%s %s）", errGateExhausted, exitIP, bv.Detail)
			}
			next, rerr := d.Restart(ctx)
			if rerr != nil {
				return exitQuality{}, rerr
			}
			exitIP = next
			continue
		}
		q := d.Measure(ctx, exitIP)
		if q.Verdict.Pass {
			q.SpeedBps = lastBps
			return q, nil
		}
		d.Block.Block(exitIP, q.Verdict)
		d.Logf(fmt.Sprintf("出口 %s 纯净度门禁拒绝：%s", exitIP, q.Verdict.Detail))
		if attempt >= d.MaxAttempts {
			return exitQuality{}, fmt.Errorf("%w（最后拒绝：%s %s）", errGateExhausted, exitIP, q.Verdict.Detail)
		}
		next, rerr := d.Restart(ctx)
		if rerr != nil {
			return exitQuality{}, rerr
		}
		exitIP = next
	}
	return exitQuality{}, fmt.Errorf("%w", errGateExhausted)
}

// commitSystemProxy points the host at the mixed port. Extracted verbatim
// from startAndVerify so the gated connect paths commit it only after the
// purity gate passes. A blocked write degrades to a warning, never a
// teardown of a working tunnel.
func commitSystemProxy(opts options, state *clientState) {
	if opts.tunMode || opts.noProxy {
		return
	}
	if opts.recovery { inheritRecoveryProxy(opts, state); return }
	stageMsg(fmt.Sprintf("数据面与纯净度验证通过，设置系统代理…"))
	var preservedSnap json.RawMessage
	if prev, err := loadState(); err == nil && prev.Connected && !prev.TUN && len(prev.ProxySnap) > 0 && core.SystemProxyEnabledAt(opts.mixedPort) {
		preservedSnap = prev.ProxySnap
	}
	snap, err := core.SetSystemProxy(opts.mixedPort)
	if err != nil && proxyHelperAllowed() {
		if runtime.GOOS == "darwin" {
			stageMsg("系统代理修改需要管理员权限，正在请求系统授权…")
		} else {
			stageMsg("代理写入被拦截，启动后台授权服务（仅本次需要 UAC 确认）…")
		}
		if herr := core.SetSystemProxyElevated(opts.mixedPort); herr == nil {
			err = nil
		} else {
			stageMsg(fmt.Sprintf("后台授权失败: %v", herr))
		}
	}
	if err != nil {
		state.ProxyWarn = err.Error()
		if runtime.GOOS == "darwin" && opts.openvpnMode {
			// A macOS network service may already have changed before another
			// one failed. Keep the pre-session snapshot so disconnect can
			// restore every service that was touched.
			state.ProxySnap = preservedSnap
			if len(preservedSnap) == 0 && snap != nil {
				state.ProxySnap, _ = json.Marshal(snap)
			}
			return
		}
		stageMsg(fmt.Sprintf("系统代理设置被拦截：请手动把系统/浏览器代理指向 127.0.0.1:%d", opts.mixedPort))
	} else if len(preservedSnap) > 0 {
		state.ProxySnap = preservedSnap
	} else if raw, err := json.Marshal(snap); err == nil {
		state.ProxySnap = raw
	}
}

// gateQuarantineTarget names the exit group and egress proxy the TUN
// quarantine flip uses. The group starts on REJECT; the flip selects the
// real egress after the gate passes.
func gateQuarantineTarget(opts options) (group, proxy string) {
	if opts.psiphonMode {
		if opts.connMode == "subscription" {
			return subExitGroup, mihomoPsiphonName
		}
		return mihomoExitGroup, mihomoPsiphonName
	}
	if opts.protonMode {
		if opts.connMode == "subscription" {
			return subExitGroup, mihomoProtonName
		}
		return mihomoProtonGroup, mihomoProtonName
	}
	if opts.customExitMode {
		if opts.connMode == "subscription" {
			return subExitGroup, mihomoCustomExitName
		}
		return mihomoCustomExitGroup, mihomoCustomExitName
	}
	if opts.urnetMode {
		if opts.connMode == "subscription" {
			return subExitGroup, mihomoURNetName
		}
		return mihomoURNetGroup, mihomoURNetName
	}
	if opts.connMode == "subscription" {
		return subExitGroup, mihomoOpenVPNName
	}
	return mihomoOpenVPNGroup, mihomoOpenVPNName
}

// finalizeGatedSession commits a session that passed the gate: in TUN mode
// it flips the quarantined exit group from REJECT to the egress; otherwise
// it sets the system proxy. A failed flip fails the connect — a session
// whose exit group is stuck on REJECT carries no traffic and must not be
// presented as connected.
func finalizeGatedSession(ctx context.Context, opts options, state *clientState) error {
	opts.gate=state.Gate
	if opts.gate.valid() {
		if err:=releaseVerifiedGate(ctx,opts,state.ExitIP); err!=nil { return err }
		if opts.tunMode { guardHostDNS(opts,stageMsg) } else { commitSystemProxy(opts,state) }
		return nil
	}
	if opts.tunMode && (opts.psiphonMode || opts.openvpnMode || opts.protonMode || opts.customExitMode || opts.urnetMode) {
		group, proxy := gateQuarantineTarget(opts)
		if err := core.SelectProxy(opts.apiPort, group, proxy); err != nil {
			return fmt.Errorf("退出检疫失败（出口组仍为 REJECT，流量未开放）: %w", err)
		}
		guardHostDNS(opts, stageMsg)
		stageMsg("纯净度门禁通过，出口组已切换到正式出口")
		return nil
	}
	commitSystemProxy(opts, state)
	return nil
}
