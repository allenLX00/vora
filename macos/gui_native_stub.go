//go:build !windows

package main

import (
	"context"
)

// guiNativeAvailable reports whether this build has a native window front-end.
const guiNativeAvailable = false

// runNativeGUI delegates to the Web GUI front-end on macOS and Unix hosts.
func runNativeGUI(ctx context.Context, opts options) error {
	return runWebGUI(ctx, opts)
}
