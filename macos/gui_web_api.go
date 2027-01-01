//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
)

func (c *webController) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		serveWebUIStatic(w, r)
	})
	mux.HandleFunc("/api/state", c.handleState)
	mux.HandleFunc("/api/events", c.handleEvents)
	mux.HandleFunc("/api/connect", c.handleConnect)
	mux.HandleFunc("/api/disconnect", c.handleDisconnect)
	mux.HandleFunc("/api/reconnect", c.handleReconnect)
	mux.HandleFunc("/api/retry-proxy", c.handleRetryProxy)
	mux.HandleFunc("/api/fix-tun", c.handleFixTun)
	mux.HandleFunc("/api/elevate", c.handleElevate)
	mux.HandleFunc("/api/settings", c.handleSettings)
	mux.HandleFunc("/api/account/register", c.handleRegisterAccount)
	mux.HandleFunc("/api/endpoints/scan", c.handleScanEndpoints)
	mux.HandleFunc("/api/endpoints/pin", c.handlePinEndpoint)
	mux.HandleFunc("/api/endpoints/star", c.handleStarEndpoint)
	mux.HandleFunc("/api/subs/import", c.handleImportSub)
	mux.HandleFunc("/api/subs/refresh", c.handleRefreshSubs)
	mux.HandleFunc("/api/subs/delay-test", c.handleDelayTestSubs)
	mux.HandleFunc("/api/subs/auto-select", c.handleAutoSelectSub)
	mux.HandleFunc("/api/subs/select", c.handleSelectSub)
	mux.HandleFunc("/api/subs/star", c.handleStarSub)
	mux.HandleFunc("/api/subs/", c.handleSubByID)
	mux.HandleFunc("/api/vpngate/refresh", c.handleVPNGateRefresh)
	mux.HandleFunc("/api/vpngate/probe", c.handleVPNGateProbe)
	mux.HandleFunc("/api/vpngate/select", c.handleVPNGateSelect)
	mux.HandleFunc("/api/proton/login", c.handleProtonLogin)
	mux.HandleFunc("/api/proton/guest", c.handleProtonGuestLogin)
	mux.HandleFunc("/api/proton/import-wg", c.handleProtonImportWG)
	mux.HandleFunc("/api/proton/logout", c.handleProtonLogout)
	mux.HandleFunc("/api/proton/refresh", c.handleProtonRefresh)
	mux.HandleFunc("/api/core/probe", c.handleCoreProbe)
	mux.HandleFunc("/api/core/download", c.handleCoreDownload)
	mux.HandleFunc("/api/geo/download", c.handleGeoDownload)
	mux.HandleFunc("/api/update/check", c.handleUpdateCheck)
	mux.HandleFunc("/api/update/apply", c.handleUpdateApply)
	mux.HandleFunc("/api/control/check", c.handleControlCheck)
	mux.HandleFunc("/api/purity/check", c.handlePurityCheck)
	mux.HandleFunc("/api/diagnostics", c.handleDiagnostics)
	mux.HandleFunc("/api/logs", c.handleLogsExport)
	mux.HandleFunc("/api/logs/clear", c.handleLogsClear)
	mux.HandleFunc("/api/psiphon/download", c.handlePsiphonDownload)
	mux.HandleFunc("/api/psiphon/config/download", c.handlePsiphonConfigDownload)
	mux.HandleFunc("/api/psiphon/config", c.handlePsiphonConfigUpload)
	mux.HandleFunc("/api/psiphon/refresh", c.handlePsiphonRefresh)
	mux.HandleFunc("/api/quit", c.handleQuit)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func (c *webController) writeOKState(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": c.snapshot()})
}

/* ============================================================================
 * JSON State Snapshot Serialization
 * ==========================================================================*/

type apiState struct {
	Version    string        `json:"version"`
	BuildStamp string        `json:"buildStamp"`
	Platform   string        `json:"platform"`
	Arch       string        `json:"arch"`
	Phase      string        `json:"phase"`
	Stage      string        `json:"stage"`
	StageLabel string        `json:"stageLabel"`
	Working    bool          `json:"working"`
	Error      string        `json:"error"`
	SetDirty   bool          `json:"setDirty"`
	Connected  int64         `json:"connectedAt"`
	Session    any           `json:"session"`
	Account    any           `json:"account"`
	Core       any           `json:"core"`
	Update     any           `json:"update"`
	Control    any           `json:"control"`
	Purity     any           `json:"purity"`
	Endpoints  any           `json:"endpoints"`
	Subs       any           `json:"subs"`
	VPNGate    any           `json:"vpngate"`
	Psiphon    any           `json:"psiphon"`
	Proton     any           `json:"proton"`
	Logs       []webLogEntry `json:"logs"`
	Settings   any           `json:"settings"`
}

func (c *webController) snapshot() apiState {
	c.mu.RLock()
	defer c.mu.RUnlock()

	phase := "disconnected"
	switch {
	case c.disconnecting:
		phase = "disconnecting"
	case c.connecting:
		phase = "connecting"
	case c.connected:
		phase = "connected"
	case c.lastErr != "":
		phase = "error"
	}

	var connAtMs int64
	if c.connected && !c.connectedAt.IsZero() {
		connAtMs = c.connectedAt.UnixMilli()
	}

	proto := c.set.Proto
	if proto == "" {
		proto = protoAWG
	}
	mixPort := c.set.MixedPort
	if mixPort <= 0 {
		mixPort = core.DefaultMixedPort
	}
	apiPort := c.status.APIPort
	if apiPort <= 0 {
		apiPort = 9090
	}

	cc := c.status.Country
	if c.status.OpenVPNMode && c.status.OpenVPNNode != nil && c.status.OpenVPNNode.CountryShort != "" {
		cc = strings.ToUpper(c.status.OpenVPNNode.CountryShort)
	} else if c.status.ProtonMode && c.status.ProtonCountry != "" {
		cc = strings.ToUpper(c.status.ProtonCountry)
	}

	starredMap := map[string]bool{}
	for _, s := range c.set.Starred {
		starredMap[s] = true
	}

	epItems := make([]map[string]any, 0, len(c.endpoints))
	for _, e := range c.endpoints {
		epItems = append(epItems, map[string]any{
			"endpoint":  e.Endpoint,
			"epPingMS":  e.EpPingMS,
			"tunPingMS": e.TunPingMS,
			"loss":      e.Loss,
			"colo":      e.Colo,
			"country":   e.Country,
			"starred":   starredMap[e.Endpoint],
		})
	}

	subCounts := map[string]int{}
	subNodes := make([]map[string]any, 0, len(c.set.CustomProxies))
	for _, n := range c.set.CustomProxies {
		subCounts[n.SubID]++
		srv, _ := n.Fields["server"].(string)
		subNodes = append(subNodes, map[string]any{
			"name":     n.Name,
			"type":     n.Type,
			"server":   srv,
			"subId":    n.SubID,
			"delayMs":  n.DelayMS,
			"delayErr": n.DelayErr,
			"cc":       n.CC,
			"starred":  starredMap[n.Name],
		})
	}
	subSources := make([]map[string]any, 0, len(c.set.SubSources))
	for _, s := range c.set.SubSources {
		subSources = append(subSources, map[string]any{
			"id":    s.ID,
			"name":  s.Name,
			"group": s.Group,
			"kind":  s.Kind,
			"url":   s.URL,
			"count": subCounts[s.ID],
		})
	}

	vgCountries := make([]map[string]any, 0, len(c.vgCountries))
	for _, co := range c.vgCountries {
		vgCountries = append(vgCountries, map[string]any{
			"code":  co.CC,
			"name":  co.Name,
			"count": co.Count,
		})
	}
	vgNodes := make([]map[string]any, 0, len(c.vgNodes))
	for _, n := range c.vgNodes {
		id := n.id()
		ping := n.LatencyMS
		if ping <= 0 {
			ping = n.ProbeMS
		}
		if ping <= 0 {
			ping = int64(n.PingMS)
		}
		cls := n.Class
		if cls == "" {
			cls = n.VerifiedClass
		}
		purityLbl := ""
		if pr, ok := c.vgProbes[id]; ok {
			if pr.MS > 0 {
				ping = pr.MS
			}
			if pr.Purity != "" {
				purityLbl = pr.Purity
			}
		}
		vgNodes = append(vgNodes, map[string]any{
			"id":          id,
			"ip":          n.IP,
			"host":        n.HostName,
			"cc":          n.CountryShort,
			"country":     n.CountryLong,
			"pingMs":      ping,
			"speed":       n.Speed,
			"classLabel":  cls,
			"purityLabel": purityLbl,
			"sourceLabel": vpnGateSourceLabel(n),
			"sourceDetail": vpnGateSourceDetail(n),
			"score":       n.Score,
		})
	}

	psRegs := []map[string]string{{"code": "", "name": "Auto"}}
	for _, r := range c.psiphonRegions {
		psRegs = append(psRegs, map[string]string{"code": r, "name": psiphonRegionLabel(r)})
	}

	protonRegions := protonRegionsFromServers(c.protonServers)
	protonSrvList := make([]map[string]any, 0, min(len(c.protonServers), 80))
	for _, s := range c.protonServers {
		if c.set.ProtonRegion != "" && !strings.EqualFold(s.ExitCountry, c.set.ProtonRegion) {
			continue
		}
		protonSrvList = append(protonSrvList, map[string]any{
			"id":          s.ID,
			"name":        s.Name,
			"exitCountry": s.ExitCountry,
			"city":        s.City,
			"tier":        s.Tier,
			"load":        s.Load,
			"entryIp":     s.EntryIP,
		})
		if len(protonSrvList) >= 80 {
			break
		}
	}
	protonMode := ""
	protonUser := ""
	protonIsGuest := false
	protonMaxTier := 0
	protonImported := ""
	if c.protonAcct != nil {
		protonMode = c.protonAcct.Mode
		protonUser = c.protonAcct.Username
		protonIsGuest = c.protonAcct.IsGuest
		protonMaxTier = c.protonAcct.MaxTier
		if c.protonAcct.ImportedWG != nil {
			protonImported = c.protonAcct.ImportedWG.ServerName
			if protonImported == "" {
				protonImported = c.protonAcct.ImportedWG.EntryIP
			}
		}
	}

	verdict := "ok"
	if c.control.Stopped {
		verdict = "stop"
	} else if !c.control.Reached && c.control.CheckedAt.IsZero() {
		verdict = "unchecked"
	}

	logStart := len(c.logs) - webSnapshotLogLines
	if logStart < 0 {
		logStart = 0
	}
	// Always retain recent session/stage logs even if core output filled the latest window.
	var logsCopy []webLogEntry
	if logStart > 0 {
		var earlierStages []webLogEntry
		for _, l := range c.logs[:logStart] {
			if l.Stage {
				earlierStages = append(earlierStages, l)
			}
		}
		if len(earlierStages) > 30 {
			earlierStages = earlierStages[len(earlierStages)-30:]
		}
		logsCopy = make([]webLogEntry, 0, len(earlierStages)+len(c.logs)-logStart)
		logsCopy = append(logsCopy, earlierStages...)
		logsCopy = append(logsCopy, c.logs[logStart:]...)
	} else {
		logsCopy = append([]webLogEntry(nil), c.logs...)
	}
	downHist := append([]*int64(nil), c.downHistory...)
	upHist := append([]*int64(nil), c.upHistory...)

	return apiState{
		Version:    shortVersion(),
		BuildStamp: buildStamp,
		Platform:   runtime.GOOS,
		Arch:       runtime.GOARCH,
		Phase:      phase,
		Stage:      c.stage,
		StageLabel: c.stageLabel,
		Working:    c.working,
		Error:      c.lastErr,
		SetDirty:   c.setDirty,
		Connected:  connAtMs,
		Session: map[string]any{
			"proto":           proto,
			"outerProto":      c.set.OuterProto,
			"innerProto":      c.set.InnerProto,
			"connMode":        c.set.ConnMode,
			"tun":             c.set.CaptureMode == captureTun,
			"elevated":        core.IsElevated(),
			"mixedPort":       mixPort,
			"apiPort":         apiPort,
			"pin":             c.set.Pin,
			"exitIP":          c.status.ExitIP,
			"exitCountry":     c.status.Country,
			"exitCountryCode": cc,
			"exitPingMS":      c.status.TunLatMS,
			"exitPurity":      c.status.r11PurityLabel(),
			"endpoint":        c.status.Endpoint,
			"proxyWarn":       c.status.ProxyWarn,
			"lanIP":           c.lanIP,
			"downBps":         c.downBps,
			"upBps":           c.upBps,
			"downTotal":       c.downTotal,
			"upTotal":         c.upTotal,
			"downHistory":     downHist,
			"upHistory":       upHist,
		},
		Account: map[string]any{
			"ready":       c.hasAccount,
			"id":          c.account.ID,
			"deviceId":    c.account.ID,
			"plus":        false,
			"masqueReady": c.account.Masque != nil,
		},
		Core: map[string]any{
			"version":   c.coreVersion,
			"ready":     c.coreReady,
			"busy":      c.coreBusy,
			"geoReady":  c.geoReady,
			"geoBusy":   c.geoBusy,
			"supported": c.capab,
		},
		Update: map[string]any{
			"busy":      c.updBusy,
			"latest":    c.updLatest,
			"hasUpdate": c.updHasNew,
			"error":     c.updErr,
		},
		Control: map[string]any{
			"code":    c.control.Code,
			"verdict": verdict,
			"message": c.control.Message,
			"busy":    c.controlBusy,
		},
		Purity: map[string]any{
			"busy":   c.purityBusy,
			"result": c.purityRes,
		},
		Endpoints: map[string]any{
			"busy":      c.epBusy,
			"scanAt":    c.epScanAt.UnixMilli(),
			"scanFresh": c.epFresh,
			"items":     epItems,
		},
		Subs: map[string]any{
			"busy":      c.subBusy,
			"delayBusy": c.subDelayBusy,
			"sources":   subSources,
			"nodes":     subNodes,
		},
		VPNGate: map[string]any{
			"busy":        c.vgBusy,
			"probeBusy":   c.vgProbeBusy,
			"note":        c.vgNote,
			"refreshedAt": c.vgFetchedAt.UnixMilli(),
			"source":      c.vgSource,
			"poolLimit":   vpnGateMaxNodes,
			"countries":   vgCountries,
			"nodes":       vgNodes,
		},
		Psiphon: map[string]any{
			"ready":                   c.psiphonOK,
			"binaryReady":             c.psiphonBinaryReady,
			"configReady":             c.psiphonConfigReady,
			"downloadBusy":            c.psiphonDownloadBusy,
			"downloadSupported":       runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" && psiphonBinarySHA256 != "",
			"configDownloadSupported": runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" && psiphonClientConfigSHA256 != "",
			"note":                    c.psiphonNote,
			"exePath":                 c.psiphonExe,
			"configPath":              c.psiphonConfig,
			"regions":                 psRegs,
		},
		Proton: map[string]any{
			"busy":         c.protonBusy,
			"loggedIn":     c.protonAcct != nil,
			"isGuest":      protonIsGuest,
			"mode":         protonMode,
			"username":     protonUser,
			"maxTier":      protonMaxTier,
			"importedName": protonImported,
			"note":         c.protonNote,
			"regions":      protonRegions,
			"servers":      protonSrvList,
			"totalServers": len(c.protonServers),
		},
		Logs: logsCopy,
		Settings: map[string]any{
			"proto":            proto,
			"outerProto":       c.set.OuterProto,
			"innerProto":       c.set.InnerProto,
			"tun":              c.set.CaptureMode == captureTun,
			"allowLan":         c.set.AllowLan,
			"lanUser":          c.set.LanUser,
			"lanPass":          c.set.LanPass,
			"mixedPort":        mixPort,
			"rank":             orDefaultStr(c.set.EndpointRank, "auto"),
			"ipStack":          orDefaultStr(c.set.IPStack, "dual"),
			"congestion":       orDefaultStr(c.set.Congestion, "auto"),
			"connMode":         orDefaultStr(c.set.ConnMode, "warp"),
			"activeProxy":      c.set.ActiveProxy,
			"activeSub":        c.set.ActiveSub,
			"starredNodes":     c.set.Starred,
			"starredEndpoints": c.set.Starred,
			"pin":              c.set.Pin,
			"ipFamily":         orDefaultStr(c.set.IPFamily, "auto"),
			"proxyMode":        orDefaultStr(c.set.ProxyMode, modeBypass),
			"proxyBuiltin":     c.set.ProxyBuiltin,
			"domainDirect":     splitDomainsList(c.set.DomainDirect),
			"domainProxy":      splitDomainsList(c.set.DomainProxy),
			"captureMode":      orDefaultStr(c.set.CaptureMode, captureProxy),
			"vpnGate":          c.set.OpenVPN,
			"vpnGateRegion":    c.set.OpenVPNRegion,
			"vpnGatePin":       c.set.OpenVPNNode,
			"psiphon":          c.set.Psiphon,
			"psiphonRegion":    c.set.PsiphonRegion,
			"proton":           c.set.Proton,
			"protonRegion":     c.set.ProtonRegion,
			"protonServerId":   c.set.ProtonServerID,
			"customExit":       c.set.CustomExit,
			"customExitUrl":    customExitDisplay(c.set.CustomExitURL),
			"autoConnect":      c.set.AutoConnect,
			"autoStart":        c.set.AutoStart,
			"theme":            orDefaultStr(c.set.Theme, "auto"),
			"lang":             orDefaultStr(c.set.Lang, langZH),
		},
	}
}

func orDefaultStr(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

func splitDomainsList(s string) []string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';'
	})
	var out []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

/* ============================================================================
 * HTTP Handlers
 * ==========================================================================*/

func (c *webController) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, c.snapshot())
}

func (c *webController) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan string, 16)
	c.subsMu.Lock()
	c.subscribers[ch] = struct{}{}
	c.subsMu.Unlock()
	defer func() {
		c.subsMu.Lock()
		delete(c.subscribers, ch)
		c.subsMu.Unlock()
	}()

	if initB, err := json.Marshal(c.snapshot()); err == nil {
		fmt.Fprintf(w, "event: state\ndata: %s\n\n", initB)
		flusher.Flush()
	}

	keep := time.NewTicker(15 * time.Second)
	defer keep.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-c.ctx.Done():
			return
		case data, more := <-ch:
			if !more {
				return
			}
			fmt.Fprint(w, data)
			flusher.Flush()
		case <-keep.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (c *webController) handleConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go c.startConnect()
	c.writeOKState(w)
}

func (c *webController) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go c.startDisconnect()
	c.writeOKState(w)
}

func (c *webController) handleReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go func() {
		c.startDisconnect()
		time.Sleep(300 * time.Millisecond)
		c.startConnect()
	}()
	c.writeOKState(w)
}

func (c *webController) handleRetryProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go func() {
		c.mu.RLock()
		port := c.status.MixedPort
		if port <= 0 {
			port = c.set.MixedPort
		}
		if port <= 0 {
			port = core.DefaultMixedPort
		}
		connected := c.connected
		c.mu.RUnlock()

		if !connected {
			_ = core.ClearSystemProxy()
			c.logAsync("已重置系统代理配置", 0, false, false)
			return
		}
		snap, err := core.SetSystemProxy(port)
		if err != nil {
			err = core.SetSystemProxyElevated(port)
		}
		if err != nil {
			c.logAsync("系统代理设置失败: "+err.Error(), 2, false, false)
			return
		}
		if st, serr := loadState(); serr == nil {
			if snap != nil {
				if b, jerr := json.Marshal(snap); jerr == nil {
					st.ProxySnap = b
				}
			}
			st.ProxyWarn = ""
			_ = saveState(st)
		}
		c.logAsync("系统代理已重新写入", 0, false, false)
	}()
	c.writeOKState(w)
}

func (c *webController) handleFixTun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go func() {
		err := runFixTunCmd(c.ctx, options{yes: true})
		c.mu.Lock()
		if err != nil {
			c.addLog("修复 TUN 失败: "+err.Error(), 2, false, false)
		} else {
			c.lastErr = ""
			c.addLog("TUN 状态检查与清理完成", 0, false, false)
		}
		c.mu.Unlock()
		c.notifyChanged()
	}()
	c.writeOKState(w)
}

func (c *webController) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPatch {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var patch map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	c.mu.Lock()
	s := c.set
	protoChanged := false
	sessionDirty := false

	if v, ok := patch["theme"].(string); ok {
		s.Theme = v
	}
	if v, ok := patch["lang"].(string); ok {
		s.Lang = v
	}
	if v, ok := patch["proto"].(string); ok && v != s.Proto {
		s.Proto = v
		s.Pin = "" // Clear pinned endpoint from previous protocol so it never triggers stale-endpoint errors
		protoChanged = true
		sessionDirty = true
	}
	if v, ok := patch["outerProto"].(string); ok && v != s.OuterProto {
		s.OuterProto = v
		sessionDirty = true
	}
	if v, ok := patch["innerProto"].(string); ok && v != s.InnerProto {
		s.InnerProto = v
		sessionDirty = true
	}
	if v, ok := patch["connMode"].(string); ok && v != s.ConnMode {
		s.ConnMode = v
		sessionDirty = true
	}
	if v, ok := patch["activeSub"].(string); ok {
		s.ActiveSub = v
	}
	if v, ok := patch["captureMode"].(string); ok && (v == captureProxy || v == captureTun) && v != s.CaptureMode {
		s.CaptureMode = v
		sessionDirty = true
	}
	if v, ok := patch["tun"].(bool); ok {
		nextCap := captureProxy
		if v {
			nextCap = captureTun
		}
		if nextCap != s.CaptureMode {
			s.CaptureMode = nextCap
			sessionDirty = true
		}
	}
	if v, ok := patch["allowLan"].(bool); ok && v != s.AllowLan {
		s.AllowLan = v
		sessionDirty = true
	}
	if v, ok := patch["lanUser"].(string); ok && v != s.LanUser {
		s.LanUser = v
		sessionDirty = true
	}
	if v, ok := patch["lanPass"].(string); ok && v != s.LanPass {
		s.LanPass = v
		sessionDirty = true
	}
	if v, ok := patch["mixedPort"].(float64); ok && int(v) > 0 && int(v) <= 65535 && int(v) != s.MixedPort {
		s.MixedPort = int(v)
		sessionDirty = true
	}
	if v, ok := patch["ipFamily"].(string); ok && v != s.IPFamily {
		s.IPFamily = v
		sessionDirty = true
	}
	if v, ok := patch["rank"].(string); ok && v != s.EndpointRank {
		if v == "auto" {
			v = ""
		}
		s.EndpointRank = v
		sessionDirty = true
	}
	if v, ok := patch["ipStack"].(string); ok && v != s.IPStack {
		if v == "dual" {
			v = ""
		}
		s.IPStack = v
		sessionDirty = true
	}
	if v, ok := patch["congestion"].(string); ok && v != s.Congestion {
		if v == "auto" {
			v = ""
		}
		s.Congestion = v
		sessionDirty = true
	}
	if v, ok := patch["proxyMode"].(string); ok && v != s.ProxyMode {
		if v == modeBypass && !geoDataReady() {
			go c.downloadGeoAsync(true)
		}
		s.ProxyMode = v
		sessionDirty = true
	}
	if v, ok := patch["proxyBuiltin"].(bool); ok && v != s.ProxyBuiltin {
		s.ProxyBuiltin = v
		sessionDirty = true
	}
	if raw, exists := patch["domainDirect"]; exists {
		s.DomainDirect = parseDomainPatch(raw)
		sessionDirty = true
	}
	if raw, exists := patch["domainProxy"]; exists {
		s.DomainProxy = parseDomainPatch(raw)
		sessionDirty = true
	}
	if v, ok := patch["vpnGate"].(bool); ok && v != s.OpenVPN {
		s.OpenVPN = v
		if v {
			s.Psiphon = false
			s.Proton = false
			s.CustomExit = false
		}
		sessionDirty = true
	}
	if v, ok := patch["vpnGateRegion"].(string); ok && v != s.OpenVPNRegion {
		s.OpenVPNRegion = strings.ToUpper(strings.TrimSpace(v))
		sessionDirty = true
	}
	if v, ok := patch["psiphon"].(bool); ok && v != s.Psiphon {
		s.Psiphon = v
		if v {
			s.OpenVPN = false
			s.Proton = false
			s.CustomExit = false
		}
		sessionDirty = true
	}
	if v, ok := patch["psiphonRegion"].(string); ok && v != s.PsiphonRegion {
		s.PsiphonRegion = strings.ToUpper(strings.TrimSpace(v))
		sessionDirty = true
	}
	if v, ok := patch["proton"].(bool); ok && v != s.Proton {
		s.Proton = v
		if v {
			s.OpenVPN = false
			s.Psiphon = false
			s.CustomExit = false
		}
		sessionDirty = true
	}
	if v, ok := patch["protonRegion"].(string); ok {
		norm := strings.ToUpper(strings.TrimSpace(v))
		if norm != s.ProtonRegion {
			s.ProtonRegion = norm
			s.ProtonServerID = ""
			sessionDirty = true
		}
	}
	if v, ok := patch["protonServerId"].(string); ok && v != s.ProtonServerID {
		s.ProtonServerID = strings.TrimSpace(v)
		sessionDirty = true
	}
	if v, ok := patch["customExitUrl"].(string); ok {
		v = strings.TrimSpace(v)
		if v != s.CustomExitURL {
			if v == "" {
				s.CustomExitURL = ""
				s.CustomExit = false
			} else if _, perr := parseCustomExitProxy(v); perr != nil {
				c.addLog("自定义出口地址无效: "+perr.Error(), 2, false, false)
			} else {
				s.CustomExitURL = v
			}
			sessionDirty = true
		}
	}
	if v, ok := patch["customExit"].(bool); ok && v != s.CustomExit {
		if v {
			if _, perr := parseCustomExitProxy(s.CustomExitURL); perr != nil {
				c.addLog("请先填写有效的自定义代理出口地址（http/socks5，经 WARP 前置）", 2, false, false)
			} else if s.ConnMode == "subscription" {
				c.addLog("自定义出口仅支持 WARP 前置，订阅模式不可用", 2, false, false)
			} else {
				s.CustomExit = true
				s.OpenVPN = false
				s.Psiphon = false
				s.Proton = false
				sessionDirty = true
			}
		} else {
			s.CustomExit = false
			sessionDirty = true
		}
	}
	if v, ok := patch["autoConnect"].(bool); ok {
		s.AutoConnect = v
	}
	if v, ok := patch["autoStart"].(bool); ok && v != s.AutoStart {
		if err := setAutoStart(v); err != nil {
			c.addLog("更新开机自启失败: "+err.Error(), 2, false, false)
		} else {
			s.AutoStart = v
		}
	}

	s.normalize()
	refreshChanged := s.OpenVPN != c.set.OpenVPN || s.ConnMode != c.set.ConnMode
	if refreshChanged {
		c.interruptVPNGateRefreshLocked()
	}
	c.set = s
	if sessionDirty && (c.connected || c.connecting) {
		c.setDirty = true
	}
	if protoChanged {
		c.refreshEndpointsLocked()
	}
	err := saveSettings(s)
	if err != nil {
		c.addLog("设置保存失败: "+err.Error(), 2, false, false)
	}
	c.mu.Unlock()
	c.notifyChanged()
	if refreshChanged && s.OpenVPN {
		c.refreshVPNGate(false)
	}
	c.writeOKState(w)
}

func parseDomainPatch(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.Join(splitDomainsList(v), ", ")
	case []any:
		var out []string
		for _, item := range v {
			if str, ok := item.(string); ok {
				if ts := strings.TrimSpace(str); ts != "" {
					out = append(out, ts)
				}
			}
		}
		return strings.Join(out, ", ")
	default:
		return ""
	}
}

func (c *webController) handleRegisterAccount(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go func() {
		c.logAsync("正在向 Cloudflare 注册/更新 WARP 设备账号…", 0, false, false)
		opts := defaultConnectOptions(c.set.Proto, false, false)
		if ap, err := accountPath(); err == nil {
			_ = os.Remove(ap)
		}
		err := ensureAccount(c.ctx, opts)
		c.mu.Lock()
		if err != nil {
			c.addLog("账号注册失败: "+err.Error(), 2, false, false)
		} else if ap, aerr := accountPath(); aerr == nil {
			if acct, lerr := loadAccount(ap); lerr == nil {
				c.account = acct
				c.hasAccount = true
				c.addLog("WARP 账号注册成功: "+acct.ID, 0, false, false)
			}
		}
		c.mu.Unlock()
		c.notifyChanged()
	}()
	c.writeOKState(w)
}

func (c *webController) handleScanEndpoints(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.Lock()
	if c.epBusy {
		c.mu.Unlock()
		c.writeOKState(w)
		return
	}
	c.epBusy = true
	proto := orDefaultStr(c.set.Proto, protoAWG)
	outer := c.set.OuterProto
	inner := c.set.InnerProto
	c.addLog("开始扫描 WARP 优选端点…", 0, false, false)
	c.mu.Unlock()
	c.notifyChanged()

	go func() {
		defer func() {
			c.mu.Lock()
			c.epBusy = false
			c.refreshEndpointsLocked()
			c.mu.Unlock()
			c.notifyChanged()
		}()
		opts := defaultConnectOptions(proto, false, true)
		if proto == protoWWarp {
			opts.outerProto = outer
			opts.innerProto = inner
		}
		_, _, err := runCachedScan(c.ctx, opts)
		if err != nil {
			c.logAsync("端点扫描失败: "+err.Error(), 2, false, false)
		} else {
			c.logAsync("WARP 优选端点扫描完成", 0, false, false)
		}
	}()
	c.writeOKState(w)
}

func (c *webController) handlePinEndpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	c.mu.Lock()
	c.set.Pin = strings.TrimSpace(req.Endpoint)
	if c.connected || c.connecting {
		c.setDirty = true
	}
	_ = saveSettings(c.set)
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleStarEndpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	c.mu.Lock()
	c.set.Starred = toggleStar(c.set.Starred, strings.TrimSpace(req.Endpoint))
	_ = saveSettings(c.set)
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

/* ============================================================================
 * Subscriptions & Nodes API
 * ==========================================================================*/

func (c *webController) handleImportSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var kind, name, group, urlStr, textData string
	var fileBytes []byte

	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		kind = strings.TrimSpace(r.FormValue("kind"))
		name = strings.TrimSpace(r.FormValue("name"))
		group = strings.TrimSpace(r.FormValue("group"))
		f, _, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "missing upload file")
			return
		}
		fileBytes, err = io.ReadAll(io.LimitReader(f, 10<<20))
		_ = f.Close()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	} else {
		var req struct {
			Kind  string `json:"kind"`
			Name  string `json:"name"`
			Group string `json:"group"`
			URL   string `json:"url"`
			Text  string `json:"text"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		kind = strings.TrimSpace(req.Kind)
		name = strings.TrimSpace(req.Name)
		group = strings.TrimSpace(req.Group)
		urlStr = strings.TrimSpace(req.URL)
		textData = req.Text
	}

	var rawBody []byte
	srcKind := "text"
	switch kind {
	case "url":
		if urlStr == "" {
			writeErr(w, http.StatusBadRequest, "missing subscription URL")
			return
		}
		srcKind = "url"
		ctx, cancel := context.WithTimeout(c.ctx, subscriptionTotalTimeout)
		b, err := FetchSubscription(ctx, urlStr, defaultFetchTimeout)
		cancel()
		if err != nil {
			writeErr(w, http.StatusBadGateway, "fetch subscription: "+err.Error())
			return
		}
		rawBody = b
		if name == "" {
			name = subNameFromURL(urlStr)
		}
	case "qr":
		decoded, err := DecodeQRBytes(fileBytes)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "QR decode: "+err.Error())
			return
		}
		decoded = strings.TrimSpace(decoded)
		if strings.HasPrefix(strings.ToLower(decoded), "http://") || strings.HasPrefix(strings.ToLower(decoded), "https://") {
			srcKind = "url"
			urlStr = decoded
			ctx, cancel := context.WithTimeout(c.ctx, subscriptionTotalTimeout)
			b, err := FetchSubscription(ctx, urlStr, defaultFetchTimeout)
			cancel()
			if err != nil {
				writeErr(w, http.StatusBadGateway, err.Error())
				return
			}
			rawBody = b
			if name == "" {
				name = subNameFromURL(urlStr)
			}
		} else {
			srcKind = "qr"
			rawBody = []byte(decoded)
		}
	case "file":
		rawBody = fileBytes
	default:
		rawBody = []byte(textData)
	}

	parsed, err := ParseSubscription(rawBody)
	if err != nil || len(parsed.Proxies) == 0 {
		msg := "no valid nodes found"
		if err != nil {
			msg = err.Error()
		}
		writeErr(w, http.StatusBadRequest, msg)
		return
	}

	if name == "" {
		name = fmt.Sprintf("Import %s", time.Now().Format("15:04"))
	}
	srcID := newSubID()
	src := SubSource{ID: srcID, Name: name, Group: group, URL: urlStr, Kind: srcKind}

	c.mu.Lock()
	c.set.SubSources = append(c.set.SubSources, src)
	seen := map[string]bool{}
	for _, p := range c.set.CustomProxies {
		seen[p.Name] = true
	}
	added := 0
	for _, p := range parsed.Proxies {
		if p.Name == "" || seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		p.SubID = srcID
		c.set.CustomProxies = append(c.set.CustomProxies, p)
		added++
	}
	if c.set.ActiveProxy == "" && len(c.set.CustomProxies) > 0 {
		c.set.ActiveProxy = c.set.CustomProxies[0].Name
	}
	_ = saveSettings(c.set)
	c.addLog(fmt.Sprintf("已导入订阅「%s」：%d 个节点", name, added), 0, false, false)
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleRefreshSubs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	go func(filterID string) {
		c.mu.Lock()
		if c.subBusy {
			c.mu.Unlock()
			return
		}
		c.subBusy = true
		var targets []SubSource
		for _, src := range c.set.SubSources {
			if src.Kind == "url" && src.URL != "" && (filterID == "" || src.ID == filterID) {
				targets = append(targets, src)
			}
		}
		c.mu.Unlock()
		c.notifyChanged()

		defer func() {
			c.mu.Lock()
			c.subBusy = false
			c.mu.Unlock()
			c.notifyChanged()
		}()

		for _, src := range targets {
			ctx, cancel := context.WithTimeout(c.ctx, subscriptionTotalTimeout)
			body, err := FetchSubscription(ctx, src.URL, defaultFetchTimeout)
			cancel()
			if err != nil {
				c.logAsync("订阅刷新失败 "+src.Name+": "+err.Error(), 2, false, false)
				continue
			}
			parsed, perr := ParseSubscription(body)
			if perr != nil {
				c.logAsync("订阅解析失败 "+src.Name+": "+perr.Error(), 2, false, false)
				continue
			}
			c.mu.Lock()
			var keep []ProxySpec
			oldByName := map[string]ProxySpec{}
			for _, p := range c.set.CustomProxies {
				oldByName[p.Name] = p
				if p.SubID != src.ID {
					keep = append(keep, p)
				}
			}
			seen := map[string]bool{}
			for _, p := range keep {
				seen[p.Name] = true
			}
			for _, p := range parsed.Proxies {
				if p.Name == "" || seen[p.Name] {
					continue
				}
				seen[p.Name] = true
				p.SubID = src.ID
				if old, ok := oldByName[p.Name]; ok {
					p.DelayMS, p.DelayErr, p.CC = old.DelayMS, old.DelayErr, old.CC
				}
				keep = append(keep, p)
			}
			c.set.CustomProxies = keep
			_ = saveSettings(c.set)
			c.addLog(fmt.Sprintf("已更新订阅「%s」：%d 个节点", src.Name, len(parsed.Proxies)), 0, false, false)
			c.mu.Unlock()
		}
	}(strings.TrimSpace(req.ID))
	c.writeOKState(w)
}

func (c *webController) handleDelayTestSubs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.Lock()
	if c.subDelayBusy || len(c.set.CustomProxies) == 0 {
		c.mu.Unlock()
		c.writeOKState(w)
		return
	}
	c.subDelayBusy = true
	proxies := append([]ProxySpec(nil), c.set.CustomProxies...)
	c.addLog(fmt.Sprintf("开始测试 %d 个订阅节点延迟…", len(proxies)), 0, false, false)
	c.mu.Unlock()
	c.notifyChanged()

	go func() {
		defer func() {
			c.mu.Lock()
			c.subDelayBusy = false
			c.mu.Unlock()
			c.notifyChanged()
		}()
		rep, err := runSubscriptionDelayTest(c.ctx, proxies, func(line string) {
			c.logAsync(line, 0, false, false)
		})
		if err != nil {
			c.logAsync("订阅延迟测试失败: "+err.Error(), 2, false, false)
			return
		}
		c.mu.Lock()
		for i := range c.set.CustomProxies {
			name := c.set.CustomProxies[i].Name
			if ms, ok := rep.MS[name]; ok && ms > 0 {
				c.set.CustomProxies[i].DelayMS = ms
				c.set.CustomProxies[i].DelayErr = false
			} else if rep.Failed[name] {
				c.set.CustomProxies[i].DelayMS = 0
				c.set.CustomProxies[i].DelayErr = true
			}
			if cc, ok := rep.CC[name]; ok && cc != "" {
				c.set.CustomProxies[i].CC = cc
			}
		}
		_ = saveSettings(c.set)
		c.addLog("订阅节点延迟测试完成", 0, false, false)
		c.mu.Unlock()
	}()
	c.writeOKState(w)
}

func (c *webController) handleAutoSelectSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.Lock()
	best := bestMeasuredProxy(c.set.CustomProxies)
	if best != "" {
		c.set.ActiveProxy = best
		c.set.ConnMode = "subscription"
		_ = saveSettings(c.set)
		c.addLog("已自动选用最低延迟节点: "+best, 0, false, false)
	}
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleSelectSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	c.mu.Lock()
	c.set.ActiveProxy = strings.TrimSpace(req.Name)
	c.set.ConnMode = "subscription"
	_ = saveSettings(c.set)
	connectedSub := c.connected && c.status.SubMode && c.status.APIPort > 0
	apiPort := c.status.APIPort
	c.mu.Unlock()

	if connectedSub && req.Name != "" {
		if err := core.SelectProxy(apiPort, subExitGroup, req.Name); err == nil {
			c.logAsync("已热切换节点: "+req.Name, 0, false, false)
		}
	}
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleStarSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	c.mu.Lock()
	c.set.Starred = toggleStar(c.set.Starred, strings.TrimSpace(req.Name))
	_ = saveSettings(c.set)
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleSubByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/subs/")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing subscription id")
		return
	}
	switch r.Method {
	case http.MethodDelete:
		c.mu.Lock()
		src := c.set.subSourceByID(id)
		if src == nil {
			c.mu.Unlock()
			writeErr(w, http.StatusNotFound, "subscription not found")
			return
		}
		var subs []SubSource
		for _, s := range c.set.SubSources {
			if s.ID != id {
				subs = append(subs, s)
			}
		}
		c.set.SubSources = subs
		var nodes []ProxySpec
		for _, p := range c.set.CustomProxies {
			if p.SubID != id {
				nodes = append(nodes, p)
			}
		}
		c.set.CustomProxies = nodes
		if c.set.ActiveSub == id {
			c.set.ActiveSub = ""
		}
		_ = saveSettings(c.set)
		c.mu.Unlock()
		c.notifyChanged()
		c.writeOKState(w)

	case http.MethodPut:
		var req struct {
			Name  string `json:"name"`
			Group string `json:"group"`
			URL   string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		c.mu.Lock()
		src := c.set.subSourceByID(id)
		if src == nil {
			c.mu.Unlock()
			writeErr(w, http.StatusNotFound, "subscription not found")
			return
		}
		if strings.TrimSpace(req.Name) != "" {
			src.Name = strings.TrimSpace(req.Name)
		}
		src.Group = strings.TrimSpace(req.Group)
		if src.Kind == "url" && strings.TrimSpace(req.URL) != "" {
			src.URL = strings.TrimSpace(req.URL)
		}
		_ = saveSettings(c.set)
		c.mu.Unlock()
		c.notifyChanged()
		c.writeOKState(w)

	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

/* ============================================================================
 * Chain Exits API (VPN Gate / URnetwork)
 * ==========================================================================*/

func (c *webController) handleVPNGateRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.refreshVPNGate(true)
	c.writeOKState(w)
}

func (c *webController) handlePsiphonDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.Lock()
	if c.psiphonDownloadBusy {
		c.mu.Unlock()
		c.writeOKState(w)
		return
	}
	c.psiphonDownloadBusy = true
	c.psiphonNote = "正在从 XEHN 官方发布页下载 macOS Psiphon 核心…"
	c.mu.Unlock()
	c.notifyChanged()

	go func() {
		dir, err := coreDir()
		if err == nil {
			_, err = downloadPsiphonBinary(c.ctx, dir)
		}
		c.mu.Lock()
		c.psiphonDownloadBusy = false
		if err != nil {
			c.psiphonNote = "Psiphon 核心下载失败: " + err.Error()
			c.addLog(c.psiphonNote, 2, false, false)
		} else {
			c.psiphonNote = "Psiphon 核心已安装；如果仍未就绪，请导入官方 client.config。"
			c.addLog("Psiphon macOS 核心下载并校验完成", 0, false, false)
		}
		c.mu.Unlock()
		c.mu.Lock()
		c.loadPsiphonStateLocked()
		c.mu.Unlock()
		c.notifyChanged()
	}()
	c.writeOKState(w)
}

func (c *webController) handlePsiphonConfigDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.Lock()
	if c.psiphonDownloadBusy {
		c.mu.Unlock()
		c.writeOKState(w)
		return
	}
	c.psiphonDownloadBusy = true
	c.psiphonNote = "正在下载并校验官方 Psiphon client.config…"
	c.mu.Unlock()
	c.notifyChanged()
	go func() {
		dir, err := coreDir()
		var path string
		if err == nil {
			path, err = downloadPsiphonClientConfig(c.ctx, dir)
		}
		if err == nil {
			_ = os.Setenv("PSIPHON_CONFIG", path)
		}
		c.mu.Lock()
		c.psiphonDownloadBusy = false
		if err != nil {
			c.psiphonNote = "官方 client.config 下载失败: " + err.Error()
			c.addLog(c.psiphonNote, 2, false, false)
		} else {
			c.psiphonNote = "官方 client.config 已下载并校验，已使用仅当前用户可读写权限保存。"
			c.addLog("Psiphon 官方 client.config 下载并校验完成", 0, false, false)
		}
		c.loadPsiphonStateLocked()
		c.mu.Unlock()
		c.notifyChanged()
	}()
	c.writeOKState(w)
}

func (c *webController) handlePsiphonConfigUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	if err := r.ParseMultipartForm(2 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "无法读取上传文件: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "请选择官方 client.config 文件")
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "读取 client.config 失败: "+err.Error())
		return
	}
	if len(raw) == 0 || len(raw) > 1<<20 {
		writeErr(w, http.StatusBadRequest, "client.config 为空或超过 1 MiB")
		return
	}
	if err := validatePsiphonClientConfig(raw); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dir, err := coreDir()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	dst := filepath.Join(dir, "client.config")
	tmpFile, err := os.CreateTemp(dir, ".client-config-*.part")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建 client.config 临时文件失败: "+err.Error())
		return
	}
	tmp := tmpFile.Name()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		writeErr(w, http.StatusInternalServerError, "设置 client.config 权限失败: "+err.Error())
		return
	}
	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		writeErr(w, http.StatusInternalServerError, "保存 client.config 失败: "+err.Error())
		return
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		writeErr(w, http.StatusInternalServerError, "同步 client.config 失败: "+err.Error())
		return
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		writeErr(w, http.StatusInternalServerError, "关闭 client.config 临时文件失败: "+err.Error())
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		writeErr(w, http.StatusInternalServerError, "安装 client.config 失败: "+err.Error())
		return
	}
	_ = os.Setenv("PSIPHON_CONFIG", dst)
	c.mu.Lock()
	c.psiphonNote = "官方 client.config 已导入。配置文件保存在本机用户数据目录，权限为仅当前用户可读写。"
	c.loadPsiphonStateLocked()
	c.addLog("Psiphon 官方 client.config 导入成功", 0, false, false)
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handlePsiphonRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.Lock()
	c.loadPsiphonStateLocked()
	ready := c.psiphonOK
	cnt := len(c.psiphonRegions)
	if ready {
		c.psiphonNote = fmt.Sprintf("Psiphon 已就绪，当前可选 %d 个出口国家/地区", cnt)
		c.addLog(c.psiphonNote, 0, false, false)
	} else if !c.psiphonBinaryReady {
		c.psiphonNote = "未检测到 Psiphon 核心程序，请先下载或检查安装包。"
		c.addLog(c.psiphonNote, 1, false, false)
	} else {
		c.psiphonNote = "未检测到官方 client.config，请导入或重新同步配置文件。"
		c.addLog(c.psiphonNote, 1, false, false)
	}
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleVPNGateProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.Lock()
	if c.vgProbeBusy {
		if c.vgProbeCancel != nil {
			c.vgProbeCancel()
		}
		c.mu.Unlock()
		c.writeOKState(w)
		return
	}
	if len(c.vgNodes) == 0 {
		c.mu.Unlock()
		writeErr(w, http.StatusBadRequest, "no VPN Gate nodes available")
		return
	}
	reg := c.set.OpenVPNRegion
	var cands []vpnGateNode
	for _, n := range c.vgNodes {
		if reg == "" || strings.EqualFold(n.CountryShort, reg) {
			cands = append(cands, n)
		}
	}
	if len(cands) == 0 {
		cands = append([]vpnGateNode(nil), c.vgNodes...)
	}
	sortVPNGateNodesByLatency(cands)

	c.interruptVPNGateRefreshLocked()
	c.vgProbeBusy = true
	ctx, cancel := context.WithCancel(c.ctx)
	c.vgProbeCancel = cancel
	setSnap := c.set
	c.addLog(fmt.Sprintf("开始测试 Top %d 个 VPN Gate OpenVPN 节点…", min(8, len(cands))), 0, false, false)
	c.mu.Unlock()
	c.notifyChanged()

	go func() {
		defer cancel()
		defer func() {
			c.mu.Lock()
			c.vgProbeBusy = false
			c.vgProbeCancel = nil
			c.mu.Unlock()
			c.notifyChanged()
		}()
		cfg := DefaultProbeConfig()
		cfg.MeasurePurity = true
		cfg.Log = func(s string) { c.logAsync(s, 0, false, false) }

		byID := map[string]vpnGateNode{}
		var pnodes []ProbeNode
		for _, n := range cands {
			id := n.id()
			byID[id] = n
			pnodes = append(pnodes, ProbeNode{
				ID:     id,
				Region: strings.ToUpper(n.CountryShort),
				Server: n.IP,
				Port:   n.Port,
				Proto:  n.Proto,
			})
		}

		o := defaultConnectOptions(orDefaultStr(setSnap.Proto, protoAWG), false, false)
		setSnap.apply(&o)
		o.customProxies = append([]ProxySpec(nil), setSnap.CustomProxies...)

		cfg.Render = func(nodeID string) ([]byte, error) {
			n, ok := byID[nodeID]
			if !ok {
				return nil, errors.New("node not found")
			}
			prof, err := parseOVPNProfile(n.Profile)
			if err != nil {
				return nil, err
			}
			if o.connMode == "subscription" {
				return probeSubscriptionExitConfig(o, prof, cfg.MixedPort, cfg.APIPort)
			}
			var b strings.Builder
			fmt.Fprintf(&b, "mixed-port: %d\nallow-lan: false\nbind-address: 127.0.0.1\n", cfg.MixedPort)
			fmt.Fprintf(&b, "external-controller: 127.0.0.1:%d\nmode: rule\nlog-level: error\nproxies:\n", cfg.APIPort)
			writeYAML(&b, mihomoOpenVPNProxy(prof, 0), "  ", "- ")
			fmt.Fprintf(&b, "rules:\n  - MATCH,%s\n", mihomoOpenVPNName)
			return []byte(b.String()), nil
		}

		outcomes := RunOpenVPNProbe(ctx, cfg, pnodes)
		cache := r11PurityCache()
		now := time.Now()
		for _, out := range outcomes {
			if out.Purity != nil {
				cache.RememberNode(out.Purity, now)
			}
		}
		r11SavePurity(cache)

		c.mu.Lock()
		for _, out := range outcomes {
			res := webProbeResult{State: "fail"}
			if out.Err == nil && out.Bps > 0 {
				res.State = "ok"
				res.MS = out.HandshakeMS
				res.Bps = out.Bps
				for i := range c.vgNodes {
					if c.vgNodes[i].id() == out.NodeID {
						c.vgNodes[i].LatencyMS = out.HandshakeMS
						c.vgNodes[i].ProbeMS = out.HandshakeMS
						break
					}
				}
			} else if out.Err != nil {
				res.Err = out.Err.Error()
			}
			c.vgProbes[out.NodeID] = res
		}
		c.addLog(fmt.Sprintf("VPN Gate 探测完成 (%d 个节点)", len(outcomes)), 0, false, false)
		c.mu.Unlock()
	}()
	c.writeOKState(w)
}

func (c *webController) handleVPNGateSelect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	c.mu.Lock()
	id := strings.TrimSpace(req.ID)
	c.set.OpenVPNNode = id
	if c.connected || c.connecting {
		c.setDirty = true
	}
	_ = saveSettings(c.set)
	c.mu.Unlock()
	if id == "" {
		clearPinnedRelay()
	} else {
		nodes, _ := loadVPNGateCache()
		for _, n := range nodes {
			if n.id() == id {
				savePinnedRelay(n)
				break
			}
		}
	}
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleProtonLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTP     string `json:"totp"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Username) == "" || req.Password == "" {
		writeErr(w, http.StatusBadRequest, "请输入 Proton 账号与密码")
		return
	}

	ctx, cancel := context.WithTimeout(c.ctx, 35*time.Second)
	defer cancel()
	proxyAddr := geoProxyAddr()

	acct, servers, err := loginProton(ctx, strings.TrimSpace(req.Username), req.Password, strings.TrimSpace(req.TOTP), proxyAddr)
	if err != nil {
		if errors.Is(err, errProtonNeed2FA) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":   err.Error(),
				"need2fa": true,
			})
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	c.mu.Lock()
	c.protonAcct = acct
	c.protonServers = servers
	c.protonNote = ""
	c.addLog(fmt.Sprintf("Proton VPN 登录成功: %s（%d 个节点）", acct.Username, len(servers)), 0, false, false)
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleProtonGuestLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.Lock()
	if c.protonBusy {
		c.mu.Unlock()
		writeErr(w, http.StatusConflict, "Proton 操作正在进行中，请稍候")
		return
	}
	c.protonBusy = true
	c.protonNote = "正在向 Proton 注册免费游客账号并拉取免费 WireGuard 节点…"
	c.mu.Unlock()
	c.notifyChanged()

	defer func() {
		c.mu.Lock()
		c.protonBusy = false
		c.mu.Unlock()
		c.notifyChanged()
	}()

	ctx, cancel := context.WithTimeout(c.ctx, 35*time.Second)
	defer cancel()
	proxyAddr := geoProxyAddr()

	acct, servers, err := loginProtonGuest(ctx, proxyAddr)
	if err != nil {
		c.mu.Lock()
		c.protonNote = "免费游客注册失败: " + err.Error()
		c.addLog(c.protonNote, 2, false, false)
		c.mu.Unlock()
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	c.mu.Lock()
	c.protonAcct = acct
	c.protonServers = servers
	c.protonNote = fmt.Sprintf("免费游客账号已就绪（%d 个免费 WireGuard 节点）", len(servers))
	c.addLog(fmt.Sprintf("Proton VPN 免费游客账号已注册（%d 个免费节点）", len(servers)), 0, false, false)
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleProtonImportWG(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		writeErr(w, http.StatusBadRequest, "请粘贴或上传 Proton WireGuard .conf 配置内容")
		return
	}

	acct, err := importProtonWGConf(req.Content)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	c.mu.Lock()
	c.protonAcct = acct
	c.protonServers = nil
	c.protonNote = ""
	c.set.ProtonServerID = ""
	_ = saveSettings(c.set)
	c.addLog("Proton VPN WireGuard 配置导入成功: "+acct.ImportedWG.ServerName, 0, false, false)
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleProtonLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	stopActiveProtonAgent()
	_ = logoutProton(ctx, geoProxyAddr())

	c.mu.Lock()
	c.protonAcct = nil
	c.protonServers = nil
	c.protonNote = ""
	c.set.Proton = false
	c.set.ProtonServerID = ""
	_ = saveSettings(c.set)
	c.addLog("已退出 Proton VPN 账号", 0, false, false)
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleProtonRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	acct, err := loadProtonAccount()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "请先登录 Proton VPN 账号")
		return
	}
	if acct.Mode == "wgconf" {
		c.writeOKState(w)
		return
	}
	go func() {
		c.mu.Lock()
		c.protonBusy = true
		c.mu.Unlock()
		c.notifyChanged()
		defer func() {
			c.mu.Lock()
			c.protonBusy = false
			c.mu.Unlock()
			c.notifyChanged()
		}()

		ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
		defer cancel()
		servers, serr := refreshProtonServers(ctx, acct, geoProxyAddr())
		c.mu.Lock()
		if serr == nil {
			c.protonAcct = acct
			c.protonServers = servers
			c.protonNote = ""
			c.addLog(fmt.Sprintf("Proton VPN 服务器列表已刷新（%d 个节点）", len(servers)), 0, false, false)
		} else {
			c.protonNote = serr.Error()
			c.addLog("Proton VPN 刷新失败: "+serr.Error(), 2, false, false)
		}
		c.mu.Unlock()
	}()
	c.writeOKState(w)
}

/* ============================================================================
 * Core, GeoData, Update, Control, Purity, Diagnostics & Quit
 * ==========================================================================*/

func (c *webController) handleCoreProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resetCoreCapabilityCache()
	go c.probeCoreAsync()
	c.writeOKState(w)
}

func (c *webController) handleCoreDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go func() {
		dir, err := coreDir()
		if err != nil {
			c.logAsync(err.Error(), 2, false, false)
			return
		}
		c.mu.Lock()
		if c.coreBusy {
			c.mu.Unlock()
			return
		}
		c.coreBusy = true
		c.mu.Unlock()
		c.notifyChanged()
		defer func() {
			c.mu.Lock()
			c.coreBusy = false
			c.mu.Unlock()
			c.notifyChanged()
		}()

		bin := core.CoreInDir(dir)
		if fi, serr := os.Stat(bin); serr != nil || fi.Size() < 1<<20 {
			_, derr := core.EnsureBinary(dir, "")
			if derr != nil {
				c.logAsync("Core 下载失败: "+derr.Error(), 2, false, false)
				return
			}
		} else {
			if _, derr := core.DownloadLatest(dir); derr != nil {
				c.logAsync("Core 更新失败: "+derr.Error(), 2, false, false)
				return
			}
		}
		resetCoreCapabilityCache()
		c.probeCoreAsync()
	}()
	c.writeOKState(w)
}

func (c *webController) handleGeoDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go c.downloadGeoAsync(false)
	c.writeOKState(w)
}

func (c *webController) downloadGeoAsync(setBypass bool) {
	dir, err := coreDir()
	if err != nil {
		return
	}
	c.mu.Lock()
	if c.geoBusy {
		c.mu.Unlock()
		return
	}
	c.geoBusy = true
	c.mu.Unlock()
	c.notifyChanged()
	defer func() {
		c.mu.Lock()
		c.geoBusy = false
		c.geoReady = geoDataReady()
		c.mu.Unlock()
		c.notifyChanged()
	}()

	logf := func(line string) { c.logAsync(line, 0, false, false) }
	if err := core.ForceDownloadGeoDataVia(c.ctx, dir, geoProxyAddr(), logf); err != nil {
		c.logAsync("Geo 数据下载失败: "+err.Error(), 2, false, false)
		return
	}
	geoIPBroken.Store(false)
	c.mu.Lock()
	if setBypass {
		c.set.ProxyMode = modeBypass
		_ = saveSettings(c.set)
	}
	c.addLog("Geo 数据已就绪", 0, false, false)
	c.mu.Unlock()
}

func (c *webController) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go func() {
		c.mu.Lock()
		c.updBusy = true
		c.updErr = ""
		c.mu.Unlock()
		c.notifyChanged()

		latest, answered := fetchLatestVersion(c.ctx)
		c.mu.Lock()
		c.updBusy = false
		if !answered {
			c.updErr = "发布页不可达"
		} else if latest != "" {
			c.updLatest = latest
			c.updHasNew = newerVersion(latest, resolveVersion())
		}
		c.mu.Unlock()
		c.notifyChanged()
	}()
	c.writeOKState(w)
}

func (c *webController) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go func() {
		c.mu.Lock()
		c.updBusy = true
		c.mu.Unlock()
		c.notifyChanged()

		rel, err := fetchLatestRelease(c.ctx)
		if err == nil {
			_, err = downloadUpdate(c.ctx, rel, func(line string) { c.logAsync(line, 0, false, false) })
		}
		if err != nil {
			c.mu.Lock()
			c.updBusy = false
			c.updErr = err.Error()
			c.mu.Unlock()
			c.notifyChanged()
			return
		}
		if exe, eerr := os.Executable(); eerr == nil {
			if abs, aerr := filepath.Abs(exe); aerr == nil {
				exe = abs
			}
			c.startDisconnect()
			if aerr := applyUpdate(exe); aerr != nil {
				c.logAsync("更新替换失败: "+aerr.Error(), 2, false, false)
			} else {
				_ = restartDetached(exe)
				go c.shutdown()
			}
		}
	}()
	c.writeOKState(w)
}

func (c *webController) handleControlCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go c.checkControlAsync(true)
	c.writeOKState(w)
}

func (c *webController) handlePurityCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	go func() {
		c.mu.Lock()
		if c.purityBusy {
			c.mu.Unlock()
			return
		}
		c.purityBusy = true
		setSnap := c.set
		mixPort := c.status.MixedPort
		if mixPort <= 0 {
			mixPort = setSnap.MixedPort
		}
		if mixPort <= 0 {
			mixPort = core.DefaultMixedPort
		}
		exIP := c.status.ExitIP
		c.mu.Unlock()
		c.notifyChanged()

		defer func() {
			c.mu.Lock()
			c.purityBusy = false
			c.mu.Unlock()
			c.notifyChanged()
		}()

		opts := defaultConnectOptions(setSnap.Proto, false, false)
		setSnap.apply(&opts)
		opts.mixedPort = mixPort

		ctx, cancel := context.WithTimeout(c.ctx, 20*time.Second)
		defer cancel()
		live := r11MeasureExit(ctx, opts, exIP)
		c.mu.Lock()
		if live != nil {
			score := 0
			if live.Score != nil {
				score = *live.Score
			}
			asn := 0
			if live.ASN != nil {
				asn = *live.ASN
			}
			typ := "Datacenter"
			if live.Residential != nil && *live.Residential {
				typ = "Residential"
			}
			lbl := typ
			if score > 0 {
				lbl = fmt.Sprintf("%s · Risk %d", typ, score)
			}
			c.purityRes = &webPurityResult{
				IP:         live.IP,
				ASN:        asn,
				Org:        live.ASNOrg,
				Type:       typ,
				FraudScore: score,
				RiskLabel:  lbl,
				CheckedAt:  time.Now().Format("15:04:05"),
			}
			c.addLog("IPPure 出口检测: "+live.IP+" · "+lbl, 0, false, false)
		} else {
			c.addLog("IPPure 出口检测暂不可达", 1, false, false)
		}
		c.mu.Unlock()
	}()
	c.writeOKState(w)
}

func (c *webController) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	dir, _ := appDir()
	sp, _ := settingsPath()
	cDir, _ := coreDir()

	c.mu.RLock()
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s (%s)\n", productName, shortVersion(), buildStamp)
	fmt.Fprintf(&b, "data: %s\nsettings: %s\ncore: %s\ncore_version: %s\n", dir, sp, core.CoreInDir(cDir), c.coreVersion)
	fmt.Fprintf(&b, "connected: %v  proto: %s  mode: %s  endpoint: %s  exit_ip: %s\n\n",
		c.connected, c.set.Proto, c.set.ProxyMode, c.status.Endpoint, c.status.ExitIP)
	for _, l := range c.logs {
		fmt.Fprintf(&b, "%s [%d] %s\n", l.TS, l.Level, l.Text)
	}
	c.mu.RUnlock()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

func (c *webController) handleLogsExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.RLock()
	logs := append([]webLogEntry(nil), c.logs...)
	c.mu.RUnlock()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	for _, line := range logs {
		_, _ = fmt.Fprintf(w, "%s [%s] %s\n", line.TS, logLevelName(line.Level), line.Text)
	}
}

func logLevelName(level int) string {
	switch level {
	case 2:
		return "ERROR"
	case 1:
		return "WARN"
	default:
		return "INFO"
	}
}

func (c *webController) handleLogsClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.mu.Lock()
	c.logs = nil
	c.mu.Unlock()
	c.notifyChanged()
	c.writeOKState(w)
}

func (c *webController) handleElevate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if err := relaunchElevated(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c.writeOKState(w)
	go c.shutdown()
}

func (c *webController) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	c.writeOKState(w)
	go c.shutdown()
}

// Keep unused imports clean cleanly.
var _ = netip.Addr{}
var _ = strconv.Itoa
var _ = sort.Slice
var _ atomic.Int64
