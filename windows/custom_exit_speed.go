package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	customExitBaseSpeedName = "custom-exit-bases.json"
	// WARP base quality changes slowly enough that six hours of speed memory
	// avoids re-learning the same ranking on every reconnect, while a stale
	// ranking from another time of day ages out.
	customExitBaseSpeedTTL = 6 * time.Hour
	// Custom exit verification uses a larger payload than the plain-WARP
	// 128 KiB probe. The double hop's 100-300 ms RTT makes the tiny transfer
	// dominated by TCP slow start and under-report sustained throughput.
	customExitSpeedProbeBytes   = 512 * 1024
	customExitSpeedProbeTimeout = 25 * time.Second
	// Do not settle for a connection whose verified exit throughput is below
	// this floor while another attempt may recover a faster proxy route.
	// The 512 KiB probe makes this a sustained-ish measurement.
	customExitAcceptBps    = 384 * 1024
	customExitSpeedAttempts = 3
)

type customExitBaseSpeedEntry struct {
	Bps int64     `json:"bps"`
	At  time.Time `json:"at"`
}

type customExitBaseSpeedFile struct {
	Entries map[string]customExitBaseSpeedEntry `json:"entries"`
}

var customExitBaseSpeedMu sync.Mutex

func customExitBaseSpeedPath() (string, error) {
	dir, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, customExitBaseSpeedName), nil
}

// Keyed by WARP endpoint + redacted custom exit so switching to another
// custom proxy starts with a clean speed history for that proxy.
func customExitBaseSpeedKey(endpoint string, exit customExitProxy) string {
	return endpoint + "|" + exit.redactedURL()
}

func loadCustomExitBaseSpeedsLocked(now time.Time) map[string]customExitBaseSpeedEntry {
	p, err := customExitBaseSpeedPath()
	if err != nil {
		return map[string]customExitBaseSpeedEntry{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return map[string]customExitBaseSpeedEntry{}
	}
	var f customExitBaseSpeedFile
	if json.Unmarshal(raw, &f) != nil || f.Entries == nil {
		return map[string]customExitBaseSpeedEntry{}
	}
	out := make(map[string]customExitBaseSpeedEntry, len(f.Entries))
	for k, v := range f.Entries {
		if v.Bps <= 0 || v.At.IsZero() || v.At.After(now) || now.Sub(v.At) >= customExitBaseSpeedTTL {
			continue
		}
		out[k] = v
	}
	return out
}

func saveCustomExitBaseSpeedsLocked(m map[string]customExitBaseSpeedEntry) {
	p, err := customExitBaseSpeedPath()
	if err != nil {
		return
	}
	raw, err := json.MarshalIndent(customExitBaseSpeedFile{Entries: m}, "", "  ")
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".custom-exit-bases-*.tmp")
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

// customExitBaseSpeedsForExit returns endpoint -> last measured Bps for one
// custom exit proxy. Entries for other proxies are ignored.
func customExitBaseSpeedsForExit(exit customExitProxy, now time.Time) map[string]int64 {
	customExitBaseSpeedMu.Lock()
	defer customExitBaseSpeedMu.Unlock()
	all := loadCustomExitBaseSpeedsLocked(now)
	suffix := "|" + exit.redactedURL()
	out := map[string]int64{}
	for k, v := range all {
		if !strings.HasSuffix(k, suffix) {
			continue
		}
		endpoint := strings.TrimSuffix(k, suffix)
		if endpoint != "" && v.Bps > 0 {
			out[endpoint] = v.Bps
		}
	}
	return out
}

func recordCustomExitBaseSpeed(key string, bps int64) {
	if key == "" || bps <= 0 {
		return
	}
	now := time.Now()
	customExitBaseSpeedMu.Lock()
	defer customExitBaseSpeedMu.Unlock()
	unlock, ok, err := trySessionLock("custom-exit-bases-write.lock")
	if err != nil || !ok {
		return
	}
	defer unlock()
	m := loadCustomExitBaseSpeedsLocked(now)
	m[key] = customExitBaseSpeedEntry{Bps: bps, At: now}
	saveCustomExitBaseSpeedsLocked(m)
}

// orderCustomExitBases keeps the fastest raw WARP bases first. Raw WARP
// throughput (cachedEndpoint.Speed, measured by rankEndpointsBySpeed without
// the custom proxy) is the primary key; the custom-exit end-to-end history is
// only a fallback for bases whose raw WARP speed could not be measured.
func orderCustomExitBases(cands []cachedEndpoint, speeds map[string]int64) []cachedEndpoint {
	out := append([]cachedEndpoint(nil), cands...)
	// Stable partition: measured raw-WARP bases first, descending by Mbps.
	sort.SliceStable(out, func(i, j int) bool {
		ai, aj := out[i].Speed, out[j].Speed
		if ai > 0 && aj > 0 {
			return ai > aj
		}
		if (ai > 0) != (aj > 0) {
			return ai > 0
		}
		return false
	})
	// Among bases without raw-WARP speed, prefer the one with the best
	// observed end-to-end custom-exit rate.
	start := 0
	for start < len(out) && out[start].Speed > 0 {
		start++
	}
	if start >= len(out) || len(speeds) == 0 {
		return out
	}
	tail := out[start:]
	sort.SliceStable(tail, func(i, j int) bool {
		bi, oki := speeds[tail[i].Endpoint]
		bj, okj := speeds[tail[j].Endpoint]
		if oki && okj {
			return bi > bj
		}
		if oki != okj {
			return oki
		}
		return false
	})
	copy(out[start:], tail)
	return out
}

// customExitAttemptPlan chooses at most customExitSpeedAttempts entries.
// Prefer distinct fastest bases; if fewer bases exist, retry the fastest one
// so a transiently slow proxy path gets another chance.
func customExitAttemptPlan(cands []cachedEndpoint) []cachedEndpoint {
	plan := make([]cachedEndpoint, 0, customExitSpeedAttempts)
	for i := 0; i < len(cands) && len(plan) < customExitSpeedAttempts; i++ {
		plan = append(plan, cands[i])
	}
	for len(plan) > 0 && len(plan) < customExitSpeedAttempts {
		plan = append(plan, plan[0])
	}
	return plan
}
