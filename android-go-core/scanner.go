package voracore

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	mathrand "math/rand"
	"net"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"golang.org/x/crypto/blake2s"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/curve25519"
)

// EndpointResult holds one scanned WARP WireGuard endpoint with measured real handshake RTT.
type EndpointResult struct {
	Endpoint  string `json:"endpoint"`
	RTTMs     int64  `json:"rtt_ms"`
	SpeedBps  int64  `json:"speed_bps,omitempty"`
	CheckedAt int64  `json:"checked_at"`
}

const (
	endpointCacheFile = "vora_wg_endpoints_v3.json"
	endpointCacheTTL  = 6 * time.Hour
)

// Exact 14 Windows v4.6.19 pools.go WARP WireGuard /24 prefixes (including all
// low-latency Asia/Singapore 8.6.112 / 8.34.70 / 8.34.146 / 8.35.211 / 8.39.125 / 8.47.69 ranges).
var (
	warpV4Prefixes = []string{
		"8.6.112", "8.34.70", "8.34.146", "8.35.211",
		"8.39.125", "8.39.204", "8.39.214", "8.47.69",
		"162.159.192", "162.159.195",
		"188.114.96", "188.114.97", "188.114.98", "188.114.99",
	}
	warpPrimaryPorts = []int{2408, 2408, 2408, 500, 4500}
)

// generateCandidateEndpoints samples candidate IP:Port pairs across all 14 Windows
// WARP /24 subnets, with heavy weight on low-latency Singapore/Asia ranges
// (8.35.211.0/24 & 8.39.125.0/24, typically ~45ms from China vs ~160ms US).
func generateCandidateEndpoints(limit int) []string {
	if limit <= 0 {
		limit = 128
	}
	rng := mathrand.New(mathrand.NewSource(time.Now().UnixNano()))
	// Always include known China-reachable Singapore (~45ms) / Asia / US WARP anchors first.
	seeds := []string{
		"8.35.211.254:2408",
		"8.35.211.202:2408",
		"8.35.211.0:2408",
		"8.35.211.32:2408",
		"8.35.211.82:2408",
		"8.39.125.116:2408",
		"8.39.125.111:2408",
		"8.39.125.211:2408",
		"8.39.125.217:2408",
		"8.6.112.71:2408",
		"8.6.112.246:2408",
		"8.47.69.136:2408",
		"8.39.214.54:2408",
		"8.39.204.13:2408",
	}
	seen := make(map[string]struct{}, limit)
	out := make([]string, 0, limit)
	for _, s := range seeds {
		seen[s] = struct{}{}
		out = append(out, s)
	}
	// Heavy Singapore/Asia sampling first (20 IPs each on port 2408) so ~45ms
	// Singapore endpoints are reliably discovered on every scan.
	sgPrefixes := []string{"8.35.211", "8.39.125"}
	for _, prefix := range sgPrefixes {
		added := 0
		for attempts := 0; attempts < 60 && added < 20 && len(out) < limit; attempts++ {
			host := 1 + rng.Intn(254)
			ep := fmt.Sprintf("%s.%d:2408", prefix, host)
			if _, ok := seen[ep]; ok {
				continue
			}
			seen[ep] = struct{}{}
			out = append(out, ep)
			added++
		}
	}
	// Sample remaining budget evenly across all 14 Windows WARP /24 prefixes.
	perPrefix := (limit - len(out) + len(warpV4Prefixes) - 1) / len(warpV4Prefixes)
	if perPrefix < 4 {
		perPrefix = 4
	}
	for _, prefix := range warpV4Prefixes {
		added := 0
		for attempts := 0; attempts < perPrefix*3 && added < perPrefix && len(out) < limit; attempts++ {
			host := 1 + rng.Intn(254)
			port := warpPrimaryPorts[rng.Intn(len(warpPrimaryPorts))]
			ep := fmt.Sprintf("%s.%d:%d", prefix, host, port)
			if _, ok := seen[ep]; ok {
				continue
			}
			seen[ep] = struct{}{}
			out = append(out, ep)
			added++
		}
	}
	return out
}

// buildWGHandshakeInitiation constructs a real Noise_IKpsk2 WireGuard
// Handshake Initiation packet (148 bytes) with Cloudflare WARP reserved bytes
// so the endpoint responds with a genuine 92-byte Handshake Response (type 2).
func buildWGHandshakeInitiation(acc *WarpAccount) ([]byte, uint32, error) {
	privBytes, err := base64.StdEncoding.DecodeString(acc.PrivateKey)
	if err != nil || len(privBytes) != 32 {
		return nil, 0, fmt.Errorf("invalid private key")
	}
	peerPubBytes, err := base64.StdEncoding.DecodeString(acc.PeerPubKey)
	if err != nil || len(peerPubBytes) != 32 {
		return nil, 0, fmt.Errorf("invalid peer public key")
	}
	staticPub, err := curve25519.X25519(privBytes, curve25519.Basepoint)
	if err != nil {
		return nil, 0, err
	}

	var ephPriv [32]byte
	if _, err := rand.Read(ephPriv[:]); err != nil {
		return nil, 0, err
	}
	ephPriv[0] &= 248
	ephPriv[31] &= 127
	ephPriv[31] |= 64
	ephPub, err := curve25519.X25519(ephPriv[:], curve25519.Basepoint)
	if err != nil {
		return nil, 0, err
	}

	// Noise_IKpsk2_25519_ChaChaPoly_BLAKE2s
	construction := []byte("Noise_IKpsk2_25519_ChaChaPoly_BLAKE2s")
	identifier := []byte("WireGuard v1 zx2c4 Jason@zx2c4.com")
	chainingKey := blake2s.Sum256(construction)
	hHash, _ := blake2s.New256(nil)
	hHash.Write(chainingKey[:])
	hHash.Write(identifier)
	var hash [32]byte
	copy(hash[:], hHash.Sum(nil))

	mixHash := func(data []byte) {
		hh, _ := blake2s.New256(nil)
		hh.Write(hash[:])
		hh.Write(data)
		copy(hash[:], hh.Sum(nil))
	}
	hmacB2s := func(key, input []byte) [32]byte {
		var kBlock [64]byte
		copy(kBlock[:], key)
		var oPad, iPad [64]byte
		for i := 0; i < 64; i++ {
			oPad[i] = kBlock[i] ^ 0x5c
			iPad[i] = kBlock[i] ^ 0x36
		}
		ih, _ := blake2s.New256(nil)
		ih.Write(iPad[:])
		ih.Write(input)
		inner := ih.Sum(nil)
		oh, _ := blake2s.New256(nil)
		oh.Write(oPad[:])
		oh.Write(inner)
		var out [32]byte
		copy(out[:], oh.Sum(nil))
		return out
	}
	kdf1 := func(ck, input []byte) [32]byte {
		t0 := hmacB2s(ck, input)
		return hmacB2s(t0[:], []byte{0x01})
	}
	kdf2 := func(ck, input []byte) ([32]byte, [32]byte) {
		t0 := hmacB2s(ck, input)
		t1 := hmacB2s(t0[:], []byte{0x01})
		var buf [33]byte
		copy(buf[:32], t1[:])
		buf[32] = 0x02
		t2 := hmacB2s(t0[:], buf[:])
		return t1, t2
	}

	mixHash(peerPubBytes)
	mixHash(ephPub)
	chainingKey = kdf1(chainingKey[:], ephPub)

	ss1, err := curve25519.X25519(ephPriv[:], peerPubBytes)
	if err != nil {
		return nil, 0, err
	}
	var key [32]byte
	chainingKey, key = kdf2(chainingKey[:], ss1)

	aead1, _ := chacha20poly1305.New(key[:])
	var zeroNonce [12]byte
	encStatic := aead1.Seal(nil, zeroNonce[:], staticPub, hash[:])
	mixHash(encStatic)

	ss2, err := curve25519.X25519(privBytes, peerPubBytes)
	if err != nil {
		return nil, 0, err
	}
	chainingKey, key = kdf2(chainingKey[:], ss2)

	// TAI64N timestamp (12 bytes)
	now := time.Now().UTC()
	var tai [12]byte
	binary.BigEndian.PutUint64(tai[0:8], uint64(now.Unix())+4611686018427387914)
	binary.BigEndian.PutUint32(tai[8:12], uint32(now.Nanosecond()))
	aead2, _ := chacha20poly1305.New(key[:])
	encTimestamp := aead2.Seal(nil, zeroNonce[:], tai[:], hash[:])
	mixHash(encTimestamp)

	var senderIdxBytes [4]byte
	_, _ = rand.Read(senderIdxBytes[:])
	senderIdx := binary.LittleEndian.Uint32(senderIdxBytes[:])

	pkt := make([]byte, 148)
	pkt[0] = 1 // MessageInitiationType (reserved bytes [1:4] MUST be zero during MAC1!)
	binary.LittleEndian.PutUint32(pkt[4:8], senderIdx)
	copy(pkt[8:40], ephPub)
	copy(pkt[40:88], encStatic)
	copy(pkt[88:116], encTimestamp)

	// MAC1 = BLAKE2s-128(key = BLAKE2s-256("mac1----" || peerPub), pkt[0:116])
	// Cloudflare WARP zeros pkt[1:4] before verifying MAC1, so MAC1 MUST be
	// calculated with zeroed reserved bytes, and reserved stamped AFTERWARD.
	mac1KeyH, _ := blake2s.New256(nil)
	mac1KeyH.Write([]byte("mac1----"))
	mac1KeyH.Write(peerPubBytes)
	mac1Key := mac1KeyH.Sum(nil)
	mac1H, _ := blake2s.New128(mac1Key)
	mac1H.Write(pkt[0:116])
	copy(pkt[116:132], mac1H.Sum(nil))
	// Stamp Cloudflare WARP 3-byte client_id reserved header AFTER MAC1.
	pkt[1] = acc.Reserved[0]
	pkt[2] = acc.Reserved[1]
	pkt[3] = acc.Reserved[2]
	// MAC2 stays zeroed (no cookie required on first initiation)

	return pkt, senderIdx, nil
}

// probeEndpointWGHandshake sends a genuine WireGuard Handshake Initiation over a
// protected UDP socket and measures real RTT until the 92-byte Handshake Response arrives.
func probeEndpointWGHandshake(ctx context.Context, protector SocketProtector, acc *WarpAccount, endpoint string) (int64, error) {
	pkt, senderIdx, err := buildWGHandshakeInitiation(acc)
	if err != nil {
		return 0, err
	}
	pCtx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()

	conn, err := dialProtectedUDP(pCtx, protector, endpoint)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(850 * time.Millisecond))

	t0 := time.Now()
	if _, err := conn.Write(pkt); err != nil {
		return 0, err
	}
	var buf [256]byte
	n, err := conn.Read(buf[:])
	if err != nil {
		return 0, err
	}
	// Valid WireGuard Handshake Response is 92 bytes, type 2, matching receiver_index == senderIdx.
	if n < 92 || buf[0] != 2 {
		return 0, fmt.Errorf("unexpected response len=%d type=%d", n, buf[0])
	}
	recvIdx := binary.LittleEndian.Uint32(buf[8:12])
	if recvIdx != senderIdx {
		return 0, fmt.Errorf("mismatched handshake receiver index")
	}
	rtt := time.Since(t0).Milliseconds()
	if rtt < 1 {
		rtt = 1
	}
	return rtt, nil
}

// scanWarpEndpointsConcurrent scans up to maxCandidates WARP WireGuard endpoints
// with 24-way protected UDP concurrency (preventing Android protect-socket burst
// contention) and returns results sorted by lowest real RTT.
func scanWarpEndpointsConcurrent(ctx context.Context, configDir string, protector SocketProtector, acc *WarpAccount, maxCandidates int) []EndpointResult {
	scanCtx, scanCancel := context.WithTimeout(ctx, 3000*time.Millisecond)
	defer scanCancel()
	candidates := generateCandidateEndpoints(maxCandidates)
	workers := 24
	if len(candidates) < workers {
		workers = len(candidates)
	}
	jobs := make(chan string, len(candidates))
	for _, ep := range candidates {
		jobs <- ep
	}
	close(jobs)

	var (
		mu      sync.Mutex
		results []EndpointResult
		wg      sync.WaitGroup
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ep := range jobs {
				if scanCtx.Err() != nil {
					return
				}
				rtt, err := probeEndpointWGHandshake(scanCtx, protector, acc, ep)
				if err == nil {
					mu.Lock()
					results = append(results, EndpointResult{
						Endpoint:  ep,
						RTTMs:     rtt,
						CheckedAt: time.Now().Unix(),
					})
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool {
		return results[i].RTTMs < results[j].RTTMs
	})
	if len(results) > 16 {
		results = results[:16]
	}
	if len(results) > 0 && configDir != "" {
		saveEndpointCache(configDir, results)
	}
	return results
}

func loadEndpointCache(configDir string) []EndpointResult {
	raw, err := os.ReadFile(filepath.Join(configDir, endpointCacheFile))
	if err != nil {
		return nil
	}
	var list []EndpointResult
	if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
		return nil
	}
	cutoff := time.Now().Add(-endpointCacheTTL).Unix()
	var fresh []EndpointResult
	for _, r := range list {
		if r.CheckedAt >= cutoff && r.Endpoint != "" && r.RTTMs > 0 {
			fresh = append(fresh, r)
		}
	}
	return fresh
}

func saveEndpointCache(configDir string, list []EndpointResult) {
	_ = os.MkdirAll(configDir, 0o700)
	if raw, err := json.MarshalIndent(list, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(configDir, endpointCacheFile), raw, 0o600)
	}
}

func resolveHostPort(ep string) (string, string, error) {
	return net.SplitHostPort(ep)
}
