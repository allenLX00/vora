package purity

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Gate reason codes. Every rejection names exactly which quality condition
// failed, so the log (not the user-facing message) can say why an exit was
// refused. A missing observation is a rejection, never a pass.
const (
	ReasonIPPureScore        = "ippure_score"
	ReasonIPPureMissing      = "ippure_missing"
	ReasonIPMismatch         = "ip_mismatch"
	ReasonNotResidential     = "not_residential"
	ReasonResidentialMissing = "residential_missing"
	ReasonBroadcast          = "broadcast"
	ReasonBroadcastMissing   = "broadcast_missing"
	ReasonFFraudScore        = "ffraud_score"
	ReasonFFraudMissing      = "ffraud_missing"
	ReasonIPureVeto          = "ipure_veto"
	ReasonPing0SharedUsers   = "ping0_shared_users"
)

// Verdict is the result of the strict exit-quality gate. All conditions are
// ANDed: any single failure rejects the exit.
type Verdict struct {
	Pass    bool
	Reasons []string
	Detail  string
}

// Evaluate applies the strict quality gate to one exit IP. live is the IPPure
// observation for that IP (nil = unmeasured), ffraud the FFraud score (nil =
// unmeasured), ipure the IPure level ("" = unmeasured, neutral: IPure's
// no-key endpoint frequently answers 401 for IPs outside its database, so
// an absent IPure level vetoes nothing — only suspicious/risky/dangerous
// vetoes; see R7). FFraud and IPPure observations are required: a missing
// score is a rejection, never a pass.
func Evaluate(live *Live, ffraud *int, ipure Level, exitIP string) Verdict {
	var v Verdict
	fail := func(reason, detail string) {
		v.Reasons = append(v.Reasons, reason)
		if v.Detail != "" {
			v.Detail += "; "
		}
		v.Detail += detail
	}
	if live == nil {
		fail(ReasonIPPureMissing, "IPPure 未测")
		if ffraud == nil {
			fail(ReasonFFraudMissing, "FFraud 未测")
		} else if *ffraud > FFraudThreshold {
			fail(ReasonFFraudScore, fmt.Sprintf("FFraud %d（>%d）", *ffraud, FFraudThreshold))
		}
		if ipure.Vetoes() {
			fail(ReasonIPureVeto, fmt.Sprintf("IPure %s", ipure))
		}
		v.Pass = false
		return v
	}
	if !sameIP(live.IP, exitIP) {
		fail(ReasonIPMismatch, fmt.Sprintf("检测 IP %s 与出口 IP %s 不一致", live.IP, exitIP))
	}
	if live.Score == nil {
		fail(ReasonIPPureMissing, "IPPure 评分缺失")
	} else if *live.Score >= IPPureThreshold {
		fail(ReasonIPPureScore, fmt.Sprintf("IPPure %d%%（≥%d%%）", *live.Score, IPPureThreshold))
	}
	if live.Residential == nil {
		fail(ReasonResidentialMissing, "住宅属性字段缺失")
	} else if !*live.Residential {
		fail(ReasonNotResidential, "非住宅 IP（机房 IP）")
	}
	if live.Broadcast == nil {
		fail(ReasonBroadcastMissing, "广播属性字段缺失")
	} else if *live.Broadcast {
		fail(ReasonBroadcast, "广播 IP")
	}
	if ffraud == nil {
		fail(ReasonFFraudMissing, "FFraud 未测")
	} else if *ffraud > FFraudThreshold {
		fail(ReasonFFraudScore, fmt.Sprintf("FFraud %d（>%d）", *ffraud, FFraudThreshold))
	}
	if ipure.Vetoes() {
		fail(ReasonIPureVeto, fmt.Sprintf("IPure %s", ipure))
	}
	v.Pass = len(v.Reasons) == 0
	if v.Pass {
		score := 0
		if live.Score != nil {
			score = *live.Score
		}
		v.Detail = fmt.Sprintf("IPPure %d%%，住宅，非广播，FFraud %d，IPure %s", score, *ffraud, ipureLevelText(ipure))
	}
	return v
}

// ApplyPing0 overlays Ping0 shared-user filtering onto an Evaluate verdict.
// When Ping0 is unavailable (e.g. Cloudflare Turnstile CAPTCHA) p0 is nil and
// ApplyPing0 returns v unchanged (neutral).
func ApplyPing0(v Verdict, p0 *Ping0Result) Verdict {
	if p0 == nil {
		return v
	}
	if p0.SharedUpper != nil && *p0.SharedUpper > Ping0SharedUpperMax {
		v.Reasons = append(v.Reasons, ReasonPing0SharedUsers)
		msg := fmt.Sprintf("Ping0 共享人数 %s (>%d)", p0.SharedUsers, Ping0SharedUpperMax)
		if v.Pass || strings.TrimSpace(v.Detail) == "" {
			v.Detail = msg
		} else {
			v.Detail += "; " + msg
		}
		v.Pass = false
		return v
	}
	if v.Pass && p0.SharedUsers != "" {
		v.Detail += fmt.Sprintf("，Ping0 共享 %s", p0.SharedUsers)
	}
	return v
}

func ipureLevelText(l Level) string {
	if l == "" {
		return "未测（中性）"
	}
	return string(l)
}

// Blocklist is the session-scoped rejection cache: an exit IP refused by the
// gate stays refused for ttl, so a reconnect that lands on the same IP never
// treats it as a new, clean node. In-memory only; a new session starts clean.
type Blocklist struct {
	ttl time.Duration
	mu  sync.Mutex
	m   map[string]blockedEntry
}

type blockedEntry struct {
	verdict Verdict
	at      time.Time
}

func NewBlocklist(ttl time.Duration) *Blocklist {
	return &Blocklist{ttl: ttl, m: map[string]blockedEntry{}}
}

func (b *Blocklist) Block(ip string, v Verdict) {
	if b == nil || ip == "" || v.Pass {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m[ip] = blockedEntry{verdict: v, at: time.Now()}
}

func (b *Blocklist) Blocked(ip string, now time.Time) (Verdict, bool) {
	if b == nil || ip == "" {
		return Verdict{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.m[ip]
	if !ok || now.Sub(e.at) < 0 || now.Sub(e.at) >= b.ttl {
		return Verdict{}, false
	}
	return e.verdict, true
}

func (b *Blocklist) Len() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.m)
}
