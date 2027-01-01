package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
	"github.com/xhwarp/warp-client/internal/purity"
)

const (
	mihomoCustomExitName  = "Custom Exit"
	mihomoCustomExitGroup = "CUSTOMEXIT"
)

// customExitProxy is the validated form of a user-supplied HTTP/SOCKS5 exit.
// It is always rendered with dialer-proxy pointing at the WARP base outbound,
// so the proxy is reached from inside WARP and never directly from this host.
type customExitProxy struct {
	Type     string // mihomo proxy type: "http" or "socks5"
	Scheme   string // display scheme: "http", "socks5" or "socks"
	Server   string
	Port     int
	Username string
	Password string
}

func (p customExitProxy) address() string {
	return net.JoinHostPort(p.Server, strconv.Itoa(p.Port))
}

// redactedURL never includes credentials and is safe for logs, state.json and
// the settings card. The full URL remains in settings/repair_config only.
func (p customExitProxy) redactedURL() string {
	scheme := p.Scheme
	if scheme == "" {
		scheme = p.Type
	}
	return scheme + "://" + p.address()
}

func parseCustomExitProxy(raw string) (customExitProxy, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return customExitProxy{}, errors.New("出口代理地址为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		// Do not wrap err: url.Parse errors can echo the raw URL, including the
		// embedded password, into logs and GUI dialogs.
		return customExitProxy{}, errors.New("无法解析地址（请检查 scheme://用户名:密码@服务器:端口 格式）")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	var typ string
	switch scheme {
	case "http":
		typ = "http"
	case "socks", "socks5", "socks5h":
		typ = "socks5"
	default:
		return customExitProxy{}, fmt.Errorf("仅支持 http://、socks5://、socks5h:// 或 socks://，当前为 %q", scheme)
	}
	if u.Host == "" || u.Hostname() == "" {
		return customExitProxy{}, errors.New("缺少代理服务器地址")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && ip.To4() == nil {
		return customExitProxy{}, errors.New("暂不支持 IPv6 代理服务器地址（WARP 前置使用 IPv4）")
	}
	if u.Port() == "" {
		return customExitProxy{}, errors.New("缺少代理端口（例如 :2299）")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return customExitProxy{}, fmt.Errorf("代理端口无效: %q", u.Port())
	}
	if u.Path != "" && u.Path != "/" {
		return customExitProxy{}, errors.New("代理地址不能包含路径")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return customExitProxy{}, errors.New("代理地址不能包含查询参数或片段")
	}
	out := customExitProxy{
		Type:   typ,
		Scheme: scheme,
		Server: u.Hostname(),
		Port:   port,
	}
	if u.User != nil {
		out.Username = u.User.Username()
		out.Password, _ = u.User.Password()
	}
	return out, nil
}

func customExitDisplay(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	p, err := parseCustomExitProxy(raw)
	if err != nil {
		return "格式无效"
	}
	return p.redactedURL()
}

// mihomoCustomExitProxy renders the remote HTTP/SOCKS5 proxy. The caller adds
// dialer-proxy pointing at the WARP outbound; this function must never be used
// without that link for a config that carries user traffic.
func mihomoCustomExitProxy(p customExitProxy) []kv {
	out := []kv{
		{k: "name", v: quoted(mihomoCustomExitName)},
		{k: "type", v: p.Type},
		{k: "server", v: quoted(p.Server)},
		{k: "port", v: p.Port},
	}
	if p.Username != "" {
		out = append(out, kv{k: "username", v: quoted(p.Username)})
	}
	if p.Password != "" {
		out = append(out, kv{k: "password", v: quoted(p.Password)})
	}
	return out
}

// customExitPurityLive keeps a valid IP-labelled evidence object even when the
// third-party IPPure provider is unavailable for the user's chosen proxy. The
// exit-IP consistency check still uses IP; only the optional display score is
// absent.
func customExitPurityLive(q exitQuality, ip string) *purity.Live {
	if q.IPPure != nil {
		return q.IPPure
	}
	return &purity.Live{IP: ip}
}

func runConnectCustomExit(ctx context.Context, opts options) error {
	if opts.mixedPort == 0 {
		opts.mixedPort = core.DefaultMixedPort
	}
	if opts.apiPort == 0 {
		opts.apiPort = core.DefaultAPIPort
	}
	if opts.connMode == "subscription" {
		return fmt.Errorf("自定义出口仅支持 WARP 前置，不能用于订阅模式")
	}
	if protoChained(opts.proto) || opts.through != "" {
		return fmt.Errorf("自定义出口不支持与嵌套协议组合：请使用 wg / awg / masque 作为 WARP 前置协议")
	}
	// CLI flags may be combined; an explicit custom exit wins just as the GUI
	// makes the exit switches mutually exclusive before calling the pipeline.
	opts.openvpnMode = false
	opts.protonMode = false
	opts.psiphonMode = false
	opts.customExitURL = strings.TrimSpace(opts.customExitURL)
	exit, err := parseCustomExitProxy(opts.customExitURL)
	if err != nil {
		return fmt.Errorf("自定义出口地址无效：%w；请在「设置 → 出口与启动 → 自定义代理出口」填写地址", err)
	}
	opts.customExitMode = true
	opts.customExit = &exit
	// The remote proxy is IPv4 in the supported URL forms; keep the WARP base
	// single-family so verification and the dialer path are deterministic.
	opts.family = famV4
	opts.ipv6 = false
	opts.speedGate = false
	// Custom exit is speed-first: rank WARP bases by their own steady-state
	// throughput before chaining the user's proxy on top. runCachedScan calls
	// rankEndpointsBySpeed for endpoint_rank=speed and persists the result in
	// the scan cache, so this cost is paid only when the cache is unmeasured.
	opts.endpointRank = rankSpeed
	outer = nil
	chainUserProto = ""

	label := protoLabel(opts.proto) + "+自定义出口"
	stageMsg(fmt.Sprintf("[%s] 开始连接：先建 WARP 前置，再经自定义出口 %s 出站…", label, exit.redactedURL()))
	if err := ensureAccount(ctx, opts); err != nil {
		return fmt.Errorf("account: %w", err)
	}
	stageMsg(fmt.Sprintf("[%s] 账号就绪，读取/扫描 WARP 基础端点…", label))
	results, run, err := runCachedScan(ctx, opts)
	if err != nil {
		return fmt.Errorf("scan failed: %w", err)
	}
	var cands []cachedEndpoint
	if opts.pick != "" {
		if best, ok := pickForced(results, opts.pick); ok {
			cands = []cachedEndpoint{best}
		} else {
			stageMsg(fmt.Sprintf("[%s] 固定端点 %s 不在当前缓存中，自动切换为可用端点…", label, opts.pick))
			opts.pick = ""
		}
	}
	if len(cands) == 0 {
		for _, ce := range results {
			if ce.Working && ce.Endpoint != "" {
				cands = append(cands, ce)
			}
		}
		if len(cands) > connectMaxAttempts {
			cands = cands[:connectMaxAttempts]
		}
		if len(cands) == 1 {
			stageMsg(fmt.Sprintf("[%s] 缓存里只有 1 个 WARP 基础端点，先确认它能转发数据…", label))
			if berr := probeBaseEndpoint(ctx, opts, cands[0], run); berr != nil {
				stageMsg(fmt.Sprintf("[%s] %v，重新扫描…", label, berr))
				markEndpointDead(opts, cands[0])
				cands = nil
			}
		}
		if len(cands) == 0 {
			if !opts.scanNow {
				stageMsg(fmt.Sprintf("[%s] 无可用 WARP 基础端点，重新扫描…", label))
				opts.scanNow = true
				return runConnectCustomExit(ctx, opts)
			}
			return fmt.Errorf("no working WARP endpoint found")
		}
	}
	if previous, lerr := loadState(); lerr == nil {
		cands = preferRecentBase(cands, opts, previous, time.Now())
	}
	knownSpeeds := customExitBaseSpeedsForExit(exit, time.Now())
	cands = orderCustomExitBases(cands, knownSpeeds)
	if len(cands) > 0 {
		if cands[0].Speed > 0 {
			stageMsg(fmt.Sprintf("[%s] 速度优先：WARP 前置 %s 原始吞吐 %.1f Mbps，排在最前", label, cands[0].Endpoint, cands[0].Speed))
		} else if bps, ok := knownSpeeds[cands[0].Endpoint]; ok {
			stageMsg(fmt.Sprintf("[%s] 速度优先：按自定义出口历史实测选择 WARP 前置 %s（≈ %d KB/s）", label, cands[0].Endpoint, bps/1024))
		}
	}
	stageMsg(fmt.Sprintf("[%s] WARP 基础端点 %d 个可用", label, len(cands)))

	cDir, err := coreDir()
	if err != nil {
		return err
	}
	stageMsg(fmt.Sprintf("[%s] 准备 Clash 核心…", label))
	syncBundledResources(cDir)
	bin, err := core.EnsureBinary(cDir, opts.corePath)
	if err != nil {
		return fmt.Errorf("Clash 核心不可用（应位于 %s）：%w；请放入 %s 或在设置中下载内核", core.CoreInDir(cDir), err, core.ExeName())
	}
	validateGeoOnStart(stageMsg)
	if !protoSupportedBy(bin, cDir, opts.proto) {
		return fmt.Errorf("当前 Core 不支持 %s 协议配置，请升级 Core（Mihomo 官方最新版）", protoLabel(opts.proto))
	}
	stageMsg(fmt.Sprintf("[%s] Clash 核心就绪，协议配置校验通过", label))

	restoreHostDNS()
	if st, lerr := loadState(); lerr == nil {
		if !opts.recovery && st.Connected && !st.TUN && !st.NoProxy && core.SystemProxyEnabledAt(st.MixedPort) && len(st.ProxySnap) > 0 {
			var snap core.ProxySnapshot
			if json.Unmarshal(st.ProxySnap, &snap) == nil {
				_ = core.UnsetSystemProxy(&snap)
			}
		}
		if st.CorePID > 0 {
			if kerr := core.KillByPID(st.CorePID, core.CoreInDir(cDir)); kerr == nil {
				fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("killed stale core (pid %d)", st.CorePID)))
			}
		}
	}
	reapOwnTunAdapters(stageMsg)

	reuse := newCoreSession(opts.tunMode)
	committed := false
	defer reuse.closeIfUncommitted(&committed)
	opts.reuseCore = reuse

	var lastErr error
	// Speed-first: up to three verified attempts. Use the fastest WARP bases
	// first; if fewer than three bases exist, retry the fastest one. A slow
	// but technically working custom exit (e.g. 70 KB/s) must not be accepted
	// while another attempt may get a healthy proxy path.
	attemptPlan := customExitAttemptPlan(cands)
	haveBest := false
	var bestCE cachedEndpoint
	var bestState clientState
	bestBps := int64(-1)
	coreCE := ""
	lastSuccessCE := ""
	var lastSuccessState clientState
	for idx, ce := range attemptPlan {
		if err := ctx.Err(); err != nil {
			return err
		}
		stageMsg(fmt.Sprintf("[%s] 尝试 WARP 前置 %s（%d/%d）→ 自定义出口 %s…",
			label, ce.Endpoint, idx+1, len(attemptPlan), exit.redactedURL()))
		coreCE = ce.Endpoint
		attemptOpts := opts
		// Defer host proxy takeover until the speed comparison selects a base.
		attemptOpts.deferProxy = true
		state, serr := startAndVerify(ctx, attemptOpts, ce, run, bin, cDir, label, nil)
		if serr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if localCoreError(serr) {
				return fmt.Errorf("本地内核无法启动：%v（请关闭占用同一端口的其它代理客户端后重试）", serr)
			}
			lastErr = serr
			stageMsg(fmt.Sprintf("[%s] WARP 前置 %s / 自定义出口验证失败：%v", label, ce.Endpoint, serr))
			continue
		}
		if state.MeasuredBps > 0 {
			recordCustomExitBaseSpeed(customExitBaseSpeedKey(ce.Endpoint, exit), state.MeasuredBps)
		}
		stageMsg(fmt.Sprintf("[%s] WARP 前置 %s 自定义出口实测 ≈ %d KB/s", label, ce.Endpoint, state.MeasuredBps/1024))
		lastSuccessCE, lastSuccessState = ce.Endpoint, state
		if !haveBest || state.MeasuredBps > bestBps {
			haveBest = true
			bestCE, bestState, bestBps = ce, state, state.MeasuredBps
		}
		if state.MeasuredBps >= customExitAcceptBps {
			break
		}
		if idx+1 < len(attemptPlan) {
			stageMsg(fmt.Sprintf("[%s] 实测 ≈ %d KB/s 低于速度优先门槛 %d KB/s，继续尝试更快路径…",
				label, state.MeasuredBps/1024, customExitAcceptBps/1024))
		}
	}
	if !haveBest {
		if lastErr != nil && !opts.scanNow {
			stageMsg(fmt.Sprintf("[%s] 当前 WARP 基础端点均未通过，重新扫描后重试…", label))
			reuse.stop()
			opts.scanNow = true
			opts.reuseCore = nil
			return runConnectCustomExit(ctx, opts)
		}
		if lastErr != nil {
			return fmt.Errorf("自定义出口连接失败: %w", lastErr)
		}
		return fmt.Errorf("自定义出口连接失败：没有可用的 WARP 基础端点")
	}
	if coreCE != bestCE.Endpoint {
		stageMsg(fmt.Sprintf("[%s] 速度优先：恢复更快的 WARP 前置 %s（≈ %d KB/s）…", label, bestCE.Endpoint, bestBps/1024))
		revertOpts := opts
		revertOpts.deferProxy = true
		reverted, rerr := startAndVerify(ctx, revertOpts, bestCE, run, bin, cDir, label, nil)
		if rerr != nil {
			if lastSuccessCE != "" && coreCE == lastSuccessCE {
				bestState = lastSuccessState
			} else {
				return fmt.Errorf("恢复最快 WARP 前置 %s 失败: %w", bestCE.Endpoint, rerr)
			}
		} else {
			bestState = reverted
			if reverted.MeasuredBps > 0 {
				recordCustomExitBaseSpeed(customExitBaseSpeedKey(bestCE.Endpoint, exit), reverted.MeasuredBps)
			}
		}
	}
	commitSystemProxy(opts, &bestState)
	if err := commitConnectedState(ctx, bestState); err != nil {
		return err
	}
	committed = true
	stageMsg(fmt.Sprintf("[%s] 连接成功（WARP 前置 %s → 自定义出口 %s，出口 IP = %s，实测 ≈ %d KB/s）",
		label, bestCE.Endpoint, exit.redactedURL(), bestState.ExitIP, bestState.MeasuredBps/1024))
	if !opts.noGuard {
		ensureSessionGuard(bestState)
	}
	return nil
}

func repairCustomExitWithOptions(ctx context.Context, st clientState, opts options, logf func(string)) (clientState, bool) {
	opts.customExitMode = true
	if strings.TrimSpace(opts.customExitURL) == "" && st.RepairConfig != nil {
		opts.customExitURL = st.RepairConfig.CustomExitURL
	}
	if strings.TrimSpace(opts.customExitURL) == "" {
		opts.customExitURL = loadSettings().CustomExitURL
	}
	if logf != nil {
		logf("正在重新建立 WARP 前置 + 自定义出口…")
	}
	if err := runConnectCustomExit(ctx, opts); err != nil {
		if logf != nil {
			logf("自定义出口修复失败: " + err.Error())
		}
		return clientState{}, false
	}
	ns, err := loadState()
	if err != nil || !ns.Connected {
		return clientState{}, false
	}
	return ns, true
}
