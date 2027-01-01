package main

import (
	"strings"
	"testing"
)

func TestFormatCustomRuleSyntax(t *testing.T) {
	cases := []struct {
		raw      string
		target   string
		wantRule string
		wantProc bool
	}{
		{"example.com", "WARP", "DOMAIN-SUFFIX,example.com,WARP", false},
		{"*.google.com", "WARP", "DOMAIN-SUFFIX,google.com,WARP", false},
		{".corp.example", "DIRECT", "DOMAIN-SUFFIX,corp.example,DIRECT", false},
		{"app:Antigravity.exe", "WARP", "PROCESS-NAME,Antigravity.exe,WARP", true},
		{"proc:WeChat.exe", "DIRECT", "PROCESS-NAME,WeChat.exe,DIRECT", true},
		{"keyword:gemini", "WARP", "DOMAIN-KEYWORD,gemini,WARP", false},
		{"full:api.example.com", "WARP", "DOMAIN,api.example.com,WARP", false},
		{"domain:oa.corp.cn", "DIRECT", "DOMAIN,oa.corp.cn,DIRECT", false},
		{"10.20.0.0/16", "DIRECT", "IP-CIDR,10.20.0.0/16,DIRECT,no-resolve", false},
		{"192.168.50.10", "DIRECT", "IP-CIDR,192.168.50.10/32,DIRECT,no-resolve", false},
		{"PROCESS-NAME,Cursor.exe", "WARP", "PROCESS-NAME,Cursor.exe,WARP", true},
		{"DOMAIN-KEYWORD,antigravity", "WARP", "DOMAIN-KEYWORD,antigravity,WARP", false},
		{"GEOSITE,openai", "WARP", "GEOSITE,openai,WARP", false},
	}
	for _, tc := range cases {
		gotRule, gotProc := formatCustomRule(tc.raw, tc.target)
		if gotRule != tc.wantRule || gotProc != tc.wantProc {
			t.Errorf("formatCustomRule(%q, %q) = (%q, %v), want (%q, %v)",
				tc.raw, tc.target, gotRule, gotProc, tc.wantRule, tc.wantProc)
		}
	}
}

func TestRenderBlacklistWithBuiltinServicesAndDirectDNS(t *testing.T) {
	opts := options{
		mixedPort:    7890,
		apiPort:      9090,
		mtu:          1280,
		dnsLeak:      true,
		proxyMode:    modeBlacklist,
		proxyBuiltin: true,
		domainProxy:  []string{"app:Antigravity.exe", "custom-ai.example"},
		tuningsOK:    true,
	}
	b, err := renderClientConfig(opts,
		cachedEndpoint{Endpoint: "162.159.192.1:2408"},
		protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig: %v", err)
	}
	cfg := string(b)
	for _, want := range []string{
		"find-process-mode: strict",
		"use-system-hosts: true",
		"direct-nameserver:",
		"direct-nameserver-follow-policy: true",
		`"+.corp": system`,
		`"+.internal": system`,
		`"+.gemini.google.com": "https://8.8.8.8/dns-query"`,
		`"+.antigravity.google": "https://8.8.8.8/dns-query"`,
		`"+.custom-ai.example": "https://8.8.8.8/dns-query"`,
		"PROCESS-NAME,Antigravity.exe,WARP",
		"DOMAIN-SUFFIX,gemini.google.com,WARP",
		"DOMAIN-SUFFIX,antigravity.google,WARP",
		"DOMAIN-SUFFIX,corp,DIRECT",
		"IP-CIDR,169.254.0.0/16,DIRECT,no-resolve",
		"  - MATCH,DIRECT",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("blacklist+builtin config missing %q\n%s", want, cfg)
		}
	}
}

func TestRenderBypassIncludesDomesticOfficeDirect(t *testing.T) {
	opts := options{
		mixedPort:    7890,
		apiPort:      9090,
		mtu:          1280,
		dnsLeak:      true,
		proxyMode:    modeBypass,
		proxyBuiltin: true,
		tunMode:      true,
	}
	b, err := renderClientConfig(opts,
		cachedEndpoint{Endpoint: "162.159.192.1:2408"},
		protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig: %v", err)
	}
	cfg := string(b)
	for _, want := range []string{
		"DOMAIN-SUFFIX,work.weixin.qq.com,DIRECT",
		"DOMAIN-SUFFIX,qq.com,DIRECT",
		"DOMAIN-SUFFIX,dingtalk.com,DIRECT",
		"DOMAIN-SUFFIX,feishu.cn,DIRECT",
		"DOMAIN-SUFFIX,gemini.google.com,WARP",
		"DOMAIN-SUFFIX,antigravity.google,WARP",
		"route-exclude-address:",
		"    - 192.168.0.0/16",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("bypass config missing %q\n%s", want, cfg)
		}
	}
}
