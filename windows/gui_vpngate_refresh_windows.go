//go:build windows

package main

import (
	"context"
	"fmt"
	"time"
)

// Accessed only by the GUI thread. The background job receives a snapshot,
// never a pointer to the mutable UI model.
type vpnGateRefreshState struct {
	fetched, attempted, requested time.Time
	cancel                        context.CancelFunc
	generation                    uint64
	loadID                        uint64
	loaded                        bool

	// Consecutive automatic failures. Only the first one is logged.
	failures int
}

func (u *natUI) vpnGateRefreshLoop() {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-u.ctx.Done():
			return
		case <-tick.C:
			u.sync(u.maybeRefreshVPNGate)
		}
	}
}

// A foreground operation owns the display and takes precedence over a
// background fetch. Ignore any already queued callback for the old epoch.
func (u *natUI) interruptVPNGateRefresh() {
	a := &u.vpnAuto
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
		a.generation++
	}
}

func (u *natUI) maybeRefreshVPNGate() {
	m, a := u.m, &u.vpnAuto
	if u.ctx.Err() != nil || !m.openvpn || !u.exitOK() || !u.exitV6OK() {
		u.interruptVPNGateRefresh()
		return
	}
	if !a.loaded || a.cancel != nil || m.vpnPoolBusy || m.vpnProbeBusy || m.working || m.connecting || m.cancelling || m.dropOpen == "vpnregion" {
		return
	}
	u.pruneVPNGateDirectory()
	// A subscription without an active local proxy must never silently
	// become a direct background fetch.
	connected := m.connected
	if !connected && m.set.ConnMode == "subscription" {
		return
	}
	now := time.Now()
	if !vpnGateRefreshDue(now, a.fetched, a.attempted, a.failures, connected, a.requested.After(a.fetched)) {
		return
	}
	a.attempted = now
	a.generation++
	id := a.generation
	ctx, cancel := context.WithTimeout(u.ctx, vpnGateRefreshDeadline)
	a.cancel = cancel
	go func() {
		defer cancel()
		nodes, err := updateVPNGateDirectory(ctx, connected)
		if err == nil {
			r11AttachPurityLabels(nodes)
			sortVPNGateNodesByLatency(nodes)
		}
		u.sync(func() {
			if id != a.generation {
				return
			}
			a.cancel = nil
			if err != nil {
				u.pruneVPNGateDirectory()
				a.failures++
				if a.failures == 1 {
					u.addLog(trf("VPN Gate 后台刷新未完成，保留仍有效的原列表（%s）", vpnShortErr(err)), false)
				}
				return
			}
			a.failures = 0
			a.fetched = time.Now()
			a.loadID++
			if !m.openvpn || m.working || m.vpnPoolBusy || m.vpnProbeBusy || m.dropOpen == "vpnregion" {
				return
			}
			m.vpnNodes = nodes
			m.vpnCountries = vpnGateCountries(nodes)
			m.vpnMeasured = false
			m.vpnPoolNote = ""
			u.addLog(trf("VPN Gate 后台刷新完成，去重后共 %d 个节点", len(nodes))+"（"+vpnGateDirectorySummary(nodes)+"）", false)
			u.invalidate()
		})
	}()
}

// Refresh only directory data. Never start a core, edit proxy settings,
// scan underlays, run IP reputation lookups or connect to candidate relays.
func updateVPNGateDirectory(ctx context.Context, connected bool) ([]vpnGateNode, error) {
	port := 0
	if st, err := loadState(); err == nil && st.Connected {
		if !st.OpenVPNMode || st.MixedPort <= 0 || st.MixedPort > 65535 {
			return nil, fmt.Errorf("当前会话不适用")
		}
		port = st.MixedPort
	} else if connected {
		return nil, fmt.Errorf("等待会话就绪")
	}
	var official vpnGateRoute
	if port == 0 {
		official = officialVPNGateDirectRoute()
	} else {
		official = officialVPNGateProxyRoute(port)
	}
	cloud := &vpnGateRoute{Name: "云端池（备用）", Fetch: func(c context.Context) ([]vpnGateNode, error) {
		if port == 0 {
			return fetchVPNGateCloudPool(c, nil)
		}
		h := vpnGateProxyClient(port, 8*time.Second)
		defer h.CloseIdleConnections()
		return fetchVPNGateCloudPool(c, h)
	}}
	nodes, _, err := vpnGatePreferredDirectory(ctx, []vpnGateRoute{official}, nil, cloud, nil)
	if err != nil {
		return nil, err
	}
	return saveVPNGateCache(ctx, nodes)
}
