package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Verified Cloudflare Anycast IPs that serve api.cloudflareclient.com on :443.
// Used as fallback when local system DNS poisons or blackholes the API host.
var cfAPIFallbackIPs = []string{
	"162.159.192.1",
	"162.159.193.1",
	"162.159.195.1",
	"162.159.198.1",
	"162.159.135.42",
	"162.159.136.42",
	"104.16.132.229",
	"104.18.32.7",
}

// Verified Vercel Anycast IPs that serve *.vercel.app relays on :443.
var vercelFallbackIPs = []string{
	"76.76.21.21",
	"64.29.17.65",
	"216.198.79.1",
	"76.76.21.22",
	"76.76.21.98",
}

const (
	cleanIPDialTimeout = 5 * time.Second
	dohQueryTimeout    = 3 * time.Second
	tlsFragChunkSize   = 24
	tlsFragChunkDelay  = 2 * time.Millisecond
)

// tlsFragConn splits the initial TLS ClientHello record into small TCP writes
// so stateless/SNI-based DPI cannot match the server name in a single packet.
// Every subsequent write passes straight through with zero overhead.
type tlsFragConn struct {
	net.Conn
	mu    sync.Mutex
	first bool
}

func newTLSFragConn(c net.Conn) net.Conn {
	return &tlsFragConn{Conn: c, first: true}
}

func (c *tlsFragConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	isFirst := c.first
	if isFirst {
		c.first = false
	}
	c.mu.Unlock()

	// Only fragment an initial TLS Handshake record (0x16 0x03 ...).
	if !isFirst || len(p) <= 5 || p[0] != 0x16 || p[1] != 0x03 {
		return c.Conn.Write(p)
	}

	if tc, ok := c.Conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}

	total := 0
	// Write the 5-byte TLS record header first, then small payload chunks.
	n, err := c.Conn.Write(p[:5])
	total += n
	if err != nil {
		return total, err
	}
	time.Sleep(tlsFragChunkDelay)

	for off := 5; off < len(p); off += tlsFragChunkSize {
		end := off + tlsFragChunkSize
		if end > len(p) {
			end = len(p)
		}
		n, err = c.Conn.Write(p[off:end])
		total += n
		if err != nil {
			return total, err
		}
		if end < len(p) {
			time.Sleep(tlsFragChunkDelay)
		}
	}
	return total, nil
}

// cleanIPTransport builds an HTTP transport that dials a fixed IPv4/IPv6 literal
// on the target port while strictly verifying TLS against serverName.
func cleanIPTransport(serverName, targetIP, port string, frag bool) *http.Transport {
	if port == "" {
		port = "443"
	}
	d := &net.Dialer{Timeout: cleanIPDialTimeout}
	if scanInterface != "" {
		d.Control = deviceControl(scanInterface, regTunnelMSS)
	}
	targetAddr := net.JoinHostPort(targetIP, port)
	return &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{
			ServerName: serverName,
			MinVersion: tls.VersionTLS12,
		},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			network := "tcp4"
			if a, err := netip.ParseAddr(targetIP); err == nil && a.Is6() {
				network = "tcp6"
			}
			conn, err := d.DialContext(ctx, network, targetAddr)
			if err != nil {
				return nil, err
			}
			if frag {
				return newTLSFragConn(conn), nil
			}
			return conn, nil
		},
	}
}

func directIPClient(serverName, targetIP string, frag bool) *http.Client {
	return &http.Client{
		Timeout:   registerTimeout,
		Transport: cleanIPTransport(serverName, targetIP, "443", frag),
	}
}

func relayIPClient(u *url.URL, targetIP string, frag bool) *http.Client {
	port := u.Port()
	if port == "" {
		if u.Scheme == "http" {
			port = "80"
		} else {
			port = "443"
		}
	}
	return &http.Client{
		Timeout: relayTimeout,
		Transport: relayTripper{
			base: u,
			rt:   cleanIPTransport(u.Hostname(), targetIP, port, frag),
		},
	}
}

// buildDNSQueryA builds a minimal RFC 1035 wire-format DNS A-record query.
func buildDNSQueryA(host string) ([]byte, error) {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if host == "" {
		return nil, fmt.Errorf("empty host")
	}
	var buf bytes.Buffer
	// Header: ID=0x1234, Flags=0x0100 (RD), QDCOUNT=1, AN/NS/AR=0.
	buf.Write([]byte{0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00})
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return nil, fmt.Errorf("invalid DNS label %q", label)
		}
		buf.WriteByte(byte(len(label)))
		buf.WriteString(label)
	}
	buf.WriteByte(0x00)
	// QTYPE=A (1), QCLASS=IN (1).
	buf.Write([]byte{0x00, 0x01, 0x00, 0x01})
	return buf.Bytes(), nil
}

// parseDNSResponseA extracts public IPv4 A records from an RFC 1035 response.
func parseDNSResponseA(msg []byte) []string {
	if len(msg) < 12 {
		return nil
	}
	qdCount := int(binary.BigEndian.Uint16(msg[4:6]))
	anCount := int(binary.BigEndian.Uint16(msg[6:8]))
	off := 12

	skipName := func(pos int) (int, bool) {
		for jumps := 0; jumps < 16 && pos < len(msg); jumps++ {
			l := int(msg[pos])
			if l == 0 {
				return pos + 1, true
			}
			if l&0xC0 == 0xC0 {
				if pos+1 >= len(msg) {
					return 0, false
				}
				return pos + 2, true
			}
			pos += 1 + l
		}
		return 0, false
	}

	for i := 0; i < qdCount; i++ {
		var ok bool
		off, ok = skipName(off)
		if !ok || off+4 > len(msg) {
			return nil
		}
		off += 4 // QTYPE + QCLASS
	}

	var out []string
	seen := make(map[string]struct{})
	for i := 0; i < anCount; i++ {
		var ok bool
		off, ok = skipName(off)
		if !ok || off+10 > len(msg) {
			break
		}
		rType := binary.BigEndian.Uint16(msg[off : off+2])
		rClass := binary.BigEndian.Uint16(msg[off+2 : off+4])
		rdLen := int(binary.BigEndian.Uint16(msg[off+8 : off+10]))
		off += 10
		if off+rdLen > len(msg) {
			break
		}
		if rType == 1 && rClass == 1 && rdLen == 4 {
			ip := netip.AddrFrom4([4]byte{msg[off], msg[off+1], msg[off+2], msg[off+3]})
			if ip.IsValid() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsLinkLocalUnicast() {
				s := ip.String()
				if _, dup := seen[s]; !dup {
					seen[s] = struct{}{}
					out = append(out, s)
				}
			}
		}
		off += rdLen
	}
	return out
}

// dohLookupIPv4 resolves A records via encrypted domestic DoH endpoints
// (223.6.6.6 / 1.12.12.12) to bypass ISP UDP/53 DNS poisoning.
func dohLookupIPv4(ctx context.Context, host string) []string {
	query, err := buildDNSQueryA(host)
	if err != nil {
		return nil
	}
	client := &http.Client{
		Timeout:   dohQueryTimeout,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	for _, endpoint := range defaultDomesticDoH {
		reqCtx, cancel := context.WithTimeout(ctx, dohQueryTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(query))
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("Content-Type", "application/dns-message")
		req.Header.Set("Accept", "application/dns-message")
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		cancel()
		if resp.StatusCode == http.StatusOK {
			if ips := parseDNSResponseA(body); len(ips) > 0 {
				return ips
			}
		}
	}
	return nil
}

// candidateIPs merges verified static Anycast IPs with DoH-resolved IPs (deduped).
func candidateIPs(ctx context.Context, host string, staticPool []string) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(ip string) {
		if ip == "" {
			return
		}
		if _, ok := seen[ip]; !ok {
			seen[ip] = struct{}{}
			out = append(out, ip)
		}
	}
	for _, ip := range staticPool {
		add(ip)
	}
	for _, ip := range dohLookupIPv4(ctx, host) {
		add(ip)
	}
	return out
}

// tryDirectCleanIPs attempts to register directly against api.cloudflareclient.com
// via verified Cloudflare Anycast IPs + DoH with TLS ClientHello fragmentation.
func tryDirectCleanIPs(ctx context.Context, existing account) (account, error) {
	ips := candidateIPs(ctx, apiHost, cfAPIFallbackIPs)
	var lastErr error
	for _, ip := range ips {
		if ctx.Err() != nil {
			return account{}, ctx.Err()
		}
		client := directIPClient(apiHost, ip, true)
		if !apiReachable(client) {
			lastErr = fmt.Errorf("%s unreachable", ip)
			continue
		}
		a, err := mintAccount(ctx, client, existing)
		if err == nil {
			return a, nil
		}
		lastErr = fmt.Errorf("%s: %w", ip, err)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no reachable Cloudflare API IP")
	}
	return account{}, lastErr
}

// tryRelayCleanIPs retries the relay URL over DoH + verified Vercel Anycast IPs
// with TLS ClientHello fragmentation when system DNS returns a poisoned IP.
func tryRelayCleanIPs(ctx context.Context, relayURL string, existing account) (account, error) {
	u, err := parseRelayURL(relayURL)
	if err != nil {
		return account{}, err
	}
	var staticPool []string
	host := strings.ToLower(u.Hostname())
	if host == "vercel.app" || strings.HasSuffix(host, ".vercel.app") {
		staticPool = vercelFallbackIPs
	}
	ips := candidateIPs(ctx, u.Hostname(), staticPool)
	if len(ips) == 0 {
		return account{}, fmt.Errorf("no clean IP found for relay %s", u.Hostname())
	}
	var lastErr error
	for _, ip := range ips {
		if ctx.Err() != nil {
			return account{}, ctx.Err()
		}
		client := relayIPClient(u, ip, true)
		a, err := mintAccount(ctx, client, existing)
		if err == nil {
			return a, nil
		}
		lastErr = fmt.Errorf("%s: %w", ip, err)
	}
	return account{}, lastErr
}
