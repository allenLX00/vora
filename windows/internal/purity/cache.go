package purity

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type ScoreEntry struct {
	Score int       `json:"score"`
	At    time.Time `json:"at"`
}
type LevelEntry struct {
	Level Level     `json:"level"`
	At    time.Time `json:"at"`
}

// Explicit negative evidence expires separately from vendor scores. Missing
// measurements and transport failures are never durable rejection evidence.
const RejectionTTL = 24*time.Hour

type RejectionEntry struct {
	Reasons []string `json:"reasons,omitempty"`
	At time.Time `json:"at"`
}

// Separate maps: FFraud scores must never become IPPure scores.
type Cache struct {
	FFraud map[string]ScoreEntry `json:"ffraud"`
	IPure  map[string]LevelEntry `json:"ipure"`
	IPPure map[string]ScoreEntry `json:"ippure"`
	Rejected map[string]RejectionEntry `json:"rejected,omitempty"`
}

func fresh(at, now time.Time) bool { d := now.Sub(at); return !at.IsZero() && d >= 0 && d <= CacheTTL }
func (c *Cache) init() {
	if c.FFraud == nil {
		c.FFraud = map[string]ScoreEntry{}
	}
	if c.IPure == nil {
		c.IPure = map[string]LevelEntry{}
	}
	if c.Rejected == nil { c.Rejected=map[string]RejectionEntry{} }
	if c.IPPure == nil {
		c.IPPure = map[string]ScoreEntry{}
	}
}
func (c *Cache) Prune(now time.Time) {
	c.init()
	pruneScores := func(m map[string]ScoreEntry) {
		for k, v := range m {
			if !validIP(k) || !fresh(v.At, now) || v.Score < 0 || v.Score > 100 {
				delete(m, k)
			}
		}
		trim(m, func(v ScoreEntry) time.Time { return v.At })
	}
	pruneScores(c.FFraud)
	pruneScores(c.IPPure)
	for k, v := range c.IPure {
		if !validIP(k) || !fresh(v.At, now) || ParseLevel(string(v.Level)) != v.Level || v.Level == "" {
			delete(c.IPure, k)
		}
	}
	trim(c.IPure, func(v LevelEntry) time.Time { return v.At })
	for ip, v := range c.Rejected {
		if age:=now.Sub(v.At); !validIP(ip) || v.At.IsZero() || age<0 || age>RejectionTTL { delete(c.Rejected,ip) }
	}
	trim(c.Rejected,func(v RejectionEntry) time.Time { return v.At })
}
func trim[T any](m map[string]T, at func(T) time.Time) {
	if len(m) <= MaxCacheEntries {
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := at(m[keys[i]]), at(m[keys[j]])
		if a.Equal(b) {
			return keys[i] < keys[j]
		}
		return a.Before(b)
	})
	for _, k := range keys[:len(keys)-MaxCacheEntries] {
		delete(m, k)
	}
}
func Load(path string, now time.Time) *Cache {
	c := &Cache{}
	f, e := os.Open(path)
	if e == nil {
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		if err == nil && len(b) <= 1<<20 {
			if json.Unmarshal(b, c) != nil {
				c = &Cache{}
			}
		}
	}
	c.Prune(now)
	return c
}
func (c *Cache) Save(path string, now time.Time) error {
	c.Prune(now)
	b, e := json.Marshal(c)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".purity-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func (c *Cache) RememberLive(l *Live, now time.Time) {
	c.init()
	if l != nil && validIP(l.IP) && validScore(l.Score) {
		c.IPPure[l.IP] = ScoreEntry{*l.Score, now}
	}
}

func (c *Cache) RememberFFraud(ip string, score *int, now time.Time) {
	c.init()
	if validIP(ip) && validScore(score) {
		c.FFraud[ip] = ScoreEntry{*score, now}
	}
}

func (c *Cache) RememberIPure(ip string, level Level, now time.Time) {
	c.init()
	if validIP(ip) {
		if parsed := ParseLevel(string(level)); parsed != "" {
			c.IPure[ip] = LevelEntry{parsed, now}
		}
	}
}
func (c *Cache) RememberVerdict(ip string, v Verdict, now time.Time) {
	if !validIP(ip) { return }
	c.init()
	var reasons []string
	mismatch := false
	for _, r := range v.Reasons { if r == ReasonIPMismatch { mismatch = true } }
	for _, r := range v.Reasons {
		if mismatch && (r == ReasonIPPureScore || r == ReasonNotResidential || r == ReasonBroadcast) { continue }
		switch r {
		case ReasonIPPureScore,ReasonNotResidential,ReasonBroadcast,ReasonFFraudScore,ReasonIPureVeto,ReasonPing0SharedUsers:
			reasons=append(reasons,r)
		}
	}
	if len(reasons)>0 || v.Pass { c.Rejected[ip]=RejectionEntry{Reasons:reasons, At:now} }
}
func (c *Cache) RejectedIP(ip string, now time.Time) bool {
	if c==nil { return false }
	v,ok:=c.Rejected[ip]
	age:=now.Sub(v.At)
	return ok && age>=0 && age<=RejectionTTL && len(v.Reasons)>0
}
func (c *Cache) PurityTier(ip string, now time.Time) int {
	v, ok := c.IPPure[ip]
	if !ok || !fresh(v.At, now) || v.Score < 0 || v.Score > 100 {
		return 1
	}
	if v.Score < IPPureThreshold {
		return 0
	}
	return 2
}

// A malformed on-disk score must not silently become zero.
func (e *ScoreEntry) UnmarshalJSON(b []byte) error {
	var w struct {
		Score *int      `json:"score"`
		At    time.Time `json:"at"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	if !validScore(w.Score) || w.At.IsZero() {
		return errors.New("invalid purity cache entry")
	}
	e.Score = *w.Score
	e.At = w.At
	return nil
}
