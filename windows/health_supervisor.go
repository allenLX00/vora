package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
)

const (
	healthSuspect   = "suspect"
	healthRepairing = "repairing"
	healthPaused    = "paused"
)

type healthPhaseRecord struct {
	CorePID   int
	StartedAt string
	Phase     string
}

func healthPhasePath() string {
	home, err := appDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "health-status.json")
}

func readHealthPhase(st clientState) string {
	if !st.Connected {
		return ""
	}
	p := healthPhasePath()
	if p == "" {
		return ""
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var rec healthPhaseRecord
	if json.Unmarshal(raw, &rec) != nil {
		return ""
	}
	// A repair is a single operation, even while a candidate replaces its
	// predecessor's PID. After a supervisor crash, the old marker is ignored
	// for other sessions and a new guard rechecks the current one.
	if rec.Phase == healthRepairing && guardRunning() && !foregroundActive() {
		return rec.Phase
	}
	if rec.CorePID != st.CorePID || rec.StartedAt != st.StartedAt {
		return ""
	}
	switch rec.Phase {
	case healthSuspect, healthRepairing, healthPaused:
		return rec.Phase
	}
	return ""
}

func setHealthPhase(st clientState, phase string) {
	p := healthPhasePath()
	if p == "" {
		return
	}
	data, err := json.Marshal(healthPhaseRecord{CorePID: st.CorePID, StartedAt: st.StartedAt, Phase: phase})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".health-*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	closeErr := tmp.Close()
	if err == nil && closeErr == nil {
		_ = os.Rename(tmp.Name(), p)
	}
}

func clearHealthPhase() {
	if p := healthPhasePath(); p != "" {
		_ = os.Remove(p)
	}
}

func gatedSession(st clientState) bool {
	return st.PsiphonMode || st.OpenVPNMode || st.ProtonMode || st.CustomExitMode
}

func healthProbe(ctx context.Context, st clientState) healthResult {
	return healthProbeBudgeted(ctx, st, healthInitialProbeBudget)
}

func healthProbeBudgeted(ctx context.Context, st clientState, budget time.Duration) healthResult {
	if !processAlive(st.CorePID) {
		return healthResult{Err: fmt.Errorf("recorded core is not running")}
	}
	// Liveness is enough for the periodic guard. The exit IP is recorded when
	// a probe source returns it, but a cheap 204 without metadata still proves
	// the tunnel is carrying traffic and must not be reported as an outage.
	return checkDataPlaneLivenessContext(ctx, st.MixedPort, st.Family, budget)
}

func hostCaptureLost(st clientState) bool {
	return !st.TUN && !st.NoProxy && !core.SystemProxyEnabledAt(st.MixedPort)
}

// Update only evidence actually returned by the probe. A gated IP change
// invalidates the previous evidence; that path cannot publish until re-gated.
func updateHealthEvidence(st clientState, r healthResult) error {
	prevIP, prevCC, prevColo, prevCity := st.ExitIP, st.Country, st.Colo, st.NodeCity
	if r.ExitIP != "" {
		st.ExitIP = r.ExitIP
	}
	if !st.ExitPurity.Matches(st.ExitIP) {
		st.ExitPurity = nil
	}
	if r.Probe.Country != "" {
		st.Country = r.Probe.Country
	}
	if r.Probe.Colo != "" {
		st.Colo = r.Probe.Colo
	}
	if r.Probe.NodeCity != "" {
		st.NodeCity = r.Probe.NodeCity
	}
	if prevIP == st.ExitIP && prevCC == st.Country && prevColo == st.Colo && prevCity == st.NodeCity {
		return nil
	}
	return saveState(st)
}

// Observe data-plane proof again AFTER a candidate has been committed.
// The candidate's quality evidence must describe that same observed exit.
func verifyRecoveredSession(ctx context.Context, logf func(string)) bool {
	t0 := time.Now()
	st, err := loadState()
	if err != nil || !st.Connected || st.CorePID <= 0 || ctx.Err() != nil {
		return false
	}
	exitProbeClient(st.MixedPort).CloseIdleConnections()
	r := healthProbeBudgeted(ctx, st, healthInitialProbeBudget)
	if !r.OK || ctx.Err() != nil {
		logf(fmt.Sprintf("恢复后数据面复验失败（%dms）：%v", time.Since(t0).Milliseconds(), r.Err))
		return false
	}
	if gatedSession(st) {
		// Existing quality evidence must still describe the current exit. If
		// it is missing, liveness alone cannot justify a successful recovery.
		if r.ExitIP == "" && !st.ExitPurity.Matches(st.ExitIP) {
			r = checkDataPlaneHealthContext(ctx, st.MixedPort, st.Family, healthInitialProbeBudget)
			if !r.OK || r.ExitIP == "" || ctx.Err() != nil {
				return false
			}
		}
		if r.ExitIP != "" && (r.ExitIP != st.ExitIP || !st.ExitPurity.Matches(r.ExitIP)) {
			if !reGateExit(ctx, st, r.ExitIP, logf) {
				return false
			}
			st, err = loadState()
			if err != nil {
				return false
			}
			// This is a gate-evidence recheck, not a liveness poll: require the
			// independently observed exit IP to match the one just re-gated.
			r = checkDataPlaneHealthContext(ctx, st.MixedPort, st.Family, healthInitialProbeBudget)
			if !r.OK || r.ExitIP != st.ExitIP || ctx.Err() != nil {
				return false
			}
		}
	}
	if hostCaptureLost(st) || (!st.NoProxy && !st.TUN && st.ProxyWarn != "" && !core.SystemProxyEnabledAt(st.MixedPort)) {
		// A valid local proxy is not proof that system-captured traffic uses it.
		logf("数据面已恢复，但系统代理未接管；暂停自动修复")
		setHealthPhase(st, healthPaused)
		markProxyLost(st)
		return true
	}
	if err := updateHealthEvidence(st, r); err != nil {
		logf("保存恢复结果失败：" + err.Error())
		return false
	}
	clearHealthPhase()
	clearProxyLost()
	logf(fmt.Sprintf("自动恢复成功：数据面复验通过 %s（复验 %dms）", st.Endpoint, time.Since(t0).Milliseconds()))
	return true
}

func repairRelayOrder(relays []vpnGateNode, previous *vpnGateNode) []vpnGateNode {
	if previous == nil {
		return relays
	}
	fallback := *previous
	out := make([]vpnGateNode, 0, len(relays)+1)
	for _, node := range relays {
		if node.id() == previous.id() {
			fallback = node
			continue
		}
		out = append(out, node)
	}
	if fallback.IP != "" && fallback.Port > 0 && fallback.Profile != "" {
		out = append(out, fallback)
	}
	return out
}

// Only explicit subscription-auto sessions may switch imported fronts. A
// measured alternative is preferred; never override a manually chosen front.
func nextAutoRepairFront(opts options, logf func(string)) options {
	if opts.connMode != "subscription" || !opts.subAutoSelect {
		return opts
	}
	var alternatives []ProxySpec
	for _, proxy := range opts.customProxies {
		if proxy.Name != opts.activeProxy {
			alternatives = append(alternatives, proxy)
		}
	}
	if len(alternatives) == 0 {
		return opts
	}
	if name := bestMeasuredProxy(alternatives); name != "" {
		logf("自动选点：切换备用前置节点 " + name)
		opts.activeProxy = name
	}
	return opts
}

// One bounded incident using graded recovery:
//
//	L1: fast self-heal of the last known working combination (in-place reload)
//	L2: cached healthy backups ranked by purity cache, speed, and history
//	L3: single forced refresh of endpoint/relay pools
//
// Every successful candidate gets an independent post-commit proof.
func recoverHealthSession(ctx context.Context, st clientState, logf func(string)) bool {
	if ctx.Err() != nil {
		return false
	}
	incidentStart := time.Now()
	// L0 only checks an already verified live exit. A changed/missing
	// quality proof is not a successful no-op recovery. Re-check with the
	// full probe budget: the incident was triggered by short confirm probes,
	// and a congested-but-alive relay usually answers within the normal budget.
	if processAlive(st.CorePID) && healthSessionCurrent(st) {
		r := healthProbeBudgeted(ctx, st, healthInitialProbeBudget)
		if r.OK && ctx.Err()==nil && (!gatedSession(st) || ((r.ExitIP=="" || r.ExitIP==st.ExitIP) && st.ExitPurity.Matches(st.ExitIP))) && !hostCaptureLost(st) {
			if updateHealthEvidence(st,r)==nil {
				clearHealthPhase(); clearProxyLost()
				logf("L0 原数据面复查通过，无需改变核心")
				return true
			}
		}
	}
	if st.OpenVPNMode {
		_, ok := recoverOpenVPNIncident(ctx, st, false, logf)
		logf(fmt.Sprintf("OpenVPN 分级恢复结束（成功=%t，%dms）",ok,time.Since(incidentStart).Milliseconds()))
		return ok
	}
	if st.PsiphonMode && st.Gate.valid() && probeUnderlaySocks(ctx, underlaySocksPort(st.MixedPort), underlayProbeTimeout) == nil {
		group, _ := gateQuarantineTarget(optionsFromState(st))
		if err := quarantineSelector(ctx, st.APIPort, group); err == nil {
		for i := 0; i < psiphonRestartLimit && ctx.Err() == nil; i++ {
			logf(fmt.Sprintf("L1 基础协议正常，重启 Psiphon 出口（%d/%d）", i+1, psiphonRestartLimit))
			if err := restartPsiphon(ctx, st, logf); err != nil {
				logf("重启 Psiphon 失败：" + err.Error())
			} else if live, err := loadState(); err == nil {
				vctx, vopts := privateVerifyContext(ctx, optionsFromState(live))
				r := checkDataPlaneHealthContext(vctx, vopts.mixedPort, live.Family, gateReleaseProbeBudget)
				if r.OK && reGateExit(ctx, live, r.ExitIP, logf) && verifyRecoveredSession(ctx, logf) {
					logf(fmt.Sprintf("L1 自愈完成（总耗时 %dms）", time.Since(incidentStart).Milliseconds()))
					return true
				}
			}
			if !processAlive(st.CorePID) { break }
			if quarantineSelector(ctx, st.APIPort, group) != nil { break }
		}
		}
	}
	if gatedSession(st) {
		if err := stopRecordedCore(st); err != nil {
			logf("无法安全停止旧核心：" + err.Error()); return false
		}
	}
	tried := map[string]bool{}
	for pass := 0; pass < 2 && ctx.Err() == nil; pass++ {
		force := pass == 1
		if force {
			logf("L3 缓存恢复未通过，刷新端点/中继池后重试…")
		}
		var ok bool
		switch {
		case st.ProtonMode:
			opts := optionsFromState(st)
			opts.scanNow = force
			if force {
				opts = nextAutoRepairFront(opts, logf)
			}
			_, ok = repairProtonWithOptions(ctx, st, opts, logf)
		case st.CustomExitMode:
			opts := optionsFromState(st)
			opts.scanNow = force
			_, ok = repairCustomExitWithOptions(ctx, st, opts, logf)
		default:
			opts := optionsFromState(st)
			opts.scanNow = force
			if force {
				opts = nextAutoRepairFront(opts, logf)
			}
			_, ok = repairOnce(ctx, opts, st.Endpoint, tried, logf)
		}
		if ok && verifyRecoveredSession(ctx, logf) {
			logf(fmt.Sprintf("故障恢复闭环完成（总耗时 %dms）", time.Since(incidentStart).Milliseconds()))
			return true
		}
		if ok && gatedSession(st) {
			if cur, err := loadState(); err == nil {
				if err := stopRecordedCore(cur); err != nil { logf("无法安全停止候选核心：" + err.Error()); return false }
			}
		}
	}
	logf(fmt.Sprintf("分级自动恢复未成功（总耗时 %dms）", time.Since(incidentStart).Milliseconds()))
	return false
}

// Runs only while the kernel-backed supervisor lock is held. Probing is
// read-only until a session-specific operation lease is acquired.
func runHealthGuardCmd(ctx context.Context, opts options) error {
	release, ok, err := trySessionLock(supervisorLock)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	defer release()
	logf := func(s string) {
		fmt.Fprintln(os.Stderr, time.Now().Format("15:04:05.000")+" [guard] "+s)
	}
	logf("数据面守护已启动")
	var previous clientState
	var firstFailAt time.Time
	var lastIPEvidence time.Time
	fails := 0
	next := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(next):
		}
		next = healthInterval
		if foregroundActive() {
			next = healthRetryInterval
			continue
		}
		st, err := loadState()
		if err != nil {
			next = healthRetryInterval
			continue
		}
		if !st.Connected || st.CorePID <= 0 || st.GuardDisabled {
			return nil
		}
		if !sameHealthSession(previous, st) {
			fails = 0
			firstFailAt = time.Time{}
			lastIPEvidence = time.Now()
			previous = st
		}
		// Do not seize a deliberately disabled or third-party host proxy.
		if hostCaptureLost(st) {
			rctx, finish, owns := beginGuardOperation(ctx, st)
			if owns {
				if rctx.Err() == nil {
					if readHealthPhase(st) != healthPaused {
						logf("系统代理被关闭或改动，暂停自动修复")
					}
					setHealthPhase(st, healthPaused)
					markProxyLost(st)
				}
				finish()
			}
			fails = 0
			firstFailAt = time.Time{}
			continue
		}
		probeBudgetNow := healthInitialProbeBudget
		if fails > 0 {
			probeBudgetNow = healthConfirmProbeBudget
		}
		probeStart := time.Now()
		r := healthProbeBudgeted(ctx, st, probeBudgetNow)
		if r.OK && r.ExitIP != "" {
			lastIPEvidence = time.Now()
		}
		// A gated session still needs an occasional IP-returning probe so a
		// changed exit or missing quality evidence cannot hide behind cheap
		// 204 liveness answers. Failure here is not an outage: liveness stands.
		if r.OK && r.ExitIP == "" && gatedSession(st) && (lastIPEvidence.IsZero() || time.Since(lastIPEvidence) >= 2*time.Minute || !st.ExitPurity.Matches(st.ExitIP)) {
			ipEvidence := checkDataPlaneHealthContext(ctx, st.MixedPort, st.Family, healthInitialProbeBudget)
			lastIPEvidence = time.Now()
			if ctx.Err() != nil {
				return nil
			}
			if ipEvidence.OK && ipEvidence.ExitIP != "" {
				r = ipEvidence
			}
		}
		probeMS := time.Since(probeStart).Milliseconds()
		if ctx.Err() != nil {
			return nil
		}
		// A manual command may have completed during the network probe.
		rctx, finish, owns := beginGuardOperation(ctx, st)
		if !owns {
			next = healthRetryInterval
			continue
		}
		if hostCaptureLost(st) {
			setHealthPhase(st, healthPaused)
			markProxyLost(st)
			fails = 0
			firstFailAt = time.Time{}
			finish()
			continue
		}
		verdict := judgeHealth(fails, r.OK)
		fails = verdict.fails // including the repair transition
		next = healthCheckDelay(fails)
		needsGate := r.OK && gatedSession(st) && r.ExitIP != "" && (r.ExitIP != st.ExitIP || !st.ExitPurity.Matches(r.ExitIP))
		if r.OK && !needsGate {
			if rctx.Err() == nil {
				if err := updateHealthEvidence(st, r); err != nil {
					logf("保存出口状态失败：" + err.Error())
				}
				if !st.NoProxy && !st.TUN && st.ProxyWarn != "" && !core.SystemProxyEnabledAt(st.MixedPort) {
					setHealthPhase(st, healthPaused)
				} else {
					clearHealthPhase()
					clearProxyLost()
				}
				if verdict.recovered {
					logf(fmt.Sprintf("数据面已恢复，无需切换（探测 %dms）", probeMS))
				}
			}
			firstFailAt = time.Time{}
			finish()
			continue
		}
		if !verdict.repair && !needsGate {
			if firstFailAt.IsZero() {
				firstFailAt = probeStart
			}
			if rctx.Err() == nil {
				setHealthPhase(st, healthSuspect)
				logf(fmt.Sprintf("数据面探测失败 (%d/%d, %dms)：%v", fails, healthFailLimit, probeMS, r.Err))
			}
			finish()
			continue
		}
		confirmMS := int64(0)
		if !firstFailAt.IsZero() {
			confirmMS = time.Since(firstFailAt).Milliseconds()
		}
		firstFailAt = time.Time{}
		setHealthPhase(st, healthRepairing)
		if needsGate {
			logf(fmt.Sprintf("开始自动恢复（出口变化或质量证据缺失，探测 %dms）", probeMS))
		} else {
			logf(fmt.Sprintf("开始自动恢复（第 3/3 次探测 %dms，确认总耗时 %dms）：%v", probeMS, confirmMS, r.Err))
		}
		recovered := false
		if needsGate {
			logf("出口变化或质量证据缺失，重新执行质量门禁")
			recovered = reGateExit(rctx, st, r.ExitIP, logf) && verifyRecoveredSession(rctx, logf)
		}
		if !recovered && rctx.Err() == nil {
			recovered = recoverHealthSession(rctx, st, logf)
		}
		if !recovered {
			// A foreground request is waiting for this lock. It owns the next
			// action; do not run extra destructive work or resurrect the session.
			if foregroundActive() || ctx.Err() != nil || rctx.Err() == context.Canceled {
				logf("手动操作或守护退出：已中止自动恢复")
				finish()
				next = healthRetryInterval
				continue
			}
			giveUp(logf)
			finish()
			return nil
		}
		finish()
		fails = 0
		next = healthInterval
	}
}
