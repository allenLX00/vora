//go:build windows

package main

import (
	"fmt"
	"log"

	"github.com/xhwarp/warp-client/internal/core"
)

func reapOwnTunAdapters(logf func(string)) {
	if !core.IsElevated() {
		return
	}
	removed, _ := core.CleanStaleWintun(true)
	if len(removed) > 0 && logf != nil {
		logf(fmt.Sprintf("清理了 %d 个残留的 XEHN TUN 虚拟网卡", len(removed)))
	}
}

func reapStaleWintun() {
	reapOwnTunAdapters(func(s string) {
		log.Print(s)
	})
}
