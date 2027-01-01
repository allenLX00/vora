package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBuildAndParseDNSQueryA(t *testing.T) {
	q, err := buildDNSQueryA("api.cloudflareclient.com")
	if err != nil {
		t.Fatalf("buildDNSQueryA: %v", err)
	}
	if len(q) < 12+26+4 {
		t.Fatalf("query too short: %d", len(q))
	}
	// Construct a minimal synthetic response echoing the question + 2 answers:
	// one private IP (10.0.0.1, must be filtered) and one public IP (162.159.192.1).
	var resp bytes.Buffer
	resp.Write(q)
	// Set QR=1, ANCOUNT=2.
	out := resp.Bytes()
	out[2] = 0x81
	out[3] = 0x80
	binary.BigEndian.PutUint16(out[6:8], 2)

	appendA := func(ip [4]byte) {
		// Pointer to offset 12 (0xC00C), TYPE=A(1), CLASS=IN(1), TTL=60, RDLEN=4
		out = append(out, 0xC0, 0x0C, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x3C, 0x00, 0x04)
		out = append(out, ip[:]...)
	}
	appendA([4]byte{10, 0, 0, 1})
	appendA([4]byte{162, 159, 192, 1})

	ips := parseDNSResponseA(out)
	if len(ips) != 1 || ips[0] != "162.159.192.1" {
		t.Fatalf("parseDNSResponseA = %v, want [162.159.192.1]", ips)
	}
}

type recordWriteConn struct {
	net.Conn
	writes [][]byte
}

func (r *recordWriteConn) Write(p []byte) (int, error) {
	cp := append([]byte(nil), p...)
	r.writes = append(r.writes, cp)
	return len(p), nil
}

func TestTLSFragConnSplitsClientHello(t *testing.T) {
	rec := &recordWriteConn{}
	fc := newTLSFragConn(rec)

	// Fake 100-byte TLS ClientHello (0x16 0x03 0x01 ...)
	hello := make([]byte, 100)
	hello[0], hello[1], hello[2] = 0x16, 0x03, 0x01
	for i := 3; i < len(hello); i++ {
		hello[i] = byte(i)
	}
	n, err := fc.Write(hello)
	if err != nil || n != len(hello) {
		t.Fatalf("first Write = (%d, %v), want (%d, nil)", n, err, len(hello))
	}
	if len(rec.writes) < 4 {
		t.Fatalf("expected fragmented ClientHello writes, got %d", len(rec.writes))
	}
	if len(rec.writes[0]) != 5 {
		t.Fatalf("first fragment len = %d, want 5-byte TLS record header", len(rec.writes[0]))
	}
	var joined []byte
	for _, w := range rec.writes {
		joined = append(joined, w...)
	}
	if !bytes.Equal(joined, hello) {
		t.Fatalf("reassembled ClientHello mismatch")
	}

	// Second write must pass straight through in a single write.
	rec.writes = nil
	payload := []byte("application-data")
	if _, err := fc.Write(payload); err != nil {
		t.Fatalf("second Write: %v", err)
	}
	if len(rec.writes) != 1 || !bytes.Equal(rec.writes[0], payload) {
		t.Fatalf("second write should not be fragmented: %v", rec.writes)
	}
}

func TestLiveCleanIPRegistrationWithFrag(t *testing.T) {
	if os.Getenv("XEHN_LIVE_REG_TEST") != "1" {
		t.Skip("set XEHN_LIVE_REG_TEST=1 to run live Cloudflare registration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client := directIPClient(apiHost, cfAPIFallbackIPs[0], true)
	a, err := registerWARP(ctx, client)
	if err != nil {
		t.Fatalf("registerWARP via clean IP + TLS frag failed: %v", err)
	}
	if a.ID == "" || a.Token == "" || a.PrivateKey == "" || a.PeerPublicKey == "" {
		t.Fatalf("incomplete registered account: %+v", a)
	}
	if !strings.HasPrefix(a.IPv4, "172.") {
		t.Fatalf("unexpected WARP IPv4 %q", a.IPv4)
	}
	t.Logf("live clean-IP WARP registration OK: id=%s v4=%s v6=%s", a.ID, a.IPv4, a.IPv6)
}
