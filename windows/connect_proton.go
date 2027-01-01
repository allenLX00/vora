package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
)

// withProtonProxy executes fn with a working proxyAddr ("" for direct,
// geoProxyAddr() if active, or a temporary mihomo carrier tunnel as fallback).
func withProtonProxy(ctx context.Context, buildCarrier func(mixedPort, apiPort int) []byte, logf func(string), fn func(proxyAddr string) error) error {
	// 1. Try active proxy first if one is already running (fast path when connected).
	if addr := geoProxyAddr(); addr != "" {
		if err := fn(addr); err == nil {
			return nil
		} else if errors.Is(err, errProtonNeed2FA) || errors.Is(err, errProtonHumanVerify) || errors.Is(err, errProtonUnauthorized) || ctx.Err() != nil {
			return err
		}
	}
	// 2. Try direct connection to vpn-api.proton.me.
	directErr := fn("")
	if directErr == nil {
		return nil
	}
	if errors.Is(directErr, errProtonNeed2FA) || errors.Is(directErr, errProtonHumanVerify) || errors.Is(directErr, errProtonUnauthorized) || ctx.Err() != nil {
		return directErr
	}
	if buildCarrier == nil {
		return directErr
	}
	// 3. Fall back to a temporary mihomo carrier tunnel (WARP or subscription node).
	if logf != nil {
		logf("直连 Proton VPN 接口不可达，正通过临时基础隧道访问…")
	}
	return withTempCore(ctx, "Proton VPN API", buildCarrier, func(mixedPort, _ int) error {
		return fn(fmt.Sprintf("127.0.0.1:%d", mixedPort))
	})
}

func buildWARPProtonCarrier(opts options, ce cachedEndpoint, run protoRun) func(int, int) []byte {
	return func(mixedPort, apiPort int) []byte {
		cOpts := defaultConnectOptions(opts.proto, false, false)
		cOpts.mixedPort = mixedPort
		cOpts.apiPort = apiPort
		cOpts.noProxy = true
		// The carrier exists to reach vpn-api.proton.me — a hostname the local
		// resolver answers with a poisoned address (e.g. a Facebook IP). With
		// noDNS the rendered config has neither a dns block nor the outbound's
		// remote-dns-resolve, so the core falls back to the system resolver,
		// dials the poisoned address through the tunnel and every request dies
		// in a TLS handshake timeout. Keep the normal session's DNS hardening
		// (DoH pinned to the WARP egress) instead.
		cOpts.dnsLeak = true
		cOpts.proxyMode = modeGlobal
		cOpts.family = famV4
		b, err := renderClientConfig(cOpts, ce, run)
		if err != nil {
			return nil
		}
		return b
	}
}

func runConnectProton(ctx context.Context, opts options) error {
	if opts.mixedPort == 0 {
		opts.mixedPort = core.DefaultMixedPort
	}
	if opts.apiPort == 0 {
		opts.apiPort = core.DefaultAPIPort
	}
	if protoChained(opts.proto) || opts.through != "" {
		return fmt.Errorf("Proton VPN 出口暂不支持与嵌套协议（GOOL / MASQUE in MASQUE）组合：请使用 wg / awg / masque 作为基础协议")
	}
	acct, err := loadProtonAccount()
	if err != nil {
		return fmt.Errorf("请先登录 Proton VPN 账号或导入 WireGuard 配置（链式出口 → Proton VPN 出口）: %w", err)
	}
	opts.family = famV4
	opts.ipv6 = false
	outer = nil
	opts.speedGate = false

	label := protoLabel(opts.proto) + "+ProtonVPN"
	stageMsg(fmt.Sprintf("[%s] 开始连接：先起基础协议，再经 Proton VPN 隧道出站…", label))

	if err := ensureAccount(ctx, opts); err != nil {
		return fmt.Errorf("account: %w", err)
	}
	stageMsg(fmt.Sprintf("[%s] 账号就绪，读取/扫描基础端点…", label))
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
			stageMsg(fmt.Sprintf("[%s] 缓存里只有 1 个基础端点，先确认它能转发数据…", label))
			if berr := probeBaseEndpoint(ctx, opts, cands[0], run); berr != nil {
				stageMsg(fmt.Sprintf("[%s] %v，重新扫描…", label, berr))
				markEndpointDead(opts, cands[0])
				cands = nil
			}
		}
		if len(cands) == 0 {
			if !opts.scanNow {
				stageMsg(fmt.Sprintf("[%s] 无可用基础端点，重新扫描…", label))
				opts.scanNow = true
				return runConnectProton(ctx, opts)
			}
			return fmt.Errorf("no working endpoint found")
		}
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

	stopActiveProtonAgent()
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

	carrier := buildWARPProtonCarrier(opts, cands[0], run)
	return runProtonSession(ctx, opts, acct, label, cands, run, bin, cDir, false, carrier)
}

func runConnectSubProton(ctx context.Context, opts options, ce cachedEndpoint, run protoRun, bin, cDir, label string) error {
	acct, err := loadProtonAccount()
	if err != nil {
		return fmt.Errorf("请先登录 Proton VPN 账号或导入 WireGuard 配置（链式出口 → Proton VPN 出口）: %w", err)
	}
	opts.family = famV4
	opts.ipv6 = false
	stopActiveProtonAgent()
	carrier := func(mixedPort, apiPort int) []byte {
		return subscriptionCarrierConfig(opts.customProxies, opts.activeProxy, mixedPort, apiPort)
	}
	return runProtonSession(ctx, opts, acct, label, []cachedEndpoint{ce}, run, bin, cDir, true, carrier)
}

func buildProtonServerCandidates(servers []protonServer, region, serverID string) ([]protonServer, error) {
	primary, err := selectProtonServer(servers, region, serverID)
	if err != nil {
		return nil, err
	}
	out := []protonServer{*primary}
	if strings.TrimSpace(serverID) != "" {
		return out, nil
	}
	region = strings.ToUpper(strings.TrimSpace(region))
	for _, s := range servers {
		if len(out) >= 3 {
			break
		}
		if s.ID == primary.ID || s.EntryIP == "" || s.PublicKey == "" || s.Status == 0 {
			continue
		}
		if region != "" && !strings.EqualFold(s.ExitCountry, region) {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func runProtonSession(ctx context.Context, opts options, acct *protonAccount, label string, cands []cachedEndpoint, run protoRun, bin, cDir string, subMode bool, buildCarrier func(int, int) []byte) error {
	// Static WireGuard .conf mode: no API certificate or local-agent handshake required.
	if acct.Mode == "wgconf" {
		if acct.ImportedWG == nil || acct.ImportedWG.EntryIP == "" || acct.ImportedWG.PublicKey == "" || acct.ImportedWG.PrivateKey == "" {
			return fmt.Errorf("已导入的 Proton WireGuard 配置不完整，请重新导入 .conf 文件")
		}
		wgCopy := *acct.ImportedWG
		wgCopy.StaticConfig = true
		var lastErr error
		for _, ce := range cands {
			if err := ctx.Err(); err != nil {
				return err
			}
			attemptOpts := opts
			attemptOpts.protonWG = &wgCopy
			attemptOpts.protonAccount = acct
			stageMsg(fmt.Sprintf("[%s] 尝试 Proton WireGuard 配置 %s:%d（基础路径 %s）…", label, wgCopy.EntryIP, wgCopy.Port, ce.Endpoint))
			state, serr := startAndVerify(ctx, attemptOpts, ce, run, bin, cDir, label, nil)
			if serr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if localCoreError(serr) {
					return fmt.Errorf("本地内核无法启动：%v（请关闭占用同一端口的其它代理客户端后重试）", serr)
				}
				lastErr = serr
				stageMsg(fmt.Sprintf("[%s] 路径 %s 验证失败：%v", label, ce.Endpoint, serr))
				continue
			}
			state.SubMode = subMode
			if err := commitConnectedState(ctx, state); err != nil {
				return err
			}
			stageMsg(fmt.Sprintf("[%s] 连接成功（Proton WireGuard %s，出口 IP = %s）", label, wgCopy.ServerName, state.ExitIP))
			if !opts.noGuard {
				ensureSessionGuard(state)
			}
			return nil
		}
		if lastErr != nil {
			return fmt.Errorf("Proton WireGuard 连接失败: %w", lastErr)
		}
		return fmt.Errorf("Proton WireGuard 连接失败")
	}

	// Account mode: ensure Proton client certificate and logical server directory.
	var servers []protonServer
	cachedServers, updatedAt := loadProtonServersCache()
	needCert := acct.CertPEM == "" || acct.CertExpiry == 0 || time.Now().Unix() >= acct.CertRefreshAt || acct.WGPrivateKey == "" || acct.Ed25519Seed == ""
	needServers := len(cachedServers) == 0 || time.Since(updatedAt) > protonServerCache

	if needCert || needServers {
		stageMsg(fmt.Sprintf("[%s] 正在同步 Proton VPN 证书与服务器目录…", label))
		if err := withProtonProxy(ctx, buildCarrier, func(s string) { stageMsg(fmt.Sprintf("[%s] %s", label, s)) }, func(proxyAddr string) error {
			if needCert {
				if cerr := ensureProtonCertificate(ctx, acct, proxyAddr); cerr != nil {
					return cerr
				}
			}
			if needServers {
				fresh, serr := refreshProtonServers(ctx, acct, proxyAddr)
				if serr != nil {
					return serr
				}
				servers = fresh
			} else {
				servers = cachedServers
			}
			return nil
		}); err != nil {
			return fmt.Errorf("Proton VPN 准备失败: %w", err)
		}
	} else {
		servers = cachedServers
	}

	edPriv, err := protonEd25519PrivateKey(acct)
	if err != nil {
		return fmt.Errorf("读取 Proton 本地密钥失败: %w", err)
	}
	serverCands, err := buildProtonServerCandidates(servers, opts.protonRegion, opts.protonServerID)
	if err != nil {
		return err
	}
	stageMsg(fmt.Sprintf("[%s] 已选定 %d 个 Proton 候选节点（首选 %s · %s · 负载 %d%%）",
		label, len(serverCands), serverCands[0].Name, serverCands[0].ExitCountry, serverCands[0].Load))

	var lastErr error
	for _, srv := range serverCands {
		port := srv.Port
		if port <= 0 {
			port = 51820
		}
		wgCfg := protonWGConfig{
			ServerName: srv.Name,
			Country:    srv.ExitCountry,
			City:       srv.City,
			EntryIP:    srv.EntryIP,
			Port:       port,
			PublicKey:  srv.PublicKey,
			PrivateKey: acct.WGPrivateKey,
			ClientIP:   "10.2.0.2",
			Domain:     srv.Domain,
		}
		for _, ce := range cands {
			if err := ctx.Err(); err != nil {
				return err
			}
			attemptOpts := opts
			wgCopy := wgCfg
			attemptOpts.protonWG = &wgCopy
			attemptOpts.protonAccount = acct

			stageMsg(fmt.Sprintf("[%s] 尝试 Proton 节点 %s (%s:%d，基础路径 %s)…",
				label, wgCopy.ServerName, wgCopy.EntryIP, wgCopy.Port, ce.Endpoint))

			afterReady := func() error {
				stageMsg(fmt.Sprintf("[%s] 正在通过 local-agent (10.2.0.1:65432) 授权隧道…", label))
				agentCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
				defer cancel()
				agent, aerr := startProtonLocalAgent(
					agentCtx,
					fmt.Sprintf("127.0.0.1:%d", attemptOpts.mixedPort),
					wgCopy.Domain,
					acct.CertPEM,
					edPriv,
				)
				if aerr != nil {
					return fmt.Errorf("Proton local-agent 授权失败: %w", aerr)
				}
				setActiveProtonAgent(agent)
				stageMsg(fmt.Sprintf("[%s] Proton local-agent 已授权（会话保活已启动）", label))
				return nil
			}

			state, serr := startAndVerify(ctx, attemptOpts, ce, run, bin, cDir, label, afterReady)
			if serr != nil {
				stopActiveProtonAgent()
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if localCoreError(serr) {
					return fmt.Errorf("本地内核无法启动：%v（请关闭占用同一端口的其它代理客户端后重试）", serr)
				}
				lastErr = serr
				stageMsg(fmt.Sprintf("[%s] 节点 %s / 路径 %s 验证失败：%v", label, wgCopy.ServerName, ce.Endpoint, serr))
				continue
			}
			state.SubMode = subMode
			if err := commitConnectedState(ctx, state); err != nil {
				return err
			}
			stageMsg(fmt.Sprintf("[%s] 连接成功（Proton VPN %s · %s，出口 IP = %s）",
				label, wgCopy.ServerName, wgCopy.Country, state.ExitIP))
			if !opts.noGuard {
				ensureSessionGuard(state)
			}
			return nil
		}
	}
	if lastErr != nil {
		return fmt.Errorf("Proton VPN 连接失败: %w", lastErr)
	}
	return fmt.Errorf("Proton VPN 未找到可用节点")
}

// repairProtonOnce attempts to recover a dropped Proton VPN chain session.
func repairProtonOnce(ctx context.Context, st clientState, logf func(string)) (clientState, bool) {
	return repairProtonWithOptions(ctx, st, optionsFromState(st), logf)
}

func repairProtonWithOptions(ctx context.Context, st clientState, opts options, logf func(string)) (clientState, bool) {
	opts.protonMode = true
	opts.protonRegion = st.ProtonRegion
		if logf != nil {
		logf("正在重新建立 Proton VPN 链式隧道…")
	}
	var err error
	if st.SubMode {
		err = runConnectSubscription(ctx, opts)
	} else {
		err = runConnectProton(ctx, opts)
	}
	if err != nil {
		if logf != nil {
			logf("Proton VPN 修复失败: " + err.Error())
		}
		return clientState{}, false
	}
	ns, lerr := loadState()
	if lerr != nil || !ns.Connected {
		return clientState{}, false
	}
	return ns, true
}
