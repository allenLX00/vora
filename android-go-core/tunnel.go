package voracore

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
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
	State          string `json:"state"` // "disconnected", "connecting", "connected", "error"
	Protocol       string `json:"protocol"`
	ActiveEndpoint string `json:"active_endpoint"`
	ExitIP         string `json:"exit_ip"`
	RTTMs          int64  `json:"rtt_ms"`
	SpeedBps       int64  `json:"speed_bps"`
	RxBytes        int64  `json:"rx_bytes"`
	TxBytes        int64  `json:"tx_bytes"`
	RxBps          int64  `json:"rx_bps"`
	TxBps          int64  `json:"tx_bps"`
	Error          string `json:"error,omitempty"`
}

type activeTunnel struct {
	ctx        context.Context
	cancel     context.CancelFunc
	dev        *device.Device
	tnet       *netstack.Net
	bind       *warpProtectedBind
	tunFile    *os.File
	httpLn     net.Listener
	socksLn    net.Listener
	cfg        TunnelConfig
	endpoint   string
	rttMs      int64
	speedBps   int64
	exitIP     atomic.Value // string
	state      atomic.Value // string
	lastErr    atomic.Value // string
	rxBytes    atomic.Int64
	txBytes    atomic.Int64
	rxBps      atomic.Int64
	txBps      atomic.Int64
}

func (t *activeTunnel) dialTarget(ctx context.Context, host string, port int) (net.Conn, error) {
	if t.cfg.ChainExit.enabled() {
		return dialThroughChainExit(ctx, t.tnet.DialContext, t.cfg.ChainExit, host, port)
	}
	return t.tnet.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
}

func (t *activeTunnel) measureSustainedSpeed(ctx context.Context) (int64, string) {
	// 512 KiB probe matching Windows custom_exit_speed.go (customExitSpeedProbeBytes).
	pCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	client := &http.Client{
		Timeout: 12 * time.Second,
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

	// 1. Fetch Exit IP
	exitIP := ""
	if req, err := http.NewRequestWithContext(pCtx, http.MethodGet, "https://api-ipv4.ip.sb/ip", nil); err == nil {
		if resp, err := client.Do(req); err == nil {
			if body, err := io.ReadAll(io.LimitReader(resp.Body, 128)); err == nil {
				exitIP = strings.TrimSpace(string(body))
			}
			_ = resp.Body.Close()
		}
	}

	// 2. Measure 512 KiB sustained download throughput
	var bps int64
	if req, err := http.NewRequestWithContext(pCtx, http.MethodGet, "https://speed.cloudflare.com/__down?bytes=524288", nil); err == nil {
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
	return bps, exitIP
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
	upstream, err := t.dialTarget(dialCtx, h, port)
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
	if _, err := io.ReadFull(client, req[:]); err != nil || req[0] != 5 || req[1] != 1 {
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

func (t *activeTunnel) relayBidirectional(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		n, _ := io.Copy(b, a)
		t.txBytes.Add(n)
		if tc, ok := b.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		n, _ := io.Copy(a, b)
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
