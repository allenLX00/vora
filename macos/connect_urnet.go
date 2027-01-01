package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
)

// withURNetAPI invokes fn directly against api.bringyour.com when reachable, or
// transparently routes through a temporary mihomo carrier tunnel otherwise.
// The temporary carrier core always stops before withURNetAPI returns so a
// subsequent session core never contends with it for ports or WARP credentials.
func withURNetAPI(ctx context.Context, apiKey string, buildCarrier func(mixedPort, apiPort int) []byte, logf func(string), fn func(*urNetAPI) error) error {
	direct := newURNetAPI(apiKey, "", 25*time.Second)
	probeCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	_, perr := direct.Locations(probeCtx)
	cancel()
	if perr == nil {
		return fn(direct)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if addr := geoProxyAddr(); addr != "" {
		proxied := newURNetAPI(apiKey, addr, 25*time.Second)
		p2Ctx, cancel2 := context.WithTimeout(ctx, 6*time.Second)
		_, perr2 := proxied.Locations(p2Ctx)
		cancel2()
		if perr2 == nil {
			return fn(proxied)
		}
	}
	if buildCarrier == nil {
		return perr
	}
	if logf != nil {
		logf("直连 URnetwork 接口不可达，正通过临时基础隧道访问…")
	}
	return withTempCore(ctx, "URnetwork API", buildCarrier, func(mixedPort, _ int) error {
		proxied := newURNetAPI(apiKey, fmt.Sprintf("127.0.0.1:%d", mixedPort), 30*time.Second)
		return fn(proxied)
	})
}

func cleanupURNetTempProxy(apiKey, clientID string, buildCarrier func(mixedPort, apiPort int) []byte) {
	if strings.TrimSpace(clientID) == "" || strings.TrimSpace(apiKey) == "" {
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = withURNetAPI(cleanCtx, apiKey, buildCarrier, nil, func(api *urNetAPI) error {
		urNetRemoveBestEffort(api, clientID)
		return nil
	})
}

func buildWARPURNetCarrier(opts options, ce cachedEndpoint, run protoRun) func(int, int) []byte {
	return func(mixedPort, apiPort int) []byte {
		cOpts := defaultConnectOptions(opts.proto, false, false)
		cOpts.mixedPort = mixedPort
		cOpts.apiPort = apiPort
		cOpts.noProxy = true
		cOpts.noDNS = true
		cOpts.proxyMode = modeGlobal
		cOpts.family = famV4
		b, err := renderClientConfig(cOpts, ce, run)
		if err != nil {
			return nil
		}
		return b
	}
}

func runConnectURNet(ctx context.Context, opts options) error {
	if opts.mixedPort == 0 {
		opts.mixedPort = core.DefaultMixedPort
	}
	if opts.apiPort == 0 {
		opts.apiPort = core.DefaultAPIPort
	}
	if protoChained(opts.proto) || opts.through != "" {
		return fmt.Errorf("URnetwork 出口暂不支持与嵌套协议（GOOL / MASQUE in MASQUE）组合：请用 wg / awg / masque 作为基础协议")
	}
	acct, err := loadURNetAccount()
	if err != nil {
		return fmt.Errorf("请先授权登录 URnetwork 账号（设置 → URnetwork 出口 → 授权/管理，或执行 xehn urnet-login）: %w", err)
	}
	opts.family = famV4
	opts.ipv6 = false
	outer = nil
	opts.speedGate = false

	label := protoLabel(opts.proto) + "+URnetwork"
	stageMsg(fmt.Sprintf("[%s] 开始连接：先起基础协议，再经 URnetwork 家宽代理出站…", label))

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
		best, ok := pickForced(results, opts.pick)
		if !ok {
			return fmt.Errorf("endpoint %q not in the cached scan (is -proto correct? try --scan-now)", opts.pick)
		}
		cands = []cachedEndpoint{best}
	} else {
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
				return runConnectURNet(ctx, opts)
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

	restoreHostDNS()
	if st, lerr := loadState(); lerr == nil {
		if st.Connected && !st.TUN && len(st.ProxySnap) > 0 {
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

	carrier := buildWARPURNetCarrier(opts, cands[0], run)
	return runURNetSession(ctx, opts, acct, label, cands, run, bin, cDir, false, carrier)
}

func runConnectSubURNet(ctx context.Context, opts options, ce cachedEndpoint, run protoRun, bin, cDir, label string) error {
	acct, err := loadURNetAccount()
	if err != nil {
		return fmt.Errorf("请先授权登录 URnetwork 账号（设置 → URnetwork 出口 → 授权/管理，或执行 xehn urnet-login）: %w", err)
	}
	opts.family = famV4
	opts.ipv6 = false
	carrier := func(mixedPort, apiPort int) []byte {
		return subscriptionCarrierConfig(opts.customProxies, opts.activeProxy, mixedPort, apiPort)
	}
	return runURNetSession(ctx, opts, acct, label, []cachedEndpoint{ce}, run, bin, cDir, true, carrier)
}

func resolveURNetLocation(locs []urNetLocation, region string) (urNetLocation, error) {
	if len(locs) == 0 {
		return urNetLocation{}, fmt.Errorf("URnetwork 地区列表为空")
	}
	region = strings.ToUpper(strings.TrimSpace(region))
	if region != "" {
		for _, l := range locs {
			if strings.EqualFold(l.CountryCode, region) {
				return l, nil
			}
		}
		return urNetLocation{}, fmt.Errorf("URnetwork 当前没有 %s 地区的可用提供商", region)
	}
	for _, l := range locs {
		if strings.EqualFold(l.CountryCode, "US") {
			return l, nil
		}
	}
	return locs[0], nil
}

func runURNetSession(ctx context.Context, opts options, acct *urNetAccount, label string, cands []cachedEndpoint, run protoRun, bin, cDir string, subMode bool, buildCarrier func(int, int) []byte) error {
	tryProxy := func(px urNetProxy) (clientState, bool, error) {
		var lastErr error
		for _, ce := range cands {
			if err := ctx.Err(); err != nil {
				return clientState{}, false, err
			}
			attemptOpts := opts
			pxCopy := px
			attemptOpts.urnetProxy = &pxCopy
			stageMsg(fmt.Sprintf("[%s] 尝试 URnetwork 代理 %s（基础路径 %s）…", label, pxCopy.endpoint(), ce.Endpoint))
			state, serr := startAndVerify(ctx, attemptOpts, ce, run, bin, cDir, label, nil)
			if serr != nil {
				if ctx.Err() != nil {
					return clientState{}, false, ctx.Err()
				}
				if localCoreError(serr) {
					return clientState{}, false, fmt.Errorf("本地内核无法启动：%v（请关闭占用同一端口的其它代理客户端后重试）", serr)
				}
				var gate *gateRejectError
				if errors.As(serr, &gate) {
					gateBlocklist.Block(gate.ip, gate.verdict)
					stageMsg(fmt.Sprintf("[%s] URnetwork 出口 %s 未通过 R11 纯净度门禁：%s", label, gate.ip, gate.verdict.Detail))
					return clientState{}, true, serr
				}
				lastErr = serr
				stageMsg(fmt.Sprintf("[%s] 路径 %s 验证失败：%v", label, ce.Endpoint, serr))
				continue
			}
			state.SubMode = subMode
			return state, false, nil
		}
		return clientState{}, false, lastErr
	}

	var (
		status urNetAccountStatus
		locs   []urNetLocation
	)
	if err := withURNetAPI(ctx, acct.APIKey, buildCarrier, func(s string) { stageMsg(fmt.Sprintf("[%s] %s", label, s)) }, func(api *urNetAPI) error {
		var err error
		status, err = api.ListProxies(ctx)
		if err != nil {
			return err
		}
		acct.Pro = status.Pro
		acct.SlotLimit = status.SlotLimit
		acct.CreatePerMin = status.CreatePerMin
		_ = saveURNetAccount(acct)
		cachedLocs, at := loadURNetLocationsCache()
		if len(cachedLocs) > 0 && time.Since(at) < urNetLocCacheTTL {
			locs = cachedLocs
		} else if freshLocs, lerr := api.Locations(ctx); lerr == nil && len(freshLocs) > 0 {
			locs = freshLocs
			saveURNetLocationsCache(locs)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("读取 URnetwork 账号状态失败: %w", err)
	}

	// 1. Explicit pinned proxy ID: connect strictly through it and never delete it.
	if opts.urnetProxyID != "" {
		var pinned *urNetProxy
		for i := range status.Proxies {
			if status.Proxies[i].ClientID == opts.urnetProxyID {
				p := status.Proxies[i]
				pinned = &p
				break
			}
		}
		if pinned == nil {
			return fmt.Errorf("指定的 URnetwork 代理 %s 不在当前账号列表中，请刷新列表后重选", opts.urnetProxyID)
		}
		state, _, err := tryProxy(*pinned)
		if err != nil {
			return err
		}
		pinned.ExitIP = state.ExitIP
		pinned.Country = state.Country
		rememberURNetManaged(*pinned)
		if err := saveState(state); err != nil {
			fmt.Fprintln(os.Stderr, errPal.warn("state not persisted: "+err.Error()))
		}
		stageMsg(fmt.Sprintf("[%s] 连接成功（已固定 URnetwork 代理 %s，出口 IP = %s）", label, pinned.endpoint(), state.ExitIP))
		if !opts.noGuard {
			ensureSessionGuard(state)
		}
		return nil
	}

	// 2. Reuse matching active proxy unless user explicitly asked for a fresh screen.
	if !opts.urnetRefresh && len(status.Proxies) > 0 {
		var reuseCandidates []urNetProxy
		for _, p := range status.Proxies {
			if opts.urnetRegion == "" || p.Country == "" || strings.EqualFold(p.Country, opts.urnetRegion) {
				reuseCandidates = append(reuseCandidates, p)
			}
		}
		for _, px := range reuseCandidates {
			state, _, rerr := tryProxy(px)
			if rerr == nil {
				px.ExitIP = state.ExitIP
				px.Country = state.Country
				rememberURNetManaged(px)
				if err := saveState(state); err != nil {
					fmt.Fprintln(os.Stderr, errPal.warn("state not persisted: "+err.Error()))
				}
				stageMsg(fmt.Sprintf("[%s] 连接成功（复用 URnetwork 代理 %s，出口 IP = %s）", label, px.endpoint(), state.ExitIP))
				if !opts.noGuard {
					ensureSessionGuard(state)
				}
				return nil
			}
			if ctx.Err() != nil || localCoreError(rerr) {
				return rerr
			}
		}
	}

	// Verify slot ownership before creating a new residential proxy.
	freeOwnedSlot := func(api *urNetAPI, curStatus *urNetAccountStatus) error {
		if len(curStatus.Proxies) < curStatus.SlotLimit {
			return nil
		}
		for i, p := range curStatus.Proxies {
			if p.OwnedByXEHN {
				stageMsg(fmt.Sprintf("[%s] 槽位已满，释放旧的 XEHN 托管代理 %s…", label, p.endpoint()))
				if rerr := api.RemoveProxy(ctx, p.ClientID); rerr != nil {
					return rerr
				}
				curStatus.Proxies = append(curStatus.Proxies[:i], curStatus.Proxies[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("URnetwork 账号槽位已满（%d/%d），且当前代理非 XEHN 创建；请在「设置 → 出口地区/管理」中先选择使用或手动删除后再优选新 IP",
			len(curStatus.Proxies), curStatus.SlotLimit)
	}

	// 3. Screen residential providers and pick the first passing R11 purity gate.
	targetLoc, err := resolveURNetLocation(locs, opts.urnetRegion)
	if err != nil {
		return err
	}
	var providers []urNetProvider
	if err := withURNetAPI(ctx, acct.APIKey, buildCarrier, nil, func(api *urNetAPI) error {
		var ferr error
		providers, ferr = api.FindProviders(ctx, targetLoc.LocationID, 400)
		return ferr
	}); err != nil {
		return fmt.Errorf("枚举 %s 地区 URnetwork 提供商失败: %w", targetLoc.CountryCode, err)
	}
	ranked := rankURNetProviders(providers, loadURNetProvCache(), time.Now())
	if len(ranked) == 0 {
		return fmt.Errorf("URnetwork %s 地区暂无可用的家宽候选提供商", targetLoc.CountryCode)
	}

	maxCand := urNetMaxFreeCandidates
	if status.Pro {
		maxCand = urNetMaxProCandidates
	}
	if len(ranked) < maxCand {
		maxCand = len(ranked)
	}
	stageMsg(fmt.Sprintf("[%s] %s 地区共枚举 %d 个提供商，预筛后按信誉/层级优选前 %d 个…",
		label, targetLoc.CountryCode, len(providers), maxCand))

	limiter := &urNetRateLimiter{}
	batchBad := map[string]int{}
	batchOK := map[string]bool{}
	var (
		lastErr     error
		gateRejects int
		tried       int
	)
	for i := 0; i < len(ranked) && tried < maxCand; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		prov := ranked[i]
		bk := urNetBatchKey(prov.ClientID)
		if batchBad[bk] >= 2 && !batchOK[bk] {
			continue
		}
		tried++
		if err := limiter.Wait(ctx, status.CreatePerMin, func(s string) { stageMsg(fmt.Sprintf("[%s] %s", label, s)) }); err != nil {
			return err
		}

		stageMsg(fmt.Sprintf("[%s] 优选家宽提供商 %s（%s，%d/%d）…",
			label, urNetBatchKey(prov.ClientID), targetLoc.CountryCode, tried, maxCand))

		var created *urNetProxy
		var createErr error
		if err := withURNetAPI(ctx, acct.APIKey, buildCarrier, nil, func(api *urNetAPI) error {
			if ferr := freeOwnedSlot(api, &status); ferr != nil {
				return ferr
			}
			px, cerr := api.CreateProxy(ctx, map[string]any{"client_id": prov.ClientID})
			if cerr != nil {
				createErr = cerr
				if rl, ok := isURNetRateLimitErr(cerr); ok && rl.PerMin > 0 {
					status.CreatePerMin = rl.PerMin
				}
				var sl *urNetSlotLimitError
				if errors.As(cerr, &sl) && sl.Cap > 0 {
					status.SlotLimit = sl.Cap
					if refreshed, lerr := api.ListProxies(ctx); lerr == nil {
						status = refreshed
					}
				}
				return nil
			}
			limiter.Record()
			created = px
			return nil
		}); err != nil {
			return err
		}
		if createErr != nil {
			lastErr = createErr
			if rl, ok := isURNetRateLimitErr(createErr); ok {
				stageMsg(fmt.Sprintf("[%s] %v，跳过等待后重试下一个…", label, rl))
				continue
			}
			stageMsg(fmt.Sprintf("[%s] 创建代理失败：%v", label, createErr))
			continue
		}
		if created == nil {
			continue
		}
		created.ProviderID = prov.ClientID
		created.Country = targetLoc.CountryCode
		created.OwnedByXEHN = true

		state, gateRejected, serr := tryProxy(*created)
		if serr != nil {
			cleanupURNetTempProxy(acct.APIKey, created.ClientID, buildCarrier)
			if gateRejected {
				gateRejects++
				dirtyIP := ""
				var gate *gateRejectError
				if errors.As(serr, &gate) {
					dirtyIP = gate.ip
				}
				markURNetProvider(prov.ClientID, "dirty", dirtyIP, "")
				batchBad[bk]++
			} else {
				markURNetProvider(prov.ClientID, "dead", "", "")
				batchBad[bk]++
			}
			lastErr = serr
			if ctx.Err() != nil || localCoreError(serr) {
				return serr
			}
			continue
		}

		created.ExitIP = state.ExitIP
		if state.Country != "" {
			created.Country = state.Country
		}
		state.URNetProxy = created
		rememberURNetManaged(*created)
		markURNetProvider(prov.ClientID, "ok", state.ExitIP, created.ISP)
		batchOK[bk] = true

		if err := saveState(state); err != nil {
			fmt.Fprintln(os.Stderr, errPal.warn("state not persisted: "+err.Error()))
		}
		stageMsg(fmt.Sprintf("[%s] 连接成功（URnetwork 家宽出口 %s，IP = %s）",
			label, created.endpoint(), state.ExitIP))
		if !opts.noGuard {
			ensureSessionGuard(state)
		}
		return nil
	}

	if gateRejects > 0 && gateRejects == tried {
		return errors.New(gateAllFailedMessage)
	}
	if lastErr != nil {
		return fmt.Errorf("URnetwork 优选全部失败: %w", lastErr)
	}
	return fmt.Errorf("URnetwork 未找到通过质量门禁的可用家宽出口")
}

func runURNetLoginCmd(ctx context.Context, opts options) error {
	if strings.TrimSpace(opts.urnetCode) == "" && strings.TrimSpace(opts.urnetKey) == "" {
		return fmt.Errorf("请指定 -code <授权码> 或 -key <API Key>（可在 %s 生成）", urNetSettingsWebURL)
	}
	proxyAddr := geoProxyAddr()
	var (
		acct   *urNetAccount
		status urNetAccountStatus
		err    error
	)
	if strings.TrimSpace(opts.urnetCode) != "" {
		acct, status, err = loginURNetWithCode(ctx, opts.urnetCode, proxyAddr)
	} else {
		acct, status, err = loginURNetWithKey(ctx, opts.urnetKey, proxyAddr)
	}
	if err != nil {
		return err
	}
	plan := "免费版"
	if acct.Pro {
		plan = "Pro"
	}
	fmt.Fprintf(os.Stdout, "URnetwork 授权成功：%s（%s，槽位 %d/%d）\n",
		maskURNetLabel(acct.Label), plan, len(status.Proxies), acct.SlotLimit)
	return nil
}

func runURNetStatusCmd(ctx context.Context, _ options) error {
	acct, err := loadURNetAccount()
	if err != nil {
		return fmt.Errorf("尚未登录 URnetwork 账号: %w", err)
	}
	plan := "免费版"
	if acct.Pro {
		plan = "Pro"
	}
	fmt.Fprintf(os.Stdout, "账号: %s (%s, 上限 %d 个槽位)\n", maskURNetLabel(acct.Label), plan, acct.SlotLimit)
	var status urNetAccountStatus
	if err := withURNetAPI(ctx, acct.APIKey, nil, nil, func(api *urNetAPI) error {
		var lerr error
		status, lerr = api.ListProxies(ctx)
		return lerr
	}); err != nil {
		fmt.Fprintf(os.Stderr, "在线刷新代理列表失败: %v\n", err)
		return nil
	}
	if len(status.Proxies) == 0 {
		fmt.Fprintln(os.Stdout, "当前账号下暂无代理。")
		return nil
	}
	for _, p := range status.Proxies {
		owner := "外部创建"
		if p.OwnedByXEHN {
			owner = "XEHN托管"
		}
		fmt.Fprintf(os.Stdout, "  - %s  %s  (%s)  [%s]\n", p.ClientID, p.endpoint(), p.Country, owner)
	}
	return nil
}

func runURNetLogoutCmd(_ context.Context, _ options) error {
	if err := clearURNetAccount(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "已清除本地保存的 URnetwork 账号凭证。")
	return nil
}

// Keep unused flag import guard clean if flags helpers change.
var _ = (*flag.FlagSet)(nil)
