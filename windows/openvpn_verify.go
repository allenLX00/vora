package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

// All operations share the mixed port of one running core. The join below
// prevents a pending request from reaching the next relay on a reused port.
type openVPNChecks struct {
	exit     func(context.Context) (clientState, error)
	echo     func(context.Context) string
	download func(context.Context) (int64, error)
	dns      func(context.Context) error
	quality  func(context.Context, string, <-chan string) exitQuality
}

func openVPNChecksFor(opts options) openVPNChecks {
	port := opts.mixedPort
	return openVPNChecks{
		exit: func(ctx context.Context) (clientState, error) {
			return fetchFastExitProbe(ctx, port)
		},
		echo: func(ctx context.Context) string {
			h := privateHTTPClient(ctx, port, purity.RequestTimeout)
			defer h.CloseIdleConnections()
			return purity.NewClient(h).IPv4(ctx)
		},
		download: func(ctx context.Context) (int64, error) {
			return probeThroughputContext(ctx, port, openvpnSpeedProbeBytes, openvpnSpeedProbeTimeout)
		},
		dns: func(ctx context.Context) error {
			return probeDNSTunnelContext(ctx, port)
		},
		quality: func(ctx context.Context, ip string, echo <-chan string) exitQuality {
			return r11MeasureWithEcho(ctx, opts, ip, echo)
		},
	}
}

// A small HTTPS response is required before starting the bulk transfer.
// The separate IPv4 echo starts at the same time as the metadata request.
// The quality gate checks both addresses before issuing any score queries.
// A positive slowFloor rejects a measured rate below it at once, without
// waiting for score queries; 4.5.0 rejected such relays before measuring.
func (v openVPNChecks) run(parent context.Context, pinned bool, slowFloor int64, logf func(string)) (clientState, exitQuality, error) {
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	started := time.Now()
	var q exitQuality
	logf("数据面验证：HTTPS 与出口 IPv4 并行核对…")
	echo := make(chan string, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		echo <- v.echo(ctx)
	}()
	probe, err := v.exit(ctx)
	if err != nil && ctx.Err() == nil {
		logf("首次 HTTPS 探测未通过，重试…")
		timer := time.NewTimer(verifyRetryDelay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return probe, q, ctx.Err()
		case <-timer.C:
		}
		probe, err = v.exit(ctx)
	}
	if ctx.Err() != nil {
		return probe, q, ctx.Err()
	}
	if err != nil {
		return probe, q, fmt.Errorf("HTTPS 请求失败: %w", err)
	}
	logf(fmt.Sprintf("HTTPS 验证通过（%dms），并行验证下载和出口质量…", time.Since(started).Milliseconds()))

	type transfer struct {
		bps int64
		err error
	}
	dl := make(chan transfer, 1)
	gate := make(chan exitQuality, 1)
	dns := make(chan error, 1)
	phase := time.Now()
	wg.Add(3)
	go func() {
		defer wg.Done()
		bps, err := v.download(ctx)
		dl <- transfer{bps, err}
	}()
	go func() {
		defer wg.Done()
		gate <- v.quality(ctx, probe.ExitIP, echo)
	}()
	go func() {
		defer wg.Done()
		dns <- v.dns(ctx)
	}()

	// DNS is diagnostic only. Drain finished results, but never hold a
	// proven exit open for a slow third-party diagnostic.
	for dl != nil || gate != nil {
		select {
		case <-ctx.Done():
			return probe, q, ctx.Err()
		case result := <-dl:
			dl = nil
			if result.err != nil {
				if !pinned {
					return probe, q, fmt.Errorf("隧道能握手但无法传输数据: %w", result.err)
				}
				logf("固定节点吞吐探测失败，保留用户选择的出口（小请求已通）")
			} else {
				probe.MeasuredBps = result.bps
				logf(fmt.Sprintf("吞吐验证成功（%dms）", time.Since(phase).Milliseconds()))
				if slowFloor > 0 && result.bps > 0 && result.bps < slowFloor {
					return probe, q, &slowRelayError{bps: result.bps}
				}
			}
		case q = <-gate:
			gate = nil
			logf(fmt.Sprintf("出口质量检测完成（%dms）", time.Since(phase).Milliseconds()))
			if !q.Verdict.Pass {
				return probe, q, &gateRejectError{ip: probe.ExitIP, verdict: q.Verdict}
			}
		case derr := <-dns:
			dns = nil
			if derr != nil {
				logf("提示：DNS 复核服务不可用（" + derr.Error() + "）")
			} else {
				logf(fmt.Sprintf("DNS 复核通过（%dms）", time.Since(phase).Milliseconds()))
			}
		}
	}
	return probe, q, ctx.Err()
}
