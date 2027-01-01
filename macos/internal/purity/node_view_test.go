package purity

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNodeObservationSeparatesRelayAndExit(t *testing.T) {
	relay, exit := "192.0.2.1", "198.51.100.2"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ip":
			fmt.Fprint(w, exit)
		case "/live":
			fmt.Fprintf(w, `{"ip":%q,"fraudScore":2}`, exit)
		case "/ff/" + relay:
			fmt.Fprintf(w, `{"ip":%q,"fraud_score":9}`, relay)
		case "/ipure/" + relay + ".json":
			fmt.Fprint(w, `{"risk":{"level":"clean"}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	o := ObserveNode(context.Background(), localClient(s), relay)
	if o == nil || o.RelayIP != relay || o.ExitIP != exit || o.FFraud == nil || *o.FFraud != 9 || o.IPPure == nil || *o.IPPure != 2 || o.IPure != "clean" {
		t.Fatalf("bad observation: %+v", o)
	}
	c := &Cache{}
	c.RememberNode(o, time.Now())
	if c.NodeView(relay, time.Now()).IPPure != nil || c.NodeView(exit, time.Now()).FFraud != nil {
		t.Fatal("wrong IP/vendor attribution")
	}
	a, b := NodeLabels(relay, c.NodeView(relay, time.Now()), o, time.Now())
	if a != "FFraud 9 · IPure clean" || b != "IPPure 2% · exit IP "+exit {
		t.Fatalf("%q / %q", a, b)
	}
}

func TestNodeObservationRejectsMismatchedExitAndKeepsUnknown(t *testing.T) {
	relay, exit := "192.0.2.1", "198.51.100.2"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ip" {
			fmt.Fprint(w, exit)
			return
		}
		if r.URL.Path == "/live" {
			fmt.Fprintf(w, `{"ip":%q,"fraudScore":0}`, relay)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer s.Close()
	o := ObserveNode(context.Background(), localClient(s), relay)
	if o == nil || o.ExitIP != exit || o.IPPure != nil || o.FFraud != nil || o.IPure != "" {
		t.Fatalf("invalid observation %+v", o)
	}
	now := time.Now()
	c := &Cache{IPPure: map[string]ScoreEntry{relay: {3, now}}}
	a, b := NodeLabels(relay, c.NodeView(relay, now), o, now)
	if a != "FFraud -- · IPure --" || b != "IPPure -- · exit IP "+exit {
		t.Fatalf("%q / %q", a, b)
	}
}

func TestNodeViewIndependentProviderExpiry(t *testing.T) {
	now := time.Now()
	ip := "192.0.2.1"
	c := &Cache{FFraud: map[string]ScoreEntry{ip: {7, now.Add(-CacheTTL - time.Second)}}, IPure: map[string]LevelEntry{ip: {"clean", now}}, IPPure: map[string]ScoreEntry{ip: {0, now}}}
	a, b := NodeLabels(ip, c.NodeView(ip, now), nil, now)
	if a != "FFraud -- · IPure clean (cache)" || b != "IPPure 0% (IP cache)" {
		t.Fatalf("%q / %q", a, b)
	}
	a, b = NodeLabels(ip, c.NodeView(ip, now), nil, now.Add(CacheTTL+time.Second))
	if a != "FFraud -- · IPure --" || b != "IPPure --" {
		t.Fatalf("expired %q / %q", a, b)
	}
}

func TestNodeObservationWrongRelayNeverDisplayed(t *testing.T) {
	zero := 0
	now := time.Now()
	o := &NodeObservation{RelayIP: "192.0.2.2", ExitIP: "198.51.100.2", FFraud: &zero, IPPure: &zero, IPure: "clean", At: now}
	a, b := NodeLabels("192.0.2.1", NodeView{}, o, now)
	if !strings.Contains(a, "FFraud --") || b != "IPPure --" {
		t.Fatalf("%q / %q", a, b)
	}
}

func TestNodeObservationCancelledAndNoTransport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if ObserveNode(ctx, NewClient(nil), "192.0.2.1") != nil {
		t.Fatal("cancelled call")
	}
	o := ObserveNode(context.Background(), NewClient(nil), "192.0.2.1")
	if o == nil || o.FFraud != nil || o.IPPure != nil || o.ExitIP != "" || o.IPure != "" {
		t.Fatalf("unavailable evidence %+v", o)
	}
}

func TestNodeObservationOlderEvidenceDoesNotReplaceNew(t *testing.T) {
	now := time.Now()
	ip := "192.0.2.1"
	a, b := 3, 8
	c := &Cache{}
	c.RememberNode(&NodeObservation{RelayIP: ip, ExitIP: ip, FFraud: &a, IPPure: &a, At: now}, now)
	c.RememberNode(&NodeObservation{RelayIP: ip, ExitIP: ip, FFraud: &b, IPPure: &b, At: now.Add(-time.Hour)}, now)
	if c.FFraud[ip].Score != a || c.IPPure[ip].Score != a {
		t.Fatal("stale observation replaced fresh cache")
	}
}

func TestNodeFieldsStructuredAttribution(t *testing.T) {
	now := time.Now()
	relay, exit := "192.0.2.1", "198.51.100.2"
	cachedAt := now.Add(-time.Hour)
	c := &Cache{
		FFraud: map[string]ScoreEntry{relay: {7, cachedAt}},
		IPure:  map[string]LevelEntry{relay: {"clean", cachedAt}},
		IPPure: map[string]ScoreEntry{relay: {3, cachedAt}},
	}
	// Fresh observation wins over cache; IPPure belongs to the exit IP.
	freshAt := now.Add(-time.Minute)
	ff, ip := 9, 2
	o := &NodeObservation{RelayIP: relay, ExitIP: exit, FFraud: &ff, IPPure: &ip, IPure: "clean", At: freshAt}
	f := NodeFields(relay, c.NodeView(relay, now), o, now)
	if f.FFraud.Text != "FFraud 9" || !f.FFraud.Known || f.FFraud.Cached || f.FFraud.IP != relay || !f.FFraud.At.Equal(freshAt) {
		t.Fatalf("ffraud field %+v", f.FFraud)
	}
	if f.IPure.Text != "IPure clean" || !f.IPure.Known || f.IPure.Cached || f.IPure.Level != "clean" {
		t.Fatalf("ipure field %+v", f.IPure)
	}
	if f.IPPure.Text != "IPPure 2%" || !f.IPPure.Known || f.IPPure.Cached || f.IPPure.IP != exit {
		t.Fatalf("ippure field %+v (must be the exit's score)", f.IPPure)
	}
	if f.ExitIP != exit || !f.NewestCacheAt.IsZero() {
		t.Fatalf("exit %q cache time %v", f.ExitIP, f.NewestCacheAt)
	}
	// Cache only: every field is marked cached, keeps its own time, and the
	// relay-keyed IPPure stays attributed to the relay IP.
	g := NodeFields(relay, c.NodeView(relay, now), nil, now)
	if g.FFraud.Text != "FFraud 7" || !g.FFraud.Cached || !g.FFraud.At.Equal(cachedAt) {
		t.Fatalf("cached ffraud %+v", g.FFraud)
	}
	if g.IPPure.Text != "IPPure 3%" || !g.IPPure.Cached || g.IPPure.IP != relay {
		t.Fatalf("cached ippure %+v", g.IPPure)
	}
	if g.ExitIP != "" || !g.NewestCacheAt.Equal(cachedAt) {
		t.Fatalf("cache-only exit %q newest %v", g.ExitIP, g.NewestCacheAt)
	}
	// Observation with an exit but no IPPure: the relay's historical IPPure
	// must never pose as the exit score.
	o2 := &NodeObservation{RelayIP: relay, ExitIP: exit, FFraud: &ff, IPure: "clean", At: freshAt}
	h := NodeFields(relay, c.NodeView(relay, now), o2, now)
	if h.IPPure.Known || h.IPPure.Text != "IPPure --" {
		t.Fatalf("relay history shown as exit score: %+v", h.IPPure)
	}
	if h.ExitIP != exit {
		t.Fatalf("exit ip %q", h.ExitIP)
	}
	// Observation for a different relay is ignored entirely.
	o3 := &NodeObservation{RelayIP: "192.0.2.2", ExitIP: exit, FFraud: &ff, IPPure: &ip, IPure: "clean", At: freshAt}
	k := NodeFields(relay, NodeView{}, o3, now)
	if k.FFraud.Known || k.IPure.Known || k.IPPure.Known || k.ExitIP != "" {
		t.Fatalf("wrong-relay observation leaked: %+v", k)
	}
	// Expired cache reads as unknown, never as a stale number.
	l := NodeFields(relay, c.NodeView(relay, now.Add(CacheTTL+time.Second)), nil, now.Add(CacheTTL+time.Second))
	if l.FFraud.Known || l.IPure.Known || l.IPPure.Known {
		t.Fatalf("expired cache shown: %+v", l)
	}
}
