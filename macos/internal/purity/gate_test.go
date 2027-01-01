package purity

import (
	"testing"
	"time"
)

func bptr(v bool) *bool { return &v }

func cleanLive(ip string) *Live {
	return &Live{IP: ip, Score: iptr(7), Residential: bptr(true), Broadcast: bptr(false)}
}

func TestGateAcceptClean(t *testing.T) {
	v := Evaluate(cleanLive(sampleIP), iptr(3), "clean", sampleIP)
	if !v.Pass {
		t.Fatalf("clean exit rejected: %+v", v)
	}
	if len(v.Reasons) != 0 {
		t.Fatalf("clean verdict carries reasons: %+v", v)
	}
}

func TestGateIPPureBoundaries(t *testing.T) {
	for _, s := range []int{0, 7, 9} {
		l := cleanLive(sampleIP)
		l.Score = iptr(s)
		if v := Evaluate(l, iptr(0), "clean", sampleIP); !v.Pass {
			t.Fatalf("IPPure %d must pass: %+v", s, v)
		}
	}
	for _, s := range []int{10, 11, 44, 100} {
		l := cleanLive(sampleIP)
		l.Score = iptr(s)
		if v := Evaluate(l, iptr(0), "clean", sampleIP); v.Pass {
			t.Fatalf("IPPure %d must be rejected: %+v", s, v)
		}
	}
}

func TestGateQualityAND(t *testing.T) {
	// IPPure 44 + non-residential + broadcast: reject.
	l := &Live{IP: sampleIP, Score: iptr(44), Residential: bptr(false), Broadcast: bptr(true)}
	if v := Evaluate(l, iptr(44), "dangerous", sampleIP); v.Pass {
		t.Fatalf("44/non-residential/broadcast accepted: %+v", v)
	}
	// IPPure 5 + non-residential: reject.
	l = &Live{IP: sampleIP, Score: iptr(5), Residential: bptr(false), Broadcast: bptr(false)}
	if v := Evaluate(l, iptr(5), "clean", sampleIP); v.Pass {
		t.Fatalf("5/non-residential accepted: %+v", v)
	}
	// IPPure 3 + residential but broadcast: reject.
	l = &Live{IP: sampleIP, Score: iptr(3), Residential: bptr(true), Broadcast: bptr(true)}
	if v := Evaluate(l, iptr(3), "clean", sampleIP); v.Pass {
		t.Fatalf("3/residential/broadcast accepted: %+v", v)
	}
	// IPPure 10 + residential + non-broadcast: reject (score gate).
	l = &Live{IP: sampleIP, Score: iptr(10), Residential: bptr(true), Broadcast: bptr(false)}
	if v := Evaluate(l, iptr(10), "clean", sampleIP); v.Pass {
		t.Fatalf("10/residential/non-broadcast accepted: %+v", v)
	}
	// FFraud 11 with clean IPPure: reject.
	if v := Evaluate(cleanLive(sampleIP), iptr(11), "clean", sampleIP); v.Pass {
		t.Fatalf("FFraud 11 accepted: %+v", v)
	}
	// FFraud 10 with clean IPPure: pass (boundary is inclusive).
	if v := Evaluate(cleanLive(sampleIP), iptr(10), "clean", sampleIP); !v.Pass {
		t.Fatalf("FFraud 10 rejected: %+v", v)
	}
	// IPure suspicious/risky/dangerous: reject even when scores are clean.
	for _, lvl := range []Level{"suspicious", "risky", "dangerous"} {
		if v := Evaluate(cleanLive(sampleIP), iptr(0), lvl, sampleIP); v.Pass {
			t.Fatalf("IPure %s accepted: %+v", lvl, v)
		}
	}
	// IPure missing is neutral (no veto): R7's verified 401 behaviour must
	// not kill an otherwise clean exit.
	if v := Evaluate(cleanLive(sampleIP), iptr(0), "", sampleIP); !v.Pass {
		t.Fatalf("IPure missing rejected: %+v", v)
	}
}

func TestGateMissingFieldsNeverPass(t *testing.T) {
	// No IPPure observation at all.
	if v := Evaluate(nil, iptr(0), "clean", sampleIP); v.Pass {
		t.Fatalf("nil IPPure accepted: %+v", v)
	}
	// Score missing.
	l := cleanLive(sampleIP)
	l.Score = nil
	if v := Evaluate(l, iptr(0), "clean", sampleIP); v.Pass {
		t.Fatalf("missing IPPure score accepted: %+v", v)
	}
	// Residential field missing.
	l = cleanLive(sampleIP)
	l.Residential = nil
	if v := Evaluate(l, iptr(0), "clean", sampleIP); v.Pass {
		t.Fatalf("missing residential accepted: %+v", v)
	}
	// Broadcast field missing.
	l = cleanLive(sampleIP)
	l.Broadcast = nil
	if v := Evaluate(l, iptr(0), "clean", sampleIP); v.Pass {
		t.Fatalf("missing broadcast accepted: %+v", v)
	}
	// FFraud missing.
	if v := Evaluate(cleanLive(sampleIP), nil, "clean", sampleIP); v.Pass {
		t.Fatalf("missing FFraud accepted: %+v", v)
	}
}

func TestGateIPMismatch(t *testing.T) {
	l := cleanLive("192.0.2.99")
	if v := Evaluate(l, iptr(0), "clean", sampleIP); v.Pass {
		t.Fatalf("IP mismatch accepted: %+v", v)
	}
	l = cleanLive(sampleIP)
	if v := Evaluate(l, iptr(0), "clean", "192.0.2.99"); v.Pass {
		t.Fatalf("IP mismatch (other direction) accepted: %+v", v)
	}
}

func TestGateVerdictReasonsAreSpecific(t *testing.T) {
	l := &Live{IP: sampleIP, Score: iptr(44), Residential: bptr(false), Broadcast: bptr(true)}
	v := Evaluate(l, iptr(44), "dangerous", sampleIP)
	if v.Pass {
		t.Fatal("must reject")
	}
	for _, want := range []string{ReasonIPPureScore, ReasonNotResidential, ReasonBroadcast, ReasonFFraudScore, ReasonIPureVeto} {
		found := false
		for _, r := range v.Reasons {
			if r == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("verdict %v lacks reason %s", v.Reasons, want)
		}
	}
	if v.Detail == "" {
		t.Fatal("verdict has no human-readable detail")
	}
}

func TestGateBlocklist(t *testing.T) {
	bl := NewBlocklist(10 * time.Minute)
	now := time.Now()
	if _, ok := bl.Blocked(sampleIP, now); ok {
		t.Fatal("fresh blocklist reports a block")
	}
	v := Evaluate(&Live{IP: sampleIP, Score: iptr(44), Residential: bptr(false), Broadcast: bptr(true)}, iptr(44), "dangerous", sampleIP)
	bl.Block(sampleIP, v)
	got, ok := bl.Blocked(sampleIP, now.Add(time.Minute))
	if !ok {
		t.Fatal("blocked IP not reported")
	}
	if got.Pass {
		t.Fatal("blocked verdict claims pass")
	}
	if _, ok := bl.Blocked(sampleIP, now.Add(11*time.Minute)); ok {
		t.Fatal("blocklist entry survived its TTL")
	}
	if _, ok := bl.Blocked("192.0.2.2", now); ok {
		t.Fatal("other IP reported blocked")
	}
	if bl.Len() != 1 {
		t.Fatalf("blocklist len = %d, want 1", bl.Len())
	}
}
