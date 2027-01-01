package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

type fastTestTransport func(*http.Request) (*http.Response, error)

func (f fastTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fastTestResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestConnectProbeFastPrimaryDoesNotStartFallback(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{Transport: fastTestTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return fastTestResponse(200, "192.0.2.1"), nil
	})}
	st, err := raceConnectExitProbe(context.Background(), client, []string{"https://primary.example", "https://fallback.example"}, time.Second, 3*time.Second)
	if err != nil || st.ExitIP != "192.0.2.1" || calls.Load() != 1 {
		t.Fatalf("state=%+v err=%v calls=%d", st, err, calls.Load())
	}
}

func TestConnectProbeHedgeWinsAndJoinsSlowRequest(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	client := &http.Client{Transport: fastTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "primary.example" {
			close(started)
			<-r.Context().Done()
			close(stopped)
			return nil, r.Context().Err()
		}
		select {
		case <-started:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return fastTestResponse(200, "192.0.2.2"), nil
	})}
	st, err := raceConnectExitProbe(context.Background(), client, []string{"https://primary.example", "https://fallback.example"}, 20*time.Millisecond, 2*time.Second)
	if err != nil || st.ExitIP != "192.0.2.2" {
		t.Fatalf("state=%+v err=%v", st, err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("slow request was not joined before the next candidate")
	}
}

func TestConnectProbeRejectsProxyErrorsAndBoundsStall(t *testing.T) {
	client := &http.Client{Transport: fastTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "primary.example" {
			return fastTestResponse(502, "192.0.2.1"), nil
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	start := time.Now()
	st, err := raceConnectExitProbe(context.Background(), client, []string{"https://primary.example", "https://fallback.example"}, time.Millisecond, 50*time.Millisecond)
	if err == nil || st.ExitIP != "" || time.Since(start) > time.Second {
		t.Fatalf("unusable probe accepted or deadline ignored: state=%+v err=%v", st, err)
	}
}

func TestConnectProbeParentCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &http.Client{Transport: fastTestTransport(func(r *http.Request) (*http.Response, error) {
		t.Error("cancelled connect started a request")
		return nil, errors.New("unexpected request")
	})}
	if _, err := raceConnectExitProbe(ctx, client, []string{"https://primary.example"}, time.Millisecond, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context cancellation", err)
	}
}

func TestConnectProbeCanUsePayloadWithoutIP(t *testing.T) {
	client := &http.Client{Transport: fastTestTransport(func(r *http.Request) (*http.Response, error) {
		return fastTestResponse(200, "not metadata"), nil
	})}
	st, err := raceConnectExitProbe(context.Background(), client, []string{"https://primary.example"}, 0, time.Second)
	if err != nil || st.ExitIP != "" {
		t.Fatalf("state=%+v err=%v", st, err)
	}
}

func TestFastRelayOnlyRecentEligibleSameRegion(t *testing.T) {
	now := time.Now()
	node := vpnGateNode{IP: "192.0.2.1", Port: 443, Proto: "tcp", Profile: "test-profile", CountryShort: "JP"}
	last := vpnGateLastFile{ID: node.id(), Country: "JP", At: now.Add(-time.Minute)}
	speed := map[string]int64{node.id(): openvpnMinBps}
	cache := &purity.Cache{FFraud: map[string]purity.ScoreEntry{node.IP: {Score: 1, At: now}}}
	got, ok := selectFastRelay([]vpnGateNode{node}, "JP", last, speed, nil, cache, now)
	if !ok || got.id() != node.id() {
		t.Fatal("recent usable relay not selected")
	}
	if _, ok := selectFastRelay([]vpnGateNode{node}, "US", last, speed, nil, cache, now); ok {
		t.Fatal("cross-region fast lane")
	}
	if _, ok := selectFastRelay([]vpnGateNode{node}, "JP", last, speed, map[string]time.Time{node.id(): now}, cache, now); ok {
		t.Fatal("recently failed relay selected")
	}
	if _, ok := selectFastRelay([]vpnGateNode{node}, "JP", last, nil, nil, cache, now); ok {
		t.Fatal("unmeasured relay selected")
	}
	if _, ok := selectFastRelay([]vpnGateNode{node}, "JP", last, speed, nil, &purity.Cache{}, now); ok {
		t.Fatal("unmeasured purity treated as pass")
	}
	last.At = now.Add(-fastRelayMaxAge - time.Second)
	if _, ok := selectFastRelay([]vpnGateNode{node}, "JP", last, speed, nil, cache, now); ok {
		t.Fatal("stale success selected")
	}
}

func TestForegroundScanBudgetAppliesBeforeExitBranches(t *testing.T) {
	for _, opts := range []options{{}, {openvpnMode: true}, {psiphonMode: true}, {protonMode: true}, {connMode: "subscription"}} {
		got := foregroundScanOptions(opts)
		if got.earlyStop != connectEarlyStop || got.openvpnMode != opts.openvpnMode || got.psiphonMode != opts.psiphonMode || got.protonMode != opts.protonMode || got.connMode != opts.connMode {
			t.Fatalf("modified unrelated options or lost early-stop: %+v", got)
		}
	}
	if got := foregroundScanOptions(options{earlyStop: 7}); got.earlyStop != 7 {
		t.Fatal("explicit scan budget overwritten")
	}
}

func TestPreferRecentBaseRespectExplicitChoice(t *testing.T) {
	now := time.Now()
	cands := []cachedEndpoint{{Endpoint: "a", Working: true}, {Endpoint: "b", Working: true}}
	opts := options{proto: protoWG, family: famV4}
	st := clientState{Proto: protoWG, Family: famV4, Endpoint: "b", StartedAt: now.Format(time.RFC3339)}
	if got := preferRecentBase(cands, opts, st, now); got[0].Endpoint != "b" || cands[0].Endpoint != "a" {
		t.Fatal("recent base not promoted without mutating input")
	}
	opts.scanNow = true
	if got := preferRecentBase(cands, opts, st, now); got[0].Endpoint != "a" {
		t.Fatal("rescan order overridden")
	}
	opts.scanNow, opts.endpointRank = false, rankSpeed
	if got := preferRecentBase(cands, opts, st, now); got[0].Endpoint != "a" {
		t.Fatal("speed rank overridden")
	}
}
