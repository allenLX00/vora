package voracore

import (
	"fmt"

	"github.com/xjasonlyu/tun2socks/v2/engine"
)

// attachTunFd binds Android's VpnService ParcelFileDescriptor (tunFd) to our
// local Go WARP WireGuard SOCKS5 listener via tun2socks (gVisor netstack),
// enabling full-device Android VPN routing with MTU 1400.
func attachTunFd(tunFd int, mtu int, socksPort int) {
	if tunFd < 0 {
		return
	}
	if mtu <= 0 {
		mtu = 1400
	}
	if socksPort <= 0 {
		socksPort = 1080
	}
	engine.Insert(&engine.Key{
		Device:   fmt.Sprintf("fd://%d", tunFd),
		Proxy:    fmt.Sprintf("socks5://127.0.0.1:%d", socksPort),
		MTU:      mtu,
		LogLevel: "silent",
	})
	engine.Start()
}

func detachTunFd() {
	engine.Stop()
}
