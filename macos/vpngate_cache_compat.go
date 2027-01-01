//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"time"
)

// loadVPNGateCacheWithMeta is the Web UI's read path: it returns only entries
// that are still usable under the official-first provenance rules, together
// with the batch timestamp and the source label for display.
func loadVPNGateCacheWithMeta() ([]vpnGateNode, time.Time, string) {
	p, err := vpnGateCachePath()
	if err != nil {
		return nil, time.Time{}, ""
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, time.Time{}, ""
	}
	var f vpnGateCacheFile
	if json.Unmarshal(raw, &f) != nil {
		return nil, time.Time{}, ""
	}
	nodes := usableVPNGateCache(f, time.Now())
	source := ""
	for _, n := range nodes {
		if n.Source == vpnGateSourceOfficial {
			source = "VPN Gate 官方"
			break
		}
		if n.Source == vpnGateSourceCloud {
			source = "云端池"
		}
	}
	return nodes, f.At, source
}
