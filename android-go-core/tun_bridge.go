package voracore

import (
	"fmt"
	"syscall"

	"github.com/xjasonlyu/tun2socks/v2/engine"
)

// attachTunFd duplicates Android's VpnService ParcelFileDescriptor (tunFd) via
// syscall.Dup so tun2socks owns an unowned FD (preventing Android 11+ fdsan
// SIGABRT when tun2socks closes the FD on disconnect/reconnect), and binds it
// to our local Go WARP WireGuard SOCKS5 listener.
func attachTunFd(tunFd int, mtu int, socksPort int) {
	if tunFd < 0 {
		return
	}
	dupFd, err := syscall.Dup(tunFd)
	if err != nil {
		return
	}
	if mtu <= 0 {
		mtu = 1280
	}
	if socksPort <= 0 {
		socksPort = 1080
	}
	engine.Insert(&engine.Key{
		Device:                   fmt.Sprintf("fd://%d", dupFd),
		Proxy:                    fmt.Sprintf("socks5://127.0.0.1:%d", socksPort),
		MTU:                      mtu,
		LogLevel:                 "silent",
		TCPModerateReceiveBuffer: true,
		TCPSendBufferSize:        "2MB",
		TCPReceiveBufferSize:     "2MB",
	})
	engine.Start()
}

func detachTunFd() {
	engine.Stop()
}
