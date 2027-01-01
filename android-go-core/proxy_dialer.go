package voracore

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
)

// ChainExitConfig describes an optional HTTP or SOCKS5 final exit dialled through WARP WireGuard.
type ChainExitConfig struct {
	Protocol string `json:"protocol"` // "http" or "socks5" or ""
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (c ChainExitConfig) enabled() bool {
	return (c.Protocol == "http" || c.Protocol == "socks5") && c.Host != "" && c.Port > 0
}

func (c ChainExitConfig) address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// dialThroughChainExit dials target (host:port) through either HTTP CONNECT or SOCKS5
// using baseDial (which dials inside the WARP WireGuard netstack).
func dialThroughChainExit(
	ctx context.Context,
	baseDial func(ctx context.Context, network, addr string) (net.Conn, error),
	exit ChainExitConfig,
	targetHost string,
	targetPort int,
) (net.Conn, error) {
	conn, err := baseDial(ctx, "tcp4", exit.address())
	if err != nil {
		return nil, fmt.Errorf("chain dial %s: %w", exit.address(), err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
		defer func() {
			if conn != nil {
				_ = conn.SetDeadline(zeroTime)
			}
		}()
	}

	switch strings.ToLower(exit.Protocol) {
	case "http":
		if err := handshakeHTTPConnect(conn, exit, targetHost, targetPort); err != nil {
			_ = conn.Close()
			conn = nil
			return nil, err
		}
	case "socks5":
		if err := handshakeSOCKS5(conn, exit, targetHost, targetPort); err != nil {
			_ = conn.Close()
			conn = nil
			return nil, err
		}
	default:
		_ = conn.Close()
		conn = nil
		return nil, fmt.Errorf("unsupported chain protocol: %s", exit.Protocol)
	}
	return conn, nil
}

// handshakeHTTPConnect uses Go's battle-tested net/http.ReadResponse (identical
// tolerance to Windows mihomo) with Proxy-Connection: Keep-Alive & Basic Auth.
func handshakeHTTPConnect(conn net.Conn, exit ChainExitConfig, host string, port int) error {
	authority := net.JoinHostPort(host, strconv.Itoa(port))
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: Keep-Alive\r\nUser-Agent: VORA/4.6.19\r\n", authority, authority)
	if exit.Username != "" || exit.Password != "" {
		token := base64.StdEncoding.EncodeToString([]byte(exit.Username + ":" + exit.Password))
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", token)
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(conn, b.String()); err != nil {
		return fmt.Errorf("http connect write: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return fmt.Errorf("http connect response: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("http connect rejected: %s", resp.Status)
	}
	return nil
}

// handshakeSOCKS5 performs RFC1928 auth + CONNECT over the WireGuard stream.
func handshakeSOCKS5(conn net.Conn, exit ChainExitConfig, host string, port int) error {
	needAuth := exit.Username != "" || exit.Password != ""
	if needAuth {
		if _, err := conn.Write([]byte{5, 2, 0, 2}); err != nil {
			return err
		}
	} else {
		if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
			return err
		}
	}
	var methodResp [2]byte
	if _, err := io.ReadFull(conn, methodResp[:]); err != nil {
		return fmt.Errorf("socks5 greeting: %w", err)
	}
	if methodResp[0] != 5 {
		return fmt.Errorf("socks5 invalid version %d", methodResp[0])
	}
	if methodResp[1] == 2 {
		if !needAuth {
			return fmt.Errorf("socks5 requires credentials")
		}
		u := []byte(exit.Username)
		p := []byte(exit.Password)
		req := make([]byte, 0, 3+len(u)+len(p))
		req = append(req, 1, byte(len(u)))
		req = append(req, u...)
		req = append(req, byte(len(p)))
		req = append(req, p...)
		if _, err := conn.Write(req); err != nil {
			return err
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			return fmt.Errorf("socks5 auth read: %w", err)
		}
		if authResp[1] != 0 {
			return fmt.Errorf("socks5 auth rejected (%d)", authResp[1])
		}
	} else if methodResp[1] != 0 {
		return fmt.Errorf("socks5 unsupported method %d", methodResp[1])
	}

	req := make([]byte, 0, 7+len(host))
	req = append(req, 5, 1, 0)
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 1)
			req = append(req, ip4...)
		} else {
			req = append(req, 4)
			req = append(req, ip.To16()...)
		}
	} else {
		req = append(req, 3, byte(len(host)))
		req = append(req, host...)
	}
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(port))
	req = append(req, portBuf[:]...)
	if _, err := conn.Write(req); err != nil {
		return err
	}
	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return fmt.Errorf("socks5 connect reply: %w", err)
	}
	if hdr[0] != 5 || hdr[1] != 0 {
		return fmt.Errorf("socks5 connect failed code=%d", hdr[1])
	}
	var skipLen int
	switch hdr[3] {
	case 1:
		skipLen = 4 + 2
	case 4:
		skipLen = 16 + 2
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return err
		}
		skipLen = int(l[0]) + 2
	default:
		return fmt.Errorf("socks5 invalid atyp %d", hdr[3])
	}
	if _, err := io.CopyN(io.Discard, conn, int64(skipLen)); err != nil {
		return err
	}
	return nil
}
