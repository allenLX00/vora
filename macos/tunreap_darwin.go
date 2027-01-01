//go:build darwin

package main

import (
	"fmt"

	"github.com/xhwarp/warp-client/internal/core"
)

func reapOwnTunAdapters(logf func(string)) {
	if n := core.KillStalePortableCores(); n > 0 && logf != nil {
		logf(fmt.Sprintf("已清理 %d 个残留 XEHN 核心进程", n))
	}
}

func reapStaleWintun() {
	_ = core.KillStalePortableCores()
}
