//go:build windows

package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
)

func dnsGuardPath() string {
	home, err := appDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "dns-guard.json")
}

func verifyGuardedDNS(ctx context.Context) error {
	checkCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupHost(checkCtx, "www.baidu.com")
	if err != nil {
		return err
	}
	if len(addrs) == 0 {
		return fmt.Errorf("empty DNS response")
	}
	return nil
}

func guardHostDNS(opts options, logf func(string)) {
	if !opts.tunMode || !dnsProtected(opts) || len(confDNSList(opts)) == 0 {
		return
	}
	path := dnsGuardPath()
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err == nil {
		restoreHostDNS()
	}
	snap, err := core.GuardSystemDNS(path, opts.ipFamily() != famV4)
	if err != nil {
		if logf != nil {
			logf("主机 DNS 防泄漏加固未生效: " + err.Error())
		}
		return
	}
	if logf != nil {
		logf(dnsGuardSummary(snap))
	}
	if verr := verifyGuardedDNS(context.Background()); verr != nil {
		restoreHostDNS()
		if logf != nil {
			logf(fmt.Sprintf("主机 DNS 接管自检失败（%v），已自动还原原 DNS 设置", verr))
		}
		return
	}
	if leaky := core.LeakyIPv6Resolvers(); len(leaky) > 0 && logf != nil {
		logf("提示：检测到物理网卡仍存在非接管 IPv6 DNS: " + strings.Join(leaky, ", "))
	}
}

func restoreHostDNS() {
	path := dnsGuardPath()
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	if err := core.RestoreSystemDNS(path); err != nil {
		if proxyHelperAllowed() {
			if herr := core.RestoreSystemDNSElevated(path); herr == nil {
				return
			}
		}
		log.Printf("restore host DNS: %v", err)
	}
}

func dnsGuardSummary(snap *core.DNSGuardSnapshot) string {
	if snap == nil || len(snap.Adapters) == 0 {
		return "主机 DNS 防泄漏：未发现需要接管的物理网卡"
	}
	names := make([]string, 0, len(snap.Adapters))
	v6Count := 0
	for _, a := range snap.Adapters {
		names = append(names, a.Alias)
		if a.V6Guarded {
			v6Count++
		}
	}
	return fmt.Sprintf("主机 DNS 防泄漏：已将 %d 个物理网卡指向 TUN（%s，v6=%d）",
		len(names), strings.Join(names, "、"), v6Count)
}
