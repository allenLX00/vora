package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

const (
	protonLocalAgentAddr     = "10.2.0.1:65432"
	protonLocalAgentMaxFrame = 32 * 1024
)

// Pinned ProtonVPN Root & Intermediate CA trust anchors matching
// usque-app (crates/usque-transport/src/proton_vpn/vpn_ca.pem).
const protonVPNCAPEM = `-----BEGIN CERTIFICATE-----
MIIFnTCCA4WgAwIBAgIUCI574SM3Lyh47GyNl0WAOYrqb5QwDQYJKoZIhvcNAQEL
BQAwXjELMAkGA1UEBhMCQ0gxHzAdBgNVBAoMFlByb3RvbiBUZWNobm9sb2dpZXMg
QUcxEjAQBgNVBAsMCVByb3RvblZQTjEaMBgGA1UEAwwRUHJvdG9uVlBOIFJvb3Qg
Q0EwHhcNMTkxMDE3MDgwNjQxWhcNMzkxMDEyMDgwNjQxWjBeMQswCQYDVQQGEwJD
SDEfMB0GA1UECgwWUHJvdG9uIFRlY2hub2xvZ2llcyBBRzESMBAGA1UECwwJUHJv
dG9uVlBOMRowGAYDVQQDDBFQcm90b25WUE4gUm9vdCBDQTCCAiIwDQYJKoZIhvcN
AQEBBQADggIPADCCAgoCggIBAMkUT7zMUS5C+NjQ7YoGpVFlfbN9HFgG4JiKfHB8
QxnPPRgyTi0zVOAj1ImsRilauY8Ddm5dQtd8qcApoz6oCx5cFiiSQG2uyhS/59Zl
5wqIkw1o+CgwZgeWkq04lcrxhhfPgJZRFjrYVezy/Z2Ssd18s3/FFNQ+2iV1KC2K
z8eSPr50u+l9vEKsKiNGkJTdlWjoDKZM2C15i/h8Smi+PdJlx7WMTtYoVC1Fzq0r
aCPDQl18kspu11b6d8ECPWghKcDIIKuA0r0nGqF1GvH1AmbC/xUaNrKgz9AfioZL
MP/l22tVG3KKM1ku0eYHX7NzNHgkM2JKnBBannImQQBGTAcvvUlnfF3AHx4vzx7H
ahpBz8ebThx2uv+vzu8lCVEcKjQObGwLbAONJN2enug8hwSSZQv7tz7onDQWlYh0
El5fnkrEQGbukNnSyOqTwfobvBllIPzBqdO38eZFA0YTlH9plYjIjPjGl931lFAA
3G9t0x7nxAauLXN5QVp1yoF1tzXc5kN0SFAasM9VtVEOSMaGHLKhF+IMyVX8h5Iu
IRC8u5O672r7cHS+Dtx87LjxypqNhmbf1TWyLJSoh0qYhMr+BbO7+N6zKRIZPI5b
MXc8Be2pQwbSA4ZrDvSjFC9yDXmSuZTyVo6Bqi/KCUZeaXKof68oNxVYeGowNeQd
g/znAgMBAAGjUzBRMB0GA1UdDgQWBBR44WtTuEKCaPPUltYEHZoyhJo+4TAfBgNV
HSMEGDAWgBR44WtTuEKCaPPUltYEHZoyhJo+4TAPBgNVHRMBAf8EBTADAQH/MA0G
CSqGSIb3DQEBCwUAA4ICAQBBmzCQlHxOJ6izys3TVpaze+rUkA9GejgsB2DZXIcm
4Lj/SNzQsPlZRu4S0IZV253dbE1DoWlHanw5lnXwx8iU82X7jdm/5uZOwj2NqSqT
bTn0WLAC6khEKKe5bPTf18UOcwN82Le3AnkwcNAaBO5/TzFQVgnVedXr2g6rmpp9
gdedeEl9acB7xqfYfkrmijqYMm+xeG2rXaanch3HjweMDuZdT/Ub5G6oir0Kowft
lA1ytjXRg+X+yWymTpF/zGLYfSodWWjMKhpzZtRJZ+9B0pWXUyY7SuCj5T5SMIAu
x3NQQ46wSbHRolIlwh7zD7kBgkyLe7ByLvGFKa2Vw4PuWjqYwrRbFjb2+EKAwPu6
VTWz/QQTU8oJewGFipw94Bi61zuaPvF1qZCHgYhVojRy6KcqncX2Hx9hjfVxspBZ
DrVH6uofCmd99GmVu+qizybWQTrPaubfc/a2jJIbXc2bRQjYj/qmjE3hTlmO3k7V
EP6i8CLhEl+dX75aZw9StkqjdpIApYwX6XNDqVuGzfeTXXclk4N4aDPwPFM/Yo/e
KnvlNlKbljWdMYkfx8r37aOHpchH34cv0Jb5Im+1H07ywnshXNfUhRazOpubJRHn
bjDuBwWS1/Vwp5AJ+QHsPXhJdl3qHc1szJZVJb3VyAWvG/bWApKfFuZX18tiI4N0
EA==
-----END CERTIFICATE-----
-----BEGIN CERTIFICATE-----
MIIFjDCCA3SgAwIBAgIBBDANBgkqhkiG9w0BAQsFADBeMQswCQYDVQQGEwJDSDEf
MB0GA1UECgwWUHJvdG9uIFRlY2hub2xvZ2llcyBBRzESMBAGA1UECwwJUHJvdG9u
VlBOMRowGAYDVQQDDBFQcm90b25WUE4gUm9vdCBDQTAeFw0yMjAxMTQxNjQ4MTBa
Fw0zMjAxMTIxNjQ4NDBaMEoxCzAJBgNVBAYTAkNIMRUwEwYDVQQKEwxQcm90b25W
UE4gQUcxJDAiBgNVBAMTG1Byb3RvblZQTiBJbnRlcm1lZGlhdGUgQ0EgMTCCAiIw
DQYJKoZIhvcNAQEBBQADggIPADCCAgoCggIBANv3uwQMFjYOx74taxadhczLbjCT
uT73jMz09EqFNv7O7UesXfYJ6kQgYV9YyE86znP4xbsswNUZYh+XdZUpOoP6Zu3t
R/iiYiuzi6jVYrJ66G89nPqS2mm5dn8Fbb8CRWkJygm8AdlYkDwYNldhDUrERlQd
CRDGsYYg/98dded+5pXnSG8Y/+iuLM6/YYhkUVQeCfq1L6XguSwu8CuvJjIjjE1P
ptUHa3Hc3tGziVydltKynxWlqb1dJqinGKiBZvYnoiV4motpFYwhc3Wd09JLPzeo
bhD2IAZ2evSatikMWDingEv1EJXpI+V/E2AK3xHKSkhw+YZx99tNxCiOu3U5BFAr
eZR3j2YnZzX1nEv9p02IGaWzzYJPNED0zSO2w07uthSmKcxA39VTvs91lptbcV7V
TxoJY0SErHIeVS3Scrnr7WvoOTuu3M3SCRqe6oI9oJZMOdfNsceBdvG+qlpOFICo
BjO53W4BK8KahzTd/PWlBRiVJ3UVv8xXwUDA+o9834DXVAobaAHXQtM9jNobqT98
FXhZktjOQEA2UORL581ZPxfKeHLRcgWJ5dmPsDBGy/L6/qW/yrm6DUDAdN5+q41+
gSNEjNBjLBJQFUmDk3l6Qxiu0uEDQ98oFvGHk5US2Kbj0OAq1RpiDjHci/536yua
9rTC+cxekTM2asdXAgMBAAGjaTBnMA4GA1UdDwEB/wQEAwIBBjASBgNVHRMBAf8E
CDAGAQH/AgEAMB8GA1UdIwQYMBaAFHjha1O4QoJo89SW1gQdmjKEmj7hMCAGA1Ud
JQEB/wQWMBQGCCsGAQUFBwMCBggrBgEFBQcDATANBgkqhkiG9w0BAQsFAAOCAgEA
fFMtLGksBmCWBbLu5SJW+6/8EtOoGD+QbCRc7kCpsKZOqgwKuVeEQHsTCJgeSyWM
XXnD5mqtEKcgaJ8bjgE2YkPPajiqnqAYPxJ4xCUXELY+Tm6LMifAuxtGIC9M04Cy
IIe44OtblEQDP+JB++TLKbwnj/+TAC7537eGxZa3Jesc4YUD2qUTp2Zqqo2Tzqib
iyuGCeVfc+OiG0xcZls9lvYOIAcEIqxvWEwgSCJUul1567b3/mKe5S2SkpY6du29
I3k3qhvSvrA1WtBlqAAeggLiQ5DE47LIMdJU+roYmk4TAJmibI2nKoonf1+OBF/S
Zg04xEd18dtAoX1CjgTHlIeNQzeGV6O0/jhn3BfNWB2a2A8u5mVxDyOG3ZJEjdKC
eiv6r/iEGI7BwOe3WSdvcmNpsa+UehbupN9azRyhEykXmG+LGF5DEylLxK128tdD
0rl3p1qEWcRYIdzE8iS7rp0y0wD0pz0ye80OyGXJYc3Y8WSxPVQL/t35x7gaKnIW
8S0Goqe7Or/F3bxYXh+kk1ARZyF0bmH/yOlkstV7ETsL7OB8aDEvlc/BG80bU68m
cQDquPP1RszuksYu6pGZPtwra23Wuo8alsxVg4aJhhIKP/iocJdWKnodMMAIF23N
+WPATcqIu3YrtUFWnNHGAa/z3xBx3VwPMGIOcmfVl4E=
-----END CERTIFICATE-----`

var (
	activeProtonAgentMu sync.Mutex
	activeProtonAgent   *protonLocalAgent
)

func setActiveProtonAgent(a *protonLocalAgent) {
	activeProtonAgentMu.Lock()
	old := activeProtonAgent
	activeProtonAgent = a
	activeProtonAgentMu.Unlock()
	if old != nil && old != a {
		old.Stop()
	}
}

func stopActiveProtonAgent() {
	setActiveProtonAgent(nil)
}

type protonLocalAgent struct {
	mu     sync.Mutex
	conn   net.Conn
	cancel context.CancelFunc
	closed bool
}

func protonRootCAPool() (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(protonVPNCAPEM)) {
		return nil, errors.New("proton: 无法加载内置 ProtonVPN CA 证书")
	}
	return pool, nil
}

func protonClientTLSCert(certPEM string, priv ed25519.PrivateKey) (tls.Certificate, error) {
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return tls.X509KeyPair([]byte(certPEM), keyPEM)
}

func writeProtonAgentFrame(w io.Writer, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(raw) == 0 || len(raw) > protonLocalAgentMaxFrame {
		return fmt.Errorf("proton agent: invalid frame length %d", len(raw))
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

func readProtonAgentFrame(r io.Reader) (map[string]any, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > protonLocalAgentMaxFrame {
		return nil, fmt.Errorf("proton agent: invalid frame size %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	var obj map[string]any
	if err := json.Unmarshal(buf, &obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func parseProtonAgentStatus(frame map[string]any) (connected bool, err error) {
	if errObj, ok := frame["error"].(map[string]any); ok && errObj != nil {
		code := intFromAny(errObj["code"])
		desc, _ := errObj["description"].(string)
		return false, fmt.Errorf("Proton local-agent 错误 (%d): %s", code, desc)
	}
	stObj, ok := frame["status"].(map[string]any)
	if !ok || stObj == nil {
		return false, nil
	}
	if reason, ok := stObj["reason"].(map[string]any); ok && reason != nil {
		code := intFromAny(reason["code"])
		desc, _ := reason["description"].(string)
		if code != 0 || desc != "" {
			return false, fmt.Errorf("Proton 节点拒绝授权 (%d): %s", code, desc)
		}
	}
	state, _ := stObj["state"].(string)
	if state == "connected" {
		return true, nil
	}
	return false, nil
}

func intFromAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	default:
		return 0
	}
}

// startProtonLocalAgent connects through mihomo's local SOCKS5 proxy to
// 10.2.0.1:65432 inside the Proton WireGuard tunnel, authenticates with the
// Proton client certificate, waits for state=="connected", and keeps the
// control channel alive in the background.
func startProtonLocalAgent(ctx context.Context, socksAddr, serverDomain, certPEM string, priv ed25519.PrivateKey) (*protonLocalAgent, error) {
	roots, err := protonRootCAPool()
	if err != nil {
		return nil, err
	}
	clientCert, err := protonClientTLSCert(certPEM, priv)
	if err != nil {
		return nil, fmt.Errorf("proton: 客户端证书加载失败: %w", err)
	}

	dialer, err := proxy.SOCKS5("tcp", socksAddr, nil, &net.Dialer{Timeout: 12 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("proton: 创建 SOCKS5 拨号器失败: %w", err)
	}

	var rawConn net.Conn
	dialDeadline := time.Now().Add(18 * time.Second)
	var lastErr error
	for time.Now().Before(dialDeadline) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c, derr := dialer.Dial("tcp", protonLocalAgentAddr)
		if derr == nil {
			rawConn = c
			break
		}
		lastErr = derr
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(600 * time.Millisecond):
		}
	}
	if rawConn == nil {
		return nil, fmt.Errorf("proton: 无法连接隧道内 local-agent (%s): %w", protonLocalAgentAddr, lastErr)
	}

	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{clientCert},
		RootCAs:      roots,
		ServerName:   serverDomain,
		MinVersion:   tls.VersionTLS13,
	}
	tlsConn := tls.Client(rawConn, tlsCfg)
	_ = tlsConn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = tlsConn.Close()
		return nil, fmt.Errorf("proton: local-agent TLS 握手失败: %w", err)
	}

	if err := writeProtonAgentFrame(tlsConn, map[string]any{
		"status-get": map[string]any{"features-statistics": false},
	}); err != nil {
		_ = tlsConn.Close()
		return nil, fmt.Errorf("proton: 发送授权请求失败: %w", err)
	}

	authDeadline := time.Now().Add(18 * time.Second)
	authorized := false
	for time.Now().Before(authDeadline) {
		_ = tlsConn.SetReadDeadline(authDeadline)
		frame, rerr := readProtonAgentFrame(tlsConn)
		if rerr != nil {
			_ = tlsConn.Close()
			return nil, fmt.Errorf("proton: 读取 local-agent 状态失败: %w", rerr)
		}
		ok, perr := parseProtonAgentStatus(frame)
		if perr != nil {
			_ = tlsConn.Close()
			return nil, perr
		}
		if ok {
			authorized = true
			break
		}
	}
	if !authorized {
		_ = tlsConn.Close()
		return nil, errors.New("proton: local-agent 授权超时")
	}

	// Clear handshake deadline and start background keepalive loop
	_ = tlsConn.SetDeadline(time.Time{})
	bgCtx, cancel := context.WithCancel(context.Background())
	agent := &protonLocalAgent{
		conn:   tlsConn,
		cancel: cancel,
	}
	go agent.keepaliveLoop(bgCtx)
	return agent, nil
}

func (a *protonLocalAgent) keepaliveLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	defer a.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.mu.Lock()
			conn := a.conn
			closed := a.closed
			a.mu.Unlock()
			if closed || conn == nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			if err := writeProtonAgentFrame(conn, map[string]any{
				"status-get": map[string]any{"features-statistics": false},
			}); err != nil {
				return
			}
			if _, err := readProtonAgentFrame(conn); err != nil {
				return
			}
			_ = conn.SetDeadline(time.Time{})
		}
	}
}

func (a *protonLocalAgent) Stop() {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	cancel := a.cancel
	conn := a.conn
	a.conn = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
}
