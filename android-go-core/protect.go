package voracore

import (
	"context"
	"net"
	"syscall"
)

// SocketProtector is implemented by Android's VpnService.protect(fd).
type SocketProtector interface {
	Protect(fd int) bool
}

// protectedDialer returns a net.Dialer whose sockets are protected via
// Android VpnService.protect(fd) so physical traffic never loops into tun0.
func protectedDialer(protector SocketProtector) *net.Dialer {
	return &net.Dialer{
		Control: func(network, address string, c syscall.RawConn) error {
			if protector == nil {
				return nil
			}
			_ = c.Control(func(fd uintptr) {
				// Best-effort VpnService.protect(fd): succeeds once tun0 is active;
				// before Builder.establish() (e.g. WARP underlay for Psiphon), Android
				// may return false even though no VPN loop exists yet — never fail with EPERM.
				_ = protector.Protect(int(fd))
			})
			return nil
		},
	}
}

// protectedListenConfig returns a net.ListenConfig that protects bound UDP
// sockets before any WireGuard packet is transmitted.
func protectedListenConfig(protector SocketProtector) net.ListenConfig {
	return net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			if protector == nil {
				return nil
			}
			_ = c.Control(func(fd uintptr) {
				// Best-effort VpnService.protect(fd): succeeds once tun0 is active;
				// before Builder.establish() (e.g. WARP underlay for Psiphon), Android
				// may return false even though no VPN loop exists yet — never fail with EPERM.
				_ = protector.Protect(int(fd))
			})
			return nil
		},
	}
}

func dialProtectedUDP(ctx context.Context, protector SocketProtector, raddr string) (*net.UDPConn, error) {
	d := protectedDialer(protector)
	conn, err := d.DialContext(ctx, "udp4", raddr)
	if err != nil {
		return nil, err
	}
	uconn, ok := conn.(*net.UDPConn)
	if !ok {
		_ = conn.Close()
		return nil, syscall.EINVAL
	}
	return uconn, nil
}
