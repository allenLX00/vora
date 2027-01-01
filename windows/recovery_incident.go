package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/xhwarp/warp-client/internal/cache"
	"github.com/xhwarp/warp-client/internal/core"
)

// Kept for the entire incident, not reset at L3. A timeout is a failed
// combination, not proof that the relay is unusable on every other carrier.
type recoveryIncident struct {
	proven, deadBases, deadRelays, tried, rejectedIPs map[string]bool
}
func newRecoveryIncident() *recoveryIncident {
	return &recoveryIncident{map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}}
}
func (i *recoveryIncident) key(base string, node vpnGateNode) string { return base + "|" + node.id() }
func (i *recoveryIncident) candidates(nodes []vpnGateNode, bases []cachedEndpoint, opts options) []vpnGateNode {
	// Drop exhausted candidates before ranking/capping so that L3 can reach
	// new nodes even if the refreshed list contains the same head.
	var available []vpnGateNode
	for _, n := range nodes {
		if i.deadRelays[n.id()] || i.rejectedIPs[n.IP] { continue }
		for _, b := range bases {
			if !i.deadBases[b.Endpoint] && !i.tried[i.key(b.Endpoint,n)] {
				available = append(available, n); break
			}
		}
	}
	vpnGateFailMu.Lock()
	failed := loadVPNGateFailuresLocked()
	vpnGateFailMu.Unlock()
	ranked, _ := rankVPNGateRecovery(available, opts.openvpnRegion, opts.openvpnNodePin, "", failed, r11PurityCache(), vpnGateSpeedSnapshot(), vpnGateHistorySnapshot(), time.Now(), vpnGateConnectNodes)
	return ranked
}

func cachedRecoveryBases(opts options, st clientState) []cachedEndpoint {
	out := []cachedEndpoint{}
	if st.Endpoint != "" { out = append(out, cachedEndpoint{Endpoint:st.Endpoint, Working:true}) }
	s, err := cache.Open(cache.Options{TTL:scanTTL})
	if err != nil { return out }
	raw, ok := s.Get(scanCacheKey(scanKeyFor(opts), scanFamilyV6()))
	if !ok { return out }
	var cs cachedScan
	if json.Unmarshal(raw,&cs) != nil || cs.Proto != opts.proto { return out }
	return mergeRecoveryBases(out, cs.Results)
}
func mergeRecoveryBases(a, b []cachedEndpoint) []cachedEndpoint {
	var out []cachedEndpoint
	seen := map[string]bool{}
	for _, pool := range [][]cachedEndpoint{a,b} {
		for _, ce := range pool {
			if ce.Endpoint == "" || seen[ce.Endpoint] || !ce.Working { continue }
			seen[ce.Endpoint] = true
			out = append(out, ce)
		}
	}
	return out
}

// No node-pool I/O before the first candidate. Both WARP and subscription
// OpenVPN modes go through this same scheduler and reuse/verification path.
func recoverOpenVPNIncident(ctx context.Context, st clientState, forceOnly bool, logf func(string)) (clientState, bool) {
	opts := optionsFromState(st)
	opts.gate = nil
	opts.openvpnNode = nil
	if st.SubMode {
		if len(opts.customProxies) == 0 { logf("订阅模式没有可用节点：请先导入订阅"); return clientState{},false }
		if opts.activeProxy == "" { opts.activeProxy = st.Endpoint }
		if opts.activeProxy == "" { logf("原订阅前置节点未知"); return clientState{},false }
	}
	if ctx.Err() != nil { return clientState{},false }
	run := protoRun{name:"订阅"}
	if !st.SubMode {
		var err error
		run, err = parseProto(opts.proto)
		if err != nil { logf("恢复协议无效: "+err.Error()); return clientState{},false }
		if err = loadOpenVPNRepairAccount(opts); err != nil { logf("恢复账号失败: "+err.Error()); return clientState{},false }
	}
	cDir, err := coreDir()
	if err != nil { logf("无法定位核心: "+err.Error()); return clientState{},false }
	bin, err := core.EnsureBinary(cDir,opts.corePath)
	if err != nil { logf("核心不可用: "+err.Error()); return clientState{},false }

	// Old TUN must cold start but is still tracked for verified cleanup.
	session := attachCoreSession(st,bin,cDir)
	if session == nil {
		session = &coreSession{}
		if st.CorePID > 0 && processAlive(st.CorePID) {
			session.pid, session.apiPort, session.mixedPort, session.bin = st.CorePID, st.APIPort, st.MixedPort, bin
			session.attached, session.tun = true, st.TUN
		}
	}
	committed := false
	defer session.closeIfUncommitted(&committed)
	opts.reuseCore = session
	incident := newRecoveryIncident()
	// The old core may be a v4.6.3 config whose probe domains bypass its
	// selector. Stop it before any refresh if it cannot be isolated safely.
	if session.pid > 0 {
		if session.attached && !core.PIDMatchesExecutable(session.pid,bin) {
			logf("记录的核心 PID 与可执行文件不匹配，停止恢复"); return clientState{},false
		}
		if !st.Gate.valid() || st.TUN {
			if err := session.stopChecked(); err != nil { logf("旧核心无法安全关闭: "+err.Error()); return clientState{},false }
		} else {
			group, _ := gateQuarantineTarget(opts)
			if err := quarantineSelector(ctx,st.APIPort,group); err != nil {
				if err = session.stopChecked(); err != nil { logf("旧核心隔离/停止失败: "+err.Error()); return clientState{},false }
			}
		}
	}
	if ctx.Err() != nil { return clientState{},false }

	// Successful attempts are credited only AFTER persisted-state and public
	// data-plane verification. Failed public verification leaves no open core.
	attemptBaseTrouble := false
	attempt := func(tier string, base cachedEndpoint, node vpnGateNode, window time.Duration) (clientState,bool,bool) {
		attemptBaseTrouble = false
		if ctx.Err() != nil { return clientState{},false,true }
		if incident.tried[incident.key(base.Endpoint,node)] { return clientState{},false,false }
		incident.tried[incident.key(base.Endpoint,node)] = true
		o := opts
		o.openvpnNode = &node
		o.openvpnWarmupWindow = window
		if st.SubMode { o.activeProxy = base.Endpoint }
		started := time.Now()
		logf(fmt.Sprintf("%s 基础 %s + 出口 %s（握手窗口 %s）",tier,base.Endpoint,node.id(),window))
		state, serr := startAndVerify(ctx,o,base,run,bin,cDir,"OpenVPN-"+tier,nil)
		if serr == nil {
			state.SubMode = st.SubMode
			ms := time.Since(started).Milliseconds()
			if ctx.Err() == nil && saveState(state) == nil && verifyRecoveredSession(ctx,logf) {
				committed = true
				clearVPNGateFailure(node.id())
				recordVPNGateSuccess(node.id(), ms)
				rememberLastGoodVPNGate(node)
				rememberVPNGateExit(node.id(),state.ExitIP)
				if readHealthPhase(state) == healthPaused {
					logf(tier+" 本机代理复验通过，系统代理未接管；暂停自动轮换")
				} else { logf(fmt.Sprintf("%s 恢复闭环完成（%dms）",tier,time.Since(started).Milliseconds())) }
				if latest, err := loadState(); err == nil { state = latest }
				return state,true,false
			}
			session.stop()
			// A newly verified candidate that lost the subsequent proof is
			// not a successful history entry.
			return clientState{},false,ctx.Err()!=nil
		}
		logf(fmt.Sprintf("%s 组合失败（%dms）：%v",tier,time.Since(started).Milliseconds(),serr))
		if ctx.Err() != nil || localCoreError(serr) { return clientState{},false,true }
		var gate *gateRejectError
		var auth *authRejectError
		var slow *slowRelayError
		switch {
		case errors.As(serr,&gate):
			incident.proven[base.Endpoint] = true
			incident.deadRelays[node.id()], incident.rejectedIPs[gate.ip] = true,true
			gateBlocklist.Block(gate.ip,gate.verdict)
			rememberVPNGateExit(node.id(),gate.ip)
			markVPNGateFailed(node.id())
		case errors.As(serr,&auth):
			incident.proven[base.Endpoint] = true
			incident.deadRelays[node.id()] = true
			markVPNGateFailed(node.id())
		case errors.As(serr,&slow):
			incident.proven[base.Endpoint] = true
		default:
			attemptBaseTrouble = true
			// Only test an unproven WARP carrier once. Never mark a
			// subscription relay dead merely because its front failed.
			if !st.SubMode && !incident.proven[base.Endpoint] && !incident.deadBases[base.Endpoint] {
				if berr := probeBaseEndpoint(ctx,o,base,run); berr != nil {
					if ctx.Err()!=nil { return clientState{},false,true }
					if localCoreError(berr) { logf("基础自检本地失败: "+berr.Error()); return clientState{},false,true }
					incident.deadBases[base.Endpoint] = true
					markEndpointDead(o,base)
					logf("基础端点未通过自检: "+berr.Error())
				} else { incident.proven[base.Endpoint] = true }
			}
			if incident.proven[base.Endpoint] { markVPNGateFailed(node.id()) }
		}
		return clientState{},false,false
	}

	originalBase := st.Endpoint
	if st.SubMode { originalBase = opts.activeProxy }
	base := cachedEndpoint{Endpoint:originalBase, Working:true}
	if !forceOnly && st.OpenVPNNode != nil && base.Endpoint != "" {
		n := *st.OpenVPNNode
		cache := r11PurityCache()
		if n.IP != "" && n.Port > 0 && n.Profile != "" &&
			!purityCacheRejectsIP(cache,n.IP,time.Now()) &&
			!purityCacheRejectsIP(cache,st.ExitIP,time.Now()) && !vpnGateKnownBad(n) {
			if state,ok,abort := attempt("L1",base,n,l1OpenVPNWarmupWindow); ok || abort { return state,ok }
		} else {
			incident.deadRelays[n.id()] = true
			logf("L1 跳过无效或已明确拒绝的原出口")
		}
	}

	var bases []cachedEndpoint
	if st.SubMode { bases = []cachedEndpoint{base} } else { bases = cachedRecoveryBases(opts,st) }
	nodes, _ := loadVPNGateCache() // L2: no network fetching or direct TCP probe
	tiers := []string{"L2","L3"}
	if forceOnly { tiers = tiers[1:] }
	for _, tier := range tiers {
		if ctx.Err()!=nil { break }
		limit := repairL2MaxAttempts
		if tier == "L3" {
			limit = openvpnMaxAttempts
			logf("L3 刷新：保留本次故障的已验证基础与已尝试组合")
			if st.SubMode {
				refreshOpts := nextAutoRepairFront(opts,logf)
				fresh, rerr := fetchVPNGateSubscriptionDirectory(ctx,refreshOpts.customProxies,refreshOpts.activeProxy)
				if rerr == nil && len(fresh)>0 {
					merged, e := saveVPNGateCache(ctx, fresh)
					if len(merged) > 0 { nodes = merged }
					if e != nil { logf("L3 缓存更新未完成："+e.Error()) }
				} else { logf(fmt.Sprintf("L3 节点池刷新失败，使用未尝试缓存节点: %v",rerr)) }
				bases = mergeRecoveryBases([]cachedEndpoint{{Endpoint:refreshOpts.activeProxy,Working:true}},bases)
			} else {
				refreshOpts := opts
				refreshOpts.scanNow = true
				// Keep the proven base instead of forcing a cold scan on a
				// functioning carrier. Refresh base pool only when none is proven.
				hasProven := false
				for _, ce := range bases { if incident.proven[ce.Endpoint] && !incident.deadBases[ce.Endpoint] { hasProven=true; break } }
				if !hasProven {
					fresh, rr, rerr := runCachedScan(ctx,refreshOpts)
					if rerr == nil { run=rr; bases=mergeRecoveryBases(bases,fresh) } else { logf("L3 基础刷新失败: "+rerr.Error()) }
				}
				if fresh, rerr := vpnGateNodesFor(ctx,bases,run,true); rerr==nil { nodes=fresh } else { logf("L3 中继池刷新失败: "+rerr.Error()) }
			}
		}
		nodes = filterUsableVPNGateNodes(nodes, time.Now())
		nodes = withPinnedRelay(nodes,opts.openvpnNodePin)
		baseFails := map[string]int{}
		baseProbes := 0
		lastBase := ""
		for count:=0; count<limit && ctx.Err()==nil; {
			if !st.SubMode && lastBase != "" && baseFails[lastBase] >= openvpnBaseRotateAfter {
				_, _ = rotateOpenVPNBase(ctx, bases, lastBase, incident.deadBases, incident.proven, opts, run, logf)
				baseFails[lastBase] = 0
				lastBase = ""
				if ctx.Err() != nil { return clientState{},false }
			}
			relays := incident.candidates(nodes,bases,opts)
			ce, idx, ok := nextRecoveryPair(bases, relays, incident.proven, incident.deadBases, incident.deadRelays, incident.tried)
			if !ok { logf(tier+" 无未尝试的合格组合"); break }
			if !st.SubMode && baseProbes < limit && ce.Endpoint != originalBase && !incident.proven[ce.Endpoint] && !incident.deadBases[ce.Endpoint] {
				baseProbes++
				logf(fmt.Sprintf("%s 预检基础端点 %s…", tier, ce.Endpoint))
				if berr := probeBaseEndpoint(ctx, opts, ce, run); berr != nil {
					if ctx.Err() != nil { return clientState{},false }
					if localCoreError(berr) { logf("基础端点预检本地失败: "+berr.Error()); return clientState{},false }
					incident.deadBases[ce.Endpoint] = true
					markEndpointDead(opts, ce)
					logf("基础端点未通过自检: "+berr.Error())
					continue
				}
				incident.proven[ce.Endpoint] = true
				logf(fmt.Sprintf("%s 基础端点预检通过: %s", tier, ce.Endpoint))
			}
			window := openvpnWarmupWindow
			if incident.proven[ce.Endpoint] { window = openvpnWarmupFastWindow }
			if !strings.EqualFold(opts.openvpnRegion,relays[idx].CountryShort) && opts.openvpnRegion != "" {
				logf(tier+" 所选地区无剩余合格组合，尝试其它地区")
			}
			count++
			baseFails[ce.Endpoint]++
			lastBase = ce.Endpoint
			if state,ok,abort := attempt(tier,ce,relays[idx],window); ok || abort { return state,ok }
			if !attemptBaseTrouble {
				baseFails[ce.Endpoint] = 0
			}
		}
	}
	return clientState{},false
}
