package purity

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const sampleIP = "192.0.2.1"

func iptr(v int) *int { return &v }
func TestFFraudParsing(t *testing.T) {
	for _, tc := range []struct {
		body string
		want int
	}{{`{"ip":"192.0.2.1","fraud_score":0}`, 0}, {`{"ip":"192.0.2.1","fraud_score":10,"success":true}`, 10}, {`{"ip":"192.0.2.1","fraud_score":11}`, 11}, {`{"ip":"192.0.2.2","fraud_score":0}`, -1}, {`{"ip":"192.0.2.1","success":false,"fraud_score":0}`, -1}, {`{"ip":"192.0.2.1","fraud_score":101}`, -1}, {`{"ip":"192.0.2.1","fraud_score":-1}`, -1}, {`{"ip":"192.0.2.1","fraud_score":"0"}`, -1}, {`{"ip":"192.0.2.1"}`, -1}} {
		got := ParseFFraud([]byte(tc.body), sampleIP)
		if tc.want < 0 {
			if got != nil {
				t.Fatalf("accepted %s", tc.body)
			}
		} else if got == nil || *got != tc.want {
			t.Fatalf("wrong score %s", tc.body)
		}
	}
}
func TestIPureLevels(t *testing.T) {
	for _, v := range []string{"pristine", "clean", "neutral", "suspicious", "risky", "dangerous", "CLEAN", "new"} {
		l := ParseIPure([]byte(fmt.Sprintf(`{"risk":{"level":%q}}`, v)))
		if l.Vetoes() != (v == "suspicious" || v == "risky" || v == "dangerous") {
			t.Fatal(v)
		}
		if v == "new" && l != "" {
			t.Fatal("unknown level accepted")
		}
	}
}
func TestIPPureRequiresActualIPv4(t *testing.T) {
	b := []byte(`{"ip":"192.0.2.1","fraudScore":10,"isResidential":false,"isBroadcast":true}`)
	l := ParseIPPure(b, sampleIP)
	if l == nil || !l.Impure() || l.Residential == nil || *l.Residential || l.Broadcast == nil || !*l.Broadcast {
		t.Fatal(l)
	}
	if ParseIPPure(b, "192.0.2.2") != nil || ParseIPPure(b, "2001:db8::1") != nil || ParseIPPure([]byte(`{"ip":"192.0.2.1","fraudScore":101}`), sampleIP) != nil {
		t.Fatal("invalid live result accepted")
	}
	l = ParseIPPure([]byte(`{"ip":"192.0.2.1","fraudScore":9}`), sampleIP)
	if l == nil || l.Impure() {
		t.Fatal("9 must be low risk")
	}
	l = ParseIPPure([]byte(`{"ip":"192.0.2.1"}`), sampleIP)
	if l == nil || l.Score != nil || l.Impure() {
		t.Fatal("missing score fabricated")
	}
}
func TestNoImplicitHTTPTransport(t *testing.T) {
	if NewClient(nil).FFraud(context.Background(), sampleIP) != nil || NewClient(&http.Client{}).FFraud(context.Background(), sampleIP) != nil {
		t.Fatal("default transport allowed")
	}
}
func localClient(s *httptest.Server) Client {
	h := s.Client()
	if h.Transport == nil {
		h.Transport = &http.Transport{}
	}
	c := NewClient(h)
	c.FFraudBase = s.URL + "/ff/"
	c.IPureBase = s.URL + "/ipure/"
	c.IPPureURL = s.URL + "/live"
	c.IPv4URL = s.URL + "/ip"
	return c
}
func TestHTTPStatusesAndBounds(t *testing.T) {
	var redirected atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/ff/"):
			http.Redirect(w, r, "/target", 302)
		case strings.HasPrefix(r.URL.Path, "/ipure/"):
			w.WriteHeader(401)
		case r.URL.Path == "/live":
			fmt.Fprint(w, strings.Repeat("x", 2049))
		case r.URL.Path == "/target":
			redirected.Add(1)
			fmt.Fprint(w, `{"ip":"192.0.2.1","fraud_score":0}`)
		default:
			fmt.Fprint(w, sampleIP)
		}
	}))
	defer s.Close()
	c := localClient(s)
	ctx := context.Background()
	if c.FFraud(ctx, sampleIP) != nil || c.IPure(ctx, sampleIP) != "" || c.IPPure(ctx, sampleIP) != nil || redirected.Load() != 0 || c.IPv4(ctx) != sampleIP {
		t.Fatal("unexpected response accepted")
	}
}
func TestCancelDoesNotReachHTTP(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"ip":"192.0.2.1","fraud_score":0}`)
	}))
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := localClient(s)
	if c.FFraud(ctx, sampleIP) != nil || calls.Load() != 0 {
		t.Fatal("cancelled request escaped")
	}
}
func TestActualTLSConnectProxy(t *testing.T) {
	var calls, connects atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch {
		case strings.HasPrefix(r.URL.Path, "/ff/"):
			fmt.Fprint(w, `{"ip":"192.0.2.1","fraud_score":10}`)
		case strings.HasPrefix(r.URL.Path, "/ipure/"):
			fmt.Fprint(w, `{"risk":{"level":"clean"}}`)
		case r.URL.Path == "/live":
			fmt.Fprint(w, `{"ip":"192.0.2.1","fraudScore":3}`)
		default:
			fmt.Fprint(w, sampleIP)
		}
	}))
	defer target.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT only", 405)
			return
		}
		connects.Add(1)
		up, e := net.DialTimeout("tcp", r.Host, time.Second)
		if e != nil {
			http.Error(w, "upstream", 502)
			return
		}
		down, rw, e := w.(http.Hijacker).Hijack()
		if e != nil {
			up.Close()
			return
		}
		_, _ = rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = rw.Flush()
		go func() { _, _ = io.Copy(up, down); _ = up.Close() }()
		_, _ = io.Copy(down, up)
		_ = down.Close()
		_ = up.Close()
	}))
	defer proxy.Close()
	c := localClient(target)
	tr := c.HTTP.Transport.(*http.Transport).Clone()
	p, _ := url.Parse(proxy.URL)
	tr.Proxy = http.ProxyURL(p)
	tr.DisableKeepAlives = true
	c.HTTP = &http.Client{Transport: tr, Timeout: 3 * time.Second}
	defer tr.CloseIdleConnections()
	ctx := context.Background()
	s := c.FFraud(ctx, sampleIP)
	if s == nil || *s != 10 || c.IPure(ctx, sampleIP) != "clean" || c.IPv4(ctx) != sampleIP {
		t.Fatal("provider proxy query failed")
	}
	l := c.IPPure(ctx, sampleIP)
	if l == nil || l.Score == nil || *l.Score != 3 || calls.Load() != 4 || connects.Load() != 4 {
		t.Fatalf("proxy counts %d %d", calls.Load(), connects.Load())
	}
	// The target stays reachable but the configured proxy is gone. No direct fallback.
	proxy.Close()
	if c.FFraud(ctx, sampleIP) != nil || calls.Load() != 4 {
		t.Fatal("proxy failure fell back to direct")
	}
}
func TestTLSVerificationIsNotDisabled(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"ip":"192.0.2.1","fraud_score":0}`) }))
	defer s.Close()
	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	c := NewClient(&http.Client{Transport: tr})
	c.FFraudBase = s.URL + "/"
	if c.FFraud(context.Background(), sampleIP) != nil {
		t.Fatal("untrusted certificate accepted")
	}
}

type testFetcher struct {
	mu           sync.Mutex
	scores       map[string]*int
	levels       map[string]Level
	f, i         map[string]int
	active, peak atomic.Int32
}

func (f *testFetcher) FFraud(ctx context.Context, ip string) *int {
	a := f.active.Add(1)
	defer f.active.Add(-1)
	for {
		old := f.peak.Load()
		if a <= old || f.peak.CompareAndSwap(old, a) {
			break
		}
	}
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(time.Millisecond):
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.f[ip]++
	return f.scores[ip]
}
func (f *testFetcher) IPure(ctx context.Context, ip string) Level {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.i[ip]++
	return f.levels[ip]
}
func newFetcher() *testFetcher {
	return &testFetcher{scores: map[string]*int{}, levels: map[string]Level{}, f: map[string]int{}, i: map[string]int{}}
}
func TestScreenThresholdBackfillAndSeparateSignals(t *testing.T) {
	f := newFetcher()
	var pool []Candidate
	for i := 1; i <= 20; i++ {
		ip := fmt.Sprintf("192.0.2.%d", i)
		pool = append(pool, Candidate{ip, ip})
		f.scores[ip] = iptr(10)
	}
	f.scores[pool[0].IP] = iptr(11)
	f.levels[pool[1].IP] = "suspicious"
	delete(f.scores, pool[2].IP)
	f.levels[pool[2].IP] = "dangerous"
	now := time.Now()
	c := &Cache{}
	c.RememberLive(&Live{IP: pool[3].IP, Score: iptr(99)}, now)
	kept, r := Screen(context.Background(), pool, c, f, now)
	if len(kept) != 16 || kept[0].IP != pool[2].IP || r.Dropped != 1 || r.IPureVetoed != 1 || r.Unmeasured != 1 || !r.Ran || f.i[pool[0].IP] != 0 || f.i[pool[2].IP] != 0 || c.IPPure[pool[3].IP].Score != 99 || c.FFraud[pool[3].IP].Score != 10 || f.peak.Load() > MaxConcurrent {
		t.Fatalf("%+v len=%d peak=%d", r, len(kept), f.peak.Load())
	}
}
func TestScreenUnknownAndCacheDedup(t *testing.T) {
	f := newFetcher()
	now := time.Now()
	c := &Cache{}
	c.Prune(now)
	c.FFraud[sampleIP] = ScoreEntry{10, now}
	c.IPure[sampleIP] = LevelEntry{"neutral", now}
	p := []Candidate{{"a", sampleIP}, {"b", sampleIP}, {"c", "192.0.2.2"}, {"d", "192.0.2.2"}}
	kept, r := Screen(context.Background(), p, c, f, now)
	if len(kept) != 4 || r.Cached != 1 || r.Unmeasured != 2 || f.f[sampleIP] != 0 || f.i[sampleIP] != 0 || f.f["192.0.2.2"] != 1 {
		t.Fatalf("%+v", r)
	}
}
func TestScreenCancelledUnknownNotClean(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := newFetcher()
	c := &Cache{}
	p := []Candidate{{"a", sampleIP}}
	k, r := Screen(ctx, p, c, f, time.Now())
	if len(k) != 1 || r.Ran || r.Unmeasured != 1 || r.Queried != 0 || len(c.FFraud) != 0 {
		t.Fatalf("%+v", r)
	}
}
func TestCacheTTLAndVendorSeparation(t *testing.T) {
	now := time.Now()
	c := &Cache{}
	c.Prune(now)
	c.FFraud[sampleIP] = ScoreEntry{0, now}
	c.IPPure[sampleIP] = ScoreEntry{12, now}
	c.IPure[sampleIP] = LevelEntry{"risky", now}
	c.FFraud["192.0.2.2"] = ScoreEntry{0, now.Add(-CacheTTL - time.Second)}
	c.IPPure["192.0.2.3"] = ScoreEntry{0, now.Add(time.Hour)}
	p := filepath.Join(t.TempDir(), "cache.json")
	if e := c.Save(p, now); e != nil {
		t.Fatal(e)
	}
	d := Load(p, now)
	if len(d.FFraud) != 1 || len(d.IPPure) != 1 || d.PurityTier(sampleIP, now) != 2 || d.PurityTier("192.0.2.2", now) != 1 || d.FFraud[sampleIP].Score != 0 || d.IPure[sampleIP].Level != "risky" {
		t.Fatalf("%+v", d)
	}
	if e := d.Save(p, now); e != nil {
		t.Fatal(e)
	}
}
func TestCorruptCacheDoesNotMakeZeroScore(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cache.json")
	now := time.Now()
	if e := os.WriteFile(p, []byte(fmt.Sprintf(`{"ffraud":{"192.0.2.1":{"at":%q}}}`, now.Format(time.RFC3339Nano))), 0600); e != nil {
		t.Fatal(e)
	}
	if c := Load(p, now); len(c.FFraud) != 0 {
		t.Fatal("fabricated zero")
	}
}
func TestCacheBound(t *testing.T) {
	now := time.Now()
	c := &Cache{}
	c.Prune(now)
	for i := 0; i < 510; i++ {
		ip := fmt.Sprintf("198.51.%d.%d", i/256, i%256)
		c.FFraud[ip] = ScoreEntry{10, now.Add(time.Duration(i-510) * time.Second)}
	}
	c.Prune(now)
	if len(c.FFraud) != 500 {
		t.Fatal(len(c.FFraud))
	}
	if _, ok := c.FFraud["198.51.0.0"]; ok {
		t.Fatal("oldest entry retained")
	}
}
