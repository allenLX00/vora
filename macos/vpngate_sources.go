package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	vpnGateCloudPoolMaxAge = 6 * time.Hour
	vpnGateSourceOfficial = "official"
	vpnGateSourceCloud = "cloud"
	vpnGateRaceMergeWindow = 1500 * time.Millisecond
)

var vpnGateCloudPoolURLs = []string{
	"https://cdn.jsdelivr.net/gh/hezhanleiok/xehn@pool/nodes.json",
	"https://raw.githubusercontent.com/hezhanleiok/xehn/pool/nodes.json",
	"https://ghproxy.net/https://raw.githubusercontent.com/hezhanleiok/xehn/pool/nodes.json",
}

func parseVPNGatePool(raw []byte, now time.Time) ([]vpnGateNode, error) {
	var f vpnGateCacheFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	if f.At.IsZero() { return nil, fmt.Errorf("云端节点池缺少采集时间") }
	if f.At.After(now) || now.Sub(f.At) >= vpnGateCloudPoolMaxAge {
		return nil, fmt.Errorf("云端节点池已过期（%s）", now.Sub(f.At).Round(time.Minute))
	}
	out := make([]vpnGateNode, 0, len(f.Nodes))
	for _, n := range f.Nodes {
		if net.ParseIP(n.IP) == nil || n.Port <= 0 || n.Port > 65535 || n.Profile == "" {
			continue
		}
		if n.Proto == "" {
			n.Proto = ovpnProtoOf(n.Profile)
		}
		// The mirror cannot claim official provenance. Never renew the
		// upstream observation merely because this device downloaded it again.
		observed := f.At
		for _, upstream := range []time.Time{n.SeenAt, n.ListedAt} {
			if !upstream.IsZero() && upstream.Before(observed) { observed = upstream }
		}
		if observed.IsZero() || now.Sub(observed) >= vpnGateCloudPoolMaxAge {
			continue
		}
		n.Source = vpnGateSourceCloud
		n.SeenAt = observed
		n.ListedAt = now
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("云端节点池为空")
	}
	return out, nil
}

// Mirrors are consulted only after official acquisition fails. They share a
// single eight-second budget, so one slow CDN cannot serially delay all
// fallbacks. Duplicate profiles are reconciled using original upstream clocks.
func fetchVPNGateCloudPool(ctx context.Context, client *http.Client) ([]vpnGateNode, error) {
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	if len(vpnGateCloudPoolURLs) == 0 {
		return nil, fmt.Errorf("没有配置云端节点池")
	}
	fctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	type result struct {
		nodes []vpnGateNode
		err error
	}
	ch := make(chan result, len(vpnGateCloudPoolURLs))
	for _, rawURL := range vpnGateCloudPoolURLs {
		go func(rawURL string) {
			nodes, err := fetchVPNGateCloudMirror(fctx, client, rawURL)
			ch <- result{nodes, err}
		}(rawURL)
	}
	var merged []vpnGateNode
	var errs []error
	for i := 0; i < len(vpnGateCloudPoolURLs); i++ {
		select {
		case r := <-ch:
			if r.err != nil {
				errs = append(errs, r.err)
			} else {
				merged = unionVPNGateNodes(merged, r.nodes)
			}
		case <-fctx.Done():
			i = len(vpnGateCloudPoolURLs)
			errs = append(errs, fctx.Err())
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(merged) > 0 {
		return capVPNGatePool(merged, vpnGateMaxNodes), nil
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return nil, fmt.Errorf("云端节点池不可用")
}

func fetchVPNGateCloudMirror(ctx context.Context, client *http.Client, rawURL string) ([]vpnGateNode, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "xehn/"+shortVersion())
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("云端节点池 HTTP %d", resp.StatusCode)
	}
	body, err := readVPNGatePayload(resp.Body)
	if err != nil {
		return nil, err
	}
	return parseVPNGatePool(body, time.Now())
}

type vpnGateRoute struct {
	Name  string
	Fetch func(context.Context) ([]vpnGateNode, error)
}

// raceVPNGateRoutes queries routes concurrently. The first non-empty route
// invokes onFirst immediately so UI responsiveness stays sub-second, then waits
// up to mergeWindow to union any fast trailing routes before cancelling slower
// routes and returning the deduplicated pool.
func raceVPNGateRoutes(ctx context.Context, routes []vpnGateRoute, mergeWindow time.Duration, onFirst func(nodes []vpnGateNode, route string)) ([]vpnGateNode, []string, error) {
	if len(routes) == 0 {
		return nil, nil, fmt.Errorf("没有可用的获取路径")
	}
	if mergeWindow <= 0 {
		mergeWindow = vpnGateRaceMergeWindow
	}
	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type routeRes struct {
		name  string
		nodes []vpnGateNode
		err   error
	}
	ch := make(chan routeRes, len(routes))
	var wg sync.WaitGroup
	for _, r := range routes {
		wg.Add(1)
		go func(r vpnGateRoute) {
			defer wg.Done()
			nodes, err := r.Fetch(raceCtx)
			ch <- routeRes{name: r.Name, nodes: nodes, err: err}
		}(r)
	}
	go func() {
		wg.Wait()
		close(ch)
	}()

	var (
		merged    []vpnGateNode
		winners   []string
		errs      []error
		completed int
		timer     *time.Timer
		timerC    <-chan time.Time
	)
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
		}
	}
	defer stopTimer()

	for completed < len(routes) {
		select {
		case res, ok := <-ch:
			if !ok {
				completed = len(routes)
				break
			}
			completed++
			if res.err == nil && len(res.nodes) > 0 {
				winners = append(winners, res.name)
				if len(merged) == 0 {
					merged = capVPNGatePool(res.nodes, vpnGateMaxNodes)
					if onFirst != nil {
						onFirst(append([]vpnGateNode(nil), merged...), res.name)
					}
					timer = time.NewTimer(mergeWindow)
					timerC = timer.C
				} else {
					merged = capVPNGatePool(unionVPNGateNodes(merged, res.nodes), vpnGateMaxNodes)
				}
			} else if res.err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", res.name, res.err))
			}
		case <-timerC:
			cancel()
			sortVPNGateNodesByLatency(merged)
			return merged, winners, nil
		case <-ctx.Done():
			cancel()
			if len(merged) > 0 {
				sortVPNGateNodesByLatency(merged)
				return merged, winners, nil
			}
			return nil, nil, ctx.Err()
		}
	}

	if len(merged) > 0 {
		sortVPNGateNodesByLatency(merged)
		return merged, winners, nil
	}
	if len(errs) > 0 {
		return nil, nil, errors.Join(errs...)
	}
	return nil, nil, fmt.Errorf("所有获取路径均返回空列表")
}

// vpnGatePreferredDirectory is the only mixed-source dispatcher. Each stage
// finishes (or reaches its own deadline) before the lower-priority stage is
// considered. The fast race is strictly between official paths, never between
// a live official API and a third-party snapshot.
func vpnGatePreferredDirectory(ctx context.Context, direct []vpnGateRoute, officialCarrier, cloud *vpnGateRoute, onFirst func([]vpnGateNode, string)) ([]vpnGateNode, []string, error) {
	var errs []error
	for level, tier := range [][]vpnGateRoute{direct, optionalVPNGateRoute(officialCarrier), optionalVPNGateRoute(cloud)} {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if len(tier) == 0 {
			continue
		}
		preview := onFirst
		if level == 2 {
			// Cloud data becomes visible only after the cache merge has
			// protected official profiles and original receipt times.
			preview = nil
		}
		nodes, routes, err := raceVPNGateRoutes(ctx, tier, vpnGateRaceMergeWindow, preview)
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err == nil && len(nodes) > 0 {
			return nodes, routes, nil
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) == 0 {
		return nil, nil, fmt.Errorf("没有可用的 VPN Gate 获取路径")
	}
	return nil, nil, errors.Join(errs...)
}

func optionalVPNGateRoute(route *vpnGateRoute) []vpnGateRoute {
	if route == nil {
		return nil
	}
	return []vpnGateRoute{*route}
}

// Official transport routes return the parsed directory immediately. No
// classification, latency scan, or third-party lookups compete in this race.
func officialVPNGateRoute(name string, fetch func(context.Context) ([]byte, error)) vpnGateRoute {
	return vpnGateRoute{Name: name, Fetch: func(ctx context.Context) ([]vpnGateNode, error) {
		raw, err := fetch(ctx)
		if err != nil {
			return nil, err
		}
		nodes := parseVPNGateCSV(raw)
		if len(nodes) == 0 {
			return nil, fmt.Errorf("VPN Gate 官方节点列表为空")
		}
		return nodes, nil
	}}
}

func isOfficialVPNGateResponse(r *http.Response) bool {
	if r == nil || r.Request == nil || r.Request.URL == nil {
		return false
	}
	u := r.Request.URL
	return strings.EqualFold(u.Scheme, "https") &&
		(strings.EqualFold(u.Hostname(), vpnGateHost) || strings.EqualFold(u.Hostname(), "vpngate.net"))
}

func officialVPNGateDirectRoute() vpnGateRoute {
	return officialVPNGateRoute("官方直连", fetchVPNGateDirect)
}

func officialVPNGateProxyRoute(port int) vpnGateRoute {
	return officialVPNGateRoute("官方/本机代理", func(ctx context.Context) ([]byte, error) {
		return fetchVPNGateViaProxy(ctx, port)
	})
}

// A cache may contain both official and cloud observations, or an older file
// without provenance. Unknown provenance never counts as official.
func vpnGateSourceRank(n vpnGateNode) int {
	switch n.Source {
	case vpnGateSourceOfficial:
		return 0
	case vpnGateSourceCloud:
		return 1
	default:
		return 2
	}
}

func vpnGatePreferObservation(a, b vpnGateNode) bool {
	ar, br := vpnGateSourceRank(a), vpnGateSourceRank(b)
	if ar != br {
		return ar < br
	}
	if !a.SeenAt.Equal(b.SeenAt) {
		return a.SeenAt.After(b.SeenAt)
	}
	// Re-downloading the exact same cloud observation must retain the first
	// receipt time rather than make its metadata look newly collected.
	return a.Source == vpnGateSourceCloud && !a.ListedAt.IsZero() &&
		(b.ListedAt.IsZero() || a.ListedAt.Before(b.ListedAt))
}

func vpnGateDirectorySummary(nodes []vpnGateNode) string {
	var official, cloud, legacy int
	for _, n := range nodes {
		switch n.Source {
		case vpnGateSourceOfficial: official++
		case vpnGateSourceCloud: cloud++
		default: legacy++
		}
	}
	return fmt.Sprintf("官方 %d，云端备用 %d，历史来源未确认 %d", official, cloud, legacy)
}

func vpnGateSourceLabel(n vpnGateNode) string {
	switch n.Source {
	case vpnGateSourceOfficial:
		return tr("官方")
	case vpnGateSourceCloud:
		return tr("云端备用")
	default:
		return tr("历史来源未确认")
	}
}

func vpnGateSourceDetail(n vpnGateNode) string {
	stamp := n.SeenAt
	if stamp.IsZero() { stamp = n.ListedAt }
	label := vpnGateSourceLabel(n)
	if stamp.IsZero() { return label }
	return label + " · " + tr("采集") + " " + stamp.Local().Format("01-02 15:04")
}
