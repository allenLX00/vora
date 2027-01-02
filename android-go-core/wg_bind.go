package voracore

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"

	"golang.zx2c4.com/wireguard/conn"
)

// warpProtectedBind is a minimal, zero-loop WireGuard conn.Bind for Android
// that protects its UDP socket via VpnService.protect(fd) and stamps Cloudflare
// WARP's 3-byte reserved client_id into outgoing WireGuard packet headers.
type warpProtectedBind struct {
	protector SocketProtector
	reserved  [3]byte

	mu     sync.Mutex
	socket *net.UDPConn
}

type warpEndpoint struct {
	addr netip.AddrPort
}

func (e warpEndpoint) ClearSrc()           {}
func (e warpEndpoint) SrcToString() string { return "" }
func (e warpEndpoint) DstToString() string { return e.addr.String() }
func (e warpEndpoint) DstToBytes() []byte {
	b, _ := e.addr.MarshalBinary()
	return b
}
func (e warpEndpoint) DstIP() netip.Addr { return e.addr.Addr() }
func (e warpEndpoint) SrcIP() netip.Addr { return netip.Addr{} }

func newWarpProtectedBind(protector SocketProtector, reserved [3]byte) *warpProtectedBind {
	return &warpProtectedBind{
		protector: protector,
		reserved:  reserved,
	}
}

func (b *warpProtectedBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.socket != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	lc := protectedListenConfig(b.protector)
	pc, err := lc.ListenPacket(context.Background(), "udp4", ":0")
	if err != nil {
		return nil, 0, err
	}
	uconn, ok := pc.(*net.UDPConn)
	if !ok {
		_ = pc.Close()
		return nil, 0, errors.New("not a UDPConn")
	}
	_ = uconn.SetReadBuffer(4 * 1024 * 1024)
	_ = uconn.SetWriteBuffer(4 * 1024 * 1024)
	b.socket = uconn

	localPort := uint16(uconn.LocalAddr().(*net.UDPAddr).Port)
	recvFn := func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		n, addr, err := uconn.ReadFromUDPAddrPort(packets[0])
		if err != nil {
			return 0, err
		}
		// Zero reserved bytes on incoming WARP packets so wireguard-go validates header cleanly.
		if n >= 4 && (packets[0][0] >= 1 && packets[0][0] <= 4) {
			packets[0][1] = 0
			packets[0][2] = 0
			packets[0][3] = 0
		}
		sizes[0] = n
		eps[0] = warpEndpoint{addr: addr}
		return 1, nil
	}
	return []conn.ReceiveFunc{recvFn}, localPort, nil
}

func (b *warpProtectedBind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.socket != nil {
		err := b.socket.Close()
		b.socket = nil
		return err
	}
	return nil
}

func (b *warpProtectedBind) SetMark(mark uint32) error { return nil }

// Reprotect calls VpnService.protect(fd) on the live WireGuard UDP socket.
// Needed when the WARP underlay started before Builder.establish() (e.g. for
// Psiphon) so the socket stays protected once tun0 becomes the default route.
func (b *warpProtectedBind) Reprotect() {
	b.mu.Lock()
	sock := b.socket
	prot := b.protector
	b.mu.Unlock()
	if sock == nil || prot == nil {
		return
	}
	if rc, err := sock.SyscallConn(); err == nil {
		_ = rc.Control(func(fd uintptr) {
			_ = prot.Protect(int(fd))
		})
	}
}

func (b *warpProtectedBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	b.mu.Lock()
	sock := b.socket
	b.mu.Unlock()
	if sock == nil {
		return net.ErrClosed
	}
	wep, ok := ep.(warpEndpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	for _, buf := range bufs {
		stamped := len(buf) >= 4 && (buf[0] >= 1 && buf[0] <= 4)
		if stamped {
			buf[1] = b.reserved[0]
			buf[2] = b.reserved[1]
			buf[3] = b.reserved[2]
		}
		_, err := sock.WriteToUDPAddrPort(buf, wep.addr)
		if stamped {
			buf[1] = 0
			buf[2] = 0
			buf[3] = 0
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *warpProtectedBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return nil, err
	}
	return warpEndpoint{addr: ap}, nil
}

func (b *warpProtectedBind) BatchSize() int { return 1 }
