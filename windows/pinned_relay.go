package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

const pinnedRelayFileName = "pinned-relay.json"

type pinnedRelayFile struct {
	Node    vpnGateNode `json:"node"`
	SavedAt time.Time   `json:"saved_at"`
}

func pinnedRelayPath() (string, error) {
	d, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, pinnedRelayFileName), nil
}

func savePinnedRelay(n vpnGateNode) {
	if n.IP == "" || n.Port <= 0 || n.Profile == "" {
		return
	}
	p, err := pinnedRelayPath()
	if err != nil {
		return
	}
	raw, err := json.MarshalIndent(pinnedRelayFile{
		Node:    n,
		SavedAt: time.Now(),
	}, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
	}
}

func clearPinnedRelay() {
	p, err := pinnedRelayPath()
	if err != nil {
		return
	}
	_ = os.Remove(p)
}

func loadPinnedRelay() (vpnGateNode, bool) {
	p, err := pinnedRelayPath()
	if err != nil {
		return vpnGateNode{}, false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return vpnGateNode{}, false
	}
	var f pinnedRelayFile
	if json.Unmarshal(raw, &f) != nil {
		return vpnGateNode{}, false
	}
	n := f.Node
	if n.IP == "" || n.Port <= 0 || n.Profile == "" {
		return vpnGateNode{}, false
	}
	if n.Proto == "" {
		n.Proto = ovpnProtoOf(n.Profile)
	}
	return n, true
}

// withPinnedRelay preserves the user's pinned relay across fresh pool refreshes
// when that relay temporarily drops out of an upstream snapshot.
func withPinnedRelay(nodes []vpnGateNode, pinID string) []vpnGateNode {
	if pinID == "" {
		return nodes
	}
	for _, n := range nodes {
		if n.id() == pinID {
			return nodes
		}
	}
	pinned, ok := loadPinnedRelay()
	if !ok || pinned.id() != pinID {
		return nodes
	}
	out := make([]vpnGateNode, 0, len(nodes)+1)
	out = append(out, pinned)
	out = append(out, nodes...)
	return out
}
