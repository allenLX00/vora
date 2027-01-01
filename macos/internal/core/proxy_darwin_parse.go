package core

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
)

const networksetupBin = "/usr/sbin/networksetup"

var macBypassDefaults = []string{
	"127.0.0.1",
	"localhost",
	"*.local",
	"*.lan",
	"*.home",
	"*.home.arpa",
	"*.localdomain",
	"*.intranet",
	"*.corp",
	"*.internal",
	"*.ts.net",
	"169.254/16",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
}

type macServiceProxySnapshot struct {
	Web       macProxyEntry `json:"web"`
	SecureWeb macProxyEntry `json:"secure_web"`
	SOCKS     macProxyEntry `json:"socks"`
	Bypass    []string      `json:"bypass,omitempty"`
}

type macProxyEntry struct {
	Enabled bool   `json:"enabled"`
	Server  string `json:"server,omitempty"`
	Port    int    `json:"port,omitempty"`
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func buildBypassCommandArgs(svc string, domains []string) string {
	q := shellQuote(svc)
	if len(domains) == 0 {
		return fmt.Sprintf("%s -setproxybypassdomains %s Empty", networksetupBin, q)
	}
	quoted := make([]string, len(domains))
	for i, d := range domains {
		quoted[i] = shellQuote(d)
	}
	return fmt.Sprintf("%s -setproxybypassdomains %s %s", networksetupBin, q, strings.Join(quoted, " "))
}

func buildSetProxyShellScriptForServices(services []string, port int) string {
	if port <= 0 || port > 65535 || len(services) == 0 {
		return ""
	}
	var cmds []string
	for _, svc := range services {
		q := shellQuote(svc)
		cmds = append(cmds,
			fmt.Sprintf("%s -setwebproxy %s 127.0.0.1 %d", networksetupBin, q, port),
			fmt.Sprintf("%s -setwebproxystate %s on", networksetupBin, q),
			fmt.Sprintf("%s -setsecurewebproxy %s 127.0.0.1 %d", networksetupBin, q, port),
			fmt.Sprintf("%s -setsecurewebproxystate %s on", networksetupBin, q),
			fmt.Sprintf("%s -setsocksfirewallproxy %s 127.0.0.1 %d", networksetupBin, q, port),
			fmt.Sprintf("%s -setsocksfirewallproxystate %s on", networksetupBin, q),
			buildBypassCommandArgs(svc, macBypassDefaults),
		)
	}
	return strings.Join(cmds, " && ")
}

func buildRestoreProxyShellScript(services []string, svcSnaps map[string]macServiceProxySnapshot) string {
	if len(svcSnaps) == 0 {
		if len(services) == 0 {
			return ""
		}
		var cmds []string
		for _, svc := range services {
			q := shellQuote(svc)
			cmds = append(cmds,
				fmt.Sprintf("%s -setwebproxystate %s off", networksetupBin, q),
				fmt.Sprintf("%s -setsecurewebproxystate %s off", networksetupBin, q),
				fmt.Sprintf("%s -setsocksfirewallproxystate %s off", networksetupBin, q),
			)
		}
		return strings.Join(cmds, " && ")
	}
	svcs := make([]string, 0, len(svcSnaps))
	for svc := range svcSnaps {
		svcs = append(svcs, svc)
	}
	sort.Strings(svcs)
	var cmds []string
	for _, svc := range svcs {
		prev := svcSnaps[svc]
		q := shellQuote(svc)
		addRestore := func(setFlag, stateFlag string, e macProxyEntry) {
			if e.Enabled && e.Server != "" && e.Port > 0 {
				cmds = append(cmds,
					fmt.Sprintf("%s %s %s %s %d", networksetupBin, setFlag, q, shellQuote(e.Server), e.Port),
					fmt.Sprintf("%s %s %s on", networksetupBin, stateFlag, q),
				)
			} else {
				cmds = append(cmds, fmt.Sprintf("%s %s %s off", networksetupBin, stateFlag, q))
			}
		}
		addRestore("-setwebproxy", "-setwebproxystate", prev.Web)
		addRestore("-setsecurewebproxy", "-setsecurewebproxystate", prev.SecureWeb)
		addRestore("-setsocksfirewallproxy", "-setsocksfirewallproxystate", prev.SOCKS)
		cmds = append(cmds, buildBypassCommandArgs(svc, prev.Bypass))
	}
	return strings.Join(cmds, " && ")
}

func parseMacNetworkServices(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "An asterisk (*)") {
			continue
		}
		if strings.HasPrefix(s, "*") {
			continue
		}
		low := strings.ToLower(s)
		if strings.Contains(low, "utun") ||
			strings.Contains(low, "wireguard") ||
			strings.Contains(low, "tailscale") ||
			strings.Contains(low, "zerotier") ||
			strings.Contains(low, "xehn") {
			continue
		}
		out = append(out, s)
	}
	return out
}

func parseMacProxyOutput(raw string) macProxyEntry {
	var e macProxyEntry
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(strings.TrimSuffix(v, "\r"))
		switch key {
		case "enabled":
			e.Enabled = strings.EqualFold(val, "yes") || strings.EqualFold(val, "true") || val == "1"
		case "server":
			e.Server = val
		case "port":
			if p, err := strconv.Atoi(val); err == nil && p > 0 {
				e.Port = p
			}
		}
	}
	return e
}

func parseMacBypassDomains(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if s == "" || strings.Contains(strings.ToLower(s), "there aren't any") {
			continue
		}
		out = append(out, s)
	}
	return out
}

func parseMacDNSServers(raw string) (static bool, servers []string) {
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if s == "" {
			continue
		}
		if strings.Contains(strings.ToLower(s), "there aren't any") {
			return false, nil
		}
		if addr, err := netip.ParseAddr(s); err == nil {
			servers = append(servers, addr.String())
		}
	}
	return len(servers) > 0, servers
}

func parseMacScutilIPv6DNS(raw string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if !strings.HasPrefix(s, "nameserver[") {
			continue
		}
		_, rhs, ok := strings.Cut(s, ":")
		if !ok {
			continue
		}
		addrStr := strings.TrimSpace(rhs)
		if idx := strings.IndexByte(addrStr, '%'); idx >= 0 {
			addrStr = addrStr[:idx]
		}
		addr, err := netip.ParseAddr(addrStr)
		if err != nil || !addr.Is6() {
			continue
		}
		if addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.String() == TunDNSv6 {
			continue
		}
		norm := addr.String()
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

func parseMacServiceHasActiveIP(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(strings.TrimSuffix(v, "\r"))
		if key == "ip address" || key == "ipv6 ip address" {
			if addr, err := netip.ParseAddr(val); err == nil && !addr.IsUnspecified() && !addr.IsLinkLocalUnicast() {
				return true
			}
		}
	}
	return false
}
