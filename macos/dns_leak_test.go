package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRenderGlobalTunDNSHardening(t *testing.T) {
	opts := options{
		mixedPort: 7890,
		apiPort:   9090,
		mtu:       1280,
		tunMode:   true,
		dnsLeak:   true,
		proxyMode: modeGlobal,
	}
	b, err := renderClientConfig(opts, cachedEndpoint{Endpoint: "162.159.192.1:2408"}, protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig: %v", err)
	}
	cfg := string(b)
	wantList := []string{
		"https://8.8.8.8/dns-query",
		"https://1.1.1.1/dns-query",
		"https://223.6.6.6/dns-query",
		"https://1.12.12.12/dns-query",
		"fake-ip-range: 198.19.0.1/16",
		"inet4-address: [198.18.0.1/30]",
		"inet6-address: [fdfe:dcba:9876::1/126]",
		"stack: mixed",
		"tcp://any:53",
		"sniffer:",
		"(IP-CIDR,223.5.5.5/32,no-resolve)",
		"(IP-CIDR,119.29.29.29/32,no-resolve)",
		"(IP-CIDR6,2400:3200::1/128,no-resolve)",
		"(IP-CIDR6,2402:4e00::/128,no-resolve)",
		"(OR,(DST-PORT,443),(DST-PORT,853)),REJECT",
	}
	if runtime.GOOS != "darwin" {
		wantList = append(wantList, `device: "XEHN"`)
	}
	for _, want := range wantList {
		if !strings.Contains(cfg, want) {
			t.Errorf("global TUN config missing %q\n%s", want, cfg)
		}
	}
}

func TestDNSGuardDoHBlockExcludesConfigured(t *testing.T) {
	opts := options{
		dns:       "223.5.5.5, 1.1.1.1",
		dnsLeak:   true,
		proxyMode: modeGlobal,
	}
	rules := dnsGuardDoHBlockRules(opts)
	joined := strings.Join(rules, "\n")
	if strings.Contains(joined, "223.5.5.5") {
		t.Errorf("configured 223.5.5.5 should be excluded from DoH block rules: %s", joined)
	}
	if !strings.Contains(joined, "119.29.29.29") {
		t.Errorf("unconfigured 119.29.29.29 missing from DoH block rules: %s", joined)
	}
}

func TestBypassSkipsGeoIPWhenBroken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)
	coreDirPath := filepath.Join(home, "core")
	if err := os.MkdirAll(coreDirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"geosite.dat", "geoip.metadb"} {
		if err := os.WriteFile(filepath.Join(coreDirPath, n), make([]byte, 600*1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	geoIPBroken.Store(true)
	defer geoIPBroken.Store(false)

	rules := routeRules(options{proxyMode: modeBypass, dnsLeak: true}, "WARP")
	joined := strings.Join(rules, "\n")
	if !strings.Contains(joined, "GEOSITE,cn,DIRECT") {
		t.Fatalf("bypass rules missing GEOSITE,cn,DIRECT:\n%s", joined)
	}
	if strings.Contains(joined, "GEOIP,CN,DIRECT,no-resolve") {
		t.Fatalf("bypass rules still emitted GEOIP,CN,DIRECT,no-resolve when geoIPBroken=true:\n%s", joined)
	}
}

func TestSubscriptionConfigUsesDoHAndTunHardening(t *testing.T) {
	opts := options{
		mixedPort: 7890,
		apiPort:   9090,
		tunMode:   true,
		dnsLeak:   true,
		proxyMode: modeGlobal,
		connMode:  "subscription",
		customProxies: []ProxySpec{
			{Name: "node-a", Type: "ss", Fields: map[string]any{
				"server": "1.2.3.4", "port": 8388, "cipher": "aes-128-gcm", "password": "pw",
			}},
		},
		activeProxy: "node-a",
	}
	b, err := renderSubscriptionConfig(opts)
	if err != nil {
		t.Fatalf("renderSubscriptionConfig: %v", err)
	}
	cfg := string(b)
	wantSub := []string{
		"https://8.8.8.8/dns-query",
		"sniffer:",
	}
	if runtime.GOOS != "darwin" {
		wantSub = append(wantSub, `device: "XEHN"`)
	}
	for _, want := range wantSub {
		if !strings.Contains(cfg, want) {
			t.Errorf("subscription TUN config missing %q\n%s", want, cfg)
		}
	}
	inNameserver := false
	for _, line := range strings.Split(cfg, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "nameserver:" {
			inNameserver = true
			continue
		}
		if inNameserver && !strings.HasPrefix(trim, "-") {
			break
		}
		if inNameserver && (trim == "- 8.8.8.8" || trim == "- 1.1.1.1") {
			t.Fatalf("subscription TUN nameserver emitted plain UDP resolver line: %s", line)
		}
	}
}
