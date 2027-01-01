package core

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseMacNetworkServices(t *testing.T) {
	raw := `An asterisk (*) denotes that a network service is disabled.
Wi-Fi
*Thunderbolt Bridge
USB 10/100/1000 LAN
Tailscale Tunnel
iPhone USB
`
	got := parseMacNetworkServices(raw)
	want := []string{"Wi-Fi", "USB 10/100/1000 LAN", "iPhone USB"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseMacProxyOutput(t *testing.T) {
	raw := `Enabled: Yes
Server: 127.0.0.1
Port: 7890
Authenticated Proxy Enabled: 0
`
	got := parseMacProxyOutput(raw)
	if !got.Enabled || got.Server != "127.0.0.1" || got.Port != 7890 {
		t.Fatalf("unexpected parse: %+v", got)
	}
	off := parseMacProxyOutput("Enabled: No\nServer: \nPort: 0\n")
	if off.Enabled || off.Server != "" || off.Port != 0 {
		t.Fatalf("unexpected off parse: %+v", off)
	}
}

func TestParseMacDNSServers(t *testing.T) {
	static, srvs := parseMacDNSServers("There aren't any DNS Servers set on Wi-Fi.\n")
	if static || len(srvs) != 0 {
		t.Fatalf("expected dhcp empty, got static=%v srvs=%v", static, srvs)
	}
	static, srvs = parseMacDNSServers("8.8.8.8\n1.1.1.1\n")
	if !static || !reflect.DeepEqual(srvs, []string{"8.8.8.8", "1.1.1.1"}) {
		t.Fatalf("got static=%v srvs=%v", static, srvs)
	}
}

func TestParseMacScutilIPv6DNS(t *testing.T) {
	raw := `resolver #1
  nameserver[0] : 198.18.0.2
  nameserver[1] : fdfe:dcba:9876::2
  nameserver[2] : 2001:4860:4860::8888
  nameserver[3] : fe80::1%en0
  nameserver[4] : ::1
  nameserver[5] : 2001:4860:4860::8888
`
	got := parseMacScutilIPv6DNS(raw)
	want := []string{"2001:4860:4860::8888"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestBuildSetProxyShellScriptForServicesIncludesBypass(t *testing.T) {
	script := buildSetProxyShellScriptForServices([]string{"Wi-Fi", "Bob's LAN"}, 7890)
	if script == "" {
		t.Fatal("expected non-empty script")
	}
	for _, want := range []string{
		"/usr/sbin/networksetup -setwebproxy 'Wi-Fi' 127.0.0.1 7890",
		"/usr/sbin/networksetup -setsecurewebproxy 'Wi-Fi' 127.0.0.1 7890",
		"/usr/sbin/networksetup -setsocksfirewallproxy 'Wi-Fi' 127.0.0.1 7890",
		"/usr/sbin/networksetup -setproxybypassdomains 'Wi-Fi' '127.0.0.1' 'localhost' '*.local'",
		"/usr/sbin/networksetup -setwebproxy 'Bob'\\''s LAN' 127.0.0.1 7890",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
}

func TestBuildRestoreProxyShellScript(t *testing.T) {
	svcSnaps := map[string]macServiceProxySnapshot{
		"Wi-Fi": {
			Web:    macProxyEntry{Enabled: true, Server: "10.0.0.2", Port: 8080},
			Bypass: []string{"*.corp", "127.0.0.1"},
		},
		"USB LAN": {
			Bypass: nil,
		},
	}
	script := buildRestoreProxyShellScript(nil, svcSnaps)
	for _, want := range []string{
		"/usr/sbin/networksetup -setwebproxy 'Wi-Fi' '10.0.0.2' 8080",
		"/usr/sbin/networksetup -setwebproxystate 'Wi-Fi' on",
		"/usr/sbin/networksetup -setsecurewebproxystate 'Wi-Fi' off",
		"/usr/sbin/networksetup -setsocksfirewallproxystate 'Wi-Fi' off",
		"/usr/sbin/networksetup -setproxybypassdomains 'Wi-Fi' '*.corp' '127.0.0.1'",
		"/usr/sbin/networksetup -setproxybypassdomains 'USB LAN' Empty",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("restore script missing %q:\n%s", want, script)
		}
	}

	clearScript := buildRestoreProxyShellScript([]string{"Wi-Fi"}, nil)
	for _, want := range []string{
		"/usr/sbin/networksetup -setwebproxystate 'Wi-Fi' off",
		"/usr/sbin/networksetup -setsecurewebproxystate 'Wi-Fi' off",
		"/usr/sbin/networksetup -setsocksfirewallproxystate 'Wi-Fi' off",
	} {
		if !strings.Contains(clearScript, want) {
			t.Fatalf("clear script missing %q:\n%s", want, clearScript)
		}
	}
}
