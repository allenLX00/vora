package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

var errVPNGateNoUsableRefresh = errors.New("VPN Gate 未返回新的有效节点，沿用仍有效的缓存")

const (
	vpnGatePayloadLimit    = 24 << 20
	vpnGateIdleRefresh     = 15 * time.Minute
	vpnGateActiveRefresh   = 10 * time.Minute
	vpnGateRefreshBackoff  = 2 * time.Minute
	vpnGateRefreshDeadline = 18 * time.Second
)

// Reject oversized or interrupted responses instead of parsing a truncated
// CSV as a successful refresh. The profiles are base64 encoded in the CSV.
func readVPNGatePayload(r io.Reader) ([]byte, error) {
	return readVPNGatePayloadLimit(r, vpnGatePayloadLimit)
}

func readVPNGatePayloadLimit(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("VPN Gate 节点列表超过 %d 字节", limit)
	}
	return b, nil
}

// A known-source node must carry an observation time and a local receipt
// time. Legacy entries can be migrated using the old batch timestamp, but
// are never called official. There is no unbounded "last batch" exception.
func normalizeCachedVPNGateNode(n vpnGateNode, batch time.Time) vpnGateNode {
	if n.ListedAt.IsZero() && n.Source == "" {
		n.ListedAt = batch
	}
	return n
}

func vpnGateNodeUsable(n vpnGateNode, now time.Time) bool {
	if n.IP == "" || n.Port < 1 || n.Port > 65535 || n.Profile == "" ||
		n.ListedAt.IsZero() || n.ListedAt.After(now) || now.Sub(n.ListedAt) >= vpnGateCacheTTL {
		return false
	}
	switch n.Source {
	case vpnGateSourceOfficial:
		return !n.SeenAt.IsZero() && !n.SeenAt.After(now) && now.Sub(n.SeenAt) < vpnGateCacheTTL
	case vpnGateSourceCloud:
		return !n.SeenAt.IsZero() && !n.SeenAt.After(now) && now.Sub(n.SeenAt) < vpnGateCloudPoolMaxAge
	default:
		// Before v4.6.5, a SeenAt value could have been a cloud timestamp.
		// Apply the conservative upstream bound whenever it is available.
		return n.SeenAt.IsZero() || (!n.SeenAt.After(now) && now.Sub(n.SeenAt) < vpnGateCloudPoolMaxAge)
	}
}

func filterUsableVPNGateNodes(nodes []vpnGateNode, now time.Time) []vpnGateNode {
	var kept []vpnGateNode
	for _, n := range nodes {
		if vpnGateNodeUsable(n, now) { kept = append(kept, n) }
	}
	return kept
}

// Foreground connection avoids directory I/O after a recent refresh. A
// cloud-only/legacy pool is reusable for ten minutes, not for three hours;
// a recent official observation is reusable for the ordinary idle interval.
// L1/L2 don't call this function and remain strictly local.
func vpnGateCacheReusableForConnect(nodes []vpnGateNode, batch, now time.Time) bool {
	if len(filterUsableVPNGateNodes(nodes, now)) == 0 || batch.IsZero() || batch.After(now) {
		return false
	}
	if now.Sub(batch) < vpnGateActiveRefresh {
		return true
	}
	for _, n := range nodes {
		if n.Source == vpnGateSourceOfficial && vpnGateNodeUsable(n, now) &&
			now.Sub(n.SeenAt) < vpnGateIdleRefresh {
			return true
		}
	}
	return false
}

func usableVPNGateCache(f vpnGateCacheFile, now time.Time) []vpnGateNode {
	var kept []vpnGateNode
	for _, n := range f.Nodes {
		n = normalizeCachedVPNGateNode(n, f.At)
		if vpnGateNodeUsable(n, now) {
			kept = append(kept, n)
		}
	}
	return capVPNGatePool(kept, vpnGateMaxNodes)
}

// A new observation updates its own endpoint only. Official configurations
// outrank cloud snapshots and old unknown-source records. Both original cloud
// age and first local receipt constrain replays of the same snapshot.
func mergeVPNGatePool(old vpnGateCacheFile, incoming []vpnGateNode, now time.Time, limit int) []vpnGateNode {
	var seenIncoming []vpnGateNode
	for _, n := range incoming {
		// Compatibility for pre-provenance callers supplying a genuinely
		// new batch. Production network parsers always set Source and
		// both timestamps; neither known-source clock is overwritten.
		if n.Source == "" { n.ListedAt = now }
		n = normalizeCachedVPNGateNode(n, now)
		if vpnGateNodeUsable(n, now) {
			seenIncoming = append(seenIncoming, n)
		}
	}
	fresh := unionVPNGateNodes(seenIncoming)
	if len(fresh) == 0 || limit <= 0 {
		return nil
	}
	current := make(map[string]int, len(fresh))
	for i := range fresh {
		current[fresh[i].dedupeKey()] = i
	}
	var retained []vpnGateNode
	for _, n := range unionVPNGateNodes(old.Nodes) {
		n = normalizeCachedVPNGateNode(n, old.At)
		if i, ok := current[n.dedupeKey()]; ok {
			if n.Source == vpnGateSourceCloud && fresh[i].Source == vpnGateSourceCloud &&
				!fresh[i].SeenAt.After(n.SeenAt) && !n.ListedAt.IsZero() && n.ListedAt.Before(fresh[i].ListedAt) {
				fresh[i].ListedAt = n.ListedAt
			}
			if vpnGateNodeUsable(n, now) {
				if n.Source != "" || fresh[i].Source != "" {
					fresh[i] = richerVPNGateNode(fresh[i], n)
				} else if fresh[i].VerifiedClass == "" {
					fresh[i].VerifiedClass = n.VerifiedClass
				}
			}
			continue
		}
		if vpnGateNodeUsable(n, now) {
			retained = append(retained, n)
		}
	}
	// A rejected replay may have acquired the old timestamp above; don't
	// accidentally renew it by a new cache file/batch timestamp.
	valid := fresh[:0]
	for _, n := range fresh {
		if vpnGateNodeUsable(n, now) {
			valid = append(valid, n)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	sortVPNGateNodes(valid)
	sortVPNGateNodes(retained)
	sort.SliceStable(retained, func(i, j int) bool {
		return retained[i].ListedAt.After(retained[j].ListedAt)
	})
	out := append(valid, retained...)
	// Capacity cannot cause the official directory to be crowded out by
	// older or better-scoring cloud entries. Preserve the original order
	// within each source (new batch then retained).
	sort.SliceStable(out, func(i, j int) bool {
		return vpnGateSourceRank(out[i]) < vpnGateSourceRank(out[j])
	})
	return out[:min(len(out), limit)]
}

// Serialize only the local read/merge/replace operation. Network requests
// never hold the cache lock. Windows also has a separate repair process.
func saveVPNGateCache(ctx context.Context, nodes []vpnGateNode) ([]vpnGateNode, error) {
	path, err := vpnGateCachePath()
	if err != nil {
		return nil, err
	}
	return commitVPNGatePool(ctx, path, nodes)
}

func commitVPNGatePool(ctx context.Context, path string, nodes []vpnGateNode) ([]vpnGateNode, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	unlock, err := lockVPNGateCache(ctx, path)
	if err != nil {
		return nil, err
	}
	defer unlock()
	var old vpnGateCacheFile
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &old) != nil {
			old = vpnGateCacheFile{}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	now := time.Now()
	merged := mergeVPNGatePool(old, nodes, now, vpnGateMaxNodes)
	if len(merged) == 0 {
		return nil, errVPNGateNoUsableRefresh
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".vpngate-*.tmp")
	if err != nil {
		return merged, err
	}
	name := tmp.Name()
	defer func() {
		if name != "" {
			_ = os.Remove(name)
		}
	}()
	err = json.NewEncoder(tmp).Encode(vpnGateCacheFile{At: now, Nodes: merged})
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return merged, err
	}
	for i := 0; ; i++ {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if err = os.Rename(name, path); err == nil {
			name = ""
			return merged, nil
		}
		if i >= 4 {
			return merged, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// A manual refresh is independent of this scheduler. Automatic refreshes
// never retry on every tick after an outage or several rapid failures.
// failures counts consecutive automatic failures since the last success.
func vpnGateRefreshDue(now, fetched, attempted time.Time, failures int, connected, urgent bool) bool {
	interval := vpnGateIdleRefresh
	if connected {
		interval = vpnGateActiveRefresh
	}
	if !attempted.IsZero() && !attempted.After(now) && now.Sub(attempted) < vpnGateRetryBackoff(failures) {
		return false
	}
	return urgent || fetched.IsZero() || fetched.After(now) || now.Sub(fetched) >= interval
}

// The wait after an attempt doubles with each consecutive failure:
// 2, 4, 8 and then 15 minutes, so a blocked network is not polled forever.
func vpnGateRetryBackoff(failures int) time.Duration {
	d := vpnGateRefreshBackoff
	for i := 1; i < failures && d < vpnGateIdleRefresh; i++ {
		d *= 2
	}
	return min(d, vpnGateIdleRefresh)
}
