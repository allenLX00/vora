package purity

import (
	"context"
	"fmt"
	"time"
)

// NodeObservation is tied to one successful isolated relay handshake. The
// relay's directory address and the public exit address need not be identical.
// A nil score represents an unavailable observation, never zero risk.
type NodeObservation struct {
	RelayIP, ExitIP string
	FFraud          *int
	IPure           Level
	IPPure          *int
	At              time.Time
}

// ObserveNode must receive the explicit HTTP transport of this node's isolated
// proxy, not the current user's global proxy or a default transport.
func ObserveNode(ctx context.Context, c Client, relayIP string) *NodeObservation {
	if !validIP(relayIP) || ctx.Err() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, OverallBudget)
	defer cancel()
	o := &NodeObservation{RelayIP: relayIP, At: time.Now()}
	o.ExitIP = c.IPv4(ctx)
	if o.ExitIP != "" {
		if l := c.IPPure(ctx, o.ExitIP); l != nil && l.Matches(o.ExitIP) {
			o.IPPure = l.Score
		}
	}
	o.FFraud = c.FFraud(ctx, relayIP)
	o.IPure = c.IPure(ctx, relayIP)
	return o
}

// NodeView contains independent historical signals keyed by their IP. It does
// not assert that a directory address is the actual current exit address.
type NodeView struct {
	FFraud *ScoreEntry
	IPure  *LevelEntry
	IPPure *ScoreEntry
}

func (c *Cache) NodeView(ip string, now time.Time) NodeView {
	var v NodeView
	if c == nil {
		return v
	}
	if x, ok := c.FFraud[ip]; ok && fresh(x.At, now) && validScore(&x.Score) {
		v.FFraud = &x
	}
	if x, ok := c.IPure[ip]; ok && fresh(x.At, now) && x.Level != "" && ParseLevel(string(x.Level)) == x.Level {
		v.IPure = &x
	}
	if x, ok := c.IPPure[ip]; ok && fresh(x.At, now) && validScore(&x.Score) {
		v.IPPure = &x
	}
	return v
}
func (c *Cache) RememberNode(o *NodeObservation, now time.Time) {
	if o == nil || !fresh(o.At, now) || !validIP(o.RelayIP) {
		return
	}
	c.init()
	if validScore(o.FFraud) {
		if old, ok := c.FFraud[o.RelayIP]; !ok || !old.At.After(o.At) {
			c.FFraud[o.RelayIP] = ScoreEntry{*o.FFraud, o.At}
		}
	}
	if o.IPure != "" && ParseLevel(string(o.IPure)) == o.IPure {
		if old, ok := c.IPure[o.RelayIP]; !ok || !old.At.After(o.At) {
			c.IPure[o.RelayIP] = LevelEntry{o.IPure, o.At}
		}
	}
	if validIP(o.ExitIP) && validScore(o.IPPure) {
		if old, ok := c.IPPure[o.ExitIP]; !ok || !old.At.After(o.At) {
			c.IPPure[o.ExitIP] = ScoreEntry{*o.IPPure, o.At}
		}
	}
}

// NodeField is one independently drawn purity result. Text is the display
// form ("FFraud 3", "IPPure 2%", "IPure clean", or the "--" unknown form);
// Score/Level carry the structured value so callers never parse the text
// back into a result. Cached means the value came from relay-IP history,
// not a fresh observation; At is the measurement time; IP is the address
// the result was measured for.
type NodeField struct {
	Text   string
	Known  bool
	Cached bool
	At     time.Time
	IP     string
	Score  *int
	Level  Level
}

// NodeFieldSet holds the three independent results for one relay, plus the
// observed public exit address and the newest measurement time among cached
// fields. Selection mirrors NodeLabels exactly: a fresh observation wins,
// otherwise the relay-IP cache; a historical relay IPPure is never shown as
// the exit's score.
type NodeFieldSet struct {
	FFraud, IPure, IPPure NodeField
	ExitIP                string
	NewestCacheAt         time.Time
}

func NodeFields(relayIP string, v NodeView, o *NodeObservation, now time.Time) NodeFieldSet {
	f := NodeField{Text: "FFraud --", IP: relayIP}
	p := NodeField{Text: "IPure --", IP: relayIP}
	l := NodeField{Text: "IPPure --", IP: relayIP}
	if v.FFraud != nil && fresh(v.FFraud.At, now) && validScore(&v.FFraud.Score) {
		s := v.FFraud.Score
		f = NodeField{Text: fmt.Sprintf("FFraud %d", s), Known: true, Cached: true, At: v.FFraud.At, IP: relayIP, Score: &s}
	}
	if v.IPure != nil && fresh(v.IPure.At, now) {
		p = NodeField{Text: "IPure " + string(v.IPure.Level), Known: true, Cached: true, At: v.IPure.At, IP: relayIP, Level: v.IPure.Level}
	}
	if v.IPPure != nil && fresh(v.IPPure.At, now) && validScore(&v.IPPure.Score) {
		s := v.IPPure.Score
		l = NodeField{Text: fmt.Sprintf("IPPure %d%%", s), Known: true, Cached: true, At: v.IPPure.At, IP: relayIP, Score: &s}
	}
	if o != nil && sameIP(relayIP, o.RelayIP) && fresh(o.At, now) {
		if validScore(o.FFraud) {
			f = NodeField{Text: fmt.Sprintf("FFraud %d", *o.FFraud), Known: true, At: o.At, IP: relayIP, Score: o.FFraud}
		}
		if o.IPure != "" {
			p = NodeField{Text: "IPure " + string(o.IPure), Known: true, At: o.At, IP: relayIP, Level: o.IPure}
		}
		if o.ExitIP != "" {
			// Do not display a historical relay score as a measurement of another exit.
			l = NodeField{Text: "IPPure --", IP: o.ExitIP}
			if validScore(o.IPPure) {
				l = NodeField{Text: fmt.Sprintf("IPPure %d%%", *o.IPPure), Known: true, At: o.At, IP: o.ExitIP, Score: o.IPPure}
			}
		}
	}
	out := NodeFieldSet{FFraud: f, IPure: p, IPPure: l}
	if o != nil && sameIP(relayIP, o.RelayIP) && fresh(o.At, now) && o.ExitIP != "" {
		out.ExitIP = o.ExitIP
	}
	for _, fld := range []NodeField{f, p, l} {
		if fld.Cached && !fld.At.IsZero() && fld.At.After(out.NewestCacheAt) {
			out.NewestCacheAt = fld.At
		}
	}
	return out
}
func NodeLabels(relayIP string, v NodeView, o *NodeObservation, now time.Time) (candidate, exit string) {
	f, p, l := "FFraud --", "IPure --", "IPPure --"
	if v.FFraud != nil && fresh(v.FFraud.At, now) && validScore(&v.FFraud.Score) {
		f = fmt.Sprintf("FFraud %d (cache)", v.FFraud.Score)
	}
	if v.IPure != nil && fresh(v.IPure.At, now) {
		p = fmt.Sprintf("IPure %s (cache)", v.IPure.Level)
	}
	if v.IPPure != nil && fresh(v.IPPure.At, now) && validScore(&v.IPPure.Score) {
		l = fmt.Sprintf("IPPure %d%% (IP cache)", v.IPPure.Score)
	}
	if o != nil && sameIP(relayIP, o.RelayIP) && fresh(o.At, now) {
		if validScore(o.FFraud) {
			f = fmt.Sprintf("FFraud %d", *o.FFraud)
		}
		if o.IPure != "" {
			p = "IPure " + string(o.IPure)
		}
		if o.ExitIP != "" {
			// Do not display a historical relay score as a measurement of another exit.
			l = "IPPure --"
			if validScore(o.IPPure) {
				l = fmt.Sprintf("IPPure %d%%", *o.IPPure)
			}
			l += " · exit IP " + o.ExitIP
		}
	}
	return f + " · " + p, l
}
