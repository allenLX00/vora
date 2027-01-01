package main

import (
	"strings"
	"testing"
)

func renderPsiphon(t *testing.T, tun bool) string {
	t.Helper()
	opts := options{
		psiphonMode:      true,
		psiphonSocksPort: 43721,
		mixedPort:        7890,
		apiPort:          9090,
		ipv6:             false,
		tunMode:          tun,
	}
	b, err := renderClientConfig(opts, cachedEndpoint{Endpoint: "162.159.192.1:2408"}, protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig: %v", err)
	}
	return string(b)
}

// Psiphon mode must never emit a plain-UDP nameserver: the sidecar's SOCKS
// server is TCP-only (goptlib), so UDP DNS through it fails and mihomo falls
// back to DIRECT — the leak the device logs showed.
func TestGateRenderPsiphonDNSIsDoH(t *testing.T) {
	cfg := renderPsiphon(t, false)
	for _, want := range []string{
		"https://dns.google/dns-query",
		"https://cloudflare-dns.com/dns-query",
		"tls://8.8.8.8",
		"tls://1.1.1.1",
		"respect-rules: true",
		"proxy-server-nameserver:",
	} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("Psiphon config lacks %q:\n%s", want, cfg)
		}
	}
	// No bare UDP resolver lines: the nameserver list must not contain a
	// plain IP literal.
	for _, line := range strings.Split(cfg, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "- 8.8.8.8") || strings.HasPrefix(trim, "- 1.1.1.1") || strings.HasPrefix(trim, "- 1.0.0.1") {
			t.Fatalf("plain UDP nameserver still rendered: %q", line)
		}
	}
}

func TestGateRenderPsiphonDNSPinsDoTToExit(t *testing.T) {
	cfg := renderPsiphon(t, false)
	// The DoT bootstrap IPs must be pinned to the Psiphon egress proxy, not
	// left to the MATCH fallback (which is DIRECT in some presets).
	if !strings.Contains(cfg, "IP-CIDR,8.8.8.8/32,Psiphon") {
		t.Fatalf("8.8.8.8 not pinned to the Psiphon egress:\n%s", cfg)
	}
	if !strings.Contains(cfg, "IP-CIDR,1.1.1.1/32,Psiphon") {
		t.Fatalf("1.1.1.1 not pinned to the Psiphon egress:\n%s", cfg)
	}
}

func TestGateRenderTunQuarantine(t *testing.T) {
	cfg := renderPsiphon(t, true)
	// The exit group must start on REJECT so no business traffic flows
	// before the purity gate passes.
	lines := strings.Split(cfg, "\n")
	seenGroup := false
	for i, l := range lines {
		if strings.TrimSpace(l) == "- name: PSIPHON" {
			seenGroup = true
			rest := strings.Join(lines[i:i+8], "\n")
			if !strings.Contains(rest, "- REJECT") {
				t.Fatalf("TUN quarantine group lacks REJECT:\n%s", rest)
			}
			idxReject := strings.Index(rest, "- REJECT")
			idxPsiphon := strings.Index(rest, "- Psiphon")
			if idxPsiphon < 0 || idxReject > idxPsiphon {
				t.Fatalf("REJECT must be listed before Psiphon in the exit group:\n%s", rest)
			}
			break
		}
	}
	if !seenGroup {
		t.Fatalf("no PSIPHON group in TUN config:\n%s", cfg)
	}
	// Probe hosts must bypass the REJECT selection and go straight to the
	// Psiphon egress proxy.
	for _, host := range []string{"api-ipv4.ip.sb", "my.ippure.com", "speed.cloudflare.com", "api.ipify.org", "www.cloudflare.com", "dns.google", "api.ffraud.com", "ipure.dev"} {
		if !strings.Contains(cfg, "DOMAIN,"+host+",Psiphon") {
			t.Fatalf("probe host %s not pinned to the Psiphon proxy:\n%s", host, cfg)
		}
	}
}

func TestGateRenderProxyStartsOpenButCanQuarantineAtRuntime(t *testing.T) {
	cfg := renderPsiphon(t, false)
	group := "- name: PSIPHON\n    type: select\n    proxies:\n      - Psiphon\n      - REJECT"
	if !strings.Contains(cfg, group) {
		t.Fatalf("non-TUN gated config must start on egress and offer REJECT during repair:\n%s", cfg)
	}
}

func TestGateRenderPlainWarpUnchanged(t *testing.T) {
	opts := options{mixedPort: 7890, apiPort: 9090, ipv6: false}
	b, err := renderClientConfig(opts, cachedEndpoint{Endpoint: "162.159.192.1:2408"}, protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig: %v", err)
	}
	cfg := string(b)
	for _, bad := range []string{"dns.google/dns-query", "cloudflare-dns.com/dns-query", "tls://8.8.8.8", "- REJECT"} {
		if strings.Contains(cfg, bad) {
			t.Fatalf("plain WARP config unexpectedly contains %q", bad)
		}
	}
}
