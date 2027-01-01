//go:build !windows

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
)

const (
	webTrafficWindow    = 60
	webMaxLogLines      = 800
	webTrimTarget       = 500
	webSnapshotLogLines = 120
)

type webLogEntry struct {
	TS    string `json:"ts"`
	Level int    `json:"lv"`
	Core  bool   `json:"core"`
	Stage bool   `json:"stage"`
	Text  string `json:"text"`
}

type webProbeResult struct {
	State  string `json:"state"`
	MS     int64  `json:"ms"`
	Bps    int64  `json:"bps"`
	Err    string `json:"err,omitempty"`
	Class  string `json:"classLabel,omitempty"`
	Purity string `json:"purityLabel,omitempty"`
}

type webPurityResult struct {
	IP         string `json:"ip"`
	ASN        int    `json:"asn,omitempty"`
	Org        string `json:"org,omitempty"`
	Type       string `json:"type,omitempty"`
	FraudScore int    `json:"fraudScore,omitempty"`
	RiskLabel  string `json:"riskLabel,omitempty"`
	CheckedAt  string `json:"checkedAt"`
}

type webController struct {
	mu sync.RWMutex

	ctx    context.Context
	cancel context.CancelFunc
	opts   options

	token      string
	listenAddr string
	baseURL    string
	readyOut   io.Writer
	quitOnce   sync.Once
	quitCh     chan struct{}
	srv        *http.Server

	set           clientSettings
	status        clientState
	control       controlState
	account       account
	hasAccount    bool
	connected     bool
	connecting    bool
	disconnecting bool
	working       bool
	setDirty      bool
	connectedAt   time.Time
	stage         string
	stageLabel    string
	lastErr       string
	lanIP         string

	// Traffic metrics
	downBps     int64
	upBps       int64
	downTotal   int64
	upTotal     int64
	downHistory []*int64
	upHistory   []*int64

	// Core & Geo
	coreVersion string
	coreReady   bool
	coreBusy    bool
	geoReady    bool
	geoBusy     bool
	capab       map[string]bool

	// Endpoints
	epBusy    bool
	epScanAt  time.Time
	epFresh   bool
	endpoints []cachedEndpoint

	// Subscriptions
	subBusy      bool
	subDelayBusy bool

	// VPN Gate
	vgAuto      webVPNGateRefresh
	vgBusy      bool
	vgProbeBusy bool
	vgNote      string
	vgNodes     []vpnGateNode
	vgCountries []vpnGateCountry
	vgProbes    map[string]webProbeResult
	vgFetchedAt time.Time
	vgSource    string

	// Psiphon
	psiphonOK           bool
	psiphonBinaryReady  bool
	psiphonConfigReady  bool
	psiphonDownloadBusy bool
	psiphonNote         string
	psiphonExe          string
	psiphonConfig       string
	psiphonRegions      []string

	// Proton VPN
	protonBusy    bool
	protonNote    string
	protonAcct    *protonAccount
	protonServers []protonServer

	// Update / Purity / Control / Logs
	pingBusy    atomic.Bool
	updBusy     bool
	updLatest   string
	updHasNew   bool
	updErr      string
	controlBusy bool
	purityBusy  bool
	purityRes   *webPurityResult
	logs        []webLogEntry

	connectCancel context.CancelFunc
	vgConnectDone chan struct{}
	vgProbeCancel context.CancelFunc

	subsMu      sync.Mutex
	subscribers map[chan string]struct{}
	broadcastQ  chan struct{}
	tickQ       chan struct{}
}

func runWebGUI(ctx context.Context, opts options) error {
	guiSessionActive.Store(true)
	readyOut := os.Stdout
	redirectLogs()
	logStartupDiagnostics()

	if !opts.webNoOpen && !opts.webBackground {
		if !claimSingleInstance() {
			return nil
		}
		defer releaseSingleInstance()
	} else if opts.webBackground {
		if !claimSingleInstance() {
			return nil
		}
		defer releaseSingleInstance()
	}

	if exe, err := os.Executable(); err == nil {
		cleanupUpdateLeftovers(exe)
	}

	sigCtx, stopSig := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSig()

	ctrl, err := newWebController(sigCtx, opts)
	if err != nil {
		return err
	}
	ctrl.readyOut = readyOut
	if err := ctrl.start(); err != nil {
		return err
	}
	defer ctrl.shutdown()

	select {
	case <-sigCtx.Done():
	case <-ctrl.quitCh:
	}
	return nil
}

func newWebController(ctx context.Context, opts options) (*webController, error) {
	cctx, cancel := context.WithCancel(ctx)
	tok, err := generateWebToken()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("generate session token: %w", err)
	}

	c := &webController{
		ctx:         cctx,
		cancel:      cancel,
		opts:        opts,
		token:       tok,
		quitCh:      make(chan struct{}),
		capab:       map[string]bool{},
		vgProbes:    map[string]webProbeResult{},
		subscribers: map[chan string]struct{}{},
		broadcastQ:  make(chan struct{}, 1),
		tickQ:       make(chan struct{}, 1),
	}

	c.initFromDisk()
	return c, nil
}

func (c *webController) initFromDisk() {
	c.set = loadSettings()
	if c.opts.mixedPort > 0 && c.opts.mixedPort != 7891 {
		c.set.MixedPort = c.opts.mixedPort
	}

	port := c.set.MixedPort
	if port <= 0 {
		port = core.DefaultMixedPort
	}
	if healProxyIfStaleWeb(port) {
		c.addLog(fmt.Sprintf("已清理上次退出残留的系统代理 (127.0.0.1:%d)", port), 0, false, false)
	}
	if st, err := loadState(); err != nil || !st.Connected {
		restoreHostDNS()
	}

	c.set.AutoStart = autoStartEnabled()
	if c.set.ensureControlCode() {
		if err := saveSettings(c.set); err != nil {
			c.addLog("设置保存失败: "+err.Error(), 2, false, false)
		}
	}

	c.control = loadControlState()
	c.control.Code = c.set.ControlCode

	if ap, err := accountPath(); err == nil {
		if acct, aerr := loadAccount(ap); aerr == nil {
			c.account = acct
			c.hasAccount = true
		}
	}

	c.refreshEndpointsLocked()
	c.loadVPNGateCacheLocked()
	c.loadPsiphonStateLocked()
	c.loadProtonLocalLocked()
	c.geoReady = geoDataReady()
	c.lanIP = detectLANIPv4()

	if st, err := loadState(); err == nil {
		if st.Connected {
			alive := st.CorePID > 0 && processAlive(st.CorePID)
			if !alive && st.APIPort > 0 {
				if _, _, terr := core.Traffic(st.APIPort); terr == nil {
					alive = true
				}
			}
			if !alive {
				st.Connected = false
				st.ExitIP, st.Country, st.Colo, st.NodeCity = "", "", "", ""
				st.ExitPurity = nil
				st.CorePID, st.PsiphonPID = 0, 0
				_ = saveState(st)
				restoreHostProxy(st)
				restoreHostDNS()
			}
		}
		c.status = st
		c.connected = st.Connected
		if st.Connected && st.StartedAt != "" {
			if t, perr := time.Parse(time.RFC3339, st.StartedAt); perr == nil {
				c.connectedAt = t
			} else {
				c.connectedAt = time.Now()
			}
		}
	}
}

func (c *webController) start() error {
	addr, err := normalizeWebListenAddr(c.opts.webListen)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen web gui on %s: %w", addr, err)
	}
	c.listenAddr = ln.Addr().String()
	c.baseURL = "http://" + c.listenAddr
	tokenURL := c.baseURL + "/?token=" + c.token

	mux := http.NewServeMux()
	c.registerRoutes(mux)

	c.srv = &http.Server{
		Handler:           c.securityMiddleware(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	writeRunningUIURL(tokenURL)
	if c.opts.webNoOpen && c.readyOut != nil {
		_, _ = fmt.Fprintf(c.readyOut, "XEHN_READY %s\n", tokenURL)
	}
	fmt.Printf("XEHN Web UI listening at %s\n", tokenURL)
	c.addLog("Web UI 就绪: "+c.baseURL, 0, false, false)

	go c.ssePump()
	go func() {
		if err := c.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			c.mu.Lock()
			c.addLog("Web 服务异常: "+err.Error(), 2, false, false)
			c.mu.Unlock()
		}
	}()

	go c.pollLoop()
	go c.guardLogLoop()
	go c.vpnGateRefreshLoop()
	go c.probeCoreAsync()
	go c.checkControlAsync(false)

	if !c.opts.webNoOpen && !c.opts.webBackground {
		go openWebUIWindow(tokenURL)
	}
	if c.set.AutoConnect && !c.connected {
		go c.startConnect()
	} else {
		c.refreshVPNGate(false)
	}

	return nil
}

func (c *webController) shutdown() {
	c.quitOnce.Do(func() {
		close(c.quitCh)
	})
	clearRunningUIURL()

	// Tear down active tunnel cleanly if connected so macOS network/DNS proxy never remains dangling.
	c.mu.Lock()
	c.interruptVPNGateRefreshLocked()
	c.disconnecting = true
	if c.connectCancel != nil {
		c.connectCancel()
	}
	wasConnected := c.connected
	done := c.vgConnectDone
	mixPort := c.set.MixedPort
	c.mu.Unlock()
	if done != nil {
		<-done
	} else if wasConnected {
		if mixPort <= 0 {
			mixPort = core.DefaultMixedPort
		}
		_ = runDisconnectCmd(context.Background(), options{mixedPort: mixPort})
	}

	c.cancel()
	if c.srv != nil {
		shCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = c.srv.Shutdown(shCtx)
		cancel()
	}

	c.subsMu.Lock()
	for ch := range c.subscribers {
		close(ch)
		delete(c.subscribers, ch)
	}
	c.subsMu.Unlock()
}

func (c *webController) pollLoop() {
	t := time.NewTimer(0)
	defer t.Stop()
	tick := 0
	deadWarned := false
	var lastStateMod time.Time
	var lastStatePath string
	if sp, err := statePath(); err == nil {
		lastStatePath = sp
	}
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-t.C:
		}
		tick++

		c.mu.RLock()
		apiPort := c.status.APIPort
		mixPort := c.status.MixedPort
		family := c.status.Family
		corePID := c.status.CorePID
		wasConn := c.connected
		working := c.working
		autoRepair := c.set.AutoRepair
		c.mu.RUnlock()

		stateChanged := false
		shouldReadState := tick == 1 || lastStatePath == ""
		if !shouldReadState {
			if fi, serr := os.Stat(lastStatePath); serr == nil {
				if !fi.ModTime().Equal(lastStateMod) {
					lastStateMod = fi.ModTime()
					shouldReadState = true
				}
			}
		}
		if shouldReadState {
			if st, err := loadState(); err == nil {
				c.mu.Lock()
				if c.status.Connected != st.Connected || c.status.ExitIP != st.ExitIP || c.status.Country != st.Country || c.status.Endpoint != st.Endpoint || c.status.CorePID != st.CorePID {
					stateChanged = true
				}
				prevLat := c.status.TunLatMS
				c.status = st
				if st.TunLatMS <= 0 && prevLat > 0 && st.Connected {
					c.status.TunLatMS = prevLat
				}
				if !working {
					if c.connected != st.Connected {
						stateChanged = true
					}
					c.connected = st.Connected
					if st.Connected && c.connectedAt.IsZero() {
						if pt, perr := time.Parse(time.RFC3339, st.StartedAt); perr == nil {
							c.connectedAt = pt
						} else {
							c.connectedAt = time.Now()
						}
					} else if !st.Connected {
						c.connectedAt = time.Time{}
					}
				}
				apiPort = st.APIPort
				mixPort = st.MixedPort
				family = st.Family
				corePID = st.CorePID
				wasConn = c.connected
				c.mu.Unlock()
			}
		}

		if wasConn && apiPort > 0 {
			up, down, err := core.Traffic(apiPort)
			c.mu.Lock()
			stForRestore := c.status
			if err == nil {
				deadWarned = false
				c.upBps = up
				c.downBps = down
				c.upTotal += up
				c.downTotal += down
				uVal, dVal := up, down
				c.upHistory = appendTrafficSample(c.upHistory, &uVal)
				c.downHistory = appendTrafficSample(c.downHistory, &dVal)
			} else {
				c.upBps = 0
				c.downBps = 0
				c.upHistory = appendTrafficSample(c.upHistory, nil)
				c.downHistory = appendTrafficSample(c.downHistory, nil)
			}
			c.mu.Unlock()

			if err != nil && !working && corePID > 0 && !processAlive(corePID) {
				if !autoRepair {
					restoreHostProxy(stForRestore)
					restoreHostDNS()
					stForRestore.Connected = false
					stForRestore.CorePID = 0
					stForRestore.PsiphonPID = 0
					_ = saveState(stForRestore)
					c.mu.Lock()
					c.status = stForRestore
					c.connected = false
					c.connectedAt = time.Time{}
					c.upBps = 0
					c.downBps = 0
					c.addLog("内核进程已异常退出，已自动恢复系统代理", 2, false, true)
					stateChanged = true
					c.mu.Unlock()
					deadWarned = false
				} else if !deadWarned {
					deadWarned = true
					c.logAsync("检测到内核进程已退出，等待守护进程自动恢复…", 1, false, true)
				}
			} else if err == nil && mixPort > 0 {
				c.mu.RLock()
				curLat := c.status.TunLatMS
				c.mu.RUnlock()
				if curLat <= 0 || tick%10 == 0 {
					c.probeExitLatencyAsync(mixPort)
				}
				if tick%45 == 0 || (tick%15 == 0 && func() bool {
					guardAlive := guardRunning()
					c.mu.RLock()
					noExitIP := c.status.ExitIP == ""
					c.mu.RUnlock()
					return !guardAlive || noExitIP
				}()) {
					if probe, perr := fetchSessionProbe(mixPort, family); perr == nil {
						c.mu.Lock()
						if probe.ExitIP != "" {
							c.status.ExitIP = probe.ExitIP
						}
						if probe.Country != "" {
							c.status.Country = probe.Country
						}
						if probe.Colo != "" {
							c.status.Colo = probe.Colo
						}
						if probe.NodeCity != "" {
							c.status.NodeCity = probe.NodeCity
						}
						stateChanged = true
						c.mu.Unlock()
					}
				}
			}
		} else {
			deadWarned = false
			c.mu.Lock()
			c.upBps = 0
			c.downBps = 0
			c.status.TunLatMS = 0
			c.mu.Unlock()
		}

		c.mu.RLock()
		active := c.connected || c.connecting || c.disconnecting || c.working
		c.mu.RUnlock()
		if stateChanged {
			c.notifyChanged()
		} else if active {
			c.notifyTick()
		}
		if active {
			t.Reset(2 * time.Second)
		} else {
			if tick%12 == 0 {
				debug.FreeOSMemory()
			}
			// An idle window does not need frequent disk/state polls.
			t.Reset(5 * time.Second)
		}
	}
}

func (c *webController) guardLogLoop() {
	home, err := appDir()
	if err != nil {
		return
	}
	path := filepath.Join(home, "xehn.log")
	var offset int64
	if fi, serr := os.Stat(path); serr == nil {
		offset = fi.Size()
	}
	t := time.NewTicker(4 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-t.C:
		}
		fi, serr := os.Stat(path)
		if serr != nil {
			continue
		}
		if fi.Size() < offset {
			offset = 0
		}
		if fi.Size() == offset {
			continue
		}
		f, oerr := os.Open(path)
		if oerr != nil {
			continue
		}
		if _, serr := f.Seek(offset, io.SeekStart); serr != nil {
			_ = f.Close()
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(f, 1<<20))
		_ = f.Close()
		end := bytes.LastIndexByte(data, '\n')
		if end < 0 {
			continue
		}
		offset += int64(end + 1)
		for _, line := range strings.Split(string(data[:end+1]), "\n") {
			line = strings.TrimRight(line, "\r")
			i := strings.Index(line, "[guard]")
			if i < 0 {
				continue
			}
			txt := strings.TrimSpace(line[i+len("[guard]"):])
			if txt == "" {
				continue
			}
			lv := 0
			if strings.Contains(txt, "失败") || strings.Contains(txt, "断开") ||
				strings.Contains(txt, "无法") || strings.Contains(txt, "结束会话") {
				lv = 2
			}
			c.logAsync("守护："+txt, lv, false, true)
		}
	}
}

func appendTrafficSample(hist []*int64, val *int64) []*int64 {
	if len(hist) < webTrafficWindow {
		pad := make([]*int64, webTrafficWindow-len(hist)-1)
		hist = append(pad, hist...)
	}
	out := append(hist, val)
	if len(out) > webTrafficWindow {
		out = out[len(out)-webTrafficWindow:]
	}
	return out
}

func (c *webController) notifyChanged() {
	select {
	case c.broadcastQ <- struct{}{}:
	default:
	}
}

func (c *webController) notifyTick() {
	select {
	case c.tickQ <- struct{}{}:
	default:
	}
}

func (c *webController) tickPayload() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var connAtMs int64
	if c.connected && !c.connectedAt.IsZero() {
		connAtMs = c.connectedAt.UnixMilli()
	}
	return json.Marshal(map[string]any{
		"downBps":     c.downBps,
		"upBps":       c.upBps,
		"downTotal":   c.downTotal,
		"upTotal":     c.upTotal,
		"downHistory": c.downHistory,
		"upHistory":   c.upHistory,
		"exitPingMS":  c.status.TunLatMS,
		"connectedAt": connAtMs,
	})
}

func (c *webController) hasSubscribers() bool {
	c.subsMu.Lock()
	n := len(c.subscribers)
	c.subsMu.Unlock()
	return n > 0
}

func (c *webController) broadcastFrame(frame string) {
	c.subsMu.Lock()
	for ch := range c.subscribers {
		select {
		case ch <- frame:
		default:
		}
	}
	c.subsMu.Unlock()
}

func (c *webController) ssePump() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.broadcastQ:
			if !c.hasSubscribers() {
				continue
			}
			payload, err := json.Marshal(c.snapshot())
			if err != nil {
				continue
			}
			c.broadcastFrame("event: state\ndata: " + string(payload) + "\n\n")
		case <-c.tickQ:
			if !c.hasSubscribers() {
				continue
			}
			payload, err := c.tickPayload()
			if err != nil {
				continue
			}
			c.broadcastFrame("event: tick\ndata: " + string(payload) + "\n\n")
		}
	}
}

func (c *webController) addLog(text string, lv int, isCore, isStage bool) {
	c.logs = append(c.logs, webLogEntry{
		TS:    time.Now().Format("15:04:05"),
		Level: lv,
		Core:  isCore,
		Stage: isStage,
		Text:  text,
	})
	if len(c.logs) > webMaxLogLines {
		c.logs = append([]webLogEntry(nil), c.logs[len(c.logs)-webTrimTarget:]...)
	}
}

func (c *webController) logAsync(text string, lv int, isCore, isStage bool) {
	c.mu.Lock()
	c.addLog(text, lv, isCore, isStage)
	c.mu.Unlock()
	c.notifyChanged()
}

func (c *webController) refreshEndpointsLocked() {
	proto := c.set.Proto
	if proto == "" {
		proto = protoAWG
	}
	cs, ok := cachedScanFor(proto, scanFamilyV6())
	if !ok || len(cs.Results) == 0 {
		c.endpoints = nil
		c.epScanAt = time.Time{}
		c.epFresh = false
		return
	}
	c.endpoints = cs.Results
	c.epScanAt = cs.At
	c.epFresh = time.Since(cs.At) < scanTTL
}

func (c *webController) loadVPNGateCacheLocked() {
	nodes, fetchedAt, source := loadVPNGateCacheWithMeta()
	r11AttachPurityLabels(nodes)
	c.vgNodes = nodes
	c.vgCountries = vpnGateCountries(nodes)
	c.vgFetchedAt = fetchedAt
	c.vgSource = source
}

func (c *webController) loadPsiphonStateLocked() {
	dir, err := coreDir()
	binaryReady := false
	configReady := false
	exePath := ""
	configPath := ""
	if err == nil {
		syncBundledResources(dir)
		opts := defaultConnectOptions(protoAWG, false, false)
		if exe, eerr := resolvePsiphonExe(opts, dir); eerr == nil {
			exePath = exe
			binaryReady = true
		}
		if cfg, cerr := resolvePsiphonClientConfig(dir); cerr == nil {
			configPath = cfg
			configReady = true
		}
	}
	c.psiphonBinaryReady = binaryReady
	c.psiphonConfigReady = configReady
	c.psiphonOK = binaryReady && configReady
	c.psiphonExe = exePath
	c.psiphonConfig = configPath
	if dir != "" {
		refreshPsiphonRegionsFromDataStore(filepath.Join(dir, "psiphon-data"))
	}
	c.psiphonRegions = effectivePsiphonRegions()
}

func (c *webController) loadProtonLocalLocked() {
	if acct, err := loadProtonAccount(); err == nil {
		c.protonAcct = acct
	} else {
		c.protonAcct = nil
	}
	if srvs, _ := loadProtonServersCache(); len(srvs) > 0 {
		c.protonServers = srvs
	}
}

func (c *webController) probeCoreAsync() {
	dir, err := coreDir()
	if err != nil {
		return
	}
	bin := core.CoreInDir(dir)
	fi, serr := os.Stat(bin)
	if serr != nil || fi.IsDir() || fi.Size() < 1<<20 {
		c.mu.Lock()
		c.coreReady = false
		c.coreVersion = ""
		c.geoReady = geoDataReady()
		c.mu.Unlock()
		c.notifyChanged()
		return
	}
	ver, sup, perr := probeCoreCapabilities(bin, dir)
	c.mu.Lock()
	c.coreReady = perr == nil
	if ver != "" {
		c.coreVersion = ver
	}
	if sup != nil {
		c.capab = sup
	}
	c.geoReady = geoDataReady()
	if perr != nil {
		c.addLog("Core 能力探测失败: "+perr.Error(), 2, false, false)
	} else {
		c.addLog("Core "+ver+" 就绪", 0, false, false)
	}
	c.mu.Unlock()
	c.notifyChanged()
}

func (c *webController) checkControlAsync(manual bool) {
	c.mu.Lock()
	if c.controlBusy {
		c.mu.Unlock()
		return
	}
	c.controlBusy = true
	code := c.set.ControlCode
	prev := c.control
	c.mu.Unlock()
	c.notifyChanged()

	st := evaluateControl(c.ctx, code, prev)
	_ = saveControlState(st)

	c.mu.Lock()
	c.controlBusy = false
	c.control = st
	if st.Stopped {
		c.addLog("远程控制：本机控制码已被停用", 2, false, false)
	} else if manual {
		if st.Reached {
			c.addLog("远程控制：控制码正常", 0, false, false)
		} else {
			c.addLog("远程控制：停用名单不可达，沿用上次结果", 1, false, false)
		}
	}
	shouldDisconnect := st.Stopped && c.connected && !c.working
	c.mu.Unlock()
	c.notifyChanged()

	if shouldDisconnect {
		go c.startDisconnect()
	}
}

func (c *webController) startConnect() {
	c.mu.Lock()
	if c.connecting || c.working || c.disconnecting {
		c.mu.Unlock()
		return
	}
	if c.control.Stopped {
		c.addLog("远程控制：客户端已停用，无法连接", 2, false, true)
		c.mu.Unlock()
		c.notifyChanged()
		return
	}
	c.interruptVPNGateRefreshLocked()
	c.connecting = true
	c.working = true
	c.lastErr = ""
	c.setDirty = false
	c.stage = "core"
	c.stageLabel = "正在初始化连接…"
	setSnap := c.set
	ctx, cancel := context.WithCancel(c.ctx)
	c.connectCancel = cancel
	if setSnap.OpenVPN {
		c.vgConnectDone = make(chan struct{})
	}
	c.mu.Unlock()
	c.notifyChanged()

	o := defaultConnectOptions(setSnap.Proto, setSnap.CaptureMode == captureTun, setSnap.Rescan)
	setSnap.apply(&o)
	o.pick = setSnap.Pin
	switch {
	case setSnap.OpenVPN:
		o.openvpnMode = true
		o.requestVPNGateRefresh = c.requestVPNGateRefresh
		o.openvpnRegion = setSnap.OpenVPNRegion
		o.openvpnNodePin = setSnap.OpenVPNNode
	case setSnap.Proton:
		o.protonMode = true
		o.protonRegion = setSnap.ProtonRegion
		o.protonServerID = setSnap.ProtonServerID
	case setSnap.Psiphon:
		o.psiphonMode = true
		o.psiphonRegion = setSnap.PsiphonRegion
	}
	if setSnap.Proto == protoWWarp {
		o.outerProto = setSnap.OuterProto
		o.innerProto = setSnap.InnerProto
	}

	o.coreLog = newWebCoreLogWriter(c)

	go func() {
		defer cancel()
		connectStage = func(stage string) {
			c.mu.Lock()
			c.stage = stage
			c.stageLabel = stage
			c.addLog(stage, 0, false, true)
			c.mu.Unlock()
			c.notifyChanged()
		}
		err := runConnectCmd(ctx, o)
		connectStage = nil

		// Treat a click during the final proxy commit as cancellation. Keep
		// ownership until cleanup is complete, before any subsequent connect.
		c.mu.Lock()
		if o.openvpnMode && ctx.Err() != nil {
			err = ctx.Err()
		}
		if errors.Is(err, context.Canceled) {
			c.mu.Unlock()
			if dir, derr := coreDir(); derr == nil {
				_ = core.KillStaleCores(core.CoreInDir(dir))
			}
			_ = runDisconnectCmd(context.Background(), options{mixedPort: o.mixedPort})
			c.mu.Lock()
		}
		if c.vgConnectDone != nil {
			close(c.vgConnectDone)
			c.vgConnectDone = nil
		}
		c.connectCancel = nil
		c.connecting = false
		c.working = false
		c.stage = ""
		c.stageLabel = ""
		if err != nil {
			if errors.Is(err, context.Canceled) {
				c.connected = false
				c.addLog("已取消连接", 0, false, true)
			} else {
				c.connected = false
				c.lastErr = err.Error()
				c.addLog("连接失败: "+err.Error(), 2, false, true)
			}
		} else {
			c.connected = true
			c.connectedAt = time.Now()
			c.downTotal = 0
			c.upTotal = 0
			c.downHistory = nil
			c.upHistory = nil
			c.addLog("已连接", 0, false, true)
		}
		if st, lerr := loadState(); lerr == nil {
			c.status = st
		}
		if o.openvpnMode && !c.vgBusy && !c.vgProbeBusy {
			if nodes, fetched, source := loadVPNGateCacheWithMeta(); fetched.After(c.vgFetchedAt) {
				r11AttachPurityLabels(nodes)
				c.vgNodes, c.vgCountries = nodes, vpnGateCountries(nodes)
				c.vgFetchedAt, c.vgSource = fetched, source
			}
		}
		if err == nil && o.psiphonMode {
			c.loadPsiphonStateLocked()
		}
		mixPortAfter := c.status.MixedPort
		connAfter := c.connected
		c.mu.Unlock()
		c.notifyChanged()
		if connAfter && mixPortAfter > 0 {
			c.probeExitLatencyAsync(mixPortAfter)
		}

		if o.openvpnMode {
			c.refreshVPNGate(false)
		}
	}()
}

func (c *webController) startDisconnect() {
	c.mu.Lock()
	if c.connectCancel != nil {
		c.connectCancel()
	}
	if done := c.vgConnectDone; done != nil {
		c.mu.Unlock()
		<-done
		return
	}
	if c.disconnecting {
		c.mu.Unlock()
		return
	}
	c.interruptVPNGateRefreshLocked()
	c.disconnecting = true
	c.working = true
	c.stageLabel = "正在断开连接…"
	mixPort := c.set.MixedPort
	if mixPort <= 0 {
		mixPort = core.DefaultMixedPort
	}
	c.mu.Unlock()
	c.notifyChanged()

	err := runDisconnectCmd(context.Background(), options{mixedPort: mixPort})

	c.mu.Lock()
	c.disconnecting = false
	c.working = false
	c.connected = false
	c.connectedAt = time.Time{}
	c.stage = ""
	c.stageLabel = ""
	if err != nil {
		c.addLog("断开清理失败: "+err.Error(), 2, false, true)
	} else {
		c.addLog("已断开连接并恢复网络设置", 0, false, true)
	}
	if st, lerr := loadState(); lerr == nil {
		c.status = st
	}
	c.mu.Unlock()
	c.notifyChanged()
	c.refreshVPNGate(false)
}

func generateWebToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func normalizeWebListenAddr(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "127.0.0.1:0", nil
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return "", fmt.Errorf("invalid listen address %q: %w", raw, err)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	if !isLoopbackHost(host) {
		return "", fmt.Errorf("refusing non-loopback listen host %q", host)
	}
	return net.JoinHostPort(host, port), nil
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(host)
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return ip.IsLoopback()
	}
	return false
}

func (c *webController) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host == "" || !isLoopbackHost(host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
			u, err := url.Parse(orig)
			if err != nil || !isLoopbackHost(u.Hostname()) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			if _, lp, lerr := net.SplitHostPort(c.listenAddr); lerr == nil && u.Port() != "" && u.Port() != lp {
				http.Error(w, "forbidden origin port", http.StatusForbidden)
				return
			}
		}
		if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs == "cross-site" {
			http.Error(w, "cross-site forbidden", http.StatusForbidden)
			return
		}

		// Token exchange on root page load
		if r.URL.Path == "/" {
			if qTok := r.URL.Query().Get("token"); qTok != "" {
				if subtle.ConstantTimeCompare([]byte(qTok), []byte(c.token)) == 1 {
					http.SetCookie(w, &http.Cookie{
						Name:     "xehn_sid",
						Value:    c.token,
						Path:     "/",
						HttpOnly: true,
						SameSite: http.SameSiteStrictMode,
					})
					target := "/"
					q := r.URL.Query()
					q.Del("token")
					if enc := q.Encode(); enc != "" {
						target = "/?" + enc
					}
					http.Redirect(w, r, target, http.StatusFound)
					return
				}
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}

		if !c.isAuthorized(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (c *webController) isAuthorized(r *http.Request) bool {
	if ck, err := r.Cookie("xehn_sid"); err == nil {
		if subtle.ConstantTimeCompare([]byte(ck.Value), []byte(c.token)) == 1 {
			return true
		}
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(auth, "Bearer ") {
		tok := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		if subtle.ConstantTimeCompare([]byte(tok), []byte(c.token)) == 1 {
			return true
		}
	}
	if qTok := r.URL.Query().Get("token"); qTok != "" {
		if subtle.ConstantTimeCompare([]byte(qTok), []byte(c.token)) == 1 {
			return true
		}
	}
	return false
}

func serveWebUIStatic(w http.ResponseWriter, r *http.Request) {
	sub, err := fs.Sub(webUIFS, "webui")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	data, rerr := fs.ReadFile(sub, p)
	if rerr != nil {
		http.NotFound(w, r)
		return
	}
	if ct := webMimeType(p); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func webMimeType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "application/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".ttf":
		return "font/ttf"
	case ".json":
		return "application/json; charset=utf-8"
	case ".txt", ".md":
		return "text/plain; charset=utf-8"
	default:
		return mime.TypeByExtension(filepath.Ext(path))
	}
}

func parseCoreLineUnix(line string) (int, string) {
	lv := 0
	for _, k := range []string{"level=warning", "level=warn"} {
		if strings.Contains(line, k) {
			lv = 1
		}
	}
	for _, k := range []string{"level=error", "level=fatal"} {
		if strings.Contains(line, k) {
			lv = 2
		}
	}
	if idx := strings.Index(line, `msg="`); idx >= 0 {
		rest := line[idx+5:]
		if end := strings.IndexByte(rest, '"'); end >= 0 {
			return lv, rest[:end]
		}
	}
	return lv, line
}

func detectLANIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok {
				if v4 := ipnet.IP.To4(); v4 != nil && !v4.IsLoopback() && !v4.IsLinkLocalUnicast() {
					return v4.String()
				}
			}
		}
	}
	return ""
}

func healStaleWebProxy(port int) bool {
	if port <= 0 {
		port = core.DefaultMixedPort
	}
	if !core.SystemProxyEnabledAt(port) {
		return false
	}
	if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond); err == nil {
		_ = conn.Close()
		return false
	}
	return core.ClearSystemProxy() == nil
}

func healProxyIfStaleWeb(port int) bool {
	if !core.SystemProxyEnabledAt(port) {
		return false
	}
	if cDir, err := coreDir(); err == nil {
		_ = core.KillStaleCores(core.CoreInDir(cDir))
	}
	return healStaleWebProxy(port)
}

const maxWebCoreLogBuf = 64 * 1024

type webCoreLogWriter struct {
	c   *webController
	mu  sync.Mutex
	buf []byte
}

func newWebCoreLogWriter(c *webController) *webCoreLogWriter {
	return &webCoreLogWriter{c: c}
}

func (w *webCoreLogWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if w == nil {
		return len(p), nil
	}
	w.mu.Lock()
	if w.c != nil && w.c.ctx != nil && w.c.ctx.Err() != nil {
		w.buf = w.buf[:0]
		w.mu.Unlock()
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	var lines []string
	for {
		idx := bytes.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimSpace(strings.TrimRight(string(w.buf[:idx]), "\r"))
		if line != "" {
			lines = append(lines, line)
		}
		rem := len(w.buf) - (idx + 1)
		copy(w.buf, w.buf[idx+1:])
		w.buf = w.buf[:rem]
	}
	if len(w.buf) > maxWebCoreLogBuf {
		tailStart := len(w.buf) - maxWebCoreLogBuf
		copy(w.buf, w.buf[tailStart:])
		w.buf = w.buf[:maxWebCoreLogBuf]
	}
	w.mu.Unlock()

	if w.c != nil {
		for _, line := range lines {
			lv, msg := parseCoreLineUnix(line)
			w.c.logAsync(msg, lv, true, false)
		}
	}
	return len(p), nil
}

// Keep unused imports or atomic clean across build tags.
var _ = runtime.GOOS
var _ atomic.Bool

// probeExitLatencyAsync measures live HTTP RTT through the active local mixed
// proxy so the Home page latency card updates promptly instead of staying on
// "检测中…".
func (c *webController) probeExitLatencyAsync(mixPort int) {
	if mixPort <= 0 || !c.pingBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer c.pingBusy.Store(false)
		proxyURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixPort))
		if err != nil {
			return
		}
		tr := &http.Transport{
			Proxy:             http.ProxyURL(proxyURL),
			DisableKeepAlives: true,
			DialContext: (&net.Dialer{
				Timeout: 3500 * time.Millisecond,
			}).DialContext,
		}
		defer tr.CloseIdleConnections()
		cli := &http.Client{Transport: tr, Timeout: 4 * time.Second}

		targets := []string{
			"http://www.gstatic.com/generate_204",
			"http://cp.cloudflare.com/generate_204",
		}
		for _, target := range targets {
			pctx, cancel := context.WithTimeout(c.ctx, 4*time.Second)
			req, rerr := http.NewRequestWithContext(pctx, http.MethodGet, target, nil)
			if rerr != nil {
				cancel()
				continue
			}
			req.Header.Set("User-Agent", "XEHN-Ping/1.0")
			t0 := time.Now()
			resp, derr := cli.Do(req)
			ms := time.Since(t0).Milliseconds()
			if resp != nil && resp.Body != nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
				_ = resp.Body.Close()
			}
			cancel()
			if derr == nil && resp != nil && resp.StatusCode >= 200 && resp.StatusCode < 400 {
				if ms < 1 {
					ms = 1
				}
				c.mu.Lock()
				if c.connected {
					c.status.TunLatMS = ms
				}
				c.mu.Unlock()
				c.notifyTick()
				return
			}
		}
	}()
}
