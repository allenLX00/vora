package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
)

// One random selector member per candidate: a persisted selection from a
// previous configuration can never select this candidate before the gate.
// The private, authenticated loopback listener is NOT the user's mixed port.
type recoveryGate struct {
	Port int    `json:"port"`
	Token string `json:"token"`
}

func newRecoveryGate(opts options) (*recoveryGate, error) {
	var secret [24]byte
	if _, err := rand.Read(secret[:]); err != nil { return nil, err }
	for i := 0; i < 8; i++ {
		p, err := freeTCPPort()
		if err != nil { return nil, err }
		if p != opts.mixedPort && p != opts.apiPort && p != underlaySocksPort(opts.mixedPort) {
			return &recoveryGate{Port:p, Token:hex.EncodeToString(secret[:])}, nil
		}
	}
	return nil, fmt.Errorf("无法分配隔离验证端口")
}

func (g *recoveryGate) valid() bool {
	if g == nil || g.Port <= 0 || g.Port > 65535 || len(g.Token) != 48 { return false }
	_, err := hex.DecodeString(g.Token)
	return err == nil
}
func (g *recoveryGate) choice() string { return "XEHN-verified-" + g.Token[:16] }

func renderRecoveryListener(b *strings.Builder, o options, exit string) {
	if !o.gate.valid() { return }
	fmt.Fprintf(b, "listeners:\n  - name: xehn-private-verifier\n    type: mixed\n    udp: false\n    port: %d\n    listen: 127.0.0.1\n    proxy: %q\n    users:\n      - username: xehn-check\n        password: %q\n", o.gate.Port, exit, o.gate.Token)
}
func renderRecoveryExitGroup(b *strings.Builder, o options, group, exit string) {
	if !o.gate.valid() {
		renderExitGroup(b, group, exit, o.tunMode)
		return
	}
	fmt.Fprintf(b, "  - name: %s\n    type: select\n    proxies:\n      - REJECT\n      - %s\n", group, o.gate.choice())
	fmt.Fprintf(b, "  - name: %s\n    type: select\n    proxies:\n      - %q\n", o.gate.choice(), exit)
}

type verifyGateContextKey struct{}
func privateVerifyContext(ctx context.Context, opts options) (context.Context, options) {
	if opts.gate.valid() {
		ctx = context.WithValue(ctx, verifyGateContextKey{}, opts.gate)
		opts.mixedPort = opts.gate.Port
	}
	return ctx, opts
}

func verifyProxyURL(ctx context.Context, port int) *url.URL {
	u := &url.URL{Scheme:"http", Host:net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
	if g, ok := ctx.Value(verifyGateContextKey{}).(*recoveryGate); ok && g.valid() && g.Port == port {
		u.User = url.UserPassword("xehn-check", g.Token)
	}
	return u
}
func recoveryDNS(o options, server string) string {
	if o.gate.valid() && dnsProtected(o) && strings.Contains(server, "://") {
		// Explicit resolver egress is for mihomo internal DNS, not a public routing rule.
		return strconv.Quote(server + "#" + o.gate.choice())
	}
	return server
}

func privateHTTPClient(ctx context.Context, port int, timeout time.Duration) *http.Client {
	return &http.Client{Timeout:timeout, Transport:&http.Transport{Proxy:http.ProxyURL(verifyProxyURL(ctx, port)), DisableKeepAlives:true}}
}

func verifiedExitChoice(opts options) (string, string) {
	group, proxy := gateQuarantineTarget(opts)
	if opts.gate.valid() { proxy = opts.gate.choice() }
	return group, proxy
}

func quarantineSelector(ctx context.Context, apiPort int, group string) error {
	if err := core.SelectProxyContext(ctx, apiPort, group, "REJECT"); err != nil { return err }
	if err := core.CheckSelectionContext(ctx, apiPort, group, "REJECT"); err != nil { return err }
	return core.CloseAllConnectionsContext(ctx, apiPort)
}

const gateReleaseProbeBudget = 5 * time.Second

func releaseVerifiedGate(ctx context.Context, opts options, exitIP string) (err error) {
	if !opts.gate.valid() || exitIP == "" { return fmt.Errorf("隔离出口验证证据缺失") }
	// Independent proof through a fresh connection to the still-private path.
	vctx, vopts := privateVerifyContext(ctx, opts)
	r := checkDataPlaneHealthContext(vctx, vopts.mixedPort, opts.ipFamily(), gateReleaseProbeBudget)
	if !r.OK || r.ExitIP != exitIP || ctx.Err() != nil { return fmt.Errorf("开放前独立出口复验失败: %v", r.Err) }
	group, target := verifiedExitChoice(opts)
	if err := core.CheckSelectionContext(ctx, opts.apiPort, group, "REJECT"); err != nil { return err }
	// If the select partially succeeds but later proof fails, re-block using
	// a bounded cleanup context. The caller also stops the candidate.
	defer func() {
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = quarantineSelector(cleanup, opts.apiPort, group)
		}
	}()
	if err := core.SelectProxyContext(ctx, opts.apiPort, group, target); err != nil { return err }
	if err := core.CheckSelectionContext(ctx, opts.apiPort, group, target); err != nil { return err }
	// Check the actual business entrance as well. Failure is fail closed.
	exitProbeClient(opts.mixedPort).CloseIdleConnections()
	public := checkDataPlaneHealthContext(ctx, opts.mixedPort, opts.ipFamily(), gateReleaseProbeBudget)
	if !public.OK || public.ExitIP != exitIP || ctx.Err() != nil {
		return fmt.Errorf("正式入口复验未通过: %v", public.Err)
	}
	return nil
}

// Recovery never seizes a system proxy following the initial manual connect.
// Preserve the pre-session snapshot, including when another app took capture.
func inheritRecoveryProxy(opts options, state *clientState) {
	if opts.tunMode || opts.noProxy { return }
	if prev, err := loadState(); err == nil {
		state.ProxySnap = prev.ProxySnap
		state.ProxyWarn = prev.ProxyWarn
	}
	if !core.SystemProxyEnabledAt(opts.mixedPort) {
		state.ProxyWarn = "自动恢复未接管：系统代理已由用户或其他程序改变"
	}
}
