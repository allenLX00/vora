package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/xhwarp/warp-client/internal/cache"
	"github.com/xhwarp/warp-client/internal/core"
)

// connectStage, when set by the native GUI, receives human-readable progress
// lines at each step of the connect pipeline. The CLI path never sets it, so
// its behaviour is unchanged.
var connectStage func(string)

func stageMsg(s string) {
	appendDiagLog("stage", s)
	if connectStage != nil {
		connectStage(s)
	}
}

const (
	// connectMaxAttempts caps how many cached endpoints one connect tries in
	// best-first order before falling back to a fresh scan. Five, because on
	// DPI-torn networks the vanilla-WG pool loses endpoints to mid-stream
	// teardown faster than the scan retires them.
	connectMaxAttempts = 5
	// connectEarlyStop is how many durable endpoints the connect-path scan
	// verifies before it stops: enough for the ranking to pick a good one,
	// without paying a full handshake for every candidate the user is not
	// waiting on.
	connectEarlyStop = 4
	// psiphonTunnelWait bounds how long a Psiphon sidecar gets to reach a
	// server through a given underlay. 75s was measured on filtered networks
	// but with 5 serial candidates it turned a dead underlay into a
	// multi-minute connect; a healthy underlay is established in well under
	// 30s, and the health guard still repairs a genuinely slow one later.
	psiphonTunnelWait = 30 * time.Second
	// psiphonSocksWait: the local SOCKS listener binds in under a second. 60s
	// only made a dead sidecar look alive for a whole minute.
	psiphonSocksWait = 12 * time.Second
	// underlayProbeTimeout: one short round trip proves mihomo forwards through
	// the underlay. 5s, not 3: a subscription front node is not pre-scanned and
	// its cold TLS+WS handshake to the relay can exceed 3s on the first dial.
	underlayProbeTimeout = 5 * time.Second
	// verifyRetryDelay spaces the two tunnel probes: the first request races
	// the WG handshake (whose trigger packet is dropped), so one retry absorbs
	// a healthy-but-slow endpoint.
	verifyRetryDelay = 2 * time.Second
	// openvpnMaxAttempts caps base-endpoint × relay combinations in one connect.
	// A VPN Gate relay that cannot handshake is common, and evening hours add
	// AUTH_FAILED and slow exits; eight attempts leave room for two relays on
	// each of several bases before paying for a full rescan and re-screening.
	openvpnMaxAttempts = 8
	// openvpnWarmupWindow is the cold handshake budget for an OpenVPN relay.
	openvpnWarmupWindow = time.Duration(openvpnHandshakeTimeout+2) * time.Second
	// openvpnWarmupFastWindow shrinks the handshake budget once the base path
	// has already proven it forwards OpenVPN traffic. A healthy relay handshake
	// was measured at 7-10s through the double tunnel, so 12s trimmed working
	// relays on a jittery path; 15s leaves headroom without doubling failures.
	openvpnWarmupFastWindow = 15 * time.Second
	// openvpnWarmupMinAttempt prevents firing doomed <3s tail /delay probes at
	// the end of a warmup window after an earlier probe already returned 503.
	openvpnWarmupMinAttempt = 3 * time.Second
	// openvpnWarmupReqTimeout bounds one warm-up request.
	openvpnWarmupReqTimeout = 15 * time.Second
	// openvpnSpeedProbeBytes / openvpnSpeedProbeTimeout are the verification
	// transfer for an OpenVPN exit. Larger than the generic 128 KiB gate
	// because the same transfer also feeds the speed ranking: 128 KiB is
	// dominated by TCP slow start and cannot separate a fast relay from one
	// that merely avoided stalling.
	// A public VPNGate relay often needs a long TLS/HTTP first byte. 512 KiB in
	// 12s used to time out while waiting for response headers even though the
	// small HTTPS probe had already passed, killing a usable relay (and a user
	// pinned to it) as "隧道能握手但无法传输数据". Halve the payload and give the
	// first byte room; the speed gate below still filters genuinely slow relays.
	openvpnSpeedProbeBytes   = 256 * 1024
	openvpnSpeedProbeTimeout = 20 * time.Second
	// openvpnMinBps is the usable-speed floor. Relays below it make every page
	// crawl; the connect loop rotates past up to openvpnSpeedRetries of them,
	// then keeps the next working relay anyway because slow beats nothing.
	// The floor sits far above the generic gate's ~11 KB/s, which this relay
	// class was passing while delivering ~14 KB/s.
	openvpnMinBps       = 150 * 1024
	openvpnSpeedRetries = 2
	// warpMinBps is the downlink floor for a plain WARP/MASQUE session. The
	// picker ranks cached endpoints by ping only, so a handshake that passes
	// at a few tens of KB/s would otherwise be reported as "connected".
	// Below this the connect loop rotates to the next endpoint at most once.
	warpMinBps       = 64 * 1024
	warpSpeedRetries = 1
	// The verification transfer is only 128 KiB, so TCP slow start can
	// under-report a healthy endpoint. Re-measure with a warmer, larger
	// transfer before deciding it is unusable.
	warpConfirmBytes   = 512 * 1024
	warpConfirmTimeout = 15 * time.Second
)

// slowRelayError marks a relay that passed every data-plane check but measured
// below the usable-speed floor. The connect loop rotates past it without
// blacklisting it (the relay works, so a later connect may still use it when
// nothing faster is left), and the speed memory keeps it out of the front.
type slowRelayError struct{ bps int64 }

func (e *slowRelayError) Error() string {
	return fmt.Sprintf("出口实测速度过慢（≈%d KB/s，低于 %d KB/s）", e.bps/1024, openvpnMinBps/1024)
}

// authRejectError marks a relay that answered the OpenVPN handshake with
// AUTH_FAILED. The rejection is definitive (a retry never succeeds) and it
// proves the base endpoint forwarded the handshake, so the connect loop drops
// this relay on every base at once — no base self-check, no repeat attempts.
type authRejectError struct{ reason string }

func (e *authRejectError) Error() string {
	return fmt.Sprintf("OpenVPN 出口认证被拒绝（%s），立即换节点", e.reason)
}

// slowWarpError marks a WARP/MASQUE endpoint that passed every data-plane
// check but measured below the usable downlink floor. The endpoint works, so
// it must NOT be marked dead: the connect loop simply tries another one.
type slowWarpError struct{ bps int64 }

func (e *slowWarpError) Error() string {
	return fmt.Sprintf("端点下行实测过慢（≈%d KB/s，低于 %d KB/s）", e.bps/1024, warpMinBps/1024)
}

var guiSessionActive atomic.Bool

// proxyHelperAllowed gates the elevation fallback: only a GUI session
// (windowsgui build on Windows, or active Web/Native GUI on macOS) may
// trigger an interactive admin prompt, and never when already elevated.
func proxyHelperAllowed() bool {
	if core.IsElevated() {
		return false
	}
	if runtime.GOOS == "darwin" {
		return guiSessionActive.Load()
	}
	return windowsGUIBuild == "1"
}

// connect: register (if needed) → scan (cached) → pick best → render config →
// start mihomo core → verify the tunnel really passes traffic → set system
// proxy → report the exit IP/latency/country. A dark tunnel (dead or
// rate-silenced endpoint) is rotated out, never reported as success: it is
// exactly the state where the proxy is "connected" but every page times out.
// The system proxy is only touched AFTER the data plane is verified, so the
// host is never pointed at a tunnel that does not pass traffic.
func runConnectCmd(ctx context.Context, opts options) error {
	if !opts.sessionLease {
		release, err := beginManualOperation(ctx)
		if err != nil {
			return err
		}
		defer release()
		opts.sessionLease = true
		defer clearHealthPhase()
		// A canceled GUI connect is cleaned up before releasing the same
		// manual lease; a later foreground action cannot be torn down by it.
		if opts.coreLog != nil {
			defer func() {
				if errors.Is(ctx.Err(), context.Canceled) {
					_ = runDisconnectLocked(opts)
				}
			}()
		}
	}
	root := opts.connectStartedAt.IsZero()
	if root {
		opts.connectStartedAt = time.Now()
	}
	err := runConnectInner(ctx, opts)
	if err == nil && root {
		stageMsg(fmt.Sprintf("连接流程总耗时 %dms", time.Since(opts.connectStartedAt).Milliseconds()))
	}
	// The steps below report their own errors, and a step that dies because the
	// context was cancelled usually wraps that into "registration failed: ...".
	// The caller has to tell "the user cancelled" from "this failed", so the
	// cancellation wins whenever it is the real reason.
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func runConnectInner(ctx context.Context, opts options) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Apply the foreground early-stop budget before dispatching exit modes.
	// Previously VPN Gate/Proton/Psiphon branched before this initialization.
	opts = foregroundScanOptions(opts)
	// Only a user-initiated connect applies the downlink floor. A health
	// repair calls startAndVerify directly and must never refuse a working
	// tunnel just because the network is slow at that moment.
	opts.speedGate = !opts.recovery
	if opts.mixedPort == 0 {
		opts.mixedPort = core.DefaultMixedPort
	}
	if opts.apiPort == 0 {
		opts.apiPort = core.DefaultAPIPort
	}
	// The core binds fixed ports; another Clash-family client on this machine
	// holds 7890 and every candidate then dies after the bind wait, which reads
	// as "all relays failed". Resolve once, before any mode branches, so the
	// system proxy, the probes and state.json all agree on the same ports.
	resolveCorePorts(&opts)
	// LAN sharing listens on 0.0.0.0, and Windows prompts for any non-loopback
	// listener unless a firewall rule already covers it. That prompt is the
	// "mihomo asks for network permission" report, and a user who dismisses it
	// leaves allow-lan enabled but unreachable. Adding the rule first means the
	// core never triggers the prompt, and the port actually answers from the LAN.
	if opts.allowLan {
		if err := core.EnsureLanFirewall(opts.mixedPort, coreBinaryPath(opts)); err != nil {
			stageMsg("局域网共享：未能自动放行端口 " + strconv.FormatInt(int64(opts.mixedPort), 10) + "（" + err.Error() + "）；若其它设备连不上，请手动允许 mihomo.exe 通过防火墙")
		} else {
			stageMsg("局域网共享：端口 " + strconv.FormatInt(int64(opts.mixedPort), 10) + " 已放行（专用/域网络）")
		}
	}
	// TUN needs an elevated process to create the adapter and edit routes. Fail
	// here, before any account/scan work, so the user sees the real reason
	// instead of a core that dies at startup with a driver error.
	if opts.tunMode && !core.IsElevated() {
		return fmt.Errorf("TUN 模式需要管理员权限：请以管理员身份重新运行本程序")
	}
	// Mode B: an imported Clash node is the first hop and WARP plays no part.
	// This has to branch before the account/scan work below — a subscription
	// connect that registered a WARP device and swept the endpoint space was
	// both a 1-2 minute detour and a lie about "订阅模式不使用 WARP".
	if opts.connMode == "subscription" {
		return runConnectSubscription(ctx, opts)
	}
	// Custom exit: a user-supplied HTTP/SOCKS5 proxy dialled through the WARP
	// base outbound. It is intentionally WARP-only and never a direct dial.
	if opts.customExitMode {
		return runConnectCustomExit(ctx, opts)
	}
	if opts.protonMode {
		return runConnectProton(ctx, opts)
	}
	// V2 OpenVPN exit: same two-axis shape as Psiphon (base protocol carries the
	// exit's dials), but the exit is mihomo's native openvpn outbound instead of
	// an external SOCKS sidecar, so it has its own node pool and verification.
	if opts.openvpnMode {
		return runConnectOpenVPN(ctx, opts)
	}
	// V1 Psiphon exit: Psiphon is an independent localhost SOCKS5 egress, not a
	// WARP transport. It has its own connect pipeline (no account, no scan, no
	// endpoint manager) and does not touch the WARP lifecycle below.
	if opts.psiphonMode {
		return runConnectPsiphon(ctx, opts)
	}
	// outer is a package global the nested scan sets; a long-lived GUI process
	// must not inherit a stale chain from an earlier run.
	if opts.through == "" {
		outer = nil
	}

	// The account globals (warpPrivateKey, masqueAcct, outerAcct) feed every
	// config render below. The warm-cache path never enters doScan, so the
	// account must be loaded-and-applied here: without it a cached connect
	// silently renders the hardcoded default device instead of the registered
	// one (and MASQUE/chain connects fail their account checks outright).
	if err := ensureAccount(ctx, opts); err != nil {
		return fmt.Errorf("account: %w", err)
	}

	// The user-facing protocol name every stage log below is stamped with.
	userProto := opts.proto
	// Chained connects render as their carrier (wwarp → wg/awg, masque-mm →
	// masque), so the state file must be told which name to record; otherwise a
	// MASQUE-in-MASQUE session would be saved as plain MASQUE H3 and come back
	// as one tunnel instead of two.
	chainUserProto = userProto
	label := protoLabel(userProto)
	stageMsg(fmt.Sprintf("[%s] 开始连接…", label))

	// MASQUE in MASQUE (H3 in H3) is the masque twin of WARP-in-WARP: the inner
	// CONNECT-IP tunnel is dialled from inside the outer one, so Cloudflare
	// sees the outer edge and the inner tunnel is handed a second exit. Like
	// wwarp it is normalised into the engine's chain form — opts.proto becomes
	// the inner run (masque), opts.through the outer endpoint — and the render
	// emits two masque outbounds with dialer-proxy.
	if opts.proto == protoMASQUEMASQUE {
		opts.outerProto = protoMASQUE
		opts.innerProto = protoMASQUE
		if opts.through == "" {
			stageMsg(fmt.Sprintf("[%s] 选择外层端点…", label))
			endpoint, err := pickOuterEndpoint(ctx, opts)
			if err != nil {
				return err
			}
			opts.through = endpoint
			opts.outerAutoPicked = true
			stageMsg(fmt.Sprintf("[%s] 外层端点 %s", label, endpoint))
		}
		// One outer netstack, one worker: parallel inner dials would all share
		// the single outer QUIC connection.
		if opts.tunnelParallel == defaultTunnelJobs {
			opts.tunnelParallel = nestedTunnelJobs
		}
		opts.proto = protoMASQUE
	}

	// WARP-in-WARP is one of the five first-class protocols but not a wire
	// protocol: normalise it into the engine's chain form — proto = outer
	// carrier, innerProto = inner tunnel, through = outer endpoint — before
	// anything below looks at opts.
	if opts.proto == protoWWarp {
		if opts.outerProto == "" {
			opts.outerProto = protoWG
		}
		for _, p := range []string{opts.outerProto, opts.innerProto} {
			if p != protoWG && p != protoAWG {
				return fmt.Errorf("WARP-in-WARP 的外层/内层协议必须是 wg 或 awg，不是 %q", p)
			}
		}
		if opts.through == "" {
			stageMsg(fmt.Sprintf("[%s] 选择外层端点…", label))
			if _, ok := cachedScanFor(opts.outerProto, scanFamilyV6()); !ok {
				stageMsg(fmt.Sprintf("[%s] 外层端点无缓存，先扫描外层（约 1-2 分钟）…", label))
			}
			endpoint, err := pickOuterEndpoint(ctx, opts)
			if err != nil {
				return err
			}
			opts.through = endpoint
			opts.outerAutoPicked = true
			stageMsg(fmt.Sprintf("[%s] 外层端点 %s", label, endpoint))
		}
		// One outer netstack, one worker: parallel inner tunnels tear it down
		// (the same nestedTunnelJobs applyNestedJobs enforces for -through).
		// Lowered only after the outer endpoint is picked, so the outer's own
		// scan above still runs at full parallelism.
		if opts.tunnelParallel == defaultTunnelJobs {
			opts.tunnelParallel = nestedTunnelJobs
		}
		opts.proto = opts.outerProto
	}

	// A cold cache means the scan step registers a WARP account and sweeps
	// the whole endpoint space — minutes, not seconds. Tell the user before
	// the silence so the click does not look dead.
	if opts.scanNow {
		stageMsg(fmt.Sprintf("[%s] 重新扫描端点，约 1-2 分钟，请稍候…", label))
	} else if _, ok := cachedScanFor(scanKeyFor(opts), scanFamilyV6()); !ok {
		stageMsg(fmt.Sprintf("[%s] 首次使用：注册账号并扫描端点，约 1-2 分钟，请稍候…", label))
	}
	stageMsg(fmt.Sprintf("[%s] 扫描 WARP 端点…", label))
	results, run, err := runCachedScan(ctx, opts)
	if err != nil {
		return fmt.Errorf("scan failed: %w", err)
	}

	// A chained scan dials the outer tunnel in-process; a warm cache does
	// not, and the mihomo render still needs the outer's identity (endpoint,
	// protocol, account keys — never its netstack). Rebuild the lightweight
	// half so a cached chain connect renders the same two-proxy config a
	// fresh one does.
	if opts.through != "" && outer == nil {
		endpoint, err := parseEndpointSpec("-through", opts.through)
		if err != nil {
			return err
		}
		outerRun, err := parseProto(opts.proto)
		if err != nil {
			return err
		}
		// A masque outer is authenticated by the same enrolled device as the
		// inner hop, so the WireGuard outer account is not needed for it.
		if outerAcct == nil && !outerRun.isMASQUE() {
			return fmt.Errorf("account holds no outer device: run \"register\" again")
		}
		outer = &nest{
			run:      outerRun,
			endpoint: endpoint,
			label:    fmt.Sprintf("%s (%s)", endpoint, outerRun.name),
		}
	}

	// -pick pins one endpoint; otherwise the working set is tried in cached
	// (best-first) order until one passes live tunnel verification.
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
		if len(cands) == 0 {
			// A cache that is "fresh" but holds no working endpoint is useless to
			// this connect: the earlier scan may simply have run while this
			// protocol had nothing (AWG / MASQUE-H2 caches go empty that way, and
			// then never get refreshed). Rescan once instead of failing instantly
			// — an immediate failure is exactly what "clicking connect does
			// nothing, no 连接中" was.
			if !opts.scanNow {
				stageMsg(fmt.Sprintf("[%s] 缓存中无可用端点，重新扫描…", label))
				opts.scanNow = true
				return runConnectCmd(ctx, opts)
			}
			return fmt.Errorf("no working endpoint found")
		}
	}
	if previous, err := loadState(); err == nil {
		cands = preferRecentBase(cands, opts, previous, time.Now())
	}
	stageMsg(fmt.Sprintf("[%s] 可用端点 %d 个，首选 %s (%s %s)",
		label, len(cands), cands[0].Endpoint, cands[0].Country, cands[0].Colo))
	fmt.Fprintln(os.Stderr, errPal.ok(fmt.Sprintf("best endpoint: %s (%s) → %s %s",
		cands[0].Endpoint, label, cands[0].Country, cands[0].Colo)))

	// Two hops need two edges. If the outer hop landed on the same endpoint the
	// inner one is about to use, the "second exit" would be one tunnel talking
	// to itself, so move the outer to the next working endpoint.
	if outer != nil && outer.run.isMASQUE() && strings.EqualFold(outer.endpoint, cands[0].Endpoint) {
		for _, ce := range results {
			if ce.Working && ce.Endpoint != "" && !strings.EqualFold(ce.Endpoint, cands[0].Endpoint) {
				stageMsg(fmt.Sprintf("[%s] 外层换一个边缘：%s", label, ce.Endpoint))
				outer.endpoint = ce.Endpoint
				break
			}
		}
	}
	if outer != nil && outer.run.isMASQUE() {
		stageMsg(fmt.Sprintf("[%s] 外层 %s → 内层 %s", label, outer.endpoint, cands[0].Endpoint))
	}

	cDir, err := coreDir()
	if err != nil {
		return err
	}
	stageMsg(fmt.Sprintf("[%s] 准备 Clash 核心…", label))
	// A read-only install falls back to %APPDATA% for writable data. Restore
	// the core/geodata shipped next to the exe before probing for them, or the
	// first launch would try (and often fail) to download a 60 MB core.
	syncBundledResources(cDir)
	bin, err := core.EnsureBinary(cDir, opts.corePath)
	if err != nil {
		return fmt.Errorf("Clash 核心不可用（应位于 %s）：%w；请放入 %s 或在设置中下载内核", core.CoreInDir(cDir), err, core.ExeName())
	}
	validateGeoOnStart(stageMsg)
	// Capability gate: never render a protocol the running core cannot parse.
	// Each probe feeds the real binary a minimal config of exactly the shape
	// connect renders and asks `mihomo -t`; anything less than a clean pass
	// means "upgrade the core" — the honest answer up front instead of an
	// unknown-field error after the config is written.
	gates := []string{userProto}
	if opts.through != "" {
		gates = append(gates, opts.innerProto)
	}
	if userProto == protoWWarp {
		gates = append(gates, opts.outerProto)
	}
	for _, p := range gates {
		if !protoSupportedBy(bin, cDir, p) {
			return fmt.Errorf("当前 Core 不支持 %s 协议配置，请升级 Core（Mihomo 官方最新版）", protoLabel(p))
		}
	}
	stageMsg(fmt.Sprintf("[%s] Clash 核心就绪，协议配置校验通过", label))
	restoreHostDNS()
	// A client that died without disconnecting (crash, Task Manager, security
	// software) leaves its core running; that core holds the mixed and API
	// ports, and every endpoint of this connect then fails with "port still in
	// use" no matter how good it is. state.json remembers one PID and is not
	// even written when the crash comes first, so sweep by binary path.
	if n := core.KillStaleCores(bin); n > 0 {
		stageMsg(fmt.Sprintf("[%s] 清理了 %d 个残留内核进程", label, n))
	}
	// A previous core can outlive its client (crash, kill -9 of the GUI): it
	// keeps the mixed/api ports bound and the new core fails to serve. Reap
	// any recorded PID before spawning our own — KillByPID verifies the image
	// path, so a recycled PID never takes out an unrelated process.
	if st, err := loadState(); err == nil && st.CorePID > 0 {
		// A live prior connect also left the system proxy pointing at itself.
		// Restore the pre-connect baseline now, so the snapshot this connect
		// takes captures the user's real proxy state instead of our leftovers.
		if !opts.recovery && st.Connected && !st.TUN && !st.NoProxy && core.SystemProxyEnabledAt(st.MixedPort) && len(st.ProxySnap) > 0 {
			var snap core.ProxySnapshot
			if json.Unmarshal(st.ProxySnap, &snap) == nil {
				_ = core.UnsetSystemProxy(&snap)
			}
		}
		if kerr := core.KillByPID(st.CorePID, bin); kerr == nil {
			fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("killed stale core (pid %d)", st.CorePID)))
		}
	}
	reapOwnTunAdapters(stageMsg)

	reuse := newCoreSession(opts.tunMode)
	committed := false
	defer reuse.closeIfUncommitted(&committed)
	opts.reuseCore = reuse

	var lastErr error
	slowWarpRejects := 0
	for i, ce := range cands {
		if i > 0 {
			stageMsg(fmt.Sprintf("[%s] 端点 %s 隧道不通，换下一个…", label, cands[i-1].Endpoint))
		}
		attemptStart := time.Now()
		stageMsg(fmt.Sprintf("[%s] 连接 %s（第 %d/%d 个）…", label, ce.Endpoint, i+1, len(cands)))
		state, serr := startAndVerify(ctx, opts, ce, run, bin, cDir, label, nil)
		if serr == nil {
			if err := commitConnectedState(ctx, state); err != nil {
				return err
			}
			committed = true
			stageMsg(fmt.Sprintf("[%s] 连接成功（%dms）", label, time.Since(attemptStart).Milliseconds()))
			fmt.Fprintln(os.Stderr, errPal.ok(diagStampLine(state.statusLine())))
			if state.ProxyWarn != "" {
				fmt.Fprintln(os.Stderr, errPal.warn("系统代理设置被拦截: "+state.ProxyWarn))
				fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("请手动把系统/浏览器代理指向 127.0.0.1:%d，或将本程序加入安全软件白名单后重连", opts.mixedPort)))
			}
			if opts.tunMode {
				fmt.Fprintln(os.Stderr, errPal.warn("TUN mode requires running with administrator rights"))
			}
			if !opts.noGuard {
				ensureSessionGuard(state)
			}
			return nil
		}
		lastErr = serr
		// A cancelled attempt stops here: marking the endpoint dead or trying
		// the next one would keep a session the user already abandoned alive,
		// and the retry loop could still end up reporting success.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if localCoreError(serr) {
			return fmt.Errorf("本地内核无法启动：%w", serr)
		}
		// A slow-but-working endpoint is not dead. Keep it in the cache and
		// spend the next attempt on a different one; after the retry budget
		// is used, accept the next working tunnel whatever its speed.
		var slowWarp *slowWarpError
		if errors.As(serr, &slowWarp) {
			slowWarpRejects++
			if slowWarpRejects > warpSpeedRetries {
				opts.acceptSlowWarp = true
				stageMsg(fmt.Sprintf("[%s] 连续 %d 个端点偏慢，后续保留当前连接", label, slowWarpRejects))
			}
			continue
		}
		fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("endpoint %s: %v", ce.Endpoint, serr)))
		markEndpointDead(opts, ce)
		stageMsg(fmt.Sprintf("[%s] 端点 %s 已标记为 failed", label, ce.Endpoint))
	}

	// Every cached candidate failed: the cache is stale as a whole, not just
	// one endpoint. A fresh scan heals it for this connect and every later one.
	if opts.pick == "" && !opts.scanNow {
		stageMsg(fmt.Sprintf("[%s] 缓存端点全部失活，重新扫描端点，约 1-2 分钟…", label))
		opts.scanNow = true
		// A chain pins its outer endpoint once, so when every inner candidate
		// died the outer itself is the suspect. Drop an auto-picked outer so
		// the retry rescans and re-picks it; a -through the user asked for
		// stays pinned, exactly like -pick does for the inner.
		if opts.outerAutoPicked {
			opts.through = ""
			opts.outerAutoPicked = false
			stageMsg(fmt.Sprintf("[%s] 外层端点一并重选…", label))
		}
		reuse.stop()
		opts.reuseCore = nil
		return runConnectCmd(ctx, opts)
	}

	// Reflect reality in state.json: the stale core was reaped at the top, so
	// an untouched connected:true would leave the GUI showing a tunnel that
	// is not there.
	if st, err := loadState(); err == nil && st.Connected {
		st.Connected = false
		_ = saveState(st)
	}
	return fmt.Errorf("connect failed: tunnel verification failed on %d endpoint(s): %w", len(cands), lastErr)
}

// runConnectPsiphon wires the V1 Psiphon exit as a two-axis session: the base
// protocol (WG/AWG/MASQUE) comes up first and its own outbound carries Psiphon's
// server dials, then Psiphon exposes a localhost SOCKS5 that becomes the client's
// final egress. The host's public exit is Psiphon's, not the base protocol's.
//
// Direct Psiphon — a bare socks5 exit with no base protocol (the "wrong plan 2")
// — is deliberately gone: on the networks V1 targets Psiphon cannot dial its own
// servers directly, so a session without an underlay never establishes a tunnel.
func runConnectPsiphon(ctx context.Context, opts options) error {
	if opts.mixedPort == 0 {
		opts.mixedPort = core.DefaultMixedPort
	}
	if opts.apiPort == 0 {
		opts.apiPort = core.DefaultAPIPort
	}
	// V1 supports Psiphon only on a plain WG/AWG/MASQUE underlay, never on a
	// chain — a WARP-in-WARP is two WARP devices and Psiphon's SOCKS has no
	// place in it. Refuse rather than render something undefined.
	if opts.proto == protoWWarp || opts.proto == protoMASQUEMASQUE || opts.through != "" {
		return fmt.Errorf("Psiphon 暂不支持与嵌套协议（GOOL / MASQUE in MASQUE）组合：请用 wg / awg / masque 作为基础协议")
	}
	// outer is a package global a nested scan sets; a long-lived GUI process must
	// not inherit a stale chain, or the config would name an outbound that is not
	// in the two-axis render (Psiphon never chains).
	outer = nil
	cDir, err := coreDir()
	if err != nil {
		return err
	}
	exe, err := resolvePsiphonExe(opts, cDir)
	if err != nil {
		return err
	}
	baseConfig, err := resolvePsiphonClientConfig(cDir)
	if err != nil {
		return err
	}

	label := protoLabel(opts.proto) + "+Psiphon"
	stageMsg(fmt.Sprintf("[%s] 开始连接：先起基础协议，Psiphon 骑在其上…", label))

	if err := ensureAccount(ctx, opts); err != nil {
		return fmt.Errorf("account: %w", err)
	}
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
		if len(cands) == 0 {
			// Nothing usable in the cache/scan: rescan rather than give up.
			if !opts.scanNow {
				stageMsg(fmt.Sprintf("[%s] 无可用基础端点，重新扫描…", label))
				opts.scanNow = true
				return runConnectPsiphon(ctx, opts)
			}
			return fmt.Errorf("no working endpoint found")
		}
	}

	// A read-only install falls back to %APPDATA% for writable data. Restore
	// the core/geodata shipped next to the exe before probing for them, or the
	// first launch would try (and often fail) to download a 60 MB core.
	syncBundledResources(cDir)
	bin, err := core.EnsureBinary(cDir, opts.corePath)
	if err != nil {
		return err
	}
	validateGeoOnStart(stageMsg)
	if !protoSupportedBy(bin, cDir, opts.proto) {
		return fmt.Errorf("当前 Core 不支持 %s 协议配置，请升级 Core（Mihomo 官方最新版）", protoLabel(opts.proto))
	}
	restoreHostDNS()
	// Reap anything a previous session left behind: the core and the Psiphon
	// sidecar both outlive the CLI, and both hold ports the new session needs.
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
		if st.PsiphonPID > 0 {
			if kerr := core.KillByPID(st.PsiphonPID, exe); kerr == nil {
				fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("killed stale psiphon (pid %d)", st.PsiphonPID)))
			}
		}
	}
	reapOwnTunAdapters(stageMsg)

	// A fixed local SOCKS port lets mihomo's config name the Psiphon exit before
	// Psiphon exists — Psiphon needs mihomo (its upstream) and mihomo's rules
	// need Psiphon's port, so a dynamic port would deadlock the two.
	psPort, err := pickFreePort()
	if err != nil {
		return err
	}
	launch := psiphonLaunch{
		ExePath:        exe,
		DataDir:        filepath.Join(cDir, "psiphon-data"),
		BaseConfigPath: baseConfig,
		Upstream:       fmt.Sprintf("socks5://127.0.0.1:%d", underlaySocksPort(opts.mixedPort)),
		SocksPort:      psPort,
		EgressRegion:   opts.psiphonRegion,
	}
	opts.psiphonMode = true
	opts.psiphonSocksPort = psPort

	// One shared Psiphon tunnel budget for the whole run: speed retries,
	// purity retries and WARP endpoint rotation all draw from it, so a
	// purity failure cannot restart the budget by rotating the underlay.
	budget := newGateBudget()
	var lastErr error
	for i, ce := range cands {
		if i > 0 {
			stageMsg(fmt.Sprintf("[%s] 基础端点 %s 不通，换下一个…", label, cands[i-1].Endpoint))
		}
		stageMsg(fmt.Sprintf("[%s] 连接基础端点 %s（第 %d/%d 个）…", label, ce.Endpoint, i+1, len(cands)))
		state, serr := connectPsiphonOn(ctx, opts, ce, run, bin, cDir, label, launch, budget)
		if serr == nil {
			if err := commitConnectedState(ctx, state); err != nil {
				return err
			}
			stageMsg(fmt.Sprintf("[%s] 连接成功（出口 = Psiphon）", label))
			fmt.Fprintln(os.Stderr, errPal.ok(diagStampLine(state.statusLine())))
			if opts.tunMode {
				fmt.Fprintln(os.Stderr, errPal.warn("TUN mode requires running with administrator rights"))
			}
			// A CLI connect returns while both cores keep serving, so the session
			// outlives this process and needs exactly one watcher. The guard is
			// Psiphon-aware: it repairs a Psiphon session by restarting Psiphon,
			// never by rotating the underlay (see psiphon_health.go).
			if !opts.noGuard {
				ensureSessionGuard(state)
			}
			return nil
		}
		// A blocked psiphon.exe is an environment problem, not a bad endpoint.
		// Retrying the remaining WARP endpoints (and rescanning afterwards)
		// only produced eight identical failures and a wall of misleading
		// "underlay 数据面不可用" follow-on errors.
		if errors.Is(serr, errPsiphonPolicyBlocked) {
			return fmt.Errorf("Psiphon 出口不可用（与基础端点无关，重试无用）：%w", serr)
		}
		// Gate exhaustion is terminal for the whole run: every tunnel
		// establishment the budget allowed ended on a rejected exit. Rotating
		// the underlay or rescanning would only re-offer the same region.
		if errors.Is(serr, errGateExhausted) {
			return fmt.Errorf("connect failed: %w", serr)
		}
		lastErr = serr
		fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("基础端点 %s: %v", ce.Endpoint, serr)))
		// Deliberately NOT markEndpointDead: a Psiphon tunnel failure does not
		// prove the underlay endpoint is dead (Psiphon owns its own servers),
		// and evicting a healthy WARP endpoint here would poison the cache.
	}
	// Every candidate failed: the scan snapshot is stale as a whole. Rescan
	// once (as runConnectCmd does) instead of reporting a dead network — a
	// fresh sweep is what finds endpoints the last one missed.
	if opts.pick == "" && !opts.scanNow {
		stageMsg(fmt.Sprintf("[%s] 基础端点全部不通，重新扫描端点…", label))
		opts.scanNow = true
		return runConnectPsiphon(ctx, opts)
	}
	return fmt.Errorf("connect failed: Psiphon 隧道验证失败于 %d 个基础端点: %w", len(cands), lastErr)
}

type openVPNAttemptPair struct {
	ce  cachedEndpoint
	idx int
}

func buildOpenVPNAttemptPairs(cands []cachedEndpoint, relayCount int, pinned bool) []openVPNAttemptPair {
	if len(cands) == 0 || relayCount <= 0 {
		return nil
	}
	pairs := make([]openVPNAttemptPair, 0, len(cands)*relayCount)
	if pinned {
		for _, ce := range cands {
			pairs = append(pairs, openVPNAttemptPair{ce: ce, idx: 0})
		}
		for relay := 1; relay < relayCount; relay++ {
			for _, ce := range cands {
				pairs = append(pairs, openVPNAttemptPair{ce: ce, idx: relay})
			}
		}
		return pairs
	}
	// Spend the first pass on distinct exits. Reuse a working underlay
	// for a few relays before rotating, so each new path need not pay the
	// cold handshake budget. Subsequent passes still cover every pair.
	for pass := range cands {
		for relay := 0; relay < relayCount; relay++ {
			ci := (pass + relay/3) % len(cands)
			pairs = append(pairs, openVPNAttemptPair{ce: cands[ci], idx: relay})
		}
	}
	return pairs
}

// runConnectOpenVPN wires the V2 OpenVPN exit into the same two-axis shape as
// Psiphon: the base protocol (WG/AWG/MASQUE) comes up first and carries the
// exit's dials, then mihomo's native openvpn outbound — pointed at one VPN Gate
// relay — becomes the client's final egress. No external OpenVPN binary and no
// sidecar SOCKS port: dialer-proxy chains the outbounds inside one core.
func runConnectOpenVPN(ctx context.Context, opts options) error {
	if opts.mixedPort == 0 {
		opts.mixedPort = core.DefaultMixedPort
	}
	if opts.apiPort == 0 {
		opts.apiPort = core.DefaultAPIPort
	}
	// The relay rides the base protocol, so a nested base would need a third
	// outbound for no benefit. Refuse it here, exactly like Psiphon does.
	if protoChained(opts.proto) || opts.through != "" {
		return fmt.Errorf("OpenVPN 出口暂不支持与嵌套协议（GOOL / MASQUE in MASQUE）组合：请用 wg / awg / masque 作为基础协议")
	}
	// VPN Gate relays are IPv4-only, and mihomo's openvpn outbound cannot carry
	// an IPv6 tunnel. Forcing v4 here also keys the scan cache correctly and
	// keeps verifyTunnel from demanding an IPv6 round-trip the exit cannot do.
	opts.family = famV4
	opts.ipv6 = false
	outer = nil
	// An interactive connect shops for a usable exit; the health repair builds
	// its own options and deliberately leaves this off.
	opts.openvpnSpeedGate = true

	label := protoLabel(opts.proto) + "+OpenVPN"
	stageMsg(fmt.Sprintf("[%s] 开始连接：先起基础协议，再经 VPN Gate 节点出站…", label))

	if err := ensureAccount(ctx, opts); err != nil {
		return fmt.Errorf("account: %w", err)
	}
	stageMsg(fmt.Sprintf("[%s] 账号就绪，读取/扫描基础端点…", label))
	results, run, err := runCachedScan(ctx, opts)
	if err != nil {
		return fmt.Errorf("scan failed: %w", err)
	}
	var cands []cachedEndpoint
	initialProven := ""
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
			stageMsg(fmt.Sprintf("[%s] 缓存里只有 1 个基础端点，先确认它能转发数据…", label))
			if berr := probeBaseEndpoint(ctx, opts, cands[0], run); berr != nil {
				stageMsg(fmt.Sprintf("[%s] %v，重新扫描…", label, berr))
				markEndpointDead(opts, cands[0])
				cands = nil
			} else {
				initialProven = cands[0].Endpoint
			}
		}
		if len(cands) == 0 {
			if !opts.scanNow {
				stageMsg(fmt.Sprintf("[%s] 无可用基础端点，重新扫描…", label))
				opts.scanNow = true
				return runConnectOpenVPN(ctx, opts)
			}
			return fmt.Errorf("no working endpoint found")
		}
	}
	if previous, err := loadState(); err == nil {
		cands = preferRecentBase(cands, opts, previous, time.Now())
	}
	stageMsg(fmt.Sprintf("[%s] 基础端点 %d 个可用", label, len(cands)))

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
	if !protoSupportedBy(bin, cDir, probeOpenVPNProto) {
		return fmt.Errorf("当前 Core 不支持 OpenVPN 出站配置，请升级 Core（Mihomo 官方最新版）")
	}
	stageMsg(fmt.Sprintf("[%s] Clash 核心就绪，协议配置校验通过", label))

	nodes, err := vpnGateNodesFor(ctx, results, run, opts.scanNow)
	if err != nil {
		return fmt.Errorf("获取 VPN Gate 节点失败: %w", err)
	}
	nodes = withPinnedRelay(nodes, opts.openvpnNodePin)
	var relays []vpnGateNode
	fastLane := false
	r11ProvenBase := ""
	if opts.openvpnNodePin == "" && opts.openvpnRegion != "" && opts.proxyMode != modeDirect {
		if !opts.scanNow && !opts.fastRelayTried && opts.pick == "" {
			if fastList := fastRelaysForConnect(nodes, opts.openvpnRegion); len(fastList) > 0 {
				relays = fastList
				fastLane = true
				stageMsg(fmt.Sprintf("快速连接：先试近期验证成功的同地区节点 %d 个（首节点 %s，仍执行完整数据面与出口质量门禁）", len(relays), relays[0].id()))
			}
		}
		if !fastLane {
			stageMsg("R11 优选：当前设备 TCP 实测 + FFraud / IPure 预筛…")
			relays, r11ProvenBase, err = r11GateAutoCandidatesWithBase(ctx, nodes, opts.openvpnRegion, cands, run)
		}
		if !fastLane && len(relays) < openvpnMaxAttempts && ctx.Err() == nil && opts.requestVPNGateRefresh != nil {
			opts.requestVPNGateRefresh()
		}
		if err != nil {
			return err
		}
	} else {
		relays = vpnGateCandidates(ctx, nodes, opts.openvpnRegion, opts.openvpnNodePin, vpnGateConnectNodes)
		relays = preferLastGoodVPNGate(relays, opts.openvpnNodePin, opts.openvpnRegion)
		if opts.openvpnNodePin != "" && len(relays) > 0 && relays[0].id() == opts.openvpnNodePin {
			if relays[0].transport() == "udp" {
				stageMsg(fmt.Sprintf("[%s] 注意：固定节点 %s 仅提供 UDP OpenVPN，经底层隧道转发成功率较低，若失败将自动回退", label, relays[0].id()))
			}
			if len(relays) > 1 {
				relays = append([]vpnGateNode{relays[0]}, demoteUDPRelays(relays[1:])...)
			}
		} else {
			relays = demoteUDPRelays(relays)
		}
	}
	if len(relays) == 0 {
		if opts.openvpnRegion != "" {
			return fmt.Errorf("VPN Gate 当前没有 %s 地区的可用节点，请换一个出口地区", opts.openvpnRegion)
		}
		return fmt.Errorf("VPN Gate 节点列表为空，请稍后重试")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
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
				fmt.Fprintln(os.Stderr, errPal.warn(diagStampLine(fmt.Sprintf("killed stale core (pid %d)", st.CorePID))))
			}
		}
	}
	reapOwnTunAdapters(stageMsg)

	// Reuse one live mihomo process across retries via hot-reload (non-TUN only).
	reuse := newCoreSession(opts.tunMode)
	committed := false
	defer reuse.closeIfUncommitted(&committed)
	opts.reuseCore = reuse

	measured := 0
	for _, n := range relays {
		if n.MeasuredBps > 0 {
			measured++
		}
	}
	if measured > 0 {
		stageMsg(fmt.Sprintf("[%s] 中继速度记忆：%d 个有实测记录，排序已按实测速度与历史可靠性优先", label, measured))
	}
	stageMsg(fmt.Sprintf("[%s] 出口候选：%d 个基础端点 × %d 个 VPN Gate 节点（最多尝试 %d 组）",
		label, len(cands), len(relays), min(openvpnMaxAttempts, len(cands)*len(relays))))

	pinned := opts.openvpnNodePin != "" && len(relays) > 0 && relays[0].id() == opts.openvpnNodePin
	if opts.openvpnNodePin != "" && !pinned {
		stageMsg(fmt.Sprintf("[%s] 固定节点 %s 不在当前 VPN Gate 列表中，本次按排序自动选点", label, opts.openvpnNodePin))
	}
	pairs := buildOpenVPNAttemptPairs(cands, len(relays), pinned)
	maxAttempts := openvpnMaxAttempts
	if fastLane {
		maxAttempts = min(len(relays), 2)
	}
	if pinned {
		maxAttempts += 2
	}
	total := min(maxAttempts, len(pairs))

	var lastErr error
	tried := 0
	slowRejects := 0
	gateRejects := 0
	consecutiveTimeouts := 0
	deadCE := map[string]bool{}
	deadRelay := map[string]bool{}
	baseChecked := map[string]bool{}
	pathProven := map[string]bool{}
	triedPairs := map[string]bool{}
	if initialProven != "" {
		pathProven[initialProven] = true
		baseChecked[initialProven] = true
	}
	if r11ProvenBase != "" {
		pathProven[r11ProvenBase] = true
		baseChecked[r11ProvenBase] = true
	}
	pinGaveUp := false
	pairIdx := 0
	lastBase := ""
	baseFails := map[string]int{}
	for tried < maxAttempts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if lastBase != "" && baseFails[lastBase] >= openvpnBaseRotateAfter && !pinned && !fastLane {
			if alt, ok := rotateOpenVPNBase(ctx, cands, lastBase, deadCE, pathProven, opts, run, func(s string) {
				stageMsg(fmt.Sprintf("[%s] %s", label, s))
			}); ok {
				baseChecked[alt] = true
			}
			baseFails[lastBase] = 0
			lastBase = ""
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		var (
			ce cachedEndpoint
			i  int
			ok bool
		)
		if pinned {
			for pairIdx < len(pairs) {
				pr := pairs[pairIdx]
				pairIdx++
				if deadCE[pr.ce.Endpoint] || deadRelay[relays[pr.idx].id()] {
					continue
				}
				key := pr.ce.Endpoint + "|" + relays[pr.idx].id()
				if triedPairs[key] {
					continue
				}
				ce, i, ok = pr.ce, pr.idx, true
				break
			}
		} else {
			ce, i, ok = nextRecoveryPair(cands, relays, pathProven, deadCE, deadRelay, triedPairs)
		}
		if !ok {
			break
		}
		node := relays[i]
		triedPairs[ce.Endpoint+"|"+node.id()] = true
		tried++
		opts.openvpnNode = &node
		attemptOpts := opts
		if fastLane || pathProven[ce.Endpoint] {
			attemptOpts.openvpnWarmupWindow = openvpnWarmupFastWindow
		} else {
			attemptOpts.openvpnWarmupWindow = openvpnWarmupWindow
		}
		attemptStart := time.Now()
		lastBase = ce.Endpoint
		stageMsg(fmt.Sprintf("[%s] 基础端点 %s + 出口节点 %s（%s，窗口 %s，组合 %d/%d）…",
			label, ce.Endpoint, node.id(), node.CountryShort, attemptOpts.openvpnWarmupWindow, tried, total))
		state, serr := startAndVerify(ctx, attemptOpts, ce, run, bin, cDir, label, nil)
		if serr != nil {
			attemptMS := time.Since(attemptStart).Milliseconds()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Relay-specific rejections prove the base forwarded the OpenVPN
			// handshake; only transport failures count toward rotating the base.
			var baseAuthErr *authRejectError
			var baseSlowErr *slowRelayError
			var baseGateErr *gateRejectError
			if errors.As(serr, &baseAuthErr) || errors.As(serr, &baseSlowErr) || errors.As(serr, &baseGateErr) {
				baseFails[ce.Endpoint] = 0
			} else {
				baseFails[ce.Endpoint]++
			}
			var timeout *openVPNWarmupTimeoutError
			if errors.As(serr, &timeout) {
				consecutiveTimeouts++
				if consecutiveTimeouts == 2 && opts.requestVPNGateRefresh != nil {
					opts.requestVPNGateRefresh()
				}
			} else {
				consecutiveTimeouts = 0
			}
			if localCoreError(serr) {
				return fmt.Errorf("本地内核无法启动：%v（请关闭占用同一端口的其它代理客户端后重试）", serr)
			}
			var auth *authRejectError
			if errors.As(serr, &auth) {
				pathProven[ce.Endpoint] = true
				baseChecked[ce.Endpoint] = true
				deadRelay[node.id()] = true
				lastErr = serr
				markVPNGateFailed(node.id())
				if pinned && node.id() == opts.openvpnNodePin && !pinGaveUp {
					pinGaveUp = true
					stageMsg(fmt.Sprintf("[%s] 固定节点 %s 被中继拒绝（AUTH_FAILED，%dms），本次改用其他节点；你的固定选择仍保留",
						label, node.id(), attemptMS))
				} else {
					stageMsg(fmt.Sprintf("[%s] 中继 %s 拒绝认证（AUTH_FAILED，%dms），换下一个中继…", label, node.id(), attemptMS))
				}
				continue
			}
			var slow *slowRelayError
			if errors.As(serr, &slow) {
				pathProven[ce.Endpoint] = true
				baseChecked[ce.Endpoint] = true
				lastErr = serr
				slowRejects++
				stageMsg(fmt.Sprintf("[%s] 出口速度过慢（≈%d KB/s，%dms），换下一个中继…", label, slow.bps/1024, attemptMS))
				if slowRejects >= openvpnSpeedRetries {
					opts.openvpnAcceptSlow = true
					stageMsg(fmt.Sprintf("[%s] 已连续 %d 个中继偏慢，后续优先保持连接、不再因速度换节点", label, slowRejects))
				}
				continue
			}
			var gate *gateRejectError
			if errors.As(serr, &gate) {
				pathProven[ce.Endpoint] = true
				baseChecked[ce.Endpoint] = true
				lastErr = serr
				gateRejects++
				if !pinned {
					deadRelay[node.id()] = true
				}
				markVPNGateFailed(node.id())
				gateBlocklist.Block(gate.ip, gate.verdict)
				rememberVPNGateExit(node.id(),gate.ip)
				stageMsg(fmt.Sprintf("[%s] 出口 %s 未通过质量门禁（%s，%dms），换下一个中继…", label, node.id(), gate.verdict.Detail, attemptMS))
				continue
			}
			if !fastLane && !baseChecked[ce.Endpoint] {
				baseChecked[ce.Endpoint] = true
				stageMsg(fmt.Sprintf("[%s] 自检基础端点 %s（确认它能转发数据）…", label, ce.Endpoint))
				if berr := probeBaseEndpoint(ctx, opts, ce, run); berr != nil {
					stageMsg(fmt.Sprintf("[%s] %v，换下一个基础端点…", label, berr))
					deadCE[ce.Endpoint] = true
					markEndpointDead(opts, ce)
					lastErr = berr
					continue
				}
				pathProven[ce.Endpoint] = true
				stageMsg(fmt.Sprintf("[%s] 基础端点正常，问题在中继 %s，换下一个中继…", label, node.id()))
			}
			lastErr = serr
			fmt.Fprintln(os.Stderr, errPal.warn(diagStampLine(fmt.Sprintf("组合 %s + %s (%dms): %v", ce.Endpoint, node.id(), attemptMS, serr))))
			if strings.Contains(serr.Error(), "base endpoint") {
				deadCE[ce.Endpoint] = true
				continue
			}
			if !localCoreError(serr) {
				markVPNGateFailed(node.id())
			}
			if !pinned {
				deadRelay[node.id()] = true
			}
			if pinned && node.id() == opts.openvpnNodePin && !pinGaveUp && tried >= len(cands) {
				pinGaveUp = true
				stageMsg(fmt.Sprintf("[%s] 固定节点 %s 在 %d 个基础端点上都没握手成功，改试其他节点…",
					label, node.id(), len(cands)))
			}
			continue
		}
		attemptMS := time.Since(attemptStart).Milliseconds()
		if err := commitConnectedState(ctx, state); err != nil { return err }
		clearVPNGateFailure(node.id())
		recordVPNGateSuccess(node.id(), attemptMS)
		rememberLastGoodVPNGate(node)
		rememberVPNGateExit(node.id(),state.ExitIP)
		if opts.openvpnNodePin != "" && node.id() == opts.openvpnNodePin { savePinnedRelay(node) }
		committed = true
		stageMsg(fmt.Sprintf("[%s] 连接成功（出口 = VPN Gate %s，%dms）", label, node.CountryShort, attemptMS))
		if opts.openvpnNodePin != "" && node.id() != opts.openvpnNodePin {
			stageMsg(fmt.Sprintf("[%s] 注意：固定节点 %s 本次未能连接，实际出口 = %s（你的固定选择仍保留）",
				label, opts.openvpnNodePin, node.id()))
		}
		if opts.openvpnRegion != "" && !strings.EqualFold(node.CountryShort, opts.openvpnRegion) {
			stageMsg(fmt.Sprintf("[%s] 注意：所选地区 %s 的节点都没连上，本次已改用 %s",
				label, opts.openvpnRegion, node.CountryShort))
		}
		fmt.Fprintln(os.Stderr, errPal.ok(diagStampLine(state.statusLine())))
		if opts.tunMode {
			fmt.Fprintln(os.Stderr, errPal.warn("TUN mode requires running with administrator rights"))
		}
		if !opts.noGuard {
			ensureSessionGuard(state)
		}
		return nil
	}
	if fastLane {
		if err := ctx.Err(); err != nil {
			return err
		}
		reuse.stop()
		opts.reuseCore = nil
		stageMsg("快速连接未通过完整验证，回到正常同地区候选优选（不缩减原有重试预算）…")
		opts.fastRelayTried = true
		return runConnectOpenVPN(ctx, opts)
	}
	if gateRejects > 0 && gateRejects == tried {
		return errors.New(gateAllFailedMessage)
	}
	if opts.pick == "" && !opts.scanNow {
		reuse.stop()
		opts.reuseCore = nil
		stageMsg(fmt.Sprintf("[%s] 全部组合失败，重新扫描基础端点并刷新 VPN Gate 节点…", label))
		opts.scanNow = true
		return runConnectOpenVPN(ctx, opts)
	}
	return fmt.Errorf("connect failed: OpenVPN 出口在 %d 个组合上均未通过验证: %w", tried, lastErr)
}

func proxyDelayMS(ctx context.Context, apiPort int, proxyName, testURL string, timeout time.Duration) (int, error) {
	if apiPort <= 0 {
		return 0, fmt.Errorf("核心 API 端口未知")
	}
	if timeout <= 0 {
		timeout = openvpnWarmupReqTimeout
	}
	q := url.Values{}
	q.Set("url", testURL)
	q.Set("timeout", strconv.FormatInt(timeout.Milliseconds(), 10))
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/proxies/%s/delay?%s", apiPort, url.PathEscape(proxyName), q.Encode())
	reqCtx, cancel := context.WithTimeout(ctx, timeout+3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var res struct {
		Delay   int    `json:"delay"`
		Message string `json:"message"`
	}
	if resp.StatusCode != http.StatusOK {
		_ = json.Unmarshal(body, &res)
		if msg := strings.TrimSpace(res.Message); msg != "" {
			return 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		}
		if msg := strings.TrimSpace(string(body)); msg != "" {
			return 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		}
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return 0, fmt.Errorf("核心返回无法解析: %s", strings.TrimSpace(string(body)))
	}
	if res.Delay <= 0 {
		if msg := strings.TrimSpace(res.Message); msg != "" {
			return 0, fmt.Errorf("%s", msg)
		}
		return 0, fmt.Errorf("delay=%d", res.Delay)
	}
	return res.Delay, nil
}

// warmupOpenVPN drives mihomo's chained OpenVPN outbound directly via the REST
// delay API until it completes its handshake, avoiding mixed-port's 5s inbound timeout.
func warmupOpenVPN(ctx context.Context, apiPort int, window time.Duration, label string) error {
	if window <= 0 {
		window = openvpnWarmupWindow
	}
	const target = "http://www.gstatic.com/generate_204"
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, window)
	defer cancel()
	deadline := time.Now().Add(window)
	started := time.Now()
	attempts := 0
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			break
		}
		attempts++
		rem := time.Until(deadline)
		if rem > 30*time.Second {
			rem = 30 * time.Second
		}
		if rem <= 0 || (attempts > 1 && rem < openvpnWarmupMinAttempt) {
			break
		}
		delayMS, err := proxyDelayMS(ctx, apiPort, mihomoOpenVPNName, target, rem)
		if err == nil && delayMS > 0 {
			stageMsg(fmt.Sprintf("[%s] OpenVPN 中继握手完成（第 %d 次探测，%dms，延迟 %dms）", label, attempts, time.Since(started).Milliseconds(), delayMS))
			return nil
		}
		lastErr = err
		stageMsg(fmt.Sprintf("[%s] OpenVPN 中继握手中…（%dms）", label, time.Since(started).Milliseconds()))
		if time.Until(deadline) < openvpnWarmupMinAttempt {
			break
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	if err := parent.Err(); err != nil {
		return err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有请求完成")
	}
	return &openVPNWarmupTimeoutError{fmt.Errorf("OpenVPN 中继握手超时（%s 内未建链）: %w", window, lastErr)}
}

type openVPNWarmupTimeoutError struct{ error }

func (e *openVPNWarmupTimeoutError) Unwrap() error { return e.error }

// watchOpenVPNLogs follows mihomo's log stream and reports a terminal relay
// failure. The warm-up's HTTP requests only see an opaque 502 when the
// outbound refuses the credentials, so the reason has to come from the core's
// own log. The stream disappearing (old core, no API) is harmless: warm-up
// then falls back to its time window.
func watchOpenVPNLogs(ctx context.Context, apiPort int) (<-chan string, func()) {
	fatal := make(chan string, 1)
	done := make(chan struct{})
	streamCtx, cancel := context.WithCancel(ctx)
	go func() {
		defer close(done)
		url := "http://127.0.0.1:" + strconv.Itoa(apiPort) + "/logs?level=info"
		req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, url, nil)
		if err != nil {
			return
		}
		client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return
		}
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 4096), 1<<20)
		for sc.Scan() {
			if reason := vpnAuthFailure(sc.Text()); reason != "" {
				select {
				case fatal <- reason:
				default:
				}
				return
			}
		}
	}()
	return fatal, func() { cancel(); <-done }
}

// vpnAuthFailure recognises a definitive OpenVPN credential rejection. This
// must stay narrow: a handshake timeout may still succeed on a retry, an
// AUTH_FAILED never does.
func vpnAuthFailure(line string) string {
	low := strings.ToLower(line)
	if strings.Contains(low, "auth_failed") || strings.Contains(low, "openvpn authentication failed") {
		return "AUTH_FAILED"
	}
	return ""
}

// connectPsiphonOn runs one two-axis attempt: render the base-protocol + Psiphon
// config, start mihomo, let startAndVerify's hook bring Psiphon up behind it and
// wait for a real tunnel, then verify traffic through the mixed port (which now
// exits via Psiphon). The base protocol is never verified on its own — the only
// thing that matters is that the final exit passes real traffic.
func connectPsiphonOn(ctx context.Context, opts options, ce cachedEndpoint, run protoRun, bin, cDir, label string, l psiphonLaunch, budget *gateBudget) (clientState, error) {
	l.EgressRegion = guardPsiphonRegion(label, l.EgressRegion)
	ps := &Psiphon{}
	// The system proxy stays uncommitted until the purity gate passes:
	// startAndVerify proves the data plane, the gate loop below proves the
	// exit, and only then does finalizeGatedSession point the host at it.
	// In TUN mode the exit group likewise starts quarantined on REJECT.
	opts.deferProxy = true
	state, err := startAndVerify(ctx, opts, ce, run, bin, cDir, label, func() error {
		// Fail fast. The scan verifies an endpoint inside its own netstack, which
		// says nothing about whether mihomo's outbound can actually forward
		// through it — and a dead underlay must cost seconds, not the whole
		// Psiphon tunnel wait. Probe the underlay inbound once before Psiphon.
		under := underlaySocksPort(opts.mixedPort)
		if err := probeUnderlaySocks(ctx, under, underlayProbeTimeout); err != nil {
			return fmt.Errorf("underlay 数据面不可用 (socks 127.0.0.1:%d): %w", under, err)
		}
		stageMsg(fmt.Sprintf("[%s] underlay 数据面可用，启动 Psiphon（上游 %s）…", label, l.Upstream))
		if err := ps.Start(ctx, l); err != nil {
			return fmt.Errorf("psiphon start: %w", err)
		}
		if err := ps.WaitForSocks(ctx, psiphonSocksWait); err != nil {
			return fmt.Errorf("psiphon socks not ready: %w", err)
		}
		stageMsg(fmt.Sprintf("[%s] Psiphon SOCKS 127.0.0.1:%d 就绪，等待隧道…", label, ps.Port()))
		if err := ps.WaitForTunnel(ctx, psiphonTunnelWait); err != nil {
			return err
		}
		stageMsg(fmt.Sprintf("[%s] Psiphon 隧道已建立", label))
		return nil
	})
	if err != nil {
		_ = ps.Stop()
		return clientState{}, err
	}
	opts.gate = state.Gate
	// Gate loop: speed probe, purity gate, restart-on-reject — all inside
	// one shared budget, so a dirty exit costs a restart, never an infinite
	// walk. The restart closure brings the sidecar back up on the same base
	// endpoint and re-reads the exit; the loop re-verifies everything.
	// Nothing is committed to the host until the loop returns a pass.
	deps := gateLoopDeps{
		MinBps:           psiphonMinBps,
		MaxAttempts:      gateMaxAttempts,
		MaxSpeedRestarts: psiphonSpeedRetries,
		Block:            gateBlocklist,
		Budget:           budget,
		Logf:             func(s string) { stageMsg(fmt.Sprintf("[%s] %s", label, s)) },
		ProbeSpeed: func(pctx context.Context) (int64, error) {
			vctx, vo := privateVerifyContext(pctx,opts)
			return probeThroughputContext(vctx, vo.mixedPort, psiphonSpeedProbeBytes, psiphonSpeedProbeTimeout)
		},
		Restart: func(pctx context.Context) (string, error) {
			// The first verified exit may change during the restart. Do not
			// publish purity evidence from the first sidecar after restarting it.
			state.ExitIP = ""
			state.ExitPurity = nil
			state.Country = ""
			state.Colo = ""
			state.NodeCity = ""
			state.MeasuredBps = 0
			if err := ps.Stop(); err != nil {
				return "", fmt.Errorf("Psiphon 停止失败: %w", err)
			}
			if err := ps.Start(pctx, l); err != nil {
				return "", fmt.Errorf("Psiphon 重启失败: %w", err)
			}
			if err := ps.WaitForSocks(pctx, psiphonSocksWait); err != nil {
				return "", err
			}
			if err := ps.WaitForTunnel(pctx, psiphonTunnelWait); err != nil {
				return "", err
			}
			exitProbeClient(opts.mixedPort).CloseIdleConnections()
			vctx, vo := privateVerifyContext(pctx,opts)
			probe, err := fetchFastExitProbe(vctx,vo.mixedPort)
			if err != nil {
				return "", fmt.Errorf("Psiphon 重连后数据面未通过: %w", err)
			}
			state.ExitIP = probe.ExitIP
			state.Country = probe.Country
			state.Colo = probe.Colo
			state.NodeCity = probe.NodeCity
			return probe.ExitIP, nil
		},
		Measure: func(pctx context.Context, exitIP string) exitQuality {
			vctx,vo:=privateVerifyContext(pctx,opts)
			return r11MeasureExitQuality(vctx,vo,exitIP)
		},
	}
	q, gerr := runPsiphonGateLoop(ctx, state.ExitIP, deps)
	if gerr != nil {
		_ = ps.Stop()
		rollbackRepair(state, stageMsg)
		return clientState{}, gerr
	}
	state.MeasuredBps = q.SpeedBps
	state.ExitIP = q.IP
	state.ExitPurity = q.IPPure
	stageMsg(fmt.Sprintf("[%s] %s", label, state.r11PurityLabel()))

	// The gate passed: commit the session. In TUN mode this flips the exit
	// group off REJECT; otherwise it sets the system proxy.
	if ferr := finalizeGatedSession(ctx,opts, &state); ferr != nil {
		_ = ps.Stop()
		rollbackRepair(state, stageMsg)
		return clientState{}, ferr
	}

	// startAndVerify already proved a real request completed through the mixed
	// port (which exits via Psiphon) — record that as the terminal lifecycle
	// state, distinct from "SOCKS up" and "tunnel established".
	ps.MarkRealTrafficReady()
	// Refresh the egress-region list from the server entries Psiphon just
	// downloaded, once per connect. If the datastore is still locked by the
	// live process this silently no-ops; Stop() retries after exit.
	refreshPsiphonRegionsFromDataStore(l.DataDir)
	// Proto stays the base protocol (A1): the exit switch lives in PsiphonMode,
	// so a "WG" session with Psiphon on is Proto=wg + PsiphonMode=true, never a
	// fabricated "Psiphon" protocol that health/repair would mis-route.
	state.PsiphonMode = true
	state.PsiphonPID = ps.PID()
	state.PsiphonSocksPort = ps.Port()
	state.PsiphonRegion = l.EgressRegion
	return state, nil
}

// underlayProbeHost is a tiny, reliable HTTP endpoint: gstatic's generate_204
// answers 204 with an empty body, so the status line alone is a full round-trip.
const underlayProbeHost = "www.gstatic.com:80"

// probeUnderlaySocks proves the underlay actually carries data end to end: it
// opens a SOCKS5 connection through the base protocol's dedicated localhost SOCKS
// and requires a real HTTP response. A bare SOCKS CONNECT is NOT enough — for a
// WireGuard-family outbound mihomo dials on the gVisor stack and can answer the
// CONNECT before any packet has crossed the tunnel, so "connect succeeded" is a
// false positive on exactly the dead underlay this check exists to catch.
func probeUnderlaySocks(ctx context.Context, port int, timeout time.Duration) error {
	if port <= 0 {
		return fmt.Errorf("underlay socks 端口未知")
	}
	conn, err := socks5Dial(ctx, port, underlayProbeHost, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	stopRead := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopRead()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := fmt.Fprintf(conn, "GET /generate_204 HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", underlayProbeHost); err != nil {
		return fmt.Errorf("underlay 写入失败: %w", err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return fmt.Errorf("underlay 无响应（基础协议 outbound 未承载流量）: %w", err)
	}
	if fields := strings.Fields(line); len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") || fields[1] != "204" {
		return fmt.Errorf("underlay 响应异常: %q", strings.TrimSpace(line))
	}
	return nil
}

// socks5Dial opens a no-auth SOCKS5 connection through the localhost SOCKS at
// socksPort to addr ("host:port"), sending the host as a domain name so the exit
// resolves it (SOCKS5h) — the probe then never depends on the host's resolver.
func socks5Dial(ctx context.Context, socksPort int, addr string, timeout time.Duration) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("probe addr %q: %w", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("probe addr %q: %w", addr, err)
	}
	if host == "" || len(host) > 255 {
		return nil, fmt.Errorf("probe host %q invalid", host)
	}
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(socksPort)))
	if err != nil {
		return nil, fmt.Errorf("连接 underlay SOCKS 失败: %w", err)
	}
	stopDial := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopDial()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	// Greeting: VER=5, NMETHODS=1, METHODS=[0x00] (no auth).
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		conn.Close()
		return nil, err
	}
	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		conn.Close()
		return nil, fmt.Errorf("underlay SOCKS 无响应: %w", err)
	}
	if greeting[0] != 0x05 || greeting[1] != 0x00 {
		conn.Close()
		return nil, fmt.Errorf("underlay SOCKS 未接受无认证 (% x)", greeting[:])
	}
	// CONNECT host:port with ATYP=0x03 (domain name).
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(host))}
	req = append(req, host...)
	req = append(req, byte(port>>8), byte(port))
	if _, err := conn.Write(req); err != nil {
		conn.Close()
		return nil, err
	}
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		conn.Close()
		return nil, fmt.Errorf("underlay CONNECT 无响应: %w", err)
	}
	if head[1] != 0x00 {
		conn.Close()
		return nil, fmt.Errorf("underlay 拒绝 CONNECT (SOCKS code %d)", head[1])
	}
	// Drain the bound address that follows the reply head.
	var skip int
	switch head[3] {
	case 0x01:
		skip = 4 + 2
	case 0x04:
		skip = 16 + 2
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			conn.Close()
			return nil, err
		}
		skip = int(l[0]) + 2
	default:
		conn.Close()
		return nil, fmt.Errorf("underlay 响应地址类型未知 (%d)", head[3])
	}
	if _, err := io.ReadFull(conn, make([]byte, skip)); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// startAndVerify renders the config for one endpoint, starts the core, and
// proves the tunnel passes traffic through the local mixed port — all BEFORE
// the system proxy is touched, so the host is never pointed at a tunnel that
// does not pass traffic. Only after the data plane is verified is the proxy
// set (and a blocked proxy edit degrades to a warning, never a teardown of a
// working tunnel). On verification failure the core is stopped and nothing
// host-side was mutated, so the candidate loop retries on a clean machine.
// The optional afterReady hook runs once the core is listening but before the
// data plane is verified: the Psiphon exit uses it to bring its sidecar up (and
// wait for a real tunnel) so the verification below already exercises the final
// egress. Every non-Psiphon caller passes nil and the flow is unchanged.
func startAndVerify(ctx context.Context, opts options, ce cachedEndpoint, run protoRun, bin, cDir, label string, afterReady func() error) (clientState, error) {
	if err := ctx.Err(); err != nil {
		return clientState{}, err
	}
	started := time.Now()
	if opts.openvpnMode || opts.psiphonMode || opts.protonMode || opts.customExitMode {
		if opts.proxyMode == modeDirect { return clientState{}, fmt.Errorf("链式出口不能在 DIRECT 模式下通过验证") }
		gate, err := newRecoveryGate(opts)
		if err != nil { return clientState{}, fmt.Errorf("core: config: %w", err) }
		opts.gate = gate
	}
	verifyCtx, verifyOpts := privateVerifyContext(ctx, opts)
	// Last gate before anything is rendered. The build ships no device identity,
	// so a repair in a process that never connected (app restarted with
	// auto-repair) must not write an empty private key into a config that then
	// looks valid and passes nothing.
	if err := validateAccountFor(opts); err != nil {
		return clientState{}, err
	}
	// Capability-gate the performance tunings before rendering: enable the
	// additive globals only if this core parses them, and fall back to the
	// shipped gvisor/bbr when a chosen ip-stack/cc override is unsupported.
	resolveTuning(&opts, bin, cDir)
	configYAML, err := renderClientConfig(opts, ce, run)
	if err != nil {
		return clientState{}, err
	}
	logVerify := func(msg string) { stageMsg(fmt.Sprintf("[%s] %s", label, msg)) }
	var localCore *coreSession
	session := opts.reuseCore
	if session == nil {
		localCore = &coreSession{}
		session = localCore
	}
	corePID, reusedCore, err := session.apply(ctx, opts, configYAML, bin, cDir, label, logVerify)
	if err != nil {
		return clientState{}, err
	}
	stopCore := func() { session.stop() }
	failCore := func(ferr error) {
		if localCore != nil || opts.tunMode || ctx.Err() != nil || localCoreError(ferr) {
			stopCore()
		}
	}
	if reusedCore {
		stageMsg(fmt.Sprintf("[%s] 已复用运行核心 (PID=%d)，开始数据面验证…", label, corePID))
	} else {
		stageMsg(fmt.Sprintf("[%s] 隧道就绪，开始数据面验证…", label))
	}
	// Verification must land on the new core/config, never an idle connection to
	// the old candidate that used the same mixed port.
	exitProbeClient(opts.mixedPort).CloseIdleConnections()
	if afterReady != nil {
		if err := afterReady(); err != nil {
			stopCore()
			return clientState{}, err
		}
	}
	if opts.openvpnMode {
		window := opts.openvpnWarmupWindow
		if window <= 0 {
			window = openvpnWarmupWindow
		}
		stageMsg(fmt.Sprintf("[%s] 预热 OpenVPN 中继（握手窗口 %s）…", label, window))
		warmCtx, cancelWarm := context.WithCancel(ctx)
		defer cancelWarm()
		fatalCh, stopWatch := watchOpenVPNLogs(warmCtx, opts.apiPort)
		warmDone := make(chan error, 1)
		go func() { warmDone <- warmupOpenVPN(warmCtx, opts.apiPort, window, label) }()
		select {
		case werr := <-warmDone:
			stopWatch()
			if werr != nil {
				failCore(werr)
				return clientState{}, werr
			}
		case reason := <-fatalCh:
			cancelWarm()
			stopWatch()
			<-warmDone
			failCore(nil)
			return clientState{}, &authRejectError{reason: reason}
		}
	}

	verifiedAt := time.Now()
	var (
		probe   clientState
		quality exitQuality
		perr    error
	)
	parallelVPN := opts.openvpnMode && opts.openvpnNode != nil && opts.ipFamily() == famV4
	if parallelVPN {
		var slowFloor int64
		if opts.openvpnSpeedGate && opts.openvpnNodePin == "" && !opts.openvpnAcceptSlow {
			slowFloor = openvpnMinBps
		}
		pinned := !opts.recovery && opts.openvpnNodePin != "" && opts.openvpnNode != nil && opts.openvpnNode.id() == opts.openvpnNodePin
		probe, quality, perr = openVPNChecksFor(verifyOpts).run(verifyCtx, pinned, slowFloor, logVerify)
	} else {
		probe, perr = verifyTunnelContext(verifyCtx, verifyOpts, logVerify)
	}
	if perr != nil || ctx.Err() != nil {
		failCore(perr)
		if ctx.Err() != nil {
			return clientState{}, ctx.Err()
		}
		var slow *slowRelayError
		if errors.As(perr, &slow) && opts.openvpnNode != nil {
			rememberVPNGateSpeed(opts.openvpnNode.id(), slow.bps)
			stageMsg(fmt.Sprintf("[%s] 出口实测速度 ≈ %d KB/s", label, slow.bps/1024))
			return clientState{}, perr
		}
		return clientState{}, fmt.Errorf("数据面验证失败: %w", perr)
	}

	if opts.openvpnMode && opts.openvpnNode != nil && probe.MeasuredBps > 0 {
		bps := probe.MeasuredBps
		rememberVPNGateSpeed(opts.openvpnNode.id(), bps)
		stageMsg(fmt.Sprintf("[%s] 出口实测速度 ≈ %d KB/s", label, bps/1024))
		if opts.openvpnSpeedGate && opts.openvpnNodePin == "" && bps < openvpnMinBps {
			if !opts.openvpnAcceptSlow {
				failCore(nil)
				return clientState{}, &slowRelayError{bps: bps}
			}
			stageMsg(fmt.Sprintf("[%s] 出口偏慢（低于 %d KB/s），但已无更快的候选，保留当前连接", label, openvpnMinBps/1024))
		}
	}

	if opts.speedGate && !opts.openvpnMode && !opts.psiphonMode && !opts.protonMode && !opts.customExitMode &&
		opts.pick == "" && !opts.acceptSlowWarp &&
		probe.MeasuredBps > 0 && probe.MeasuredBps < warpMinBps {
		bps := probe.MeasuredBps
		confirm, confirmErr := probeThroughputContext(ctx, opts.mixedPort, warpConfirmBytes, warpConfirmTimeout)
		if err := ctx.Err(); err != nil {
			stopCore()
			return clientState{}, err
		}
		if confirmErr == nil && confirm >= warpMinBps {
			bps = confirm
			probe.MeasuredBps = confirm
			stageMsg(fmt.Sprintf("[%s] 复测下行 ≈ %d KB/s，端点正常", label, confirm/1024))
		} else {
			if confirm > 0 {
				bps = confirm
			}
			stageMsg(fmt.Sprintf("[%s] 下行实测 ≈ %d KB/s，低于 %d KB/s，换端点…", label, bps/1024, warpMinBps/1024))
			failCore(nil)
			return clientState{}, &slowWarpError{bps: bps}
		}
	}
	if probe.MeasuredBps > 0 {
		stageMsg(fmt.Sprintf("[%s] 下行实测 ≈ %d KB/s", label, probe.MeasuredBps/1024))
	}

	protoName := run.name
	if chainUserProto != "" {
		protoName = chainUserProto
	} else if opts.through != "" {
		protoName = protoWWarp
	}
	country, colo, city := ce.Country, ce.Colo, ce.NodeCity
	if opts.psiphonMode || opts.openvpnMode || opts.protonMode || opts.customExitMode {
		country, colo, city = "", "", ""
	}
	state := clientState{
		Proto:         protoName,
		Endpoint:      ce.Endpoint,
		Country:       country,
		Colo:          colo,
		NodeCity:      city,
		LatencyMS:     ce.EpPingMS,
		TunLatMS:      ce.TunPingMS,
		Connected:     true,
		Gate: opts.gate,
		MixedPort:     opts.mixedPort,
		APIPort:       opts.apiPort,
		CorePID:       corePID,
		TUN:           opts.tunMode,
		AllowLan:      opts.allowLan,
		Family:        opts.ipFamily(),
		NoProxy:       opts.noProxy,
		StartedAt:     time.Now().Format(time.RFC3339Nano),
		GuardDisabled: opts.noGuard && !opts.recovery,
		RepairConfig: &sessionRepairConfig{
			LanAuth: opts.lanAuth, NoDNS: opts.noDNS, MTU: opts.mtu,
			EndpointRank: opts.endpointRank, IPStack: opts.ipStack, Congestion: opts.congestion, TuningsOK: opts.tuningsOK,
			OuterProto: opts.outerProto, InnerProto: opts.innerProto, CorePath: opts.corePath, PsiphonExe: opts.psiphonExe,
			ActiveProxy: opts.activeProxy, SubAutoSelect: opts.subAutoSelect, OpenVPNPin: opts.openvpnNodePin, ProtonID: opts.protonServerID,
			CustomExitURL: opts.customExitURL,
		},
		ProxyMode:    opts.proxyMode,
		ProxyBuiltin: opts.proxyBuiltin,
		DNS:          opts.dns,
		DNSLeak:      opts.dnsLeak,
		DomainDirect: strings.Join(opts.domainDirect, ","),
		DomainProxy:  strings.Join(opts.domainProxy, ","),
	}
	state.MeasuredBps = probe.MeasuredBps
	if opts.openvpnMode && opts.openvpnNode != nil {
		node := *opts.openvpnNode
		state.OpenVPNMode = true
		state.OpenVPNRegion = opts.openvpnRegion
		state.OpenVPNNode = &node
		if cc := strings.ToUpper(node.CountryShort); cc != "" {
			state.Country = cc
		}
		state.Colo = ""
		state.NodeCity = ""
	}
	if opts.protonMode && opts.protonWG != nil {
		state.ProtonMode = true
		state.ProtonRegion = opts.protonRegion
		state.ProtonServerName = opts.protonWG.ServerName
		state.ProtonCountry = strings.ToUpper(strings.TrimSpace(opts.protonWG.Country))
		if state.ProtonCountry != "" {
			state.Country = state.ProtonCountry
		} else if cc := strings.ToUpper(opts.protonRegion); cc != "" {
			state.Country = cc
		}
		if opts.protonWG.City != "" {
			state.NodeCity = opts.protonWG.City
		}
		state.Colo = ""
	}
	if opts.customExitMode && opts.customExit != nil {
		state.CustomExitMode = true
		state.CustomExitProxy = opts.customExit.redactedURL()
		state.Colo = ""
		state.NodeCity = ""
	}
	state.ExitIP = probe.ExitIP
	if opts.customExitMode {
		// The user chose this proxy explicitly. Measure its purity for display,
		// but do not reject it for a third-party reputation verdict; the real
		// HTTPS/download verification and the independent exit-IP recheck below
		// remain mandatory.
		state.ExitPurity = r11MeasureExit(verifyCtx, verifyOpts, state.ExitIP)
		measured := state.ExitPurity != nil
		state.ExitPurity = customExitPurityLive(exitQuality{IPPure: state.ExitPurity}, state.ExitIP)
		if ctx.Err() == nil {
			if measured {
				stageMsg(fmt.Sprintf("[%s] %s", label, state.r11PurityLabel()))
			} else {
				stageMsg(fmt.Sprintf("[%s] IPPure 未测（自定义出口，不按第三方评分阻断）", label))
			}
		}
		if ferr := releaseVerifiedGate(ctx, opts, state.ExitIP); ferr != nil {
			stopCore()
			return clientState{}, fmt.Errorf("出口开放/独立复验失败: %w", ferr)
		}
		if opts.tunMode {
			guardHostDNS(opts, func(s string) { stageMsg(fmt.Sprintf("[%s] %s", label, s)) })
		}
	} else if opts.openvpnMode && opts.openvpnNode != nil {
		q := quality
		if !parallelVPN {
			q = r11MeasureExitQuality(verifyCtx, verifyOpts, state.ExitIP)
		}
		if !q.Verdict.Pass {
			failCore(nil)
			return clientState{}, &gateRejectError{ip: state.ExitIP, verdict: q.Verdict}
		}
		state.ExitPurity = q.IPPure
		stageMsg(fmt.Sprintf("[%s] %s", label, state.r11PurityLabel()))
		if ferr := releaseVerifiedGate(ctx, opts, state.ExitIP); ferr != nil {
			// The selector may already have been changed, so never retain
			// this core on a failed post-release check.
			stopCore()
			return clientState{}, fmt.Errorf("出口开放/独立复验失败: %w", ferr)
		}
		if opts.tunMode { guardHostDNS(opts, func(s string) { stageMsg(fmt.Sprintf("[%s] %s", label, s)) }) }

	} else if !opts.psiphonMode {
		state.ExitPurity = r11MeasureExit(verifyCtx, verifyOpts, state.ExitIP)
		if ctx.Err() == nil {
			stageMsg(fmt.Sprintf("[%s] %s", label, state.r11PurityLabel()))
		}
	}
	if probe.Country != "" {
		state.Country = probe.Country
	}
	if probe.Colo != "" {
		state.Colo = probe.Colo
	}
	if probe.NodeCity != "" {
		state.NodeCity = probe.NodeCity
	}

	if err := ctx.Err(); err != nil {
		stopCore()
		return clientState{}, err
	}
	if opts.protonMode {
		if ferr:=releaseVerifiedGate(ctx,opts,state.ExitIP); ferr!=nil { stopCore(); return clientState{},ferr }
	}
	if opts.tunMode && !opts.openvpnMode && !opts.customExitMode && !opts.deferProxy {
		guardHostDNS(opts, func(s string) { stageMsg(fmt.Sprintf("[%s] %s", label, s)) })
	}
	// deferProxy (Psiphon path): the purity gate has not run yet, so the
	// host must not be pointed at the tunnel. The caller commits the proxy
	// via finalizeGatedSession only after the gate passes.
	if opts.recovery && !opts.deferProxy {
		inheritRecoveryProxy(opts, &state)
	} else if !opts.tunMode && !opts.noProxy && !opts.deferProxy {
		stageMsg(fmt.Sprintf("[%s] 数据面验证通过，设置系统代理…", label))
		var preservedSnap json.RawMessage
		if prev, perr := loadState(); perr == nil && prev.Connected && !prev.TUN && len(prev.ProxySnap) > 0 && core.SystemProxyEnabledAt(opts.mixedPort) {
			preservedSnap = prev.ProxySnap
		}
		snap, err := core.SetSystemProxy(opts.mixedPort)
		if err != nil && proxyHelperAllowed() {
			// Security software on some hosts blocks every non-elevated
			// write path (registry, wininet API, even reg.exe). The elevated
			// daemon takes over: one UAC prompt now, and every later proxy
			// edit this session (switch, disconnect, exit) is silent.
			if runtime.GOOS == "darwin" {
				stageMsg(fmt.Sprintf("[%s] 系统代理修改需要管理员权限，正在请求系统授权…", label))
			} else {
				stageMsg(fmt.Sprintf("[%s] 代理写入被拦截，启动后台授权服务（仅本次需要 UAC 确认）…", label))
			}
			if herr := core.SetSystemProxyElevated(opts.mixedPort); herr == nil {
				err = nil
			} else {
				stageMsg(fmt.Sprintf("[%s] 后台授权失败: %v", label, herr))
			}
		}
		if err != nil {
			// The core is up and the mixed port serves verified traffic; a
			// blocked host-side proxy edit (antivirus proxy-hijack heuristic,
			// locked-down machine) must not tear down a working tunnel. Stay
			// connected and surface a warning with the manual fallback.
			state.ProxyWarn = err.Error()
			stageMsg(fmt.Sprintf("[%s] 系统代理设置被拦截：请手动把系统/浏览器代理指向 127.0.0.1:%d", label, opts.mixedPort))
		} else if len(preservedSnap) > 0 {
			state.ProxySnap = preservedSnap
		} else if raw, err := json.Marshal(snap); err == nil {
			state.ProxySnap = raw
		}
	}
	coreMode := "冷启动核心"
	if reusedCore {
		coreMode = "复用核心"
	}
	logVerify(fmt.Sprintf("本次候选初始化到验证及接管完成耗时 %dms（%s）", time.Since(started).Milliseconds(), coreMode))
	if parallelVPN && state.ProxyWarn == "" {
		logVerify(fmt.Sprintf("中继握手完成到连接就绪用时 %dms", time.Since(verifiedAt).Milliseconds()))
	}
	return state, nil
}

// markEndpointDead persists a tunnel-verification failure in the scan cache so
// later connects skip straight past the endpoint instead of timing out on it
// again. Endpoints CF has silenced for this network only recover on a fresh
// scan, which is also the only thing that un-does the mark.
func markEndpointDead(opts options, ce cachedEndpoint) {
	store, err := cache.Open(cache.Options{TTL: scanTTL})
	if err != nil {
		return
	}
	// scanKeyFor, not opts.proto: a chained connect must mark the endpoint
	// dead in the chain's own cache (wwarp), not in the outer carrier's plain
	// cache where it never gets looked up again.
	key := scanCacheKey(scanKeyFor(opts), scanFamilyV6())
	raw, ok := store.Get(key)
	if !ok {
		return
	}
	var cs cachedScan
	if json.Unmarshal(raw, &cs) != nil {
		return
	}
	changed := false
	for i := range cs.Results {
		if cs.Results[i].Endpoint == ce.Endpoint && cs.Results[i].Working {
			cs.Results[i].Working = false
			changed = true
		}
	}
	if !changed {
		return
	}
	if raw, err := json.Marshal(cs); err == nil {
		_ = store.Put(key, raw)
	}
}

// pickOuterEndpoint resolves the outer carrier endpoint for a WARP-in-WARP
// connect: it runs (or loads) the ordinary cached scan for the outer protocol
// and returns its best working endpoint. The outer half of a chain is just a
// plain tunnel, so its scan is the plain one — never the chained scan, which
// is what the inner half uses.
func pickOuterEndpoint(ctx context.Context, opts options) (string, error) {
	outerOpts := opts
	outerOpts.proto = opts.outerProto
	outerOpts.through = ""
	// Inherit scanNow: a fresh-scan retry (every inner candidate died on this
	// outer) must rescan the outer pool too, or the same dead endpoint wins
	// the re-pick straight from the stale cache.
	outerOpts.scanNow = opts.scanNow
	outerOpts.pick = ""
	results, _, err := runCachedScan(ctx, outerOpts)
	if err != nil {
		return "", fmt.Errorf("outer endpoint scan failed: %w", err)
	}
	best, ok := pickBest(results)
	if !ok {
		return "", fmt.Errorf("no working outer endpoint for %s: run a scan first", opts.outerProto)
	}
	return best.Endpoint, nil
}

// restoreHostProxy puts WinINET back the way it was before the session, and
// falls back to simply switching it off when no snapshot was persisted: a
// connect that died before saving one still left the proxy pointing at a port
// that is about to stop listening, and "no internet after quitting" is exactly
// that leftover.
func restoreHostProxy(state clientState) {
	if state.TUN || state.NoProxy || !core.SystemProxyEnabledAt(state.MixedPort) {
		return
	}
	var snap core.ProxySnapshot
	if len(state.ProxySnap) > 0 && json.Unmarshal(state.ProxySnap, &snap) == nil {
		err := core.UnsetSystemProxy(&snap)
		if err == nil {
			return
		}
		if proxyHelperAllowed() && core.RestoreSystemProxyElevated(&snap) == nil {
			return
		}
		fmt.Fprintln(os.Stderr, errPal.warn("restore system proxy: "+err.Error()))
	} else if core.SystemProxyEnabledAt(state.MixedPort) {
		// No snapshot: the proxy is ours, so switch it off rather than leave the
		// host pointed at a dead port.
		off := &core.ProxySnapshot{}
		if err := core.UnsetSystemProxy(off); err != nil {
			if proxyHelperAllowed() {
				_ = core.RestoreSystemProxyElevated(off)
			}
			fmt.Fprintln(os.Stderr, errPal.warn("clear system proxy: "+err.Error()))
		}
	}
	if core.SystemProxyEnabledAt(state.MixedPort) {
		// Restoring the snapshot is not enough when the snapshot itself points at
		// our own mixed port: that happens when a previous exit failed to clean
		// up, so every later connect records the dead proxy as "what the user
		// had" and faithfully restores it. Force it off instead of only warning —
		// a leftover proxy is the "closed the app and now nothing loads" report,
		// and a warning the user never sees does not fix their browser.
		off := &core.ProxySnapshot{}
		if err := core.UnsetSystemProxy(off); err != nil {
			if proxyHelperAllowed() {
				_ = core.RestoreSystemProxyElevated(off)
			}
			fmt.Fprintln(os.Stderr, errPal.warn("clear system proxy: "+err.Error()))
		}
	}
	if core.SystemProxyEnabledAt(state.MixedPort) {
		fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf(
			"系统代理仍指向 127.0.0.1:%d，请手动关闭系统代理，或以管理员身份运行本程序后断开", state.MixedPort)))
	}
}

// clearProxyIfOurs is the state-less fallback: with no state file there is no
// snapshot to restore, but a host proxy still pointing at our port has to go.
// Covers every port this install could have used (the configured one and the
// default), so a hand-edited port does not escape the cleanup.
func clearProxyIfOurs(ports ...int) {
	for _, port := range ports {
		if port <= 0 || !core.SystemProxyEnabledAt(port) {
			continue
		}
		off := &core.ProxySnapshot{}
		if err := core.UnsetSystemProxy(off); err != nil {
			if proxyHelperAllowed() {
				_ = core.RestoreSystemProxyElevated(off)
			}
			fmt.Fprintln(os.Stderr, errPal.warn("clear system proxy: "+err.Error()))
			return
		}
	}
}

// disconnect stops the core and restores the system proxy.
// coreBinaryPath resolves the bundled core, for the program-level firewall rule
// that stops Windows asking "allow mihomo.exe?" on the first shared connect.
func coreBinaryPath(opts options) string {
	if opts.corePath != "" {
		return opts.corePath
	}
	cDir, err := coreDir()
	if err != nil {
		return ""
	}
	return core.CoreInDir(cDir)
}

func runDisconnectCmd(ctx context.Context, opts options) error {
	release, lockErr := beginManualOperation(ctx)
	if lockErr != nil {
		return lockErr
	}
	defer release()
	defer clearHealthPhase()
	return runDisconnectLocked(opts)
}

// Caller must own the session operation lock (manual intent for normal calls).
func runDisconnectLocked(opts options) error {
	state, err := loadState()
	if err != nil {
		// No state file means no snapshot, but the host proxy/DNS may still
		// point at this client's port/TUN from a session that died badly.
		ports := []int{opts.mixedPort, core.DefaultMixedPort}
		if s := loadSettings(); s.MixedPort > 0 {
			ports = append(ports, s.MixedPort)
		}
		clearProxyIfOurs(ports...)
		restoreHostDNS()
		reapOwnTunAdapters(nil)
		return err
	}
	cDir, err := coreDir()
	if err != nil {
		return err
	}
	bin := core.CoreInDir(cDir)
	if state.RepairConfig != nil {
		if state.RepairConfig.CorePath != "" {
			bin = state.RepairConfig.CorePath
		}
		opts.psiphonExe = state.RepairConfig.PsiphonExe
	}
	if opts.corePath != "" {
		bin = opts.corePath
	}
	c, err := core.New(core.Config{
		BinaryPath: bin,
		WorkDir:    cDir,
		MixedPort:  state.MixedPort,
		APIPort:    state.APIPort,
		TUN:        state.TUN,
	})
	if err != nil {
		return err
	}
	// Withdraw the session before teardown. The guard cannot resurrect it.
	state.Connected = false
	if err := saveState(state); err != nil {
		fmt.Fprintln(os.Stderr, errPal.warn("withdraw session: "+err.Error()))
		// Still stop the core: a state-disk error must not prevent teardown.
	}
	// Stop Proton local-agent keepalive if active.
	stopActiveProtonAgent()
	// The host proxy and guarded DNS go first.
	restoreHostProxy(state)
	restoreHostDNS()

	if state.CorePID > 0 {
		// The core was started by an earlier connect (CLI: a different process,
		// GUI: a different Core instance), so only the recorded pid can reach
		// it. The image path is verified before the kill: a reused pid must
		// never take an unrelated process down with it.
		if err := core.KillByPID(state.CorePID, bin); err != nil {
			fmt.Fprintln(os.Stderr, errPal.warn(err.Error()))
		}
	} else if err := c.Stop(); err != nil {
		fmt.Fprintln(os.Stderr, errPal.warn("stop core: "+err.Error()))
	}
	// Stop the external Psiphon process before restoring the host proxy, so no
	// traffic is left pointing at a dead localhost SOCKS listener.
	if state.PsiphonMode && state.PsiphonPID > 0 {
		if pexe, perr := resolvePsiphonExe(opts, cDir); perr == nil {
			if kerr := core.KillByPID(state.PsiphonPID, pexe); kerr != nil {
				fmt.Fprintln(os.Stderr, errPal.warn("stop psiphon: "+kerr.Error()))
			}
		} else {
			fmt.Fprintln(os.Stderr, errPal.warn("psiphon exe not found: "+perr.Error()))
		}
	}
	reapOwnTunAdapters(nil)
	state.Connected = false
	state.ExitPurity = nil
	// The recorded core is gone now; zero the pid so a later connect does not
	// "kill" it again (KillByPID treats an already-dead pid as success, which
	// printed a misleading "killed stale core" line on every connect).
	state.CorePID = 0
	state.PsiphonMode = false
	state.PsiphonPID = 0
	state.PsiphonSocksPort = 0
	// The OpenVPN exit is part of the same session: clearing it here is what
	// keeps a later health repair or reconnect from resurrecting a relay the
	// user already disconnected.
	state.OpenVPNMode = false
	state.OpenVPNRegion = ""
	state.OpenVPNNode = nil
	state.ProtonMode = false
	state.ProtonRegion = ""
	state.ProtonServerName = ""
	state.ProtonCountry = ""
	state.CustomExitMode = false
	state.CustomExitProxy = ""
	state.RepairConfig = nil
	if err := saveState(state); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, errPal.ok("disconnected"))
	return nil
}

// runStatusCmd reports the recorded connection plus whether it is actually
// carrying traffic right now. A recorded state alone is not evidence of
// anything: an endpoint torn down after connect leaves connected:true in the
// file while every page the user opens times out, which is exactly the report
// this command must never give.
func runStatusCmd(ctx context.Context, opts options) error {
	state, err := loadState()
	if err != nil {
		return err
	}
	// A live run can report the current exit even if state was lost.
	if state.Connected && state.MixedPort > 0 {
		// A connected session must never be left unattended, and status is the
		// one command run against a session that may have gone wrong: if the
		// guard is gone (killed, crashed, its claim stale), a successor starts
		// here. No-op when the session already has an owner.
		ensureSessionGuard(state)
		if probe, perr := fetchExitProbe(state.MixedPort); perr == nil {
			state.ExitIP = probe.ExitIP
			if !state.ExitPurity.Matches(state.ExitIP) {
				state.ExitPurity = nil
			}
			if probe.Country != "" {
				state.Country = probe.Country
			}
			if probe.Colo != "" {
				state.Colo = probe.Colo
			}
		} else {
			// The file says connected and the data plane says nothing - say
			// both, and say it in the status line, not only afterwards.
			fmt.Fprintln(os.Stdout, "connected (tunnel up, INTERNET UNAVAILABLE)")
			fmt.Fprintf(os.Stdout, "  %-18s %v\n", "data-plane", perr)
			fmt.Fprintf(os.Stdout, "  %-18s %s\n", "hint", "端点可能已失效，运行 disconnect 后重新 connect 会自动换端点")
			rows := [][2]string{
				{"session", state.sessionLabel()},
				{"protocol", state.Proto},
				{"endpoint", state.Endpoint},
				{"relay", relayRow(state)},
				{"mixed port", strconv.Itoa(state.MixedPort)},
			}
			for _, r := range rows {
				if r[1] == "" || r[1] == "?" {
					continue
				}
				fmt.Fprintf(os.Stdout, "  %-18s %s\n", r[0], r[1])
			}
			return nil
		}
	}
	fmt.Fprintln(os.Stdout, state.statusLine())
	if state.Connected {
		rows := [][2]string{
			{"session", state.sessionLabel()},
			{"protocol", state.Proto},
			{"endpoint", state.Endpoint},
			{"relay", relayRow(state)},
			{"exit IP", state.ExitIP},
			{"exit purity", state.r11PurityLabel()},
			{"country", state.Country},
			{"colo", state.Colo},
			{"node city", state.NodeCity},
			{"endpoint latency", latencyStr(time.Duration(state.LatencyMS) * time.Millisecond)},
			{"in-tunnel latency", latencyStr(time.Duration(state.TunLatMS) * time.Millisecond)},
			{"mixed port", strconv.Itoa(state.MixedPort)},
			{"tun", strconv.FormatBool(state.TUN)},
			{"started", state.StartedAt},
		}
		for _, r := range rows {
			if r[1] == "" || r[1] == "?" {
				continue
			}
			fmt.Fprintf(os.Stdout, "  %-18s %s\n", r[0], r[1])
		}
	}
	return nil
}

// runListCmd prints the cached scan results for the selected protocol.
func runListCmd(ctx context.Context, opts options) error {
	store, err := cache.Open(cache.Options{TTL: scanTTL})
	if err != nil {
		return err
	}
	key := scanCacheKey(opts.proto, scanFamilyV6())
	raw, ok := store.Get(key)
	if !ok {
		fmt.Fprintf(os.Stdout, "no cached scan for proto=%s ipv6=%t\n", opts.proto, scanFamilyV6())
		return nil
	}
	var cs cachedScan
	if err := json.Unmarshal(raw, &cs); err != nil {
		return fmt.Errorf("cache corrupt: %w", err)
	}
	fmt.Fprintf(os.Stdout, "cached scan: proto=%s ipv6=%t at=%s (%d endpoints)\n", cs.Proto, cs.IPv6, cs.At.Format(time.RFC3339), len(cs.Results))
	fmt.Fprintf(os.Stdout, "%-24s %-10s %-12s %-6s %-8s %-8s %-8s\n", "ENDPOINT", "COUNTRY", "COLO", "NODE", "EP-PING", "TUN-PING", "LOSS")
	for _, ce := range cs.Results {
		fmt.Fprintf(os.Stdout, "%-24s %-10s %-12s %-6s %-8s %-8s %.0f%%\n",
			ce.Endpoint, ce.Country, ce.Colo, ce.NodeCity,
			latencyStr(time.Duration(ce.EpPingMS)*time.Millisecond),
			latencyStr(time.Duration(ce.TunPingMS)*time.Millisecond),
			ce.Loss,
		)
	}
	return nil
}

func runFixTunCmd(_ context.Context, opts options) error {
	if !core.IsElevated() {
		return fmt.Errorf("清理虚拟网卡需要管理员权限，请以管理员身份运行")
	}
	devs, err := core.WintunAdapters()
	if err != nil {
		return err
	}
	var ownDisc []core.WintunDevice
	var otherDisc []core.WintunDevice
	for _, d := range devs {
		if !strings.EqualFold(strings.TrimSpace(d.Status), "Disconnected") {
			continue
		}
		if d.Ours() {
			ownDisc = append(ownDisc, d)
		} else {
			otherDisc = append(otherDisc, d)
		}
	}
	if len(otherDisc) > 0 {
		fmt.Fprintf(os.Stdout, "检测到 %d 个其他程序的已断开 Wintun 网卡（保持不动）：\n", len(otherDisc))
		for _, d := range otherDisc {
			fmt.Fprintf(os.Stdout, "  - %s (%s)\n", d.ConnName, d.InstanceID)
		}
	}
	if len(ownDisc) == 0 {
		fmt.Fprintln(os.Stdout, "未发现需要清理的残留 XEHN TUN 虚拟网卡。")
		return nil
	}
	fmt.Fprintf(os.Stdout, "发现 %d 个可清理的 XEHN 已断开虚拟网卡：\n", len(ownDisc))
	for _, d := range ownDisc {
		fmt.Fprintf(os.Stdout, "  - %s (%s)\n", d.ConnName, d.InstanceID)
	}
	if !opts.yes {
		fmt.Fprint(os.Stdout, "确认移除这些 XEHN 虚拟网卡？[y/N]: ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			fmt.Fprintln(os.Stdout, "已取消。")
			return nil
		}
	}
	removed := 0
	for _, d := range ownDisc {
		if rerr := core.RemoveWintunDevice(d.InstanceID); rerr != nil {
			fmt.Fprintln(os.Stderr, errPal.warn(fmt.Sprintf("移除 %s 失败: %v", d.InstanceID, rerr)))
			continue
		}
		removed++
	}
	fmt.Fprintln(os.Stdout, errPal.ok(fmt.Sprintf("已清理 %d 个 XEHN Wintun 虚拟网卡", removed)))
	return nil
}
