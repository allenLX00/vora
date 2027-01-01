package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

const (
	// The first provider gets a head start. Only slow/unavailable responses
	// trigger the additional independent providers, so a normal fast response
	// still uses a single request. The hedge is for candidate connection verification, not periodic status.
	connectProbeHedge = 250 * time.Millisecond
	fastRelayMaxAge   = 10 * time.Minute
)

// A connect scan stops after a small usable set; standalone/manual scans
// never call this helper and therefore remain exhaustive.
func foregroundScanOptions(opts options) options {
	if opts.earlyStop == 0 {
		opts.earlyStop = connectEarlyStop
	}
	return opts
}

type exitProbeOutcome struct {
	state clientState
	err   error
}

func probeExitSource(ctx context.Context, client *http.Client, source string) (clientState, error) {
	var out clientState
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return out, err
	}
	if strings.HasPrefix(source, "https://speed.cloudflare.com") {
		req.Header.Set("Referer", metaReferer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out, fmt.Errorf("probe via tunnel: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return out, err
	}
	raw := string(body)
	m := parseMeta(raw)
	if net.ParseIP(m.ip) != nil {
		out.ExitIP, out.Country, out.Colo, out.NodeCity = m.ip, m.loc, m.colo, m.coloCity
	} else if ip := traceField(raw, "ip"); net.ParseIP(ip) != nil {
		out.ExitIP = ip
	} else if ip := strings.TrimSpace(raw); net.ParseIP(ip) != nil {
		out.ExitIP = ip
	}
	return out, nil
}

// A hedge is bounded to the existing total HTTPS probe budget. A winner must
// complete an actual 2xx through the proxy with a readable response body.
// A 2xx without exit IP still proves connectivity, but we wait for an IP
// if possible because the quality gate needs that separately. Cancel and join
// every losing request before another attempt can reuse the same local port.
func raceConnectExitProbe(parent context.Context, client *http.Client, sources []string, hedge, budget time.Duration) (clientState, error) {
	ctx, cancel := context.WithTimeout(parent, budget)
	results := make(chan exitProbeOutcome, len(sources))
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	for i, source := range sources {
		wg.Add(1)
		go func(delay time.Duration, url string) {
			defer wg.Done()
			if delay > 0 {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
			}
			if ctx.Err() != nil {
				return
			}
			probe, err := probeExitSource(ctx, client, url)
			results <- exitProbeOutcome{state: probe, err: err}
		}(time.Duration(i)*hedge, source)
	}
	var proof clientState
	proven := false
	var lastErr error
	for remaining := len(sources); remaining > 0; remaining-- {
		select {
		case result := <-results:
			if result.err != nil {
				lastErr = result.err
				continue
			}
			if err := parent.Err(); err != nil {
				return clientState{}, err
			}
			if result.state.ExitIP != "" {
				return result.state, nil
			}
			proof, proven = result.state, true
		case <-ctx.Done():
			if err := parent.Err(); err != nil {
				return clientState{}, err
			}
			if proven {
				return proof, nil
			}
			return clientState{}, ctx.Err()
		}
	}
	if err := parent.Err(); err != nil {
		return clientState{}, err
	}
	if proven {
		return proof, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no HTTPS probe source")
	}
	return clientState{}, lastErr
}

// raceHealthProbe accepts the first complete 2xx response, with or without an
// exit IP. The background guard only needs proof that a real request crossed
// the tunnel; a cheap 204 must not wait for a slower metadata provider.
func raceHealthProbe(parent context.Context, client *http.Client, sources []string, hedge, budget time.Duration) (clientState, error) {
	ctx, cancel := context.WithTimeout(parent, budget)
	results := make(chan exitProbeOutcome, len(sources))
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	for i, source := range sources {
		wg.Add(1)
		go func(delay time.Duration, url string) {
			defer wg.Done()
			if delay > 0 {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
			}
			if ctx.Err() != nil {
				return
			}
			probe, err := probeExitSource(ctx, client, url)
			results <- exitProbeOutcome{state: probe, err: err}
		}(time.Duration(i)*hedge, source)
	}
	var lastErr error
	for remaining := len(sources); remaining > 0; remaining-- {
		select {
		case result := <-results:
			if result.err != nil {
				lastErr = result.err
				continue
			}
			if err := parent.Err(); err != nil {
				return clientState{}, err
			}
			return result.state, nil
		case <-ctx.Done():
			if err := parent.Err(); err != nil {
				return clientState{}, err
			}
			if lastErr != nil {
				return clientState{}, lastErr
			}
			return clientState{}, ctx.Err()
		}
	}
	if err := parent.Err(); err != nil {
		return clientState{}, err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no health probe source")
	}
	return clientState{}, lastErr
}

func fetchFastExitProbe(ctx context.Context, mixedPort int) (clientState, error) {
	if g, ok := ctx.Value(verifyGateContextKey{}).(*recoveryGate); ok && g.valid() && g.Port == mixedPort {
		c := privateHTTPClient(ctx, mixedPort, probeTimeout); defer c.CloseIdleConnections()
		return raceConnectExitProbe(ctx, c, dataPlaneSources, connectProbeHedge, probeBudget)
	}
	return raceConnectExitProbe(ctx, exitProbeClient(mixedPort), dataPlaneSources, connectProbeHedge, probeBudget)
}

func fetchHealthExitProbe(ctx context.Context, mixedPort int, budget time.Duration) (clientState, error) {
	if g, ok := ctx.Value(verifyGateContextKey{}).(*recoveryGate); ok && g.valid() && g.Port == mixedPort {
		c := privateHTTPClient(ctx, mixedPort, probeTimeout); defer c.CloseIdleConnections()
		return raceConnectExitProbe(ctx, c, dataPlaneSources, healthProbeHedge, budget)
	}
	return raceConnectExitProbe(ctx, exitProbeClient(mixedPort), dataPlaneSources, healthProbeHedge, budget)
}

func fetchHealthLivenessProbe(ctx context.Context, mixedPort int, budget time.Duration) (clientState, error) {
	if g, ok := ctx.Value(verifyGateContextKey{}).(*recoveryGate); ok && g.valid() && g.Port == mixedPort {
		c := privateHTTPClient(ctx, mixedPort, probeTimeout)
		defer c.CloseIdleConnections()
		return raceHealthProbe(ctx, c, healthLivenessSources, healthProbeHedge, budget)
	}
	return raceHealthProbe(ctx, exitProbeClient(mixedPort), healthLivenessSources, healthProbeHedge, budget)
}

// Retry the recent successful base first, but only within the already
// ranked, working shortlist. Explicit pin, rescan and throughput ranking
// retain the original ordering.
func preferRecentBase(cands []cachedEndpoint, opts options, st clientState, now time.Time) []cachedEndpoint {
	if opts.pick != "" || opts.scanNow || opts.through != "" || st.SubMode ||
		normalizeRank(opts.endpointRank) == rankSpeed || st.Proto != opts.proto ||
		st.Family != opts.ipFamily() || st.Endpoint == "" {
		return cands
	}
	at, err := time.Parse(time.RFC3339, st.StartedAt)
	if err != nil || now.Sub(at) < 0 || now.Sub(at) > fastRelayMaxAge {
		return cands
	}
	for i, ce := range cands {
		if i > 0 && ce.Working && ce.Endpoint == st.Endpoint {
			ordered := append([]cachedEndpoint(nil), cands...)
			copy(ordered[1:i+1], ordered[:i])
			ordered[0] = ce
			return ordered
		}
	}
	return cands
}

// Only a recently successful, sufficiently fast relay in the requested
// country qualifies for the one-attempt fast lane. Cached screening is a
// ranking hint, not evidence of the current exit: the normal live OpenVPN
// checks still run (HTTPS, download, independent IPv4 echo and R11 gate).
func selectFastRelay(nodes []vpnGateNode, region string, last vpnGateLastFile, speeds map[string]int64, failed map[string]time.Time, cache *purity.Cache, now time.Time) (vpnGateNode, bool) {
	if region == "" || !strings.EqualFold(region, last.Country) ||
		last.ID == "" || last.At.IsZero() || now.Sub(last.At) < 0 ||
		now.Sub(last.At) > fastRelayMaxAge || speeds[last.ID] < openvpnMinBps {
		return vpnGateNode{}, false
	}
	if at, ok := failed[last.ID]; ok && now.Sub(at) >= 0 && now.Sub(at) < vpnGateFailTTL {
		return vpnGateNode{}, false
	}
	if cache == nil {
		return vpnGateNode{}, false
	}
	cache.Prune(now)
	for _, node := range nodes {
		if node.id() != last.ID || !strings.EqualFold(node.CountryShort, region) ||
			node.Proto != "tcp" || net.ParseIP(node.IP) == nil || node.Port <= 0 ||
			node.Port > 65535 || node.Profile == "" || r11GateClass(node) == 2 {
			continue
		}
		// Never override a cached rejection or bypass an unknown pre-screen.
		ff, ok := cache.FFraud[node.IP]
		if !ok || ff.Score > purity.FFraudThreshold || cache.IPure[node.IP].Level.Vetoes() ||
			purityCacheRejectsIP(cache, node.IP, now) {
			continue
		}
		node.MeasuredBps = speeds[node.id()]
		return node, true
	}
	return vpnGateNode{}, false
}

func fastRelayForConnect(nodes []vpnGateNode, region string) (vpnGateNode, bool) {
	last, ok := loadLastGoodVPNGate()
	if !ok {
		return vpnGateNode{}, false
	}
	vpnGateFailMu.Lock()
	failed := loadVPNGateFailuresLocked()
	vpnGateFailMu.Unlock()
	now := time.Now()
	cache := r11PurityCache()
	n, ok := selectFastRelay(nodes, region, last, vpnGateSpeedSnapshot(), failed, cache, now)
	if !ok || knownBadRelay(cache, vpnGateHistorySnapshot(), n, now) { return vpnGateNode{}, false }
	return n, true
}

// fastRelaysForConnect returns up to two recently verified, purity-eligible
// same-region TCP relays (last-good first, then recent history backups) so a
// single cooled-down node does not force a full cold R11 screening sweep.
func fastRelaysForConnect(nodes []vpnGateNode, region string) []vpnGateNode {
	if region == "" {
		return nil
	}
	now := time.Now()
	speeds := vpnGateSpeedSnapshot()
	vpnGateFailMu.Lock()
	failed := loadVPNGateFailuresLocked()
	vpnGateFailMu.Unlock()
	cache := r11PurityCache()
	if cache == nil {
		return nil
	}
	cache.Prune(now)
	history := vpnGateHistorySnapshot()
	var out []vpnGateNode
	seen := map[string]bool{}
	if first, ok := fastRelayForConnect(nodes, region); ok && !knownBadRelay(cache,history,first,now) {
		out = append(out, first)
		seen[first.id()] = true
	}
	var extras []vpnGateNode
	for _, n := range nodes {
		id := n.id()
		if len(out)+len(extras) >= 8 || seen[id] || !strings.EqualFold(n.CountryShort, region) ||
			n.Proto != "tcp" || net.ParseIP(n.IP) == nil || n.Port <= 0 || n.Port > 65535 ||
			n.Profile == "" || r11GateClass(n) == 2 {
			continue
		}
		if speeds[id] < openvpnMinBps {
			continue
		}
		if at, ok := failed[id]; ok && now.Sub(at) >= 0 && now.Sub(at) < vpnGateFailTTL {
			continue
		}
		if ff, ok := cache.FFraud[n.IP]; !ok || ff.Score > purity.FFraudThreshold || cache.IPure[n.IP].Level.Vetoes() || knownBadRelay(cache,history,n,now) {
			continue
		}
		h, ok := history[id]
		if !ok || h.Successes == 0 || now.Sub(h.LastSuccessAt) > 2*time.Hour {
			continue
		}
		n.MeasuredBps = speeds[id]
		extras = append(extras, n)
	}
	if len(extras) > 0 {
		ranked, _ := rankVPNGateRecovery(extras, region, "", "", failed, cache, speeds, history, now, 2-len(out))
		for _, n := range ranked {
			if len(out) >= 2 {
				break
			}
			if !seen[n.id()] {
				out = append(out, n)
				seen[n.id()] = true
			}
		}
	}
	return out
}
