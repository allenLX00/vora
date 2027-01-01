package main

import (
	"strings"
	"testing"
)

func TestParseCustomExitProxy(t *testing.T) {
	cases := []struct {
		raw      string
		wantType string
		rawOut   string
		user     string
		pass     string
		server   string
		port     int
	}{
		{"http://sxEKNETk:sZhjcZni@204.143.92.140:2299", "http", "http://204.143.92.140:2299", "sxEKNETk", "sZhjcZni", "204.143.92.140", 2299},
		{"socks5://sxEKNETk:sZhjcZni@204.143.92.140:2299", "socks5", "socks5://204.143.92.140:2299", "sxEKNETk", "sZhjcZni", "204.143.92.140", 2299},
		{"socks://sxEKNETk:sZhjcZni@204.143.92.140:2299", "socks5", "socks://204.143.92.140:2299", "sxEKNETk", "sZhjcZni", "204.143.92.140", 2299},
		{"socks5h://user:p%40ss@198.51.100.9:1080/", "socks5", "socks5h://198.51.100.9:1080", "user", "p@ss", "198.51.100.9", 1080},
	}
	for _, tc := range cases {
		got, err := parseCustomExitProxy(tc.raw)
		if err != nil {
			t.Fatalf("parseCustomExitProxy(%q): %v", tc.raw, err)
		}
		if got.Type != tc.wantType || got.redactedURL() != tc.rawOut || got.Username != tc.user ||
			got.Password != tc.pass || got.Server != tc.server || got.Port != tc.port {
			t.Fatalf("parseCustomExitProxy(%q) = %+v / %q", tc.raw, got, got.redactedURL())
		}
		if strings.Contains(got.redactedURL(), tc.pass) {
			t.Fatalf("redacted URL leaks password: %q", got.redactedURL())
		}
	}
}

func TestParseCustomExitProxyRejectsUnsafeOrIncomplete(t *testing.T) {
	for _, raw := range []string{
		"",
		"ftp://user:pass@198.51.100.1:21",
		"http://user:pass@198.51.100.1",
		"http://user:pass@198.51.100.1:99999",
		"socks5://user:pass@[2001:db8::1]:1080",
		"socks5://user:pass@198.51.100.1:1080/path",
		"socks5://user:pass@198.51.100.1:1080?x=1",
	} {
		if _, err := parseCustomExitProxy(raw); err == nil {
			t.Fatalf("parseCustomExitProxy(%q) unexpectedly succeeded", raw)
		}
	}
}

func TestRenderClientConfigCustomExitIsChainedThroughWARP(t *testing.T) {
	prevOuter := outer
	outer = nil
	defer func() { outer = prevOuter }()
	opts := defaultConnectOptions(protoWG, false, false)
	opts.customExitMode = true
	opts.customExitURL = "socks5://sxEKNETk:sZhjcZni@204.143.92.140:2299"
	exit, err := parseCustomExitProxy(opts.customExitURL)
	if err != nil {
		t.Fatal(err)
	}
	opts.customExit = &exit
	opts.proxyMode = modeBypass
	ce := cachedEndpoint{Endpoint: "162.159.192.1:2408"}
	run := protoRun{name: protoWG}
	raw, err := renderClientConfig(opts, ce, run)
	if err != nil {
		t.Fatalf("renderClientConfig(custom exit): %v", err)
	}
	yml := string(raw)
	for _, want := range []string{
		`name: "Custom Exit"`,
		"type: socks5",
		`server: "204.143.92.140"`,
		"port: 2299",
		`username: "sxEKNETk"`,
		`password: "sZhjcZni"`,
		`dialer-proxy: "WG WARP"`,
		"name: CUSTOMEXIT",
		"MATCH,CUSTOMEXIT",
	} {
		if !strings.Contains(yml, want) {
			t.Fatalf("rendered custom-exit config missing %q:\n%s", want, yml)
		}
	}
	idx := strings.Index(yml, `name: "Custom Exit"`)
	if idx < 0 || !strings.Contains(yml[idx:], `dialer-proxy: "WG WARP"`) {
		t.Fatalf("custom exit is not chained through the WARP base:\n%s", yml)
	}
}

func TestSettingsCustomExitMutualExclusivityAndApply(t *testing.T) {
	s := defaultSettings()
	s.ConnMode = "warp"
	s.CustomExit = true
	s.CustomExitURL = "  http://user:pass@198.51.100.7:8080  "
	s.Psiphon = true
	s.OpenVPN = true
	s.Proton = true
	s.normalize()
	if !s.CustomExit || s.Psiphon || s.OpenVPN || s.Proton || s.IPFamily != famV4 {
		t.Fatalf("unexpected normalized custom-exit settings: %+v", s)
	}
	if s.CustomExitURL != "http://user:pass@198.51.100.7:8080" {
		t.Fatalf("CustomExitURL = %q", s.CustomExitURL)
	}
	o := defaultConnectOptions(protoWG, false, false)
	s.apply(&o)
	if !o.customExitMode || o.customExitURL != s.CustomExitURL {
		t.Fatalf("custom exit not applied to options: mode=%v url=%q", o.customExitMode, o.customExitURL)
	}
}

func TestSettingsSubscriptionModeDisablesCustomExit(t *testing.T) {
	s := defaultSettings()
	s.ConnMode = "subscription"
	s.CustomExit = true
	s.CustomExitURL = "socks5://user:pass@198.51.100.7:1080"
	s.normalize()
	if s.CustomExit {
		t.Fatalf("subscription mode must not keep custom exit enabled: %+v", s)
	}
}

func TestCustomExitSessionLabelAndRedactedRelay(t *testing.T) {
	s := clientState{CustomExitMode: true, CustomExitProxy: "socks5://198.51.100.7:1080", Proto: protoWG}
	if !strings.Contains(s.sessionLabel(), "CustomExit") {
		t.Fatalf("sessionLabel = %q", s.sessionLabel())
	}
	if relayRow(s) != "socks5://198.51.100.7:1080" {
		t.Fatalf("relayRow = %q", relayRow(s))
	}
}
