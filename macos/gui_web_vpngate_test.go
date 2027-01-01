//go:build !windows

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestWebVPNGateRefreshOwnership(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		c := &webController{ctx: ctx, set: clientSettings{OpenVPN: true, ConnMode: "subscription"}}
		c.vgNodes = []vpnGateNode{directoryFixture(1)}
		c.requestVPNGateRefresh()
		calls := 0
		fetch := func(ctx context.Context, port int) ([]vpnGateNode, []string, error) {
			if port != 7892 {
				t.Errorf("wrong proxy %d", port)
			}
			calls++
			if calls <= 2 {
				return nil, nil, errors.New("offline")
			}
			return []vpnGateNode{directoryFixture(calls)}, []string{"source"}, nil
		}
		c.refreshVPNGateUsing(false, fetch)
		c.connected = true
		c.status = clientState{Connected: true, MixedPort: 7892}
		c.connecting = true
		c.refreshVPNGateUsing(false, fetch)
		c.connecting = false
		synctest.Wait()
		if calls != 0 || !c.vgAuto.urgent {
			t.Fatal("started while busy or lost request")
		}
		for i := 1; i <= 2; i++ {
			c.refreshVPNGateUsing(false, fetch)
			synctest.Wait()
			if calls != i || c.vgAuto.failures != i || len(c.logs) != 1 || c.vgNodes[0].id() != directoryFixture(1).id() {
				t.Fatal("failure lost the directory, failed to back off, or logged twice")
			}
			time.Sleep(2 * time.Minute)
		}
		c.refreshVPNGateUsing(true, fetch)
		synctest.Wait()
		if calls != 3 || c.vgAuto.failures != 0 || c.vgAuto.urgent || c.vgSource != "source" || c.vgBusy {
			t.Fatal("manual refresh did not reset state")
		}
		time.Sleep(10 * time.Minute)
		c.refreshVPNGateUsing(false, func(ctx context.Context, port int) ([]vpnGateNode, []string, error) {
			<-ctx.Done()
			return []vpnGateNode{directoryFixture(99)}, []string{"obsolete"}, nil
		})
		synctest.Wait()
		c.mu.Lock()
		c.interruptVPNGateRefreshLocked()
		c.mu.Unlock()
		synctest.Wait()
		if c.vgSource != "source" || c.vgAuto.failures != 0 {
			t.Fatal("stale callback changed the new selection")
		}
		c.refreshVPNGateUsing(false, fetch)
		synctest.Wait()
		if calls != 4 || len(c.vgNodes) != 2 || !strings.Contains(c.logs[len(c.logs)-1].Text, "后台刷新完成") {
			t.Fatal("background update not published")
		}
	})
}
