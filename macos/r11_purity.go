package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

var r11PurityMu sync.Mutex

func r11PurityPath() (string, error) {
	dir, e := appDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(dir, "r11-purity.json"), nil
}
func r11PurityCache() *purity.Cache {
	path, e := r11PurityPath()
	if e != nil {
		return purity.Load("", time.Now())
	}
	return purity.Load(path, time.Now())
}

// Merge the observations into the current cache rather than replacing it with
// a snapshot taken before network I/O. Only fresh observed values are stored.
func r11SavePurity(observed *purity.Cache) {
	r11PurityMu.Lock()
	defer r11PurityMu.Unlock()
	path, e := r11PurityPath()
	if e != nil {
		return
	}
	lockCtx,cancel:=context.WithTimeout(context.Background(),2*time.Second)
	defer cancel()
	unlock,err:=acquireSessionLock(lockCtx,"purity-cache-write.lock")
	if err!=nil { stageMsg("纯净度缓存写入锁不可用"); return }
	defer unlock()
	now := time.Now()
	current := purity.Load(path, now)
	for ip, v := range observed.FFraud {
		if old, ok := current.FFraud[ip]; !ok || v.At.After(old.At) {
			current.FFraud[ip] = v
		}
	}
	for ip, v := range observed.IPure {
		if old, ok := current.IPure[ip]; !ok || v.At.After(old.At) {
			current.IPure[ip] = v
		}
	}
	for ip, v := range observed.IPPure {
		if old, ok := current.IPPure[ip]; !ok || v.At.After(old.At) {
			current.IPPure[ip] = v
		}
	}
	for ip,v:=range observed.Rejected {
		if old,ok:=current.Rejected[ip]; !ok || v.At.After(old.At) { current.Rejected[ip]=v }
	}
	if e := current.Save(path, now); e != nil {
		stageMsg("IP 纯净度缓存保存失败（本次结果仍有效）")
	}
}

// R11 live measurement, once per verified connection. It deliberately does not
// run in the two-second status ticker. Explicit DIRECT mode is not a VPN exit.
// The two probe domains are pinned to the egress by routeRules. An IPv6-only
// or mismatched observation is not displayed as an IPv4 score.
func r11MeasureExit(ctx context.Context, opts options, exitIP string) *purity.Live {
	if opts.proxyMode == modeDirect || opts.ipFamily() == famV6 || opts.mixedPort < 1 || opts.mixedPort > 65535 {
		return nil
	}
	a, e := netip.ParseAddr(exitIP)
	if e != nil || !a.Is4() {
		return nil
	}
	h := privateHTTPClient(ctx,opts.mixedPort, purity.RequestTimeout)
	defer h.CloseIdleConnections()
	c := purity.NewClient(h)
	ctx, cancel := context.WithTimeout(ctx, 3*purity.RequestTimeout+time.Second)
	defer cancel()
	actual := c.IPv4(ctx)
	if actual != a.String() {
		return nil
	}
	result := c.IPPure(ctx, actual)
	if result == nil && ctx.Err() == nil {
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		result = c.IPPure(ctx, actual)
	}
	if ctx.Err() != nil {
		return nil
	}
	if result != nil && result.Score != nil {
		cache := r11PurityCache()
		cache.RememberLive(result, time.Now())
		r11SavePurity(cache)
	}
	return result
}
func (s clientState) r11PurityLabel() string {
	if !s.Connected || !s.ExitPurity.Matches(s.ExitIP) || s.ExitPurity.Score == nil {
		return "IPPure 未测"
	}
	risk := "低风险"
	if s.ExitPurity.Impure() {
		risk = "风险"
	}
	base := fmt.Sprintf("IPPure %d%% %s", *s.ExitPurity.Score, risk)
	if !s.ExitPurity.Impure() {
		if s.ExitPurity.Ping0Shared != "" && s.ExitPurity.Ping0SharedUpper != nil && *s.ExitPurity.Ping0SharedUpper <= purity.Ping0SharedUpperMax {
			base += " · Ping0共享" + strings.ReplaceAll(s.ExitPurity.Ping0Shared, " ", "")
		}
	}
	return base
}

// Candidate lookup is only for the explicit-country WARP auto-pick path.
// A manual pin continues through the original Windows path. No directory
// ping or speed is treated as an on-device measurement here.
func r11GateSample(nodes []vpnGateNode, region string, failed map[string]time.Time, last string, now time.Time) []vpnGateNode {
	return r11SampleWithHistory(nodes, region, failed, last, now, nil)
}

func r11SampleWithHistory(nodes []vpnGateNode, region string, failed map[string]time.Time, last string, now time.Time, speeds map[string]int64) []vpnGateNode {
	return r11SampleWithEvidence(nodes, region, failed, last, now, speeds, nil)
}

// r11SampleWithEvidence reserves a few probe slots for relays this device has
// recently connected through, even when their measured speed is below the
// preferred floor. At peak hours a known-working 100-140 KiB/s relay is often
// more useful than an untested volunteer node; every reserved candidate still
// has to pass the live TCP, FFraud/IPure and full data-plane checks.
func r11SampleWithEvidence(nodes []vpnGateNode, region string, failed map[string]time.Time, last string, now time.Time, speeds map[string]int64, history map[string]vpnGateHistoryEntry) []vpnGateNode {
	var healthyHome, healthyUnknown, healthyDC, cooling, proven, recent []vpnGateNode
	var first *vpnGateNode
	for _, n := range nodes {
		if !strings.EqualFold(n.CountryShort, region) || n.Proto != "tcp" || n.Port < 1 || n.Port > 65535 || n.Profile == "" || net.ParseIP(n.IP) == nil {
			continue
		}
		n.LatencyMS = 0
		n.MeasuredBps = 0
		if at, ok := failed[n.id()]; ok && now.Sub(at) >= 0 && now.Sub(at) < vpnGateFailTTL {
			cooling = append(cooling, n)
			continue
		}
		if r11GateClass(n) != 2 {
			if speeds[n.id()] >= openvpnMinBps {
				proven = append(proven, n)
			} else if h := history[n.id()]; h.Successes > 0 && !h.LastSuccessAt.IsZero() &&
				now.Sub(h.LastSuccessAt) >= 0 && now.Sub(h.LastSuccessAt) <= 2*time.Hour {
				recent = append(recent, n)
			}
		}
		if n.id() == last {
			v := n
			first = &v
		}
		// Original Windows classifier can default volunteers to residential. Only
		// an explicit class with provider evidence gets the home tier here.
		switch {
		case r11GateClass(n) == 2:
			healthyDC = append(healthyDC, n)
		case r11GateClass(n) == 0:
			healthyHome = append(healthyHome, n)
		default:
			healthyUnknown = append(healthyUnknown, n)
		}
	}
	var out []vpnGateNode
	seen := map[string]bool{}
	add := func(n vpnGateNode) {
		if len(out) >= purity.ProbePoolLimit || seen[n.endpoint()] {
			return
		}
		seen[n.endpoint()] = true
		out = append(out, n)
	}
	if first != nil {
		add(*first)
	}
	// Reserve a few slots for locally measured successes, before the
	// evenly spaced sample can drop them. They still need a live TCP test.
	sort.SliceStable(proven, func(i, j int) bool {
		return speeds[proven[i].id()] > speeds[proven[j].id()]
	})
	for _, n := range proven[:min(len(proven), purity.ProbePoolLimit/4)] {
		add(n)
	}
	sort.SliceStable(recent, func(i, j int) bool {
		a, b := history[recent[i].id()], history[recent[j].id()]
		if !a.LastSuccessAt.Equal(b.LastSuccessAt) {
			return a.LastSuccessAt.After(b.LastSuccessAt)
		}
		return vpnGateReliabilityScore(a, now) > vpnGateReliabilityScore(b, now)
	})
	for _, n := range recent[:min(len(recent), 3)] {
		add(n)
	}
	for _, tier := range [][]vpnGateNode{healthyHome, healthyUnknown, healthyDC, cooling} {
		for i := 0; i < purity.ProbePoolLimit && len(tier) > 0 && len(out) < purity.ProbePoolLimit; i++ {
			add(tier[i*len(tier)/purity.ProbePoolLimit])
		}
		for _, n := range tier {
			add(n)
		}
	}
	return out
}
func r11GateClass(n vpnGateNode) int {
	if n.VerifiedClass == "datacenter" || strings.HasPrefix(strings.ToLower(n.HostName), "public-vpn") {
		return 2
	}
	if n.VerifiedClass == "residential" {
		return 0
	}
	return 1
}

// Screen would reject these same fresh observations. Excluding them
// before sampling frees TCP slots for other relays in the chosen region.
// An absent score remains unknown and still needs the ordinary checks.
func r11UntriedNodes(nodes, tried []vpnGateNode, cache *purity.Cache, now time.Time) []vpnGateNode {
	cache.Prune(now)
	seen := make(map[string]bool, len(tried))
	for _, n := range tried {
		seen[n.endpoint()] = true
	}
	out := make([]vpnGateNode, 0, len(nodes))
	for _, n := range nodes {
		if seen[n.endpoint()] {
			continue
		}
		if purityCacheRejectsIP(cache, n.IP, now) {
			continue
		}
		out = append(out, n)
	}
	return out
}

const r11FastEnoughCandidates = 3

func r11RankRelays(nodes []vpnGateNode, failed map[string]time.Time, last string, cache *purity.Cache, now time.Time) {
	r11RankRelaysWithHistory(nodes, failed, last, cache, vpnGateHistorySnapshot(), now)
}

func r11RankRelaysWithHistory(nodes []vpnGateNode, failed map[string]time.Time, last string, cache *purity.Cache, history map[string]vpnGateHistoryEntry, now time.Time) {
	cooling := func(n vpnGateNode) bool {
		at, ok := failed[n.id()]
		return ok && now.Sub(at) >= 0 && now.Sub(at) < vpnGateFailTTL
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		a, b := nodes[i], nodes[j]
		if cooling(a) != cooling(b) {
			return !cooling(a)
		}
		if x, y := r11GateClass(a), r11GateClass(b); x != y {
			return x < y
		}
		if x, y := cache.PurityTier(a.IP, now), cache.PurityTier(b.IP, now); x != y {
			return x < y
		}
		if x, y := vpnGateSpeedTier(a.MeasuredBps), vpnGateSpeedTier(b.MeasuredBps); x != y {
			return x < y
		}
		if (a.id() == last) != (b.id() == last) {
			return a.id() == last
		}
		if ra, rb := vpnGateReliabilityScore(history[a.id()], now), vpnGateReliabilityScore(history[b.id()], now); ra != rb {
			return ra > rb
		}
		if a.MeasuredBps != b.MeasuredBps {
			return a.MeasuredBps > b.MeasuredBps
		}
		if a.LatencyMS != b.LatencyMS {
			return a.LatencyMS < b.LatencyMS
		}
		return a.id() < b.id()
	})
}

func r11GateAutoCandidates(ctx context.Context, nodes []vpnGateNode, region string, bases []cachedEndpoint, run protoRun) ([]vpnGateNode, error) {
	relays, _, err := r11GateAutoCandidatesWithBase(ctx, nodes, region, bases, run)
	return relays, err
}

func r11GateAutoCandidatesWithBase(ctx context.Context, nodes []vpnGateNode, region string, bases []cachedEndpoint, run protoRun) ([]vpnGateNode, string, error) {
	t0 := time.Now()
	vpnGateFailMu.Lock()
	failed := loadVPNGateFailuresLocked()
	vpnGateFailMu.Unlock()
	last, _ := loadLastGoodVPNGate()
	now := time.Now()
	cache := r11PurityCache()
	nodes = r11UntriedNodes(nodes, nil, cache, now)
	speeds := vpnGateSpeedSnapshot()
	history := vpnGateHistorySnapshot()
	var eligible []vpnGateNode
	for _, n := range nodes { if !knownBadRelay(cache,history,n,now) { eligible=append(eligible,n) } }
	nodes = eligible
	pool := r11SampleWithEvidence(nodes, region, failed, last.ID, now, speeds, history)
	if len(pool) == 0 {
		return nil, "", fmt.Errorf("R11 优选：所选地区没有可进行 TCP 实测的候选（手动选择仍可用）")
	}
	// Use the existing isolated WARP tunnel/netstack, not a physical HTTP
	// fallback or the previous (possibly stale) final VPN Gate exit.
	t, e := newTunnel(run)
	if e != nil {
		return nil, "", fmt.Errorf("R11 优选：基础隧道初始化失败: %w", e)
	}
	defer t.Close()
	ready := false
	provenBase := ""
	for i, base := range bases {
		if i >= 3 || ctx.Err() != nil {
			break
		}
		if base.Endpoint == "" {
			continue
		}
		hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ready = t.handshake(hctx, base.Endpoint, 5*time.Second)
		cancel()
		if ready {
			provenBase = base.Endpoint
			break
		}
	}
	if !ready || t.stack() == nil || t.stack().tnet == nil {
		return nil, "", fmt.Errorf("R11 优选：基础 WARP 通道未就绪，未执行纯净度预筛")
	}
	stack := t.stack()
	dial := func(c context.Context, addr string) (net.Conn, error) {
		return stack.tnet.DialContext(c, "tcp", addr)
	}
	h := newStackHTTPClient(stack, purity.RequestTimeout)
	defer h.CloseIdleConnections()
	fetch := purity.NewClient(h)
	var out []vpnGateNode
	reached := 0

	// Probe at most three disjoint samples. Stop as soon as a compact shortlist
	// of clean reachable relays exists, avoiding extra cold-start wait.
	probeVPNGateLatency(ctx, pool, dial)
	budget, cancel := context.WithTimeout(ctx, purity.OverallBudget)
	defer cancel()
	batchCtx := budget
	shortened := false
	for batch := 0; batch < 3; batch++ {
		if batch > 0 {
			if len(out) >= r11FastEnoughCandidates || batchCtx.Err() != nil {
				break
			}
			if len(out) > 0 && !shortened {
				var stop context.CancelFunc
				batchCtx, stop = context.WithTimeout(budget, vpnGateProbeTimeout)
				defer stop()
				shortened = true
			}
			now = time.Now()
			nodes = r11UntriedNodes(nodes, pool, cache, now)
			pool = r11SampleWithEvidence(nodes, region, failed, last.ID, now, speeds, history)
			if len(pool) == 0 {
				break
			}
			stageMsg(fmt.Sprintf("R11 优选：已保留 %d 个，补测同地区 %d 个节点…", len(out), len(pool)))
			probeVPNGateLatency(batchCtx, pool, dial)
		}
		if err := ctx.Err(); err != nil {
			return nil, provenBase, err
		}
		var reachable []vpnGateNode
		for _, n := range pool {
			if n.LatencyMS > 0 {
				n.MeasuredBps = speeds[n.id()]
				reachable = append(reachable, n)
			}
		}
		if len(reachable) == 0 {
			continue
		}
		reached += len(reachable)
		r11RankRelaysWithHistory(reachable, failed, last.ID, cache, history, now)
		candidates := make([]purity.Candidate, 0, len(reachable))
		byID := make(map[string]vpnGateNode, len(reachable))
		for _, n := range reachable {
			candidates = append(candidates, purity.Candidate{ID: n.id(), IP: n.IP})
			byID[n.id()] = n
		}
		kept, report := purity.Screen(batchCtx, candidates, cache, fetch, time.Now())
		if err := ctx.Err(); err != nil {
			return nil, provenBase, err
		}
		if !report.Ran {
			stageMsg("R11 优选：FFraud 不可用，候选为未测，未宣称纯净")
		} else {
			stageMsg(fmt.Sprintf("R11 优选：FFraud 请求 %d / 缓存 %d / 筛除 %d；IPure 有结果 %d / 否决 %d；未测 %d", report.Queried, report.Cached, report.Dropped, report.IPureChecked, report.IPureVetoed, report.Unmeasured))
		}
		for _, n := range kept {
			out = append(out, byID[n.ID])
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, provenBase, err
	}
	if reached == 0 {
		return nil, provenBase, fmt.Errorf("R11 优选：所选地区没有通过本次 TCP 实测的候选")
	}
	r11SavePurity(cache)
	if len(out) == 0 {
		return nil, provenBase, fmt.Errorf("R11 优选：所有实测候选均被纯净度预筛否决")
	}
	r11RankRelaysWithHistory(out, failed, last.ID, cache, history, time.Now())
	stageMsg(fmt.Sprintf("R11 优选完成：基础端点 %s，保留 %d 个候选（%dms）", provenBase, min(len(out), purity.ShortlistLimit), time.Since(t0).Milliseconds()))
	return out[:min(len(out), purity.ShortlistLimit)], provenBase, nil
}

func r11AttachPurityLabels(nodes []vpnGateNode) {
	r11AttachPurityCache(nodes, r11PurityCache(), time.Now())
}
func r11AttachPurityCache(nodes []vpnGateNode, cache *purity.Cache, now time.Time) {
	for i := range nodes {
		nodes[i].PurityView = cache.NodeView(nodes[i].IP, now)
	}
}
