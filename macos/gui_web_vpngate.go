//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// All scheduler state, including the owner of the in-flight fetch, is
// protected by webController.mu. Network requests only see a snapshot.
type webVPNGateRefresh struct {
	vpnGateRefreshSchedule
	cancel     context.CancelFunc
	generation uint64
}

func (c *webController) interruptVPNGateRefreshLocked() {
	if c.vgAuto.cancel == nil {
		return
	}
	c.vgAuto.generation++
	c.vgAuto.cancel()
	c.vgAuto.cancel = nil
	if c.vgBusy {
		c.vgBusy = false
		c.vgNote = ""
	}
}

func (c *webController) requestVPNGateRefresh() {
	c.mu.Lock()
	c.vgAuto.urgent = true
	c.mu.Unlock()
}

func (c *webController) vpnGateRefreshLoop() {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
			c.refreshVPNGate(false)
		}
	}
}

func (c *webController) vpnGateForegroundBusyLocked() bool {
	return c.working || c.connecting || c.disconnecting || c.vgProbeBusy ||
		c.epBusy || c.subBusy || c.subDelayBusy || c.purityBusy || c.coreBusy ||
		c.geoBusy || c.protonBusy || c.updBusy || c.psiphonDownloadBusy
}

func (c *webController) refreshVPNGate(manual bool) {
	c.refreshVPNGateUsing(manual, webFetchVPNGateDirectory)
}

func (c *webController) refreshVPNGateUsing(manual bool, fetch func(context.Context, int) ([]vpnGateNode, []string, error)) {
	c.mu.Lock()
	a := &c.vgAuto
	if c.ctx.Err() != nil || c.vgBusy || c.connecting || c.disconnecting || c.working || c.vgProbeBusy {
		c.mu.Unlock()
		return
	}
	set := c.set
	connected := c.connected || c.status.Connected
	port, ok := vpnGateDirectoryPort(connected, c.status.MixedPort)
	if !ok {
		if manual {
			c.addLog("VPN Gate 刷新失败，等待当前会话代理就绪", 2, false, false)
		}
		c.mu.Unlock()
		return
	}
	deadline := vpnGateRefreshDeadline
	if manual {
		c.interruptVPNGateRefreshLocked()
		c.vgBusy = true
		c.vgNote = "正在刷新 VPN Gate 节点…"
		deadline = 90 * time.Second
	} else if a.cancel != nil || !a.due(time.Now(), c.vgFetchedAt, set.OpenVPN, connected,
		set.ConnMode == "subscription", c.vpnGateForegroundBusyLocked()) {
		c.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, deadline)
	a.generation++
	generation := a.generation
	a.cancel = cancel
	c.mu.Unlock()
	if manual {
		c.notifyChanged()
	}

	go func() {
		defer cancel()
		nodes, sources, err := fetch(ctx, port)
		// Only a manual, disconnected WARP refresh may launch an underlay when
		// both the official API and the cloud mirrors returned nothing.
		if manual && ctx.Err() == nil && len(nodes) == 0 && !connected && set.ConnMode != "subscription" && !protoChained(set.Proto) {
			opts := defaultConnectOptions(set.Proto, false, false)
			set.apply(&opts)
			results, run, scanErr := runCachedScan(ctx, opts)
			if scanErr == nil && len(results) > 0 {
				wn, warpErr := fetchVPNGateNodesViaWARP(ctx, results, run, loadVPNGateUnderlay())
				if warpErr == nil && len(wn) > 0 {
					nodes = wn
					sources, err = []string{"WARP 官方"}, nil
				} else if len(nodes) == 0 {
					err = errors.Join(err, warpErr)
				}
			} else if len(nodes) == 0 && scanErr != nil {
				err = errors.Join(err, scanErr)
			}
		}
		source := strings.Join(sources, " + ")
		if err == nil {
			nodes, err = saveVPNGateCache(ctx, nodes)
		}
		if err == nil {
			r11AttachPurityLabels(nodes)
			sortVPNGateNodesByLatency(nodes)
		}

		c.mu.Lock()
		defer c.mu.Unlock()
		if generation != a.generation || c.ctx.Err() != nil {
			return
		}
		a.cancel = nil
		c.vgBusy = false
		if err != nil {
			if manual {
				c.vgNote = vpnShortErr(err)
				c.addLog("VPN Gate 刷新失败，保留上次缓存: "+c.vgNote, 2, false, false)
			} else if a.failed(time.Now()) {
				c.addLog("VPN Gate 后台刷新未完成，保留原列表（"+vpnShortErr(err)+"）", 1, false, false)
			}
		} else {
			a.succeeded()
			c.vgNodes, c.vgCountries = nodes, vpnGateCountries(nodes)
			c.vgFetchedAt, c.vgSource, c.vgNote = time.Now(), source, ""
			if manual {
				c.addLog(fmt.Sprintf("VPN Gate 刷新成功：%d 个节点（来源：%s；节点池上限 %d）", len(nodes), source, vpnGateMaxNodes), 0, false, false)
			} else {
				c.addLog(fmt.Sprintf("VPN Gate 后台刷新完成，去重后共 %d 个节点", len(nodes)), 0, false, false)
			}
		}
		c.notifyChanged()
	}()
}

// webFetchVPNGateDirectory is the macOS Web UI entry point for the
// official-first directory: live official API first, cloud mirror only when
// every official route failed. Neither route starts a tunnel or probes nodes.
func webFetchVPNGateDirectory(ctx context.Context, port int) ([]vpnGateNode, []string, error) {
	if port > 0 {
		official := officialVPNGateProxyRoute(port)
		cloud := &vpnGateRoute{Name: "云端池（备用）", Fetch: func(c context.Context) ([]vpnGateNode, error) {
			h := vpnGateProxyClient(port, 8*time.Second)
			defer h.CloseIdleConnections()
			return fetchVPNGateCloudPool(c, h)
		}}
		return vpnGatePreferredDirectory(ctx, []vpnGateRoute{official}, nil, cloud, nil)
	}
	official := officialVPNGateDirectRoute()
	cloud := &vpnGateRoute{Name: "云端池（备用）", Fetch: func(c context.Context) ([]vpnGateNode, error) {
		return fetchVPNGateCloudPool(c, nil)
	}}
	return vpnGatePreferredDirectory(ctx, []vpnGateRoute{official}, nil, cloud, nil)
}
