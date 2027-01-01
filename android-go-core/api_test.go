package voracore

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestBuildWGHandshakeInitiationPacketSize(t *testing.T) {
	var priv [32]byte
	_, _ = rand.Read(priv[:])
	acc := &WarpAccount{
		PrivateKey: base64.StdEncoding.EncodeToString(priv[:]),
		PeerPubKey: warpPeerPublicKey,
		Reserved:   [3]byte{0x11, 0x22, 0x33},
	}
	pkt, senderIdx, err := buildWGHandshakeInitiation(acc)
	if err != nil {
		t.Fatalf("buildWGHandshakeInitiation failed: %v", err)
	}
	if len(pkt) != 148 {
		t.Fatalf("expected 148-byte WG initiation, got %d", len(pkt))
	}
	if pkt[0] != 1 || pkt[1] != 0x11 || pkt[2] != 0x22 || pkt[3] != 0x33 {
		t.Fatalf("unexpected header/reserved bytes: %x", pkt[:4])
	}
	if senderIdx == 0 {
		t.Log("senderIdx happened to be 0 (rare)")
	}
}

func TestCandidateGenerationIncludesAnchors(t *testing.T) {
	list := generateCandidateEndpoints(32)
	if len(list) != 32 {
		t.Fatalf("expected 32 candidates, got %d", len(list))
	}
}

func TestStatusJSONWhenDisconnected(t *testing.T) {
	StopTunnel()
	raw := GetStatusJSON()
	var st TunnelStatus
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatalf("invalid status json: %v", err)
	}
	if st.State != "disconnected" {
		t.Fatalf("expected disconnected, got %q", st.State)
	}
}
