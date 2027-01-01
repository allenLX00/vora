package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func v465Node(source string, observed, listed time.Time) vpnGateNode {
	return vpnGateNode{
		IP: "203.0.113.7", Port: 443, Proto: "tcp", CountryShort: "JP",
		Profile: "proto tcp\n", Source: source, SeenAt: observed, ListedAt: listed,
	}
}

func TestV465OfficialDirectoryPriority(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name string
		directOK, carrierOK bool
		wantSource string
		wantCarrier, wantCloud, wantPreview int32
	}{
		{"slow official wins", true, true, vpnGateSourceOfficial, 0, 0, 1},
		{"official carrier before cloud", false, true, vpnGateSourceOfficial, 1, 0, 1},
		{"cloud after both fail", false, false, vpnGateSourceCloud, 1, 1, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var carrierCalls, cloudCalls, previewCalls atomic.Int32
			official := v465Node(vpnGateSourceOfficial, now, now)
			cloudNode := v465Node(vpnGateSourceCloud, now.Add(-time.Hour), now)
			direct := vpnGateRoute{Name: "direct", Fetch: func(ctx context.Context) ([]vpnGateNode, error) {
				select {
				case <-ctx.Done(): return nil, ctx.Err()
				case <-time.After(25*time.Millisecond):
				}
				if tc.directOK { return []vpnGateNode{official}, nil }
				return nil, errors.New("direct blocked")
			}}
			carrier := &vpnGateRoute{Name: "carrier", Fetch: func(context.Context) ([]vpnGateNode, error) {
				carrierCalls.Add(1)
				if tc.carrierOK { return []vpnGateNode{official}, nil }
				return nil, errors.New("carrier blocked")
			}}
			cloud := &vpnGateRoute{Name: "cloud", Fetch: func(context.Context) ([]vpnGateNode, error) {
				cloudCalls.Add(1)
				return []vpnGateNode{cloudNode}, nil
			}}
			nodes, routes, err := vpnGatePreferredDirectory(context.Background(), []vpnGateRoute{direct}, carrier, cloud,
				func([]vpnGateNode, string) { previewCalls.Add(1) })
			if err != nil || len(nodes) != 1 || len(routes) != 1 || nodes[0].Source != tc.wantSource {
				t.Fatalf("directory %v: %v, %v", routes, nodes, err)
			}
			if carrierCalls.Load() != tc.wantCarrier || cloudCalls.Load() != tc.wantCloud || previewCalls.Load() != tc.wantPreview {
				t.Fatalf("carrier/cloud/preview: %d/%d/%d", carrierCalls.Load(), cloudCalls.Load(), previewCalls.Load())
			}
		})
	}
}

func TestV465NoCloudFallbackAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var cloudCalls atomic.Int32
	direct := vpnGateRoute{Name: "direct", Fetch: func(c context.Context) ([]vpnGateNode, error) {
		cancel()
		return nil, c.Err()
	}}
	cloud := &vpnGateRoute{Name: "cloud", Fetch: func(context.Context) ([]vpnGateNode, error) {
		cloudCalls.Add(1)
		return nil, nil
	}}
	_, _, err := vpnGatePreferredDirectory(ctx, []vpnGateRoute{direct}, nil, cloud, nil)
	if !errors.Is(err, context.Canceled) || cloudCalls.Load() != 0 {
		t.Fatalf("cancel: %v, cloud calls: %d", err, cloudCalls.Load())
	}
}

func TestV465OfficialCSVProvenance(t *testing.T) {
	line := strings.Join([]string{
		"vpn123456.opengw.net", "203.0.113.7", "100", "12", "5000000",
		"Japan", "JP", "1", "1", "1", "1", "1", "1", "",
		base64.StdEncoding.EncodeToString([]byte(testOVPNProfile)),
	}, ",")
	before := time.Now()
	nodes := parseVPNGateCSV([]byte("*vpn_servers\n"+line+"\n"))
	after := time.Now()
	if len(nodes) != 1 { t.Fatalf("nodes: %d", len(nodes)) }
	n := nodes[0]
	if n.Source != vpnGateSourceOfficial || n.SeenAt.Before(before) || n.SeenAt.After(after) || !n.ListedAt.Equal(n.SeenAt) {
		t.Fatalf("official provenance: %s, %s, %s", n.Source, n.SeenAt, n.ListedAt)
	}
}

func TestV465OfficialHTTPSOrigin(t *testing.T) {
	for _, tc := range []struct{ raw string; ok bool }{
		{"https://www.vpngate.net/api/iphone/", true},
		{"https://vpngate.net/api/iphone/", true},
		{"http://www.vpngate.net/api/iphone/", false},
		{"https://www.vpngate.net.example.org/api/iphone/", false},
		{"https://example.org/api/iphone/", false},
	} {
		u, err := url.Parse(tc.raw)
		if err != nil { t.Fatal(err) }
		r := &http.Response{Request: &http.Request{URL:u}}
		if got := isOfficialVPNGateResponse(r); got != tc.ok { t.Errorf("%s: %t", tc.raw, got) }
	}
}

func TestV465CloudTimestampsAndProvenance(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	node := v465Node(vpnGateSourceOfficial, now.Add(-2*time.Hour), now.Add(-time.Hour))
	f := vpnGateCacheFile{At: now.Add(-time.Minute), Nodes: []vpnGateNode{node}}
	body, _ := json.Marshal(f)
	got, err := parseVPNGatePool(body, now)
	if err != nil || len(got) != 1 { t.Fatalf("parse: %v, %v", got, err) }
	if got[0].Source != vpnGateSourceCloud || !got[0].SeenAt.Equal(node.SeenAt) || !got[0].ListedAt.Equal(now) {
		t.Fatalf("cloud cannot claim official or renew original time: %+v", got[0])
	}
	for _, badAt := range []time.Time{{}, now.Add(time.Minute), now.Add(-vpnGateCloudPoolMaxAge)} {
		f.At = badAt
		body, _ = json.Marshal(f)
		if _, err := parseVPNGatePool(body, now); err == nil { t.Fatalf("accepted batch time %v", badAt) }
	}
	f.At = now
	f.Nodes[0].SeenAt = now.Add(-vpnGateCloudPoolMaxAge)
	body, _ = json.Marshal(f)
	if _, err := parseVPNGatePool(body, now); err == nil { t.Fatal("fresh batch accepted expired individual record") }
}

func TestV465OfficialProfileProtectedFromCloud(t *testing.T) {
	now := time.Now()
	official := v465Node(vpnGateSourceOfficial, now.Add(-time.Hour), now.Add(-time.Hour))
	official.Profile, official.Score = "official config", 100
	cloud := v465Node(vpnGateSourceCloud, now.Add(-time.Minute), now)
	cloud.Profile, cloud.Score = "cloud config", 999
	for _, set := range [][]vpnGateNode{{official, cloud}, {cloud, official}} {
		got := unionVPNGateNodes(set)
		if len(got) != 1 || got[0].Profile != official.Profile || got[0].Score != official.Score || !got[0].SeenAt.Equal(official.SeenAt) {
			t.Fatalf("cloud overwrote official: %+v", got)
		}
	}
	f := vpnGateCacheFile{At:official.ListedAt, Nodes:[]vpnGateNode{official}}
	got := mergeVPNGatePool(f, []vpnGateNode{cloud}, now, 10)
	if len(got) != 1 || got[0].Source != vpnGateSourceOfficial || !got[0].ListedAt.Equal(official.ListedAt) {
		t.Fatalf("merge lowered provenance: %+v", got)
	}
	newOfficial := official
	newOfficial.SeenAt, newOfficial.ListedAt, newOfficial.Profile = now, now, "new official config"
	got = mergeVPNGatePool(f, []vpnGateNode{newOfficial}, now, 10)
	if len(got) != 1 || got[0].Profile != newOfficial.Profile || !got[0].SeenAt.Equal(now) { t.Fatalf("new official lost: %+v", got) }
	cloud.IP = "203.0.113.8"
	got = mergeVPNGatePool(f, []vpnGateNode{cloud}, now, 1)
	if len(got) != 1 || got[0].Source != vpnGateSourceOfficial { t.Fatalf("capacity dropped official: %+v", got) }
}

func TestV465CloudReplayDoesNotRenewTimes(t *testing.T) {
	now := time.Now()
	old := v465Node(vpnGateSourceCloud, now.Add(-2*time.Hour), now.Add(-time.Hour))
	replay := old
	replay.ListedAt = now
	batch := vpnGateCacheFile{At:old.ListedAt, Nodes:[]vpnGateNode{old}}
	got := mergeVPNGatePool(batch, []vpnGateNode{replay}, now, 10)
	if len(got) != 1 || !got[0].SeenAt.Equal(old.SeenAt) || !got[0].ListedAt.Equal(old.ListedAt) {
		t.Fatalf("replay renewed age: %+v", got)
	}
	later := now.Add(2*time.Hour)
	replay.ListedAt = later
	if got := mergeVPNGatePool(batch, []vpnGateNode{replay}, later, 10); len(got) != 0 {
		t.Fatal("expired local receipt renewed by replay")
	}
	old.ListedAt = now
	old.SeenAt = now.Add(-vpnGateCloudPoolMaxAge)
	if vpnGateNodeUsable(old, now) { t.Fatal("cloud accepted at absolute upstream expiry") }
}

func TestV465NoExpiredLastBatchAndLegacyMigration(t *testing.T) {
	now := time.Now()
	legacy := v465Node("", time.Time{}, time.Time{})
	f := vpnGateCacheFile{At:now.Add(-time.Hour), Nodes:[]vpnGateNode{legacy}}
	got := usableVPNGateCache(f, now)
	if len(got) != 1 || got[0].Source != "" || !got[0].ListedAt.Equal(f.At) { t.Fatalf("legacy migration: %+v", got) }
	f.At = now.Add(-vpnGateCacheTTL)
	if len(usableVPNGateCache(f, now)) != 0 { t.Fatal("expired last batch retained") }
	official := v465Node(vpnGateSourceOfficial, now.Add(-vpnGateCacheTTL), now)
	if vpnGateNodeUsable(official, now) { t.Fatal("old official observation accepted with new receipt") }
	cloud := v465Node(vpnGateSourceCloud, now.Add(-time.Hour), now)
	if !vpnGateCacheReusableForConnect([]vpnGateNode{cloud}, now.Add(-9*time.Minute), now) ||
		vpnGateCacheReusableForConnect([]vpnGateNode{cloud}, now.Add(-10*time.Minute), now) {
		t.Fatal("cloud foreground freshness interval")
	}
	official.SeenAt = now.Add(-14*time.Minute)
	if !vpnGateCacheReusableForConnect([]vpnGateNode{official}, now.Add(-14*time.Minute), now) { t.Fatal("recent official not reusable") }
	official.SeenAt = now.Add(-15*time.Minute)
	if vpnGateCacheReusableForConnect([]vpnGateNode{official}, now.Add(-15*time.Minute), now) { t.Fatal("old official incorrectly skips refresh") }
}
