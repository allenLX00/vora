package voracore

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/xjasonlyu/tun2socks/v2/core/option"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

var zeroTime time.Time

// TunnelConfig is passed as JSON from Kotlin UsqueVpnService to StartTunnel.
type TunnelConfig struct {
	Endpoint    string          `json:"endpoint"` // optional explicit IP:Port; empty = auto-scan & speed-rank
	MTU         int             `json:"mtu"`
	ChainExit   ChainExitConfig `json:"chain_exit"`
	HTTPPort    int             `json:"http_port"`  // local HTTP proxy port (default 8080)
	SOCKS5Port  int             `json:"socks_port"` // local SOCKS5 proxy port (default 1080)
	SpeedProbe  bool            `json:"speed_probe"`
}

// TunnelStatus is returned as JSON by GetStatusJSON() for 1Hz Flutter UI polling.
type TunnelStatus struct {
	State           string `json:"state"` // "disconnected", "connecting", "connected", "error"
	Protocol        string `json:"protocol"`
	ActiveEndpoint  string `json:"active_endpoint"`
	ExitIP          string `json:"exit_ip"`
	ExitCountry     string `json:"exit_country,omitempty"`
	ExitCountryCode string `json:"exit_country_code,omitempty"`
	ExitCity        string `json:"exit_city,omitempty"`
	RTTMs           int64  `json:"rtt_ms"`
	SpeedBps        int64  `json:"speed_bps"`
	RxBytes         int64  `json:"rx_bytes"`
	TxBytes         int64  `json:"tx_bytes"`
	RxBps           int64  `json:"rx_bps"`
	TxBps           int64  `json:"tx_bps"`
	Error           string `json:"error,omitempty"`
}

type activeTunnel struct {
	ctx             context.Context
	cancel          context.CancelFunc
	dev             *device.Device
	tnet            *netstack.Net
	bind            *warpProtectedBind
	tunFile         *os.File
	httpLn          net.Listener
	socksLn         net.Listener
	domains         *domainCache
	cfg             TunnelConfig
	endpoint        string
	rttMs           int64
	speedBps        int64
	exitIP          atomic.Value // string
	exitCountry     atomic.Value // string
	exitCountryCode atomic.Value // string
	exitCity        atomic.Value // string
	state           atomic.Value // string
	lastErr         atomic.Value // string
	rxBytes         atomic.Int64
	txBytes         atomic.Int64
	rxBps           atomic.Int64
	txBps           atomic.Int64
	psiphonPort     atomic.Int32
}

func (t *activeTunnel) fetchExitGeoIP() {
	gCtx, cancel := context.WithTimeout(t.ctx, 8*time.Second)
	defer cancel()
	client := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			DialContext: func(c context.Context, network, addr string) (net.Conn, error) {
				h, pStr, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				p, _ := strconv.Atoi(pStr)
				return t.dialTarget(c, h, p)
			},
			DisableKeepAlives: true,
		},
	}
	if req, err := http.NewRequestWithContext(gCtx, http.MethodGet, "https://api.ip.sb/geoip", nil); err == nil {
		req.Header.Set("User-Agent", "curl/8.0")
		if resp, err := client.Do(req); err == nil {
			defer resp.Body.Close()
			if body, err := io.ReadAll(io.LimitReader(resp.Body, 4096)); err == nil {
				var g struct {
					IP          string `json:"ip"`
					Country     string `json:"country"`
					CountryCode string `json:"country_code"`
					City        string `json:"city"`
				}
				if json.Unmarshal(body, &g) == nil && g.CountryCode != "" {
					if g.IP != "" {
						t.exitIP.Store(g.IP)
					}
					t.exitCountry.Store(g.Country)
					t.exitCountryCode.Store(strings.ToUpper(g.CountryCode))
					t.exitCity.Store(g.City)
					return
				}
			}
		}
	}
	if req, err := http.NewRequestWithContext(gCtx, http.MethodGet, "http://ip-api.com/json/?fields=status,country,countryCode,city,query", nil); err == nil {
		req.Header.Set("User-Agent", "curl/8.0")
		if resp, err := client.Do(req); err == nil {
			defer resp.Body.Close()
			if body, err := io.ReadAll(io.LimitReader(resp.Body, 4096)); err == nil {
				var g struct {
					Status      string `json:"status"`
					Country     string `json:"country"`
					CountryCode string `json:"countryCode"`
					City        string `json:"city"`
					Query       string `json:"query"`
				}
				if json.Unmarshal(body, &g) == nil && g.CountryCode != "" {
					if g.Query != "" {
						t.exitIP.Store(g.Query)
					}
					t.exitCountry.Store(g.Country)
					t.exitCountryCode.Store(strings.ToUpper(g.CountryCode))
					t.exitCity.Store(g.City)
				}
			}
		}
	}
}

func (t *activeTunnel) dialTarget(ctx context.Context, host string, port int) (net.Conn, error) {
	if pp := int(t.psiphonPort.Load()); pp > 0 {
		// Route app traffic through local Psiphon SOCKS5 (whose own upstream dials
		// out through our 127.0.0.1:8080 Go WARP WireGuard underlay!).
		localDial := (&net.Dialer{Timeout: 8 * time.Second}).DialContext
		return dialThroughChainExit(ctx, localDial, ChainExitConfig{
			Protocol: "socks5",
			Host:     "127.0.0.1",
			Port:     pp,
		}, host, port)
	}
	if t.cfg.ChainExit.enabled() {
		return dialThroughChainExit(ctx, t.tnet.DialContext, t.cfg.ChainExit, host, port)
	}
	return t.tnet.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
}

func (t *activeTunnel) dialUnderlayOrTarget(ctx context.Context, host string, port int) (net.Conn, error) {
	// When Psiphon uses 127.0.0.1:8080 as its WARP underlay, 8080 MUST dial
	// directly over WARP WireGuard (never back into Psiphon) to avoid looping.
	if t.psiphonPort.Load() > 0 {
		return t.tnet.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	}
	return t.dialTarget(ctx, host, port)
}

func (t *activeTunnel) measureSustainedSpeed(ctx context.Context) (int64, string) {
	// Fast parallel-safe data-plane probe: give two-hop chained exits enough
	// budget for WG handshake + proxy CONNECT + TLS (~6s), while keeping direct WARP snappy (~3.5s).
	ipBudget := 3500 * time.Millisecond
	totalBudget := 5500 * time.Millisecond
	if t.cfg.ChainExit.enabled() {
		ipBudget = 6500 * time.Millisecond
		totalBudget = 8500 * time.Millisecond
	}
	pCtx, cancel := context.WithTimeout(ctx, totalBudget)
	defer cancel()

	client := &http.Client{
		Timeout: totalBudget,
		Transport: &http.Transport{
			DialContext: func(c context.Context, network, addr string) (net.Conn, error) {
				h, pStr, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				p, _ := strconv.Atoi(pStr)
				return t.dialTarget(c, h, p)
			},
			DisableKeepAlives: true,
		},
	}

	// 1. Fetch Exit IP:
	// - Direct WARP: hit https://1.1.1.1/cdn-cgi/trace (zero DNS overhead).
	// - Chained HTTP/SOCKS5 exit: hit https://www.cloudflare.com/cdn-cgi/trace (domain name!
	//   Many residential HTTP proxies reject raw-IP CONNECT 1.1.1.1:443), with api-ipv4.ip.sb fallback.
	exitIP := ""
	probeURL := "https://1.1.1.1/cdn-cgi/trace"
	if t.cfg.ChainExit.enabled() {
		probeURL = "https://www.cloudflare.com/cdn-cgi/trace"
	}
	ipCtx, ipCancel := context.WithTimeout(pCtx, ipBudget)
	if req, err := http.NewRequestWithContext(ipCtx, http.MethodGet, probeURL, nil); err == nil {
		req.Header.Set("User-Agent", "curl/8.0")
		if resp, err := client.Do(req); err == nil {
			if body, err := io.ReadAll(io.LimitReader(resp.Body, 4096)); err == nil {
				for _, line := range strings.Split(string(body), "\n") {
					if strings.HasPrefix(line, "ip=") {
						exitIP = strings.TrimSpace(strings.TrimPrefix(line, "ip="))
						break
					}
				}
			}
			_ = resp.Body.Close()
		}
	}
	if exitIP == "" && t.cfg.ChainExit.enabled() {
		if req, err := http.NewRequestWithContext(ipCtx, http.MethodGet, "https://api-ipv4.ip.sb/ip", nil); err == nil {
			req.Header.Set("User-Agent", "curl/8.0")
			if resp, err := client.Do(req); err == nil {
				if body, err := io.ReadAll(io.LimitReader(resp.Body, 128)); err == nil {
					exitIP = strings.TrimSpace(string(body))
				}
				_ = resp.Body.Close()
			}
		}
	}
	ipCancel()
	if exitIP == "" {
		return 0, ""
	}

	// 2. Sustained 512 KiB throughput burst (opens TCP congestion window past
	// slow-start so speed ranking matches real steady-state download throughput).
	if !t.cfg.SpeedProbe {
		return 512 * 1024, exitIP
	}
	var bps int64
	spCtx, spCancel := context.WithTimeout(pCtx, 4000*time.Millisecond)
	if req, err := http.NewRequestWithContext(spCtx, http.MethodGet, "https://speed.cloudflare.com/__down?bytes=524288", nil); err == nil {
		t0 := time.Now()
		if resp, err := client.Do(req); err == nil {
			n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 524288))
			_ = resp.Body.Close()
			dt := time.Since(t0).Seconds()
			if n > 0 && dt > 0 {
				bps = int64(float64(n) / dt)
			}
		}
	}
	spCancel()
	return bps, exitIP
}

// tuneNetstackTCP upgrades wireguard-go's embedded gVisor TCP stack from its
// tiny-buffer Reno defaults to high-BDP settings (CUBIC congestion control,
// RACK loss recovery, Nagle disabled, 1MB default / 4MB max send & receive
// buffers with receive-buffer auto-tuning).
func tuneNetstackTCP(tnet *netstack.Net) bool {
	if tnet == nil {
		return false
	}
	v := reflect.ValueOf(tnet).Elem()
	f := v.FieldByName("stack")
	if !f.IsValid() || f.IsNil() || !f.CanAddr() {
		return false
	}
	s, ok := reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Interface().(*stack.Stack)
	if !ok || s == nil {
		return false
	}
	_ = option.WithTCPSendBufferSizeRange(4<<10, 1<<20, 4<<20)(s)
	_ = option.WithTCPReceiveBufferSizeRange(4<<10, 1<<20, 4<<20)(s)
	_ = option.WithTCPModerateReceiveBuffer(true)(s)
	_ = option.WithTCPCongestionControl("cubic")(s)
	_ = option.WithTCPDelay(false)(s)
	_ = option.WithTCPRecovery(tcpip.TCPRACKLossDetection)(s)
	return true
}

func startWireGuardNetstack(
	acc *WarpAccount,
	endpoint string,
	mtu int,
	protector SocketProtector,
) (*device.Device, *netstack.Net, *warpProtectedBind, error) {
	if mtu <= 0 {
		mtu = 1280
	}
	v4Addr, err := netip.ParseAddr(strings.Split(acc.V4, "/")[0])
	if err != nil {
		return nil, nil, nil, fmt.Errorf("parse warp v4 %q: %w", acc.V4, err)
	}
	localAddrs := []netip.Addr{v4Addr}
	if acc.V6 != "" {
		if v6Addr, err := netip.ParseAddr(strings.Split(acc.V6, "/")[0]); err == nil {
			localAddrs = append(localAddrs, v6Addr)
		}
	}
	dnsAddrs := []netip.Addr{netip.MustParseAddr("1.1.1.1")}
	wgTun, tnet, err := netstack.CreateNetTUN(localAddrs, dnsAddrs, mtu)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create netstack tun: %w", err)
	}
	tuneNetstackTCP(tnet)

	privRaw, err := base64.StdEncoding.DecodeString(acc.PrivateKey)
	if err != nil {
		return nil, nil, nil, err
	}
	pubRaw, err := base64.StdEncoding.DecodeString(acc.PeerPubKey)
	if err != nil {
		return nil, nil, nil, err
	}

	bind := newWarpProtectedBind(protector, acc.Reserved)
	dev := device.NewDevice(wgTun, bind, device.NewLogger(device.LogLevelSilent, ""))
	uapi := fmt.Sprintf(
		"private_key=%s\npublic_key=%s\nendpoint=%s\nallowed_ip=0.0.0.0/0\nallowed_ip=::/0\npersistent_keepalive_interval=25\n",
		hex.EncodeToString(privRaw),
		hex.EncodeToString(pubRaw),
		endpoint,
	)
	if err := dev.IpcSet(uapi); err != nil {
		dev.Close()
		return nil, nil, nil, fmt.Errorf("wg ipc set: %w", err)
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return nil, nil, nil, fmt.Errorf("wg device up: %w", err)
	}
	return dev, tnet, bind, nil
}

func (t *activeTunnel) startLocalProxies() error {
	httpPort := t.cfg.HTTPPort
	if httpPort <= 0 {
		httpPort = 8080
	}
	socksPort := t.cfg.SOCKS5Port
	if socksPort <= 0 {
		socksPort = 1080
	}

	if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", httpPort)); err == nil {
		t.httpLn = ln
		go t.serveHTTPProxy(ln)
	}
	if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", socksPort)); err == nil {
		t.socksLn = ln
		go t.serveSOCKS5Proxy(ln)
	}
	return nil
}

func (t *activeTunnel) serveHTTPProxy(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
		go t.handleHTTPClient(c)
	}
}

func (t *activeTunnel) handleHTTPClient(client net.Conn) {
	defer client.Close()
	br := bufio.NewReader(client)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	host := req.Host
	if !strings.Contains(host, ":") {
		if req.Method == http.MethodConnect {
			host += ":443"
		} else {
			host += ":80"
		}
	}
	h, pStr, err := net.SplitHostPort(host)
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 400 Bad Request\r\n\r\n")
		return
	}
	port, _ := strconv.Atoi(pStr)
	dialCtx, cancel := context.WithTimeout(t.ctx, 15*time.Second)
	upstream, err := t.dialUnderlayOrTarget(dialCtx, h, port)
	cancel()
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 16\r\n\r\n502 Bad Gateway\n")
		return
	}
	defer upstream.Close()

	if req.Method == http.MethodConnect {
		_, _ = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
	} else {
		_ = req.Write(upstream)
	}
	t.relayBidirectional(client, upstream)
}

func (t *activeTunnel) serveSOCKS5Proxy(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
		go t.handleSOCKS5Client(c)
	}
}

func (t *activeTunnel) handleSOCKS5Client(client net.Conn) {
	defer client.Close()
	var hdr [2]byte
	if _, err := io.ReadFull(client, hdr[:]); err != nil || hdr[0] != 5 {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(client, methods); err != nil {
		return
	}
	_, _ = client.Write([]byte{5, 0})

	var req [4]byte
	if _, err := io.ReadFull(client, req[:]); err != nil || req[0] != 5 {
		_, _ = client.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	cmd := req[1]
	if cmd != 1 && cmd != 3 {
		_, _ = client.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	var host string
	switch req[3] {
	case 1:
		var ip [4]byte
		if _, err := io.ReadFull(client, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(client, l[:]); err != nil {
			return
		}
		dom := make([]byte, l[0])
		if _, err := io.ReadFull(client, dom); err != nil {
			return
		}
		host = string(dom)
	case 4:
		var ip [16]byte
		if _, err := io.ReadFull(client, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	default:
		return
	}
	var pbuf [2]byte
	if _, err := io.ReadFull(client, pbuf[:]); err != nil {
		return
	}
	port := int(binary.BigEndian.Uint16(pbuf[:]))
	if cmd == 3 {
		t.handleSOCKS5UDPAssociate(client)
		return
	}

	// Recover domain name for raw-IP TCP connections from Android tun0 so
	// residential HTTP proxies (which reject raw-IP CONNECT) work 100%.
	isRawIP := net.ParseIP(host) != nil
	if isRawIP && t.domains != nil {
		if dom := t.domains.lookup(host); dom != "" {
			host = dom
			isRawIP = false
		}
	}

	// Layer 2 fallback: if still a raw IP under a chained HTTP/SOCKS5 exit,
	// accept SOCKS5 first, peek the client's TLS ClientHello SNI or HTTP Host header,
	// then dial the chained exit with the sniffed domain name!
	if isRawIP && t.cfg.ChainExit.enabled() && (port == 443 || port == 80 || port == 8443 || port == 8080) {
		_, _ = client.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
		peek := make([]byte, 4096)
		n, err := client.Read(peek)
		_ = client.SetReadDeadline(zeroTime)
		if err != nil || n == 0 {
			return
		}
		if sni := sniffTLSSNI(peek[:n]); sni != "" {
			host = sni
		} else if httpHost := sniffHTTPHost(peek[:n]); httpHost != "" {
			host = httpHost
		}
		dialCtx, cancel := context.WithTimeout(t.ctx, 15*time.Second)
		upstream, err := t.dialTarget(dialCtx, host, port)
		cancel()
		if err != nil {
			return
		}
		defer upstream.Close()
		if _, err := upstream.Write(peek[:n]); err != nil {
			return
		}
		t.txBytes.Add(int64(n))
		t.relayBidirectional(client, upstream)
		return
	}

	dialCtx, cancel := context.WithTimeout(t.ctx, 15*time.Second)
	upstream, err := t.dialTarget(dialCtx, host, port)
	cancel()
	if err != nil {
		_, _ = client.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer upstream.Close()
	_, _ = client.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	t.relayBidirectional(client, upstream)
}

func (t *activeTunnel) handleSOCKS5UDPAssociate(tcpClient net.Conn) {
	udpLn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		_, _ = tcpClient.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer udpLn.Close()
	uAddr := udpLn.LocalAddr().(*net.UDPAddr)
	resp := []byte{5, 0, 0, 1, 127, 0, 0, 1, byte(uAddr.Port >> 8), byte(uAddr.Port)}
	if _, err := tcpClient.Write(resp); err != nil {
		return
	}

	// Close UDP relay when the controlling TCP association closes.
	go func() {
		var tmp [16]byte
		for {
			if _, err := tcpClient.Read(tmp[:]); err != nil {
				_ = udpLn.Close()
				return
			}
		}
	}()

	buf := make([]byte, 65535)
	for {
		n, clientAddr, err := udpLn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n < 10 || buf[2] != 0 {
			continue
		}
		atyp := buf[3]
		var dstHost string
		var hdrLen int
		switch atyp {
		case 1:
			if n < 10 {
				continue
			}
			dstHost = net.IP(buf[4:8]).String()
			hdrLen = 10
		case 3:
			dLen := int(buf[4])
			if n < 7+dLen {
				continue
			}
			dstHost = string(buf[5 : 5+dLen])
			hdrLen = 7 + dLen
		case 4:
			if n < 22 {
				continue
			}
			dstHost = net.IP(buf[4:20]).String()
			hdrLen = 22
		default:
			continue
		}
		dstPort := int(binary.BigEndian.Uint16(buf[hdrLen-2 : hdrLen]))
		hdrCopy := make([]byte, hdrLen)
		copy(hdrCopy, buf[:hdrLen])
		payload := make([]byte, n-hdrLen)
		copy(payload, buf[hdrLen:n])

		go t.forwardSOCKS5UDPPacket(udpLn, clientAddr, hdrCopy, dstHost, dstPort, payload)
	}
}

func (t *activeTunnel) forwardSOCKS5UDPPacket(
	udpLn *net.UDPConn,
	clientAddr *net.UDPAddr,
	socksHdr []byte,
	dstHost string,
	dstPort int,
	payload []byte,
) {
	ctx, cancel := context.WithTimeout(t.ctx, 5*time.Second)
	defer cancel()

	// Rewrite Android tun0 fake DNS (198.18.0.1 / fd00::1) or any port 53 DNS to 1.1.1.1:53.
	// Always query 1.1.1.1:53 over WARP WireGuard UDP first (encrypted inside WARP,
	// never blocked by residential HTTP proxies that forbid CONNECT *:53), falling back to TCP.
	if dstPort == 53 {
		dnsResp, err := t.queryUDPThroughWG(ctx, "1.1.1.1", 53, payload)
		if err != nil {
			dnsResp, err = t.queryDNSOverTCP(ctx, "1.1.1.1", 53, payload)
		}
		if err == nil && len(dnsResp) > 0 {
			if t.domains != nil {
				t.domains.recordDNSResponse(dnsResp)
			}
			out := make([]byte, len(socksHdr)+len(dnsResp))
			copy(out, socksHdr)
			copy(out[len(socksHdr):], dnsResp)
			_, _ = udpLn.WriteToUDP(out, clientAddr)
			t.txBytes.Add(int64(len(payload)))
			t.rxBytes.Add(int64(len(dnsResp)))
		}
		return
	}

	// Non-DNS UDP (QUIC/NTP/etc.): forward over WARP WireGuard netstack UDP.
	resp, err := t.queryUDPThroughWG(ctx, dstHost, dstPort, payload)
	if err == nil && len(resp) > 0 {
		out := make([]byte, len(socksHdr)+len(resp))
		copy(out, socksHdr)
		copy(out[len(socksHdr):], resp)
		_, _ = udpLn.WriteToUDP(out, clientAddr)
		t.txBytes.Add(int64(len(payload)))
		t.rxBytes.Add(int64(len(resp)))
	}
}

func (t *activeTunnel) queryUDPThroughWG(ctx context.Context, host string, port int, payload []byte) ([]byte, error) {
	conn, err := t.tnet.DialContext(ctx, "udp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err := conn.Write(payload); err != nil {
		return nil, err
	}
	var resp [4096]byte
	n, err := conn.Read(resp[:])
	if err != nil {
		return nil, err
	}
	return resp[:n], nil
}

func (t *activeTunnel) queryDNSOverTCP(ctx context.Context, host string, port int, payload []byte) ([]byte, error) {
	conn, err := t.dialTarget(ctx, host, port)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	msg := make([]byte, 2+len(payload))
	binary.BigEndian.PutUint16(msg[:2], uint16(len(payload)))
	copy(msg[2:], payload)
	if _, err := conn.Write(msg); err != nil {
		return nil, err
	}
	var lenBuf [2]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return nil, err
	}
	rLen := int(binary.BigEndian.Uint16(lenBuf[:]))
	if rLen <= 0 || rLen > 4096 {
		return nil, fmt.Errorf("invalid dns tcp len %d", rLen)
	}
	out := make([]byte, rLen)
	if _, err := io.ReadFull(conn, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (t *activeTunnel) relayBidirectional(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, 128*1024)
		n, _ := io.CopyBuffer(b, a, buf)
		t.txBytes.Add(n)
		if tc, ok := b.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		buf := make([]byte, 128*1024)
		n, _ := io.CopyBuffer(a, b, buf)
		t.rxBytes.Add(n)
		if tc, ok := a.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
}

func (t *activeTunnel) runRateTicker() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var prevRx, prevTx int64
	for {
		select {
		case <-t.ctx.Done():
			return
		case <-ticker.C:
			rx := t.rxBytes.Load()
			tx := t.txBytes.Load()
			t.rxBps.Store(rx - prevRx)
			t.txBps.Store(tx - prevTx)
			prevRx, prevTx = rx, tx
		}
	}
}

func (t *activeTunnel) close() {
	t.cancel()
	if t.httpLn != nil {
		_ = t.httpLn.Close()
	}
	if t.socksLn != nil {
		_ = t.socksLn.Close()
	}
	if t.dev != nil {
		t.dev.Close()
	}
	if t.tunFile != nil {
		_ = t.tunFile.Close()
	}
}
