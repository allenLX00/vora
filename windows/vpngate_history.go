package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

const (
	vpnGateHistoryName = "vpngate-history.json"
	vpnGateHistoryTTL  = 24 * time.Hour
	vpnGateHistoryMax  = 256
)

type vpnGateHistoryEntry struct {
	Successes     int       `json:"ok"`
	Failures      int       `json:"fail"`
	LastSuccessAt time.Time `json:"last_ok,omitempty"`
	LastFailAt    time.Time `json:"last_fail,omitempty"`
	LastConnectMS int64     `json:"last_ms,omitempty"`
	LastExitIP string `json:"last_exit_ip,omitempty"`
	LastExitAt time.Time `json:"last_exit_at,omitempty"`
}

type vpnGateHistoryFile struct {
	Entries map[string]vpnGateHistoryEntry `json:"entries"`
}

var vpnGateHistoryMu sync.Mutex

func vpnGateHistoryPath() (string, error) {
	d, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, vpnGateHistoryName), nil
}

func loadVPNGateHistoryLocked() map[string]vpnGateHistoryEntry {
	p, err := vpnGateHistoryPath()
	if err != nil {
		return map[string]vpnGateHistoryEntry{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return map[string]vpnGateHistoryEntry{}
	}
	var f vpnGateHistoryFile
	if json.Unmarshal(raw, &f) != nil || f.Entries == nil {
		return map[string]vpnGateHistoryEntry{}
	}
	return f.Entries
}

func saveVPNGateHistoryLocked(m map[string]vpnGateHistoryEntry, now time.Time) {
	for id, e := range m {
		latest := e.LastSuccessAt
		if e.LastFailAt.After(latest) { latest = e.LastFailAt }
		if e.LastExitAt.After(latest) { latest=e.LastExitAt }
		if latest.IsZero() || now.Sub(latest) > vpnGateHistoryTTL {
			delete(m, id)
		}
	}
	if len(m) > vpnGateHistoryMax {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			ai := m[keys[i]].LastSuccessAt
			if m[keys[i]].LastFailAt.After(ai) {
				ai = m[keys[i]].LastFailAt
			}
			if m[keys[i]].LastExitAt.After(ai) { ai=m[keys[i]].LastExitAt }
			aj := m[keys[j]].LastSuccessAt
			if m[keys[j]].LastFailAt.After(aj) {
				aj = m[keys[j]].LastFailAt
			}
			if m[keys[j]].LastExitAt.After(aj) { aj=m[keys[j]].LastExitAt }
			return ai.Before(aj)
		})
		for _, k := range keys[:len(keys)-vpnGateHistoryMax] {
			delete(m, k)
		}
	}
	p, err := vpnGateHistoryPath()
	if err != nil {
		return
	}
	raw, err := json.MarshalIndent(vpnGateHistoryFile{Entries: m}, "", "  ")
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".vg-hist-*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return
	}
	if tmp.Close() == nil {
		_ = os.Rename(tmp.Name(), p)
	}
}

func recordVPNGateSuccess(id string, elapsedMS int64) {
	if id == "" {
		return
	}
	now := time.Now()
	vpnGateHistoryMu.Lock()
	defer vpnGateHistoryMu.Unlock()
	unlock,ok,err:=trySessionLock("vpngate-history-write.lock")
	if err!=nil || !ok { return }; defer unlock()
	m := loadVPNGateHistoryLocked()
	e := m[id]
	e.Successes++
	e.LastSuccessAt = now
	if elapsedMS > 0 {
		e.LastConnectMS = elapsedMS
	}
	m[id] = e
	saveVPNGateHistoryLocked(m, now)
}

func recordVPNGateFailure(id string) {
	if id == "" {
		return
	}
	now := time.Now()
	vpnGateHistoryMu.Lock()
	defer vpnGateHistoryMu.Unlock()
	unlock,ok,err:=trySessionLock("vpngate-history-write.lock")
	if err!=nil || !ok { return }; defer unlock()
	m := loadVPNGateHistoryLocked()
	e := m[id]
	e.Failures++
	e.LastFailAt = now
	m[id] = e
	saveVPNGateHistoryLocked(m, now)
}

func vpnGateHistorySnapshot() map[string]vpnGateHistoryEntry {
	now := time.Now()
	vpnGateHistoryMu.Lock()
	defer vpnGateHistoryMu.Unlock()
	raw := loadVPNGateHistoryLocked()
	out := make(map[string]vpnGateHistoryEntry, len(raw))
	for id, e := range raw {
		latest := e.LastSuccessAt
		if e.LastFailAt.After(latest) { latest = e.LastFailAt }
		if e.LastExitAt.After(latest) { latest=e.LastExitAt }
		if !latest.IsZero() && now.Sub(latest) <= vpnGateHistoryTTL && now.Sub(latest) >= 0 {
			out[id] = e
		}
	}
	return out
}

func rememberVPNGateExit(id, ip string) {
	if id=="" || net.ParseIP(ip)==nil { return }
	now:=time.Now()
	vpnGateHistoryMu.Lock()
	defer vpnGateHistoryMu.Unlock()
	unlock,ok,err:=trySessionLock("vpngate-history-write.lock")
	if err!=nil || !ok { return }
	defer unlock()
	m:=loadVPNGateHistoryLocked()
	e:=m[id]; e.LastExitIP=ip; e.LastExitAt=now; m[id]=e
	saveVPNGateHistoryLocked(m,now)
}
func vpnGateKnownBad(n vpnGateNode) bool {
	return knownBadRelay(r11PurityCache(),vpnGateHistorySnapshot(),n,time.Now())
}
func knownBadRelay(cache *purity.Cache, history map[string]vpnGateHistoryEntry, n vpnGateNode, now time.Time) bool {
	if purityCacheRejectsIP(cache,n.IP,now) { return true }
	h := history[n.id()]
	age:=now.Sub(h.LastExitAt)
	return !h.LastExitAt.IsZero() && age>=0 && age<=vpnGateHistoryTTL && purityCacheRejectsIP(cache,h.LastExitIP,now)
}

// vpnGateReliabilityScore returns a bounded score in (0, 1.5] favoring relays
// with higher smoothed success rate, recent verified success, and no recent failure.
func vpnGateReliabilityScore(e vpnGateHistoryEntry, now time.Time) float64 {
	// Laplace-smoothed success rate keeps untested nodes neutral (0.5).
	rate := float64(e.Successes+1) / float64(e.Successes+e.Failures+2)
	score := rate
	if !e.LastSuccessAt.IsZero() {
		age := now.Sub(e.LastSuccessAt)
		switch {
		case age >= 0 && age <= 15*time.Minute:
			score += 0.35
		case age >= 0 && age <= 2*time.Hour:
			score += 0.20
		case age >= 0 && age <= 6*time.Hour:
			score += 0.10
		}
	}
	if !e.LastFailAt.IsZero() {
		age := now.Sub(e.LastFailAt)
		if age >= 0 && age <= vpnGateFailTTL {
			score -= 0.40
		} else if age >= 0 && age <= time.Hour {
			score -= 0.15
		}
	}
	return score
}

func purityCacheRejectsIP(cache *purity.Cache, ip string, now time.Time) bool {
	if cache == nil || ip == "" {
		return false
	}
	if cache.RejectedIP(ip,now) { return true }
	if ff, ok := cache.FFraud[ip]; ok && ff.Score > purity.FFraudThreshold && !ff.At.IsZero() && now.Sub(ff.At)>=0 && now.Sub(ff.At)<=purity.CacheTTL {
		return true
	}
	if lvl, ok := cache.IPure[ip]; ok && lvl.Level.Vetoes() && !lvl.At.IsZero() && now.Sub(lvl.At)>=0 && now.Sub(lvl.At)<=purity.CacheTTL {
		return true
	}
	return cache.PurityTier(ip, now) == 2
}

// rankVPNGateRecovery selects and orders VPN Gate recovery candidates strictly
// from local cache + reliability history + purity cache, with ZERO host-direct
// TCP blocking. It returns (ordered, fellBackAbroad).
func rankVPNGateRecovery(nodes []vpnGateNode, region, pin, excludeID string, failed map[string]time.Time, cache *purity.Cache, speeds map[string]int64, history map[string]vpnGateHistoryEntry, now time.Time, max int) ([]vpnGateNode, bool) {
	if cache != nil {
		cache.Prune(now)
	}
	region = strings.ToUpper(strings.TrimSpace(region))
	isCooling := func(id string) bool {
		at, ok := failed[id]
		return ok && now.Sub(at) >= 0 && now.Sub(at) < vpnGateFailTTL
	}
	sortPool := func(pool []vpnGateNode) {
		sort.SliceStable(pool, func(i, j int) bool {
			a, b := pool[i], pool[j]
			if (pin != "" && a.id() == pin) != (pin != "" && b.id() == pin) {
				return pin != "" && a.id() == pin
			}
			// TCP relays consistently outperform UDP relays through WARP.
			atcp, btcp := strings.EqualFold(a.Proto, "tcp"), strings.EqualFold(b.Proto, "tcp")
			if atcp != btcp {
				return atcp
			}
			if ca, cb := isCooling(a.id()), isCooling(b.id()); ca != cb {
				return !ca
			}
			if xa, xb := r11GateClass(a), r11GateClass(b); xa != xb {
				return xa < xb
			}
			if cache != nil {
				if pa, pb := cache.PurityTier(a.IP, now), cache.PurityTier(b.IP, now); pa != pb {
					return pa < pb
				}
			}
			if sa, sb := vpnGateSpeedTier(a.MeasuredBps), vpnGateSpeedTier(b.MeasuredBps); sa != sb {
				return sa < sb
			}
			ra := vpnGateReliabilityScore(history[a.id()], now)
			rb := vpnGateReliabilityScore(history[b.id()], now)
			if ra != rb {
				return ra > rb
			}
			if a.MeasuredBps != b.MeasuredBps {
				return a.MeasuredBps > b.MeasuredBps
			}
			if a.LatencyMS > 0 && b.LatencyMS > 0 && a.LatencyMS != b.LatencyMS {
				return a.LatencyMS < b.LatencyMS
			}
			if a.Score != b.Score {
				return a.Score > b.Score
			}
			return a.id() < b.id()
		})
	}

	var inFresh, inCooling, outFresh, outCooling []vpnGateNode
	seen := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		if n.IP == "" || n.Port <= 0 || n.Port > 65535 || n.Profile == "" || net.ParseIP(n.IP) == nil {
			continue
		}
		id := n.id()
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if excludeID != "" && id == excludeID && id != pin {
			continue
		}
		// Never spend a recovery attempt on an exit already rejected by purity cache.
		if knownBadRelay(cache,history,n,now) {
			continue
		}
		if bps, ok := speeds[id]; ok {
			n.MeasuredBps = bps
		}
		sameCountry := region == "" || strings.EqualFold(n.CountryShort, region)
		cool := isCooling(id)
		switch {
		case sameCountry && !cool:
			inFresh = append(inFresh, n)
		case sameCountry && cool:
			inCooling = append(inCooling, n)
		case !cool:
			outFresh = append(outFresh, n)
		default:
			outCooling = append(outCooling, n)
		}
	}
	sortPool(inFresh)
	sortPool(inCooling)
	sortPool(outFresh)
	sortPool(outCooling)

	out := make([]vpnGateNode, 0, len(inFresh)+len(outFresh))
	fellBackAbroad := false
	// Respect country selection: try fresh same-country first, then cooling
	// same-country before ever leaving the requested region.
	out = append(out, inFresh...)
	if len(out) == 0 && len(inCooling) > 0 {
		out = append(out, inCooling...)
	}
	if len(out) == 0 && region != "" && len(outFresh) > 0 {
		out = append(out, outFresh...)
		fellBackAbroad = true
	} else if region == "" {
		out = append(out, outFresh...)
	}
	if len(out) == 0 && len(outCooling) > 0 {
		out = append(out, outCooling...)
		if region != "" {
			fellBackAbroad = true
		}
	}
	if max > 0 && len(out) > max {
		out = out[:max]
	}
	return out, fellBackAbroad
}

// nextRecoveryPair picks the next (base, relay) combination for recovery,
// strictly keeping a proven working base endpoint ahead of unproven bases so
// recovery never drops a verified base just to wait on a 32s cold handshake.
func nextRecoveryPair(bases []cachedEndpoint, relays []vpnGateNode, provenBases, deadBases, deadRelays, triedPairs map[string]bool) (cachedEndpoint, int, bool) {
	// Pass 1: try untried relays on proven bases first.
	for _, ce := range bases {
		if deadBases[ce.Endpoint] || !provenBases[ce.Endpoint] {
			continue
		}
		for i, n := range relays {
			if deadRelays[n.id()] {
				continue
			}
			key := ce.Endpoint + "|" + n.id()
			if triedPairs[key] {
				continue
			}
			return ce, i, true
		}
	}
	// Pass 2: try untried relays on remaining unproven bases.
	for _, ce := range bases {
		if deadBases[ce.Endpoint] || provenBases[ce.Endpoint] {
			continue
		}
		for i, n := range relays {
			if deadRelays[n.id()] {
				continue
			}
			key := ce.Endpoint + "|" + n.id()
			if triedPairs[key] {
				continue
			}
			return ce, i, true
		}
	}
	return cachedEndpoint{}, -1, false
}
