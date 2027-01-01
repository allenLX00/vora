//go:build !windows

package main

import "context"

var vpnGateCacheWriter = make(chan struct{}, 1)

func lockVPNGateCache(ctx context.Context, _ string) (func(), error) {
	select {
	case vpnGateCacheWriter <- struct{}{}:
		return func() { <-vpnGateCacheWriter }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
