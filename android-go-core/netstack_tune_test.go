package voracore

import (
	"net/netip"
	"testing"

	"golang.zx2c4.com/wireguard/tun/netstack"
)

func TestTuneNetstackTCP(t *testing.T) {
	dev, tnet, err := netstack.CreateNetTUN(
		[]netip.Addr{netip.MustParseAddr("172.16.0.2")},
		[]netip.Addr{netip.MustParseAddr("1.1.1.1")},
		1280,
	)
	if err != nil {
		t.Fatalf("CreateNetTUN failed: %v", err)
	}
	defer dev.Close()

	if !tuneNetstackTCP(tnet) {
		t.Fatalf("expected tuneNetstackTCP to locate and tune embedded gVisor stack")
	}
}
