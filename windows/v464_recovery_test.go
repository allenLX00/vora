package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
	"github.com/xhwarp/warp-client/internal/purity"
)

func TestV464PrivateGateRender(t *testing.T) {
	for _, sub := range []bool{false, true} {
		for _, tun := range []bool{false, true} {
			o := defaultConnectOptions(protoWG, tun, false)
			o.mixedPort, o.apiPort = 7890, 9090
			o.openvpnMode = true
			o.openvpnNode = &vpnGateNode{IP: "203.0.113.7", Port: 443, Proto: "tcp", Profile: testOVPNProfile}
			o.gate = &recoveryGate{Port: 27890, Token: strings.Repeat("a", 48)}
			if sub {
				o.connMode = "subscription"
				o.customProxies = []ProxySpec{{Name: "front", Type: "ss", Fields: map[string]any{"server": "203.0.113.8", "port": 443, "cipher": "aes-128-gcm", "password": "p"}}}
				o.activeProxy = "front"
			}
			raw, err := renderClientConfig(o, cachedEndpoint{Endpoint: "162.159.192.1:2408"}, mustParseProto(protoWG))
			if err != nil { t.Fatal(err) }
			cfg := string(raw)
			group, actual := gateQuarantineTarget(o)
			for _, want := range []string{
				"listen: 127.0.0.1", "port: 27890", "username: xehn-check", "proxy: "+strconv.Quote(actual),
				"name: "+group+"\n    type: select\n    proxies:\n      - REJECT\n      - "+o.gate.choice(),
				"DOMAIN,api-ipv4.ip.sb,"+group,
			} {
				if !strings.Contains(cfg, want) { t.Fatalf("sub=%t tun=%t: missing %q", sub, tun, want) }
			}
			if strings.Contains(cfg, "DOMAIN,api-ipv4.ip.sb,"+actual+"\n") { t.Fatal("public verification host bypasses the gate") }
			ctx, probe := privateVerifyContext(context.Background(), o)
			u := verifyProxyURL(ctx, probe.mixedPort)
			if u.User == nil || u.User.Username() != "xehn-check" || probe.mixedPort != o.gate.Port { t.Fatal("private authentication missing") }
			if verifyProxyURL(ctx, o.mixedPort).User != nil { t.Fatal("private credentials reached public port") }
		}
	}
}

func TestV464RejectionPersistsAcrossLoadAndMapsRelay(t *testing.T) {
	now := time.Now().UTC()
	c := &purity.Cache{}
	c.RememberVerdict("198.51.100.1", purity.Verdict{Reasons: []string{purity.ReasonNotResidential}}, now)
	c.RememberVerdict("198.51.100.2", purity.Verdict{Reasons: []string{purity.ReasonIPPureMissing}}, now)
	c.RememberVerdict("198.51.100.3", purity.Verdict{Reasons: []string{purity.ReasonIPMismatch,purity.ReasonIPPureScore}}, now)
	path := filepath.Join(t.TempDir(), "purity.json")
	if err := c.Save(path, now); err != nil { t.Fatal(err) }
	c = purity.Load(path, now.Add(time.Second))
	if !c.RejectedIP("198.51.100.1", now.Add(time.Second)) { t.Fatal("explicit rejection lost across file load") }
	for _, ip := range []string{"198.51.100.2","198.51.100.3"} {
		if c.RejectedIP(ip, now.Add(time.Second)) { t.Fatal("missing or mismatched evidence persisted as rejection") }
	}
	n := vpnGateNode{IP:"203.0.113.1",Port:443,Proto:"tcp",CountryShort:"JP",Profile:"p"}
	history := map[string]vpnGateHistoryEntry{n.id():{LastExitIP:"198.51.100.1",LastExitAt:now}}
	if !knownBadRelay(c, history, n, now.Add(time.Second)) { t.Fatal("relay's actual rejected exit not recognized") }
	if c.RejectedIP("198.51.100.1", now.Add(purity.RejectionTTL+time.Second)) { t.Fatal("rejection did not expire") }
}

func TestV464RecoveryIncidentPreservesTriedPairs(t *testing.T) {
	i := newRecoveryIncident()
	n := vpnGateNode{IP:"203.0.113.8",Port:443,Proto:"tcp",Profile:"p"}
	bases := []cachedEndpoint{{Endpoint:"base1",Working:true},{Endpoint:"base2",Working:true}}
	i.proven["base1"] = true
	i.tried[i.key("base1", n)] = true
	refreshed := mergeRecoveryBases(bases, []cachedEndpoint{{Endpoint:"base1",Working:true},{Endpoint:"base3",Working:true}})
	if len(refreshed)!=3 { t.Fatal("duplicate base on refresh") }
	b, _, ok := nextRecoveryPair(refreshed, []vpnGateNode{n}, i.proven,i.deadBases,i.deadRelays,i.tried)
	if !ok || b.Endpoint!="base2" { t.Fatalf("retried exhausted pair or ignored alternative: %v %v", b, ok) }
}

func TestV464ControllerRejectsUnconfirmedIsolation(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) {
		switch r.Method {
		case http.MethodGet: fmt.Fprint(w, `{"now":"OPENVPN"}`)
		case http.MethodDelete: w.WriteHeader(http.StatusInternalServerError)
		default: w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer s.Close()
	u, err := url.Parse(s.URL)
	if err != nil { t.Fatal(err) }
	port, err := strconv.Atoi(u.Port())
	if err != nil { t.Fatal(err) }
	ctx := context.Background()
	if err := quarantineSelector(ctx,port,"gate"); err == nil { t.Fatal("successful PUT without confirmed REJECT accepted") }
	if err := core.CloseAllConnectionsContext(ctx,port); err == nil { t.Fatal("failed DELETE accepted") }
}

// Opt-in: real core, local HTTP origin, no external VPN or system proxy changes.
// Also checks that hot reload cannot carry the previous selector member forward.
func TestV464MihomoQuarantineIntegration(t *testing.T) {
	bin := os.Getenv("WARP_TEST_MIHOMO")
	if bin == "" { t.Skip("set WARP_TEST_MIHOMO to the target executable") }
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer origin.Close()
	o := options{mixedPort:freePort(t),apiPort:freePort(t)}
	g, err := newRecoveryGate(o)
	if err != nil { t.Fatal(err) }
	o.gate = g
	render := func() []byte {
		var b strings.Builder
		fmt.Fprintf(&b,"mixed-port: %d\nexternal-controller: 127.0.0.1:%d\nallow-lan: false\nmode: rule\nlog-level: error\n", o.mixedPort,o.apiPort)
		renderRecoveryListener(&b,o,"DIRECT")
		b.WriteString("proxy-groups:\n")
		renderRecoveryExitGroup(&b,o,"TEST-GATE","DIRECT")
		b.WriteString("rules:\n  - MATCH,TEST-GATE\n")
		return []byte(b.String())
	}
	c, err := core.New(core.Config{BinaryPath:bin,WorkDir:t.TempDir(),MixedPort:o.mixedPort,APIPort:o.apiPort})
	if err != nil { t.Fatal(err) }
	if err := c.WriteConfig(render()); err != nil { t.Fatal(err) }
	ctx, cancel := context.WithTimeout(context.Background(),40*time.Second)
	defer cancel()
	if err := c.StartContext(ctx); err != nil { t.Fatal(err) }
	defer c.Stop()
	if err := c.WaitReady(ctx); err != nil { t.Fatal(err) }
	check := func(pctx context.Context,port int) bool {
		h := privateHTTPClient(pctx,port,2*time.Second)
		defer h.CloseIdleConnections()
		req, e := http.NewRequestWithContext(pctx,http.MethodGet,origin.URL,nil)
		if e != nil { return false }
		r, e := h.Do(req)
		if e != nil { return false }
		defer r.Body.Close()
		return r.StatusCode==http.StatusNoContent
	}
	if err := core.CheckSelectionContext(ctx,o.apiPort,"TEST-GATE","REJECT"); err != nil { t.Fatal(err) }
	vctx,vo := privateVerifyContext(ctx,o)
	if check(ctx,o.mixedPort) || check(ctx,vo.mixedPort) || !check(vctx,vo.mixedPort) {
		t.Fatal("expected public/unauthenticated denied and private authenticated allowed")
	}
	if err := core.SelectProxyContext(ctx,o.apiPort,"TEST-GATE",o.gate.choice()); err != nil { t.Fatal(err) }
	if !check(ctx,o.mixedPort) { t.Fatal("verified selector did not open") }
	if err := quarantineSelector(ctx,o.apiPort,"TEST-GATE"); err != nil { t.Fatal(err) }
	next, err := newRecoveryGate(o)
	if err != nil { t.Fatal(err) }
	o.gate = next
	if err := c.WriteConfig(render()); err != nil { t.Fatal(err) }
	if err := core.ReloadConfigContext(ctx,o.apiPort,c.ConfigPath()); err != nil { t.Fatal(err) }
	if err := core.CheckSelectionContext(ctx,o.apiPort,"TEST-GATE","REJECT"); err != nil { t.Fatal(err) }
	if check(ctx,o.mixedPort) { t.Fatal("business entrance opened during candidate reload") }
}
