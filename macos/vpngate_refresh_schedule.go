package main

import "time"

// A queued request survives foreground work and failed refreshes. Success
// (including a manual one) clears the failure streak and pending request.
// Used by the macOS Web UI refresh loop; Windows keeps its own GUI state in
// gui_vpngate_refresh_windows.go.
type vpnGateRefreshSchedule struct {
	attempted time.Time
	failures  int
	urgent    bool
}

func (a *vpnGateRefreshSchedule) due(now, fetched time.Time, enabled, connected, subscription, busy bool) bool {
	return enabled && !busy && (connected || !subscription) &&
		vpnGateRefreshDue(now, fetched, a.attempted, a.failures, connected, a.urgent)
}

func (a *vpnGateRefreshSchedule) failed(now time.Time) bool {
	a.attempted = now
	a.failures++
	return a.failures == 1
}

func (a *vpnGateRefreshSchedule) succeeded() {
	*a = vpnGateRefreshSchedule{}
}

func vpnGateDirectoryPort(connected bool, port int) (int, bool) {
	if !connected {
		return 0, true
	}
	return port, port > 0 && port <= 65535
}
