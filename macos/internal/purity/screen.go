package purity

import (
	"context"
	"sync"
	"time"
)

type Candidate struct{ ID, IP string }
type Report struct {
	Queried, Cached, Dropped, Unmeasured, IPureChecked, IPureVetoed int
	Ran                                                             bool
}
type Fetcher interface {
	FFraud(context.Context, string) *int
	IPure(context.Context, string) Level
}

// Screen takes a pre-ranked, freshly device-probed candidate pool. It preserves
// order, backfills rejected entries, resolves each IP once, and never turns a
// timeout into a low risk score. Cache is owned by this invocation.
func Screen(ctx context.Context, pool []Candidate, cache *Cache, fetch Fetcher, now time.Time) ([]Candidate, Report) {
	ctx, cancel := context.WithTimeout(ctx, OverallBudget)
	defer cancel()
	cache.Prune(now)
	if len(pool) > ProbePoolLimit {
		pool = pool[:ProbePoolLimit]
	}
	var report Report
	var kept []Candidate
	scores := map[string]*int{}
	levels := map[string]Level{}
	for start := 0; start < len(pool) && len(kept) < ShortlistLimit; start += MaxConcurrent {
		end := start + MaxConcurrent
		if end > len(pool) {
			end = len(pool)
		}
		chunk := pool[start:end]
		// Collect distinct unresolved IPs before dispatch; only the main goroutine
		// touches maps and cache. No background workers survive this call.
		var ips []string
		for _, n := range chunk {
			if _, ok := scores[n.IP]; ok {
				continue
			}
			scores[n.IP] = nil
			if v, ok := cache.FFraud[n.IP]; ok {
				s := v.Score
				scores[n.IP] = &s
				report.Cached++
			} else if ctx.Err() == nil && fetch != nil && validIP(n.IP) {
				ips = append(ips, n.IP)
			}
		}
		results := make([]*int, len(ips))
		var wg sync.WaitGroup
		for i, ip := range ips {
			wg.Add(1)
			go func(i int, ip string) { defer wg.Done(); results[i] = fetch.FFraud(ctx, ip) }(i, ip)
		}
		wg.Wait()
		report.Queried += len(ips)
		for i, ip := range ips {
			if validScore(results[i]) {
				s := *results[i]
				scores[ip] = &s
				cache.FFraud[ip] = ScoreEntry{s, time.Now()}
			}
		}
		ips = nil
		for _, n := range chunk {
			s := scores[n.IP]
			if s == nil || *s > FFraudThreshold {
				continue
			}
			if _, ok := levels[n.IP]; ok {
				continue
			}
			levels[n.IP] = ""
			if v, ok := cache.IPure[n.IP]; ok {
				levels[n.IP] = v.Level
			} else if ctx.Err() == nil && fetch != nil && validIP(n.IP) {
				ips = append(ips, n.IP)
			}
		}
		lr := make([]Level, len(ips))
		for i, ip := range ips {
			wg.Add(1)
			go func(i int, ip string) { defer wg.Done(); lr[i] = fetch.IPure(ctx, ip) }(i, ip)
		}
		wg.Wait()
		for i, ip := range ips {
			if l := ParseLevel(string(lr[i])); l != "" {
				levels[ip] = l
				cache.IPure[ip] = LevelEntry{l, time.Now()}
			}
		}
		for _, n := range chunk {
			if len(kept) >= ShortlistLimit {
				break
			}
			s := scores[n.IP]
			if s == nil {
				report.Unmeasured++
			} else {
				report.Ran = true
				if *s > FFraudThreshold {
					report.Dropped++
					continue
				}
				l := levels[n.IP]
				if l != "" {
					report.IPureChecked++
				}
				if l.Vetoes() {
					report.IPureVetoed++
					continue
				}
			}
			kept = append(kept, n)
		}
	}
	return kept, report
}
