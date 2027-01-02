package voracore

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

var (
	globalMu sync.Mutex
	current  *activeTunnel
)

// ScanWarpEndpoints registers (or loads) the WARP WireGuard account, concurrently
// scans up to maxCandidates Cloudflare WARP endpoints using real Noise_IKpsk2
// WireGuard Handshake RTT over protected UDP sockets, and returns a JSON array
// of EndpointResult sorted by lowest RTT.
func ScanWarpEndpoints(configDir string, protector SocketProtector, maxCandidates int) string {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	acc, err := loadOrRegisterWarpAccount(ctx, configDir, protector)
	if err != nil {
		raw, _ := json.Marshal(map[string]any{"error": err.Error()})
		return string(raw)
	}
	results := scanWarpEndpointsConcurrent(ctx, configDir, protector, acc, maxCandidates)
	raw, _ := json.Marshal(map[string]any{
		"endpoints": results,
		"count":     len(results),
	})
	return string(raw)
}

// StartTunnel starts the Go WARP WireGuard engine (with automatic endpoint speed
// ranking matching Windows v4.6.19 custom_exit_speed.go) + optional HTTP/SOCKS5
// chained exit + local 127.0.0.1 HTTP/SOCKS5 listeners + optional Android tunFd
// full-device VPN forwarding (pass tunFd < 0 for proxy-only mode).
func StartTunnel(tunFd int, configJSON string, configDir string, protector SocketProtector) string {
	var cfg TunnelConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return marshalErr(fmt.Errorf("invalid config json: %w", err))
	}

	StopTunnel()

	ctx, cancel := context.WithCancel(context.Background())
	acc, err := loadOrRegisterWarpAccount(ctx, configDir, protector)
	if err != nil {
		cancel()
		return marshalErr(err)
	}

	// Pick endpoint: explicit > fast Asia/Singapore cache (<=110ms) > live 128-way real-WG handshake scan.
	usedCache := false
	var candidates []EndpointResult
	if cfg.Endpoint != "" {
		candidates = []EndpointResult{{Endpoint: cfg.Endpoint, RTTMs: 0}}
	} else {
		candidates = loadEndpointCache(configDir)
		if len(candidates) > 0 && candidates[0].RTTMs <= 110 {
			usedCache = true
		} else {
			candidates = scanWarpEndpointsConcurrent(ctx, configDir, protector, acc, 128)
		}
		if len(candidates) == 0 {
			candidates = []EndpointResult{
				{Endpoint: "8.35.211.254:2408", RTTMs: 0},
				{Endpoint: "8.35.211.202:2408", RTTMs: 0},
				{Endpoint: "8.39.125.116:2408", RTTMs: 0},
				{Endpoint: "8.39.125.111:2408", RTTMs: 0},
				{Endpoint: "8.6.112.71:2408", RTTMs: 0},
				{Endpoint: "8.39.214.54:2408", RTTMs: 0},
			}
		}
	}

	raceCandidates := func(list []EndpointResult) *activeTunnel {
		maxTry := 6
		if len(list) < maxTry {
			maxTry = len(list)
		}
		type raceResult struct {
			cand   *activeTunnel
			bps    int64
			exitIP string
		}
		raceBudget := 7 * time.Second
		if cfg.ChainExit.enabled() {
			raceBudget = 11 * time.Second
		}
		raceCtx, raceCancel := context.WithTimeout(ctx, raceBudget)
		resCh := make(chan raceResult, maxTry)
		for i := 0; i < maxTry; i++ {
			ep := list[i]
			go func(ep EndpointResult) {
				dev, tnet, bind, err := startWireGuardNetstack(acc, ep.Endpoint, cfg.MTU, protector)
				if err != nil {
					resCh <- raceResult{}
					return
				}
				cand := &activeTunnel{
					ctx:      ctx,
					cancel:   cancel,
					dev:      dev,
					tnet:     tnet,
					bind:     bind,
					domains:  newDomainCache(),
					cfg:      cfg,
					endpoint: ep.Endpoint,
					rttMs:    ep.RTTMs,
				}
				cand.state.Store("connecting")
				cand.exitIP.Store("")
				cand.exitCountry.Store("")
				cand.exitCountryCode.Store("")
				cand.exitCity.Store("")
				cand.lastErr.Store("")

				bps, exitIP := cand.measureSustainedSpeed(raceCtx)
				cand.speedBps = bps
				if exitIP != "" {
					cand.exitIP.Store(exitIP)
				}
				if exitIP == "" && bps <= 0 {
					cand.dev.Close()
					resCh <- raceResult{}
					return
				}
				resCh <- raceResult{cand: cand, bps: bps, exitIP: exitIP}
			}(ep)
		}

		var winner *activeTunnel
		var bestBps int64 = -1
		received := 0
		for received < maxTry {
			r := <-resCh
			received++
			if r.cand == nil {
				continue
			}
			if r.bps > bestBps {
				if winner != nil {
					winner.dev.Close()
				}
				winner = r.cand
				bestBps = r.bps
			} else {
				r.cand.dev.Close()
			}
			if r.bps >= 600*1024 && r.exitIP != "" {
				raceCancel()
				go func(rem int) {
					for j := 0; j < rem; j++ {
						if extra := <-resCh; extra.cand != nil {
							extra.cand.dev.Close()
						}
					}
				}(maxTry - received)
				break
			}
		}
		raceCancel()
		return winner
	}

	best := raceCandidates(candidates)
	// Windows-parity speed floor: if cached endpoints failed OR measured below
	// 384 KB/s, auto-rescan fresh 128 candidates (Singapore-weighted) and keep the faster tunnel!
	if cfg.Endpoint == "" && usedCache && (best == nil || (cfg.SpeedProbe && best.speedBps < 384*1024)) {
		fresh := scanWarpEndpointsConcurrent(ctx, configDir, protector, acc, 128)
		if len(fresh) > 0 {
			if cand2 := raceCandidates(fresh); cand2 != nil {
				if best == nil || cand2.speedBps > best.speedBps {
					if best != nil {
						best.dev.Close()
					}
					best = cand2
				} else {
					cand2.dev.Close()
				}
			}
		}
	}

	if best == nil {
		cancel()
		return marshalErr(fmt.Errorf("all WARP WireGuard candidates failed data-plane check"))
	}

	_ = best.startLocalProxies()
	socksPort := cfg.SOCKS5Port
	if socksPort <= 0 {
		socksPort = 1080
	}
	if tunFd >= 0 {
		attachTunFd(tunFd, cfg.MTU, socksPort)
	}
	best.state.Store("connected")
	go best.runRateTicker()
	go best.fetchExitGeoIP()

	globalMu.Lock()
	current = best
	globalMu.Unlock()

	return GetStatusJSON()
}

// AttachPsiphonTun binds Android's tunFd to the already-running Go WARP
// WireGuard underlay while routing all SOCKS5/TUN app traffic through Psiphon's
// local SOCKS5 port (Psiphon itself dials out via our 127.0.0.1:8080 WARP proxy).
func AttachPsiphonTun(tunFd int, mtu int, psiphonSocksPort int) string {
	globalMu.Lock()
	t := current
	globalMu.Unlock()
	if t == nil {
		return marshalErr(fmt.Errorf("warp underlay not running"))
	}
	if psiphonSocksPort <= 0 {
		return marshalErr(fmt.Errorf("invalid psiphon socks port %d", psiphonSocksPort))
	}
	// Re-protect the WARP UDP socket now that tun0 is established so WireGuard
	// packets never loop back into tun0 after Builder.establish().
	if t.bind != nil {
		t.bind.Reprotect()
	}
	t.psiphonPort.Store(int32(psiphonSocksPort))
	socksPort := t.cfg.SOCKS5Port
	if socksPort <= 0 {
		socksPort = 1080
	}
	if tunFd >= 0 {
		attachTunFd(tunFd, mtu, socksPort)
	}
	t.state.Store("connected")
	go t.fetchExitGeoIP()
	return GetStatusJSON()
}

// ReprotectTunnel re-protects the active Go WARP WireGuard UDP socket via
// VpnService.protect(fd) after Android establishes or replaces tun0 (e.g. when
// Rust VPN Gate / OpenVPN finishes building its final_network TUN).
func ReprotectTunnel() {
	globalMu.Lock()
	t := current
	globalMu.Unlock()
	if t != nil && t.bind != nil {
		t.bind.Reprotect()
	}
}

// StopTunnel tears down the active Go WARP WireGuard tunnel, TUN bridge, and listeners.
func StopTunnel() {
	detachTunFd()
	globalMu.Lock()
	t := current
	current = nil
	globalMu.Unlock()
	if t != nil {
		t.state.Store("disconnected")
		t.close()
	}
}

// GetStatusJSON returns the current live TunnelStatus JSON for 1Hz UI polling.
func GetStatusJSON() string {
	globalMu.Lock()
	t := current
	globalMu.Unlock()
	if t == nil {
		raw, _ := json.Marshal(TunnelStatus{State: "disconnected", Protocol: "wireguard"})
		return string(raw)
	}
	st, _ := t.state.Load().(string)
	ip, _ := t.exitIP.Load().(string)
	country, _ := t.exitCountry.Load().(string)
	countryCode, _ := t.exitCountryCode.Load().(string)
	city, _ := t.exitCity.Load().(string)
	errMsg, _ := t.lastErr.Load().(string)
	raw, _ := json.Marshal(TunnelStatus{
		State:           st,
		Protocol:        "wireguard",
		ActiveEndpoint:  t.endpoint,
		ExitIP:          ip,
		ExitCountry:     country,
		ExitCountryCode: countryCode,
		ExitCity:        city,
		RTTMs:           t.rttMs,
		SpeedBps:        t.speedBps,
		RxBytes:         t.rxBytes.Load(),
		TxBytes:         t.txBytes.Load(),
		RxBps:           t.rxBps.Load(),
		TxBps:           t.txBps.Load(),
		Error:           errMsg,
	})
	return string(raw)
}

func marshalErr(err error) string {
	raw, _ := json.Marshal(TunnelStatus{
		State:    "error",
		Protocol: "wireguard",
		Error:    err.Error(),
	})
	return string(raw)
}
