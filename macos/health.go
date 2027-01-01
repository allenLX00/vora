package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
)

// ---------------------------------------------------------------------------
// Data-plane health and repair.
//
// The client's whole contract with the user is "click connect and browse", so
// the only honest definition of connected is "a real request through the proxy
// completed just now". Everything nearer the tunnel - a WG handshake, a
// listening mixed port, mihomo answering /version - is a precondition, never
// proof: an endpoint torn down after connect keeps every sign of life while
// dropping payloads, and that used to be reported as "connected" against a
// browser that could load nothing.
//
// This file owns the check and what happens once it stops passing: repair by
// rotating to another endpoint, and only when every option is exhausted stop
// pretending and hand the host back to its own network.
// ---------------------------------------------------------------------------

const (
	// healthInterval spaces the checks: shorter than a page load, long enough
	// that an idle session costs nothing measurable.
	healthInterval = 5 * time.Second
	// healthRetryInterval spaces confirmation probes during a suspected outage.
	// With hedged 3.5s confirm probes, two follow-up failures confirm in ~9s.
	healthRetryInterval = 1 * time.Second
	// healthFailLimit consecutive failures before the endpoint counts as dead.
	healthFailLimit = 3
	// Multi-source hedged probe parameters for the background guard.
	// VPN Gate relays sit behind a ~170ms double tunnel; a complete HTTPS
	// round-trip through the relay commonly takes 1-3s and spikes above 3s
	// under load. The old 3s budget cut off healthy probes and cascaded into
	// needless graded recovery, so the initial and confirmation budgets keep
	// enough tail room. The longer hedge lets a healthy primary finish alone
	// instead of racing three TLS handshakes through a slow relay every 5s.
	healthProbeHedge         = 800 * time.Millisecond
	healthInitialProbeBudget = 5 * time.Second
	healthConfirmProbeBudget = 3500 * time.Millisecond
	// Graded auto-recovery windows/caps (L1 fast self-heal, L2 cached pool).
	// A healthy OpenVPN relay handshake measured 7-10s through the tunnel;
	// the old 10s L1 window timed out working relays and forced an L2 detour.
	l1OpenVPNWarmupWindow = 15 * time.Second
	repairL2MaxAttempts   = 4
)

type healthResult struct {
	OK     bool
	ExitIP string
	Probe  clientState
	Err    error
}

// healthVerdict is what one data-plane check means for the session: how many
// consecutive failures to carry forward, whether enough have stacked up to
// rotate endpoints, and whether a working answer just ended a bad streak.
//
// The three-way decision is kept out of the loop because it is the whole reason
// a transient hiccup costs nothing and a torn-down endpoint costs one rotation:
// one answer clears every failure before it, and nothing short of the limit
// moves the session. Getting either wrong is invisible in a log review and
// obvious in front of a browser.
type healthVerdict struct {
	fails     int
	repair    bool
	recovered bool
}

func judgeHealth(fails int, ok bool) healthVerdict {
	if ok {
		// One completed request through the proxy clears the lot: DNS hiccups,
		// a single EOF and one slow answer are all failures too, and none of
		// them means the endpoint went anywhere.
		return healthVerdict{fails: 0, recovered: fails > 0}
	}
	fails++
	if fails < healthFailLimit {
		return healthVerdict{fails: fails}
	}
	// Enough missed checks to call it dead - and start counting from zero, so
	// the successor endpoint is judged on what it does, not its predecessor.
	return healthVerdict{fails: 0, repair: true}
}

func healthCheckDelay(fails int) time.Duration {
	if fails > 0 {
		return healthRetryInterval
	}
	return healthInterval
}

// checkDataPlane asks the question status used to assume the answer to: does a
// real HTTPS request through the local mixed port complete right now? A v6-only
// session is probed against a v6 literal, because its public sources are v4
// hostnames that the tunnel intentionally cannot reach.
func checkDataPlane(mixedPort int, family string) healthResult {
	return checkDataPlaneContext(context.Background(), mixedPort, family)
}

func checkDataPlaneContext(parent context.Context, mixedPort int, family string) healthResult {
	return checkDataPlaneHealthContext(parent, mixedPort, family, probeBudget)
}

// checkDataPlaneHealthContext uses staggered multi-source probing so one
// stalled provider never holds a health check for the full 9s serial budget.
// When the primary provider answers within healthProbeHedge, no fallback runs.
func checkDataPlaneHealthContext(parent context.Context, mixedPort int, family string, budget time.Duration) healthResult {
	return checkDataPlaneProbeContext(parent, mixedPort, family, budget, fetchHealthExitProbe)
}

// checkDataPlaneLivenessContext is the background guard's lighter variant: a
// 2xx response proves traffic crosses the tunnel even when no exit IP was
// returned. Gate release still uses checkDataPlaneHealthContext because that
// proof must compare the independently observed exit IP.
func checkDataPlaneLivenessContext(parent context.Context, mixedPort int, family string, budget time.Duration) healthResult {
	return checkDataPlaneProbeContext(parent, mixedPort, family, budget, fetchHealthLivenessProbe)
}

func checkDataPlaneProbeContext(parent context.Context, mixedPort int, family string, budget time.Duration, fetch func(context.Context, int, time.Duration) (clientState, error)) healthResult {
	if mixedPort <= 0 {
		return healthResult{Err: fmt.Errorf("no mixed port in state")}
	}
	if budget <= 0 {
		budget = healthInitialProbeBudget
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	if family == famV6 {
		ip, err := fetchV6ProbeContext(ctx, mixedPort)
		if err != nil {
			return healthResult{Err: err}
		}
		return healthResult{OK: true, ExitIP: ip, Probe: clientState{ExitIP: ip}}
	}
	// Check both legs concurrently, sharing a deadline. Cancel and join the
	// second probe on failure before the repair loop can reuse the proxy port.
	var v6Done chan error
	if family == famBoth {
		v6Done = make(chan error, 1)
		go func() {
			_, err := fetchV6ProbeContext(ctx, mixedPort)
			v6Done <- err
		}()
	}
	probe, err := fetch(ctx, mixedPort, budget)
	if err != nil {
		cancel()
		if v6Done != nil {
			<-v6Done
		}
		return healthResult{Err: err}
	}
	if v6Done != nil {
		if err := <-v6Done; err != nil {
			return healthResult{Err: fmt.Errorf("IPv6: %w", err)}
		}
	}
	return healthResult{OK: true, ExitIP: probe.ExitIP, Probe: probe}
}

// A streak belongs to a core/session, never to the next connection or a
// newly selected exit. Metadata updates intentionally do not reset the streak.
func sameHealthSession(a, b clientState) bool {
	return a.Connected && b.Connected && a.CorePID == b.CorePID &&
		a.StartedAt == b.StartedAt && a.Endpoint == b.Endpoint &&
		a.MixedPort == b.MixedPort && a.APIPort == b.APIPort &&
		a.Proto == b.Proto && a.Family == b.Family && a.SubMode == b.SubMode &&
		a.OpenVPNMode == b.OpenVPNMode && a.ProtonMode == b.ProtonMode && a.CustomExitMode == b.CustomExitMode &&
		a.PsiphonMode == b.PsiphonMode && a.TUN == b.TUN && a.NoProxy == b.NoProxy
}

// Re-read before destructive actions: a status probe can finish after the
// user has disconnected or switched the session.
func healthSessionCurrent(st clientState) bool {
	cur, err := loadState()
	return err == nil && sameHealthSession(st, cur)
}

func optionsFromState(st clientState) options {
	proto := st.Proto
	if proto == "" {
		proto = protoAWG
	}
	// The persisted protocol for a chain is the user-facing "wwarp"; repairing
	// it needs its outer endpoint, which the state does not carry, so a chain
	// is repaired by a fresh pick rather than reproduced here.
	opts := foregroundScanOptions(defaultConnectOptions(proto, st.TUN, false))
	opts.mixedPort = st.MixedPort
	opts.apiPort = st.APIPort
	if opts.mixedPort == 0 {
		opts.mixedPort = core.DefaultMixedPort
	}
	if opts.apiPort == 0 {
		opts.apiPort = core.DefaultAPIPort
	}
	// Address family is a property of the session's endpoint, not something to
	// default away: markEndpointDead and runCachedScan both key the endpoint
	// cache on it, so guessing v4 here silently no-ops the eviction of a v6
	// endpoint and repairs onto it forever.
	opts.ipv6 = endpointIsV6(st.Endpoint)
	opts.family = st.Family
	switch opts.family {
	case famV4, famV6, famBoth:
	default:
		opts.family = famV4
		if opts.ipv6 {
			opts.family = famV6
		}
	}
	opts.allowLan = st.AllowLan
	opts.noProxy = st.NoProxy
	opts.noGuard = true // the existing supervisor owns follow-up checks
	opts.sessionLease = true
	opts.recovery = true
	opts.gate = st.Gate
	opts.psiphonMode = st.PsiphonMode
	if st.RepairConfig != nil {
		c := st.RepairConfig
		opts.lanAuth = c.LanAuth
		opts.noDNS = c.NoDNS
		opts.mtu = c.MTU
		opts.endpointRank = c.EndpointRank
		opts.ipStack = c.IPStack
		opts.congestion = c.Congestion
		opts.tuningsOK = c.TuningsOK
		opts.outerProto, opts.innerProto = c.OuterProto, c.InnerProto
		opts.corePath = c.CorePath
		opts.psiphonExe = c.PsiphonExe
	} else if st.AllowLan {
		// Older files never saved the LAN authentication decision. In doubt,
		// disable LAN rather than accidentally exposing an unauthenticated listener.
		saved := loadSettings()
		if saved.AllowLan && saved.LanUser != "" && saved.LanPass != "" {
			opts.lanAuth = saved.LanUser + ":" + saved.LanPass
		} else {
			opts.allowLan = false
		}
	}
	// The preset and the DNS settings are part of what the user asked for, not
	// per-process defaults: a repair that forgets them turns 绕过大陆 into
	// "proxy everything" and switches DNS leak protection off.
	if st.ProxyMode != "" {
		opts.proxyMode = st.ProxyMode
	}
	opts.proxyBuiltin = st.ProxyBuiltin
	opts.dns = st.DNS
	opts.dnsLeak = st.DNSLeak
	opts.domainDirect = splitStoredList(st.DomainDirect)
	opts.domainProxy = splitStoredList(st.DomainProxy)
	// A Psiphon session re-launches its exit with the same region it was
	// started with, so a repair never swaps the user's chosen country.
	opts.psiphonRegion = st.PsiphonRegion
	// Mode B: the front node and the whole proxy list live in settings.json,
	// not in state.json. A repair that skipped them would render a WARP config
	// for a session that never used WARP.
	if st.SubMode {
		opts.connMode = "subscription"
		s := loadSettings()
		opts.customProxies = s.CustomProxies
		opts.activeProxy = s.ActiveProxy
		opts.subAutoSelect = s.SubAutoSelect
		if st.RepairConfig != nil {
			opts.subAutoSelect = st.RepairConfig.SubAutoSelect
			opts.activeProxy = st.RepairConfig.ActiveProxy
		} else if s.SubAutoSelect {
			if best := bestMeasuredProxy(s.CustomProxies); best != "" {
				opts.activeProxy = best
			}
		}
	}
	// An OpenVPN session must come back as the SAME kind of session: without the
	// exit descriptor a repair would rebuild the bare underlay and silently
	// drop the relay the user picked.
	if st.OpenVPNMode {
		opts.openvpnMode = true
		opts.openvpnRegion = st.OpenVPNRegion
		opts.openvpnNode = st.OpenVPNNode
		// subscriptionRelayCandidates orders by the pin, not by openvpnNode, so
		// without this a repair would rotate off the relay the user fixed — the
		// exact silent swap the pinned-failure dialog exists to prevent.
		opts.openvpnNodePin = loadSettings().OpenVPNNode
		if st.RepairConfig != nil {
			opts.openvpnNodePin = st.RepairConfig.OpenVPNPin
		}
		// The relay is IPv4-only; a v6 endpoint family would fail verification
		// on a chain that can never carry it.
		opts.ipv6 = false
		opts.family = famV4
	}
	if st.ProtonMode {
		opts.protonMode = true
		opts.protonRegion = st.ProtonRegion
		opts.protonServerID = loadSettings().ProtonServerID
		if st.RepairConfig != nil {
			opts.protonServerID = st.RepairConfig.ProtonID
		}
		opts.ipv6 = false
		opts.family = famV4
	}
	if st.CustomExitMode {
		opts.customExitMode = true
		opts.customExitURL = loadSettings().CustomExitURL
		if st.RepairConfig != nil && st.RepairConfig.CustomExitURL != "" {
			opts.customExitURL = st.RepairConfig.CustomExitURL
		}
		opts.ipv6 = false
		opts.family = famV4
	}
	if st.URNetMode {
		opts.urnetMode = true
		opts.urnetRegion = st.URNetRegion
		opts.urnetProxy = st.URNetProxy
		opts.urnetProxyID = loadSettings().URNetProxyID
		opts.ipv6 = false
		opts.family = famV4
	}
	return opts
}

// splitStoredList turns a comma-separated list stored in state back into its
// entries. It is deliberately not splitList: that one upper-cases and exits the
// process on an empty value, which is right for a command-line flag and wrong
// for a domain list read back from disk.
func splitStoredList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// endpointIsV6 says whether an "host:port" pair is IPv6 - the same question the
// scan asked of every candidate, answered the same way.
func endpointIsV6(endpoint string) bool {
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil {
		host = endpoint
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return addr.Is6()
}

// stopRecordedCore kills the core the state names, if any. Called before a
// repair hands the ports to a fresh one: two mihomo instances cannot share a
// mixed port, and the dying one would answer the readiness check of the new.
func stopRecordedCore(st clientState) error {
	if st.CorePID <= 0 {
		return nil
	}
	cDir, err := coreDir()
	if err != nil {
		return err
	}
	bin := core.CoreInDir(cDir)
	if st.RepairConfig != nil && st.RepairConfig.CorePath != "" {
		bin = st.RepairConfig.CorePath
	}
	if err := core.KillByPID(st.CorePID, bin); err != nil {
		return err
	}
	// A killed core does not release its sockets the instant TerminateProcess
	// returns, and the replacement core binding too early is what leaves this
	// exact failure class behind: a core that failed its bind yet keeps
	// running and being probed. core.Start waits for the ports itself, so this
	// only has to not race it.
	return nil
}

// stopRecordedPsiphon kills the external Psiphon sidecar the state names, if
// any. The mirror of stopRecordedCore for the exit sidecar: without it a
// giveUp (or a rollback) leaves a Psiphon process listening on localhost with
// nobody pointing at it — a stray that holds its SOCKS port and keeps dialing
// through an underlay that is being torn down.
func stopRecordedPsiphon(st clientState) error {
	if st.PsiphonPID <= 0 {
		return nil
	}
	cDir, err := coreDir()
	if err != nil {
		return err
	}
	opts := options{}
	if st.RepairConfig != nil {
		opts.psiphonExe = st.RepairConfig.PsiphonExe
	}
	exe, err := resolvePsiphonExe(opts, cDir)
	if err != nil {
		// The state still records the PID; not knowing the image path (e.g. the
		// exe was moved) must not abort the rest of the teardown.
		return err
	}
	return core.KillByPID(st.PsiphonPID, exe)
}

// nextCandidates is the working-and-not-yet-tried set a repair may attempt,
// best-first and capped like an ordinary connect.
func nextCandidates(results []cachedEndpoint, tried map[string]bool, max int) []cachedEndpoint {
	var cands []cachedEndpoint
	for _, ce := range results {
		if !ce.Working || ce.Endpoint == "" || tried[ce.Endpoint] {
			continue
		}
		cands = append(cands, ce)
		if len(cands) >= max {
			break
		}
	}
	return cands
}

// repairOnce stops the current core and brings the tunnel up on another cached
// endpoint, keeping the host pointing at the mixed port it already uses. The
// dead endpoint is marked as such in the scan cache first, so the next connect
// never has to time out on it again - without that, a repair is only ever a
// reprieve: the cache keeps handing the dead endpoint back.
//
// It returns the new state and true when a candidate carried traffic.
//
// For a Psiphon session (opts.psiphonMode) this rotates the UNDERLAY and brings
// Psiphon back up on the new base endpoint: the base protocol is a WARP layer, so
// rotating it is the right remedy when it dies. The EXIT stays Psiphon — the
// sidecar is restarted on a fresh socks port that the same render names — and a
// bare WARP tunnel is never what comes back.
func repairOnce(ctx context.Context, opts options, dead string, tried map[string]bool, logf func(string)) (clientState, bool) {
	// A subscription session has no endpoint pool to rotate: the front node is
	// the user's choice and the whole repair is "bring the same chain back".
	if opts.connMode == "subscription" {
		return repairSubscriptionOnce(ctx, opts, logf)
	}
	// A chained session (WARP-in-WARP / MASQUE-in-MASQUE) does not persist its
	// outer endpoint in state.json; rebuild both hops via runConnectCmd rather
	// than passing pseudo-protocol "wwarp" to parseProto.
	if opts.proto == protoWWarp || opts.proto == protoMASQUEMASQUE {
		opts.noGuard = true
		if opts.proto == protoWWarp {
			s := loadSettings()
			if opts.outerProto == "" {
				opts.outerProto = s.OuterProto
			}
			if opts.innerProto == "" {
				opts.innerProto = s.InnerProto
			}
		}
		if err := runConnectCmd(ctx, opts); err != nil {
			if errors.Is(err, context.Canceled) {
				logf("会话已断开，中止修复")
			} else {
				logf("修复失败：" + err.Error())
			}
			return clientState{}, false
		}
		if st, serr := loadState(); serr == nil && st.Connected {
			return st, true
		}
		return clientState{}, false
	}
	if ctx.Err() != nil {
		return clientState{}, false
	}
	// A repair can be the first thing this process does (auto-repair after a
	// restart), and a warm scan cache would otherwise skip the account load
	// that doScan performs. Without it the config renders with no device
	// identity at all — there is no built-in fallback any more.
	if err := loadOpenVPNRepairAccount(opts); err != nil {
		logf(fmt.Sprintf("修复失败：%v", err))
		return clientState{}, false
	}
	cDir, err := coreDir()
	if err != nil {
		logf(fmt.Sprintf("修复失败：无法定位核心目录：%v", err))
		return clientState{}, false
	}
	bin, err := core.EnsureBinary(cDir, opts.corePath)
	if err != nil {
		logf(fmt.Sprintf("修复失败：核心不可用：%v", err))
		return clientState{}, false
	}
	results, run, err := runCachedScan(ctx, opts)
	if err != nil {
		logf(fmt.Sprintf("修复失败：无法获取端点列表：%v", err))
		return clientState{}, false
	}
	label := protoLabel(opts.proto)
	if opts.psiphonMode {
		label += "+Psiphon"
		// The proxy stays uncommitted until the gate passes: the repair
		// runs the same gate loop as connect and commits via
		// finalizeGatedSession afterwards.
		opts.deferProxy = true
	}

	// One shared Psiphon tunnel budget for the whole repair: speed retries,
	// purity retries and base-endpoint rotation all draw from it.
	repairBudget := newGateBudget()

	// Attach to the live core so L1/L2/L3 hot-reload without respawning mihomo.
	// Psiphon and TUN keep clean process restarts.
	var reuse *coreSession
	if !opts.tunMode && !opts.psiphonMode {
		if prev, perr := loadState(); perr == nil {
			reuse = attachCoreSession(prev, bin, cDir)
		}
		if reuse == nil {
			reuse = newCoreSession(false)
		}
	}
	committed := false
	defer func() {
		if reuse != nil {
			reuse.closeIfUncommitted(&committed)
		}
	}()
	opts.reuseCore = reuse

	coreWasAlive := true
	l1Candidate := ""
	if dead != "" {
		prev, perr := loadState()
		coreWasAlive = perr == nil && prev.CorePID > 0 && processAlive(prev.CorePID)
		if !coreWasAlive {
			logf("核心进程已消失（非端点问题），优先重启原端点 " + dead)
		} else if !opts.scanNow && !tried[dead] {
			// L1: give the previously working endpoint one fast in-place retry
			// before evicting it from the cache on a transient network blip.
			l1Candidate = dead
			logf("L1 快速自愈：优先复用原端点 " + dead)
		} else {
			tried[dead] = true
			for _, ce := range results {
				if ce.Endpoint == dead {
					markEndpointDead(opts, ce)
					break
				}
			}
		}
	}

	cands := nextCandidates(results, tried, connectMaxAttempts)
	if (!coreWasAlive || l1Candidate != "") && dead != "" && !tried[dead] {
		for _, ce := range results {
			if ce.Working && ce.Endpoint == dead {
				ordered := []cachedEndpoint{ce}
				for _, candidate := range cands {
					if candidate.Endpoint != dead && len(ordered) < connectMaxAttempts {
						ordered = append(ordered, candidate)
					}
				}
				cands = ordered
				break
			}
		}
	}
	if len(cands) == 0 {
		logf("无可用备用端点")
		return clientState{}, false
	}
	for i, ce := range cands {
		if ctx.Err() != nil {
			return clientState{}, false
		}
		tried[ce.Endpoint] = true
		if prev, serr := loadState(); serr == nil && !prev.Connected {
			logf("会话已断开，中止修复")
			return clientState{}, false
		}
		tierLabel := "L2"
		if opts.scanNow {
			tierLabel = "L3"
		} else if l1Candidate != "" && ce.Endpoint == l1Candidate {
			tierLabel = "L1"
		}
		attemptStart := time.Now()
		logf(fmt.Sprintf("%s 切换端点 %s（第 %d/%d 个）…", tierLabel, ce.Endpoint, i+1, len(cands)))
		if reuse == nil || !reuse.canReuse(opts) {
			if prev, serr := loadState(); serr == nil {
				if kerr := stopRecordedCore(prev); kerr != nil {
					logf(fmt.Sprintf("停止旧核心失败: %v", kerr))
				}
				if perr := stopRecordedPsiphon(prev); perr != nil {
					logf(fmt.Sprintf("停止旧 Psiphon 失败: %v", perr))
				}
			}
		}
		var (
			ps         *Psiphon
			psPort     int
			launch     psiphonLaunch
			afterReady func() error
		)
		if opts.psiphonMode {
			psPort, err = pickFreePort()
			if err != nil {
				logf(fmt.Sprintf("修复失败：无法选 Psiphon 端口：%v", err))
				return clientState{}, false
			}
			exe, xerr := resolvePsiphonExe(opts, cDir)
			if xerr != nil {
				logf(fmt.Sprintf("修复失败：%v", xerr))
				return clientState{}, false
			}
			baseConfig, cerr := resolvePsiphonClientConfig(cDir)
			if cerr != nil {
				logf(fmt.Sprintf("修复失败：%v", cerr))
				return clientState{}, false
			}
			opts.psiphonSocksPort = psPort
			launch = psiphonLaunch{
				ExePath:        exe,
				DataDir:        filepath.Join(cDir, "psiphon-data"),
				BaseConfigPath: baseConfig,
				Upstream:       fmt.Sprintf("socks5://127.0.0.1:%d", underlaySocksPort(opts.mixedPort)),
				SocksPort:      psPort,
				EgressRegion:   opts.psiphonRegion,
			}
			ps = &Psiphon{}
			afterReady = func() error {
				under := underlaySocksPort(opts.mixedPort)
				if uerr := probeUnderlaySocks(ctx, under, underlayProbeTimeout); uerr != nil {
					return fmt.Errorf("underlay 数据面不可用: %w", uerr)
				}
				if serr := ps.Start(ctx, launch); serr != nil {
					return fmt.Errorf("psiphon start: %w", serr)
				}
				if werr := ps.WaitForSocks(ctx, psiphonSocksWait); werr != nil {
					return fmt.Errorf("psiphon socks 未就绪: %w", werr)
				}
				if werr := ps.WaitForTunnel(ctx, psiphonTunnelWait); werr != nil {
					return werr
				}
				return nil
			}
		}
		state, serr := startAndVerify(ctx, opts, ce, run, bin, cDir, label, afterReady)
		if serr != nil && ps != nil {
			_ = ps.Stop()
		}
		if serr == nil {
			if cur, cerr := loadState(); cerr == nil && !cur.Connected {
				logf("会话已断开，回滚刚启动的核心")
				if ps != nil {
					_ = ps.Stop()
				}
				rollbackRepair(state, logf)
				return clientState{}, false
			}
			if ps != nil {
				opts.gate = state.Gate
				q, gerr := runPsiphonGateLoop(ctx, state.ExitIP, gateLoopDeps{
					MinBps:           psiphonMinBps,
					MaxAttempts:      gateMaxAttempts,
					MaxSpeedRestarts: psiphonSpeedRetries,
					Block:            gateBlocklist,
					Budget:           repairBudget,
					Logf:             logf,
					ProbeSpeed: func(pctx context.Context) (int64, error) {
						vctx,vo:=privateVerifyContext(pctx,opts)
						return probeThroughputContext(vctx, vo.mixedPort, psiphonSpeedProbeBytes, psiphonSpeedProbeTimeout)
					},
					Restart: func(pctx context.Context) (string, error) {
						state.ExitIP = ""
						state.ExitPurity = nil
						state.Country = ""
						state.Colo = ""
						state.NodeCity = ""
						state.MeasuredBps = 0
						if err := ps.Stop(); err != nil {
							return "", fmt.Errorf("Psiphon 停止失败: %w", err)
						}
						if err := ps.Start(pctx, launch); err != nil {
							return "", fmt.Errorf("Psiphon 重启失败: %w", err)
						}
						if err := ps.WaitForSocks(pctx, psiphonSocksWait); err != nil {
							return "", err
						}
						if err := ps.WaitForTunnel(pctx, psiphonTunnelWait); err != nil {
							return "", err
						}
						exitProbeClient(opts.mixedPort).CloseIdleConnections()
						vctx,vo:=privateVerifyContext(pctx,opts)
						probe, err := fetchHealthExitProbe(vctx, vo.mixedPort, healthInitialProbeBudget)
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
				})
				if gerr != nil {
					_ = ps.Stop()
					stopRepairCandidate(state, logf)
					logf(fmt.Sprintf("Psiphon 出口未通过纯净度门禁: %v", gerr))
					continue
				}
				state.MeasuredBps = q.SpeedBps
				state.ExitIP = q.IP
				state.ExitPurity = q.IPPure
				if ferr := finalizeGatedSession(ctx,opts, &state); ferr != nil {
					_ = ps.Stop()
					stopRepairCandidate(state, logf)
					logf(fmt.Sprintf("会话提交失败: %v", ferr))
					continue
				}
				ps.MarkRealTrafficReady()
				state.PsiphonMode = true
				state.PsiphonPID = ps.PID()
				state.PsiphonSocksPort = psPort
			}
			if ctx.Err() != nil || saveState(state) != nil {
				logf("修复取消或状态保存失败，回滚候选")
				rollbackRepair(state, logf)
				return clientState{}, false
			}
			committed = true
			logf(fmt.Sprintf("%s 已切换到 %s（耗时 %dms）", tierLabel, ce.Endpoint, time.Since(attemptStart).Milliseconds()))
			return state, true
		}
		if ctx.Err() != nil {
			return clientState{}, false
		}
		if localCoreError(serr) {
			logf("本地内核错误：" + serr.Error())
			return clientState{}, false
		}
		markEndpointDead(opts, ce)
		logf(fmt.Sprintf("%s 端点 %s 修复失败（%dms）: %v", tierLabel, ce.Endpoint, time.Since(attemptStart).Milliseconds(), serr))
	}
	return clientState{}, false
}

// repairOpenVPNOnce rebuilds a session whose final egress is a VPN Gate relay.
func repairOpenVPNOnce(ctx context.Context, st clientState, logf func(string)) (clientState, bool) {
	return repairOpenVPNWithRefresh(ctx, st, false, logf)
}

func loadOpenVPNRepairAccount(opts options) error {
	path, err := accountPath()
	if err != nil {
		return err
	}
	a, err := loadAccount(path)
	if err != nil {
		return fmt.Errorf("无法加载已有 WARP 账号: %w", err)
	}
	applyAccount(a)
	return validateAccountFor(opts)
}

func repairOpenVPNWithRefresh(ctx context.Context, st clientState, forceRefresh bool, logf func(string)) (clientState, bool) {
	return recoverOpenVPNIncident(ctx, st, forceRefresh, logf)
}

// rollbackRepair undoes a repair that finished after the session it was
// repairing had been disconnected: stop the core it started and give the host
// its own proxy back. Everything else startAndVerify did (a written config, a
// dead endpoint's cache entry) is either local or desirable.
func rollbackRepair(state clientState, logf func(string)) {
	stopRepairCandidate(state, logf)
	restoreHostProxy(state)
}

func stopRepairCandidate(state clientState, logf func(string)) {
	restoreHostDNS()
	if state.CorePID > 0 {
		if kerr := stopRecordedCore(state); kerr != nil {
			logf(fmt.Sprintf("回滚：停止核心失败: %v", kerr))
		}
	}
	if state.PsiphonPID > 0 {
		if perr := stopRecordedPsiphon(state); perr != nil {
			logf(fmt.Sprintf("回滚：停止 Psiphon 失败: %v", perr))
		}
	}
	reapOwnTunAdapters(logf)
}

// reGateExit quarantines the affected exit group, verifies the new IP
// and quality, then reopens the group. The supervisor alone schedules retries.
func reGateExit(ctx context.Context, st clientState, newIP string, logf func(string)) bool {
	if newIP == "" || ctx.Err() != nil { return false }
	opts := optionsFromState(st)
	group, egress := verifiedExitChoice(opts)
	if group != "" && st.APIPort > 0 {
		if err := quarantineSelector(ctx, st.APIPort, group); err != nil {
			logf("出口组检疫失败：" + err.Error())
			// Fail closed rather than let an unchecked exit stay active.
			_ = stopRecordedCore(st)
			return false
		}
	}
	if gatedSession(st) && !opts.gate.valid() {
		logf("旧会话没有独立检疫入口，必须安全重建")
		_ = stopRecordedCore(st)
		return false
	}
	vctx, vopts := privateVerifyContext(ctx, opts)
	q := r11MeasureExitQuality(vctx, vopts, newIP)
	if ctx.Err() != nil { return false }
	if !q.Verdict.Pass && !st.CustomExitMode {
		gateBlocklist.Block(newIP, q.Verdict)
		logf("新出口未通过质量门禁：" + q.Verdict.Detail)
		return false
	}
	if opts.gate.valid() {
		if err := releaseVerifiedGate(ctx, opts, newIP); err != nil {
			_ = stopRecordedCore(st)
			logf("恢复出口组失败：" + err.Error())
			return false
		}
	} else if group != "" && st.APIPort > 0 {
		if err := core.SelectProxyContext(ctx, st.APIPort, group, egress); err != nil {
			logf("恢复出口组失败：" + err.Error())
			return false
		}
	}
	st.ExitIP, st.ExitPurity = newIP, q.IPPure
	if st.CustomExitMode {
		st.ExitPurity = customExitPurityLive(q, newIP)
	}
	if err := saveState(st); err != nil {
		_ = stopRecordedCore(st)
		logf("保存门禁结果失败：" + err.Error())
		return false
	}
	logf("新出口 " + newIP + " 通过质量门禁")
	return true
}

// giveUp is the honest end of a session nothing can revive: restore the host's
// own proxy and DNS state, stop the core, and record that nothing is connected.
func giveUp(logf func(string)) {
	logf("所有备用端点均无法恢复：正在恢复系统代理并停止核心")
	stopActiveProtonAgent()
	restoreHostDNS()
	if prev, err := loadState(); err == nil {
		if prev.CorePID > 0 {
			_ = stopRecordedCore(prev)
		}
		// The Psiphon sidecar must die with the session, exactly as the core
		// does: a giveUp that stopped only the core would leave Psiphon holding
		// its SOCKS port and dialing a tunnel nobody uses.
		if prev.PsiphonPID > 0 {
			if perr := stopRecordedPsiphon(prev); perr != nil {
				logf(fmt.Sprintf("停止 Psiphon 失败: %v", perr))
			}
		}
		restoreHostProxy(prev)
		prev.ExitPurity = nil
		prev.Gate = nil
		prev.ProtonMode = false
		prev.ProtonRegion, prev.ProtonServerName, prev.ProtonCountry = "", "", ""
		prev.Connected = false
		prev.CorePID = 0
		prev.PsiphonMode = false
		prev.PsiphonPID = 0
		prev.PsiphonSocksPort = 0
		prev.OpenVPNMode = false
		prev.OpenVPNRegion = ""
		prev.OpenVPNNode = nil
		prev.CustomExitMode = false
		prev.CustomExitProxy = ""
		prev.RepairConfig = nil
		if err := saveState(prev); err != nil {
			logf("记录断开状态失败：" + err.Error())
		}
	}
	reapOwnTunAdapters(logf)
	clearHealthPhase()
	logf("已断开：请重新点击连接（会重新扫描端点）")
}

// A separate marker surfaces a host proxy that no longer points to this session.
func proxyLostPath() string {
	home, err := appDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "proxy-lost.json")
}

// markProxyLost leaves a note the GUI turns into a visible warning. Silence is
// the dangerous outcome: a session that looks connected while every packet goes
// out directly is worse than a session that clearly failed.
func markProxyLost(st clientState) {
	p := proxyLostPath()
	if p == "" {
		return
	}
	rec := map[string]any{
		"at":   time.Now().Format(time.RFC3339),
		"port": st.MixedPort,
		"exit": st.ExitIP,
	}
	raw, _ := json.Marshal(rec)
	_ = os.WriteFile(p, raw, 0o644)
}

// clearProxyLost drops the marker; called when a session starts or ends, so the
// warning never outlives the session it described.
func clearProxyLost() {
	if p := proxyLostPath(); p != "" {
		_ = os.Remove(p)
	}
}

// runHealthGuard is the guard's entry point when spawned detached: it parses
// the two ports connect handed it and blocks watching the data plane until the
// session ends. Context lifetime belongs to the process, so nothing here can
// outlive a session that another command already ended.
func runHealthGuard(args []string) int {
	fs := flag.NewFlagSet("guard", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	mixedPort := fs.Int("mixed-port", core.DefaultMixedPort, "local proxy port to probe")
	apiPort := fs.Int("api-port", core.DefaultAPIPort, "core controller port")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	// The guard runs detached with no console of its own, so its findings would
	// evaporate if they went to stderr. Everything it says lands in the same
	// log every other headless part of the client uses - the whole point of
	// watching the data plane is being able to read afterwards what it saw.
	if home, herr := appDir(); herr == nil {
		if f, ferr := os.OpenFile(filepath.Join(home, "xehn.log"),
			os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); ferr == nil {
			os.Stderr = f
			log.SetOutput(f)
			log.SetFlags(log.LstdFlags)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := options{mixedPort: *mixedPort, apiPort: *apiPort}
	if err := runHealthGuardCmd(ctx, opts); err != nil {
		fmt.Fprintln(os.Stderr, "guard: "+err.Error())
		return 1
	}
	return 0
}

// ensureSessionGuard makes sure a connected session has exactly one watcher.
// It is safe to call from anywhere that observes a session - a connect, a
// status run, a GUI poll - because ownership is decided once, by the claim:
//
//	already owned by a living process  -> do nothing
//	nobody owns it                     -> spawn a guard, which claims it
//	claimed by a process since dead    -> the claim is stale, so spawn
//
// That last case is why a killed guard is not the end of monitoring: the next
// process to look at the session replaces it. Nothing polls the guard from
// outside, and nothing needs to.
func ensureSessionGuard(st clientState) {
	if !st.Connected || st.CorePID <= 0 || st.GuardDisabled || guardRunning() {
		return
	}
	spawnHealthGuard(st)
}

// spawnHealthGuard starts a detached guard for a session this process is about
// to leave behind (a CLI connect returns while the core keeps serving). It is
// launched hidden and never waited on: its lifetime belongs to the session, not
// to this process. Whether its work is wanted is settled by the claim, decided
// by the guard itself on startup.
func spawnHealthGuard(st clientState) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	port := st.MixedPort
	if port <= 0 {
		port = core.DefaultMixedPort
	}
	cmd := exec.Command(exe, "guard",
		"--mixed-port", strconv.Itoa(port),
		"--api-port", strconv.Itoa(st.APIPort))
	hideGuard(cmd)
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, errPal.warn("health guard not started: "+err.Error()))
		return
	}
	_ = cmd.Process.Release()
	fmt.Fprintln(os.Stderr, errPal.dim(diagStampLine(fmt.Sprintf("health guard: pid %d watches the data plane on port %d", cmd.Process.Pid, port))))
}
