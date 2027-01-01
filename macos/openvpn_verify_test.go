package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

func testOpenVPNChecks() openVPNChecks {
	return openVPNChecks{
		exit: func(context.Context) (clientState, error) {
			return clientState{ExitIP: "192.0.2.1"}, nil
		},
		echo: func(context.Context) string { return "192.0.2.1" },
		dns:  func(context.Context) error { return nil },
		download: func(context.Context) (int64, error) {
			return openvpnMinBps, nil
		},
		quality: func(ctx context.Context, ip string, echo <-chan string) exitQuality {
			select {
			case actual := <-echo:
				return exitQuality{IP: ip, Verdict: purity.Verdict{Pass: actual == ip}}
			case <-ctx.Done():
				return exitQuality{}
			}
		},
	}
}

// Use barriers instead of a wall-clock speed assertion. A serial pipeline
// cannot pass either barrier. DNS must be cancelled and joined before return.
func TestOpenVPNParallelChecksAndSlowDNS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v := testOpenVPNChecks()
	echoStarted := make(chan struct{})
	downloadStarted := make(chan struct{})
	gateStarted := make(chan struct{})
	dnsStopped := make(chan struct{})
	v.echo = func(context.Context) string {
		close(echoStarted)
		return "192.0.2.1"
	}
	v.exit = func(ctx context.Context) (clientState, error) {
		select {
		case <-echoStarted:
			return clientState{ExitIP: "192.0.2.1"}, nil
		case <-ctx.Done():
			return clientState{}, ctx.Err()
		}
	}
	v.download = func(ctx context.Context) (int64, error) {
		close(downloadStarted)
		select {
		case <-gateStarted:
			return openvpnMinBps, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	check := v.quality
	v.quality = func(ctx context.Context, ip string, echo <-chan string) exitQuality {
		close(gateStarted)
		select {
		case <-downloadStarted:
			return check(ctx, ip, echo)
		case <-ctx.Done():
			return exitQuality{}
		}
	}
	v.dns = func(ctx context.Context) error {
		defer close(dnsStopped)
		<-ctx.Done()
		return ctx.Err()
	}
	p, q, err := v.run(ctx, false, 0, func(string) {})
	if err != nil || !q.Verdict.Pass || p.MeasuredBps != openvpnMinBps {
		t.Fatalf("exit %q, rate %d, pass %t, error %v", p.ExitIP, p.MeasuredBps, q.Verdict.Pass, err)
	}
	select {
	case <-dnsStopped:
	default:
		t.Fatal("DNS probe survived the attempt")
	}
}

func TestOpenVPNRejectsMissingOrMismatchedEcho(t *testing.T) {
	for _, ip := range []string{"", "192.0.2.2"} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		v := testOpenVPNChecks()
		v.echo = func(context.Context) string { return ip }
		// Neither case may reach a remote quality service.
		v.quality = openVPNChecksFor(options{mixedPort: 1, proxyMode: modeBypass, family: famV4}).quality
		v.download = func(ctx context.Context) (int64, error) {
			<-ctx.Done()
			return 0, ctx.Err()
		}
		_, q, err := v.run(ctx, true, 0, func(string) {})
		cancel()
		var rejection *gateRejectError
		if !errors.As(err, &rejection) || q.Verdict.Pass || !strings.Contains(q.Diag, "出口 IP") {
			t.Fatalf("echo %q, verdict %+v, error %v", ip, q.Verdict, err)
		}
	}
}

func TestOpenVPNTransferExceptionOnlyForPinnedRelay(t *testing.T) {
	for _, pin := range []bool{false, true} {
		v := testOpenVPNChecks()
		failed := errors.New("short payload")
		v.download = func(context.Context) (int64, error) { return 100, failed }
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		p, q, err := v.run(ctx, pin, 0, func(string) {})
		cancel()
		if pin {
			if err != nil || !q.Verdict.Pass || p.MeasuredBps != 0 {
				t.Fatalf("pinned transfer: %v, %d", err, p.MeasuredBps)
			}
		} else if !errors.Is(err, failed) {
			t.Fatalf("unverified automatic relay: %v", err)
		}
	}
}

func TestOpenVPNCancelledAttemptJoinsWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v := testOpenVPNChecks()
	done := make(chan struct{})
	v.echo = func(ctx context.Context) string {
		defer close(done)
		<-ctx.Done()
		return ""
	}
	v.exit = func(context.Context) (clientState, error) {
		cancel()
		return clientState{}, context.Canceled
	}
	_, _, err := v.run(ctx, false, 0, func(string) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel returned %v", err)
	}
	select {
	case <-done:
	default:
		t.Fatal("echo survived cancellation")
	}
}

// A relay below the speed floor is rejected as soon as the transfer ends.
// Pending score queries are cancelled and joined instead of awaited.
func TestOpenVPNSlowRelaySkipsPendingQualityGate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v := testOpenVPNChecks()
	gateStopped := make(chan struct{})
	v.download = func(context.Context) (int64, error) { return openvpnMinBps - 1, nil }
	v.quality = func(ctx context.Context, ip string, echo <-chan string) exitQuality {
		defer close(gateStopped)
		<-ctx.Done()
		return exitQuality{}
	}
	p, _, err := v.run(ctx, false, openvpnMinBps, func(string) {})
	var slow *slowRelayError
	if !errors.As(err, &slow) || slow.bps != openvpnMinBps-1 || p.MeasuredBps != openvpnMinBps-1 {
		t.Fatalf("slow relay: rate %d, error %v", p.MeasuredBps, err)
	}
	select {
	case <-gateStopped:
	default:
		t.Fatal("quality gate survived the rejection")
	}
	// Without a floor (pin or accept-slow) the same rate waits for the gate.
	v.quality = testOpenVPNChecks().quality
	if _, q, err := v.run(ctx, false, 0, func(string) {}); err != nil || !q.Verdict.Pass {
		t.Fatalf("no floor: pass %t, error %v", q.Verdict.Pass, err)
	}
}
