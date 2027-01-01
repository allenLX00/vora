//go:build darwin

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// ProxySnapshot holds the pre-change macOS networksetup proxy configuration
// per network service so UnsetSystemProxy restores the exact prior state.
type ProxySnapshot struct {
	Services map[string]macServiceProxySnapshot `json:"services,omitempty"`
}

func runNetworksetup(args ...string) (string, error) {
	out, err := exec.Command(networksetupBin, args...).CombinedOutput()
	return string(out), err
}

func targetMacServices() ([]string, error) {
	out, err := runNetworksetup("-listallnetworkservices")
	if err != nil {
		return nil, fmt.Errorf("core: listallnetworkservices: %w (%s)", err, strings.TrimSpace(out))
	}
	all := parseMacNetworkServices(out)
	if len(all) == 0 {
		return nil, errors.New("core: no enabled macOS network services found")
	}
	var active []string
	var fallback []string
	for _, svc := range all {
		info, ierr := runNetworksetup("-getinfo", svc)
		if ierr == nil && parseMacServiceHasActiveIP(info) {
			active = append(active, svc)
			continue
		}
		low := strings.ToLower(svc)
		if strings.Contains(low, "wi-fi") ||
			strings.Contains(low, "wifi") ||
			strings.Contains(low, "ethernet") ||
			strings.Contains(low, "lan") ||
			strings.Contains(low, "usb") ||
			strings.Contains(low, "thunderbolt") {
			fallback = append(fallback, svc)
		}
	}
	if len(active) > 0 {
		return active, nil
	}
	if len(fallback) > 0 {
		return fallback, nil
	}
	return all, nil
}

func snapshotServiceProxy(svc string) macServiceProxySnapshot {
	var snap macServiceProxySnapshot
	if out, err := runNetworksetup("-getwebproxy", svc); err == nil {
		snap.Web = parseMacProxyOutput(out)
	}
	if out, err := runNetworksetup("-getsecurewebproxy", svc); err == nil {
		snap.SecureWeb = parseMacProxyOutput(out)
	}
	if out, err := runNetworksetup("-getsocksfirewallproxy", svc); err == nil {
		snap.SOCKS = parseMacProxyOutput(out)
	}
	if out, err := runNetworksetup("-getproxybypassdomains", svc); err == nil {
		snap.Bypass = parseMacBypassDomains(out)
	}
	return snap
}

func SetSystemProxy(port int) (*ProxySnapshot, error) {
	if port <= 0 || port > 65535 {
		return nil, fmt.Errorf("core: invalid proxy port %d", port)
	}
	services, err := targetMacServices()
	if err != nil {
		return nil, err
	}
	snap := &ProxySnapshot{
		Services: make(map[string]macServiceProxySnapshot, len(services)),
	}
	pStr := strconv.Itoa(port)
	for _, svc := range services {
		snap.Services[svc] = snapshotServiceProxy(svc)
	}
	var firstErr error
	for _, svc := range services {
		cmds := [][]string{
			{"-setwebproxy", svc, "127.0.0.1", pStr},
			{"-setwebproxystate", svc, "on"},
			{"-setsecurewebproxy", svc, "127.0.0.1", pStr},
			{"-setsecurewebproxystate", svc, "on"},
			{"-setsocksfirewallproxy", svc, "127.0.0.1", pStr},
			{"-setsocksfirewallproxystate", svc, "on"},
			append([]string{"-setproxybypassdomains", svc}, macBypassDefaults...),
		}
		for _, args := range cmds {
			if out, cerr := runNetworksetup(args...); cerr != nil && firstErr == nil {
				firstErr = fmt.Errorf("core: networksetup %s: %w (%s)", strings.Join(args, " "), cerr, strings.TrimSpace(out))
			}
		}
	}
	if firstErr != nil {
		return snap, firstErr
	}
	return snap, nil
}

func restoreOneEntry(setFlag, stateFlag, svc string, e macProxyEntry) error {
	if e.Enabled && e.Server != "" && e.Port > 0 {
		if out, err := runNetworksetup(setFlag, svc, e.Server, strconv.Itoa(e.Port)); err != nil {
			return fmt.Errorf("networksetup %s: %w (%s)", setFlag, err, strings.TrimSpace(out))
		}
		if out, err := runNetworksetup(stateFlag, svc, "on"); err != nil {
			return fmt.Errorf("networksetup %s: %w (%s)", stateFlag, err, strings.TrimSpace(out))
		}
		return nil
	}
	if out, err := runNetworksetup(stateFlag, svc, "off"); err != nil {
		return fmt.Errorf("networksetup %s: %w (%s)", stateFlag, err, strings.TrimSpace(out))
	}
	return nil
}

func UnsetSystemProxy(snap *ProxySnapshot) error {
	if snap == nil || len(snap.Services) == 0 {
		return ClearSystemProxy()
	}
	var firstErr error
	for svc, prev := range snap.Services {
		if err := restoreOneEntry("-setwebproxy", "-setwebproxystate", svc, prev.Web); err != nil && firstErr == nil {
			firstErr = err
		}
		if err := restoreOneEntry("-setsecurewebproxy", "-setsecurewebproxystate", svc, prev.SecureWeb); err != nil && firstErr == nil {
			firstErr = err
		}
		if err := restoreOneEntry("-setsocksfirewallproxy", "-setsocksfirewallproxystate", svc, prev.SOCKS); err != nil && firstErr == nil {
			firstErr = err
		}
		bypassArgs := []string{"-setproxybypassdomains", svc}
		if len(prev.Bypass) > 0 {
			bypassArgs = append(bypassArgs, prev.Bypass...)
		} else {
			bypassArgs = append(bypassArgs, "Empty")
		}
		if out, err := runNetworksetup(bypassArgs...); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("networksetup -setproxybypassdomains: %w (%s)", err, strings.TrimSpace(out))
		}
	}
	return firstErr
}

func ClearSystemProxy() error {
	out, err := runNetworksetup("-listallnetworkservices")
	if err != nil {
		return fmt.Errorf("core: listallnetworkservices: %w", err)
	}
	var firstErr error
	for _, svc := range parseMacNetworkServices(out) {
		for _, flag := range []string{"-setwebproxystate", "-setsecurewebproxystate", "-setsocksfirewallproxystate"} {
			if _, cerr := runNetworksetup(flag, svc, "off"); cerr != nil && firstErr == nil {
				firstErr = cerr
			}
		}
	}
	return firstErr
}

func isLoopbackHost(s string) bool {
	s = strings.TrimSpace(strings.ToLower(s))
	return s == "127.0.0.1" || s == "localhost" || s == "::1"
}

func SystemProxyEnabledAt(port int) bool {
	if port <= 0 {
		return false
	}
	services, err := targetMacServices()
	if err != nil {
		return false
	}
	for _, svc := range services {
		snap := snapshotServiceProxy(svc)
		if (snap.Web.Enabled && snap.Web.Port == port && isLoopbackHost(snap.Web.Server)) ||
			(snap.SecureWeb.Enabled && snap.SecureWeb.Port == port && isLoopbackHost(snap.SecureWeb.Server)) ||
			(snap.SOCKS.Enabled && snap.SOCKS.Port == port && isLoopbackHost(snap.SOCKS.Server)) {
			return true
		}
	}
	return false
}

func SystemProxyPointsElsewhere(port int) bool {
	services, err := targetMacServices()
	if err != nil {
		return false
	}
	for _, svc := range services {
		snap := snapshotServiceProxy(svc)
		for _, e := range []macProxyEntry{snap.Web, snap.SecureWeb, snap.SOCKS} {
			if e.Enabled && (e.Port != port || !isLoopbackHost(e.Server)) {
				return true
			}
		}
	}
	return false
}

func DetectProxyBlocker() string { return "" }

func IsElevated() bool { return os.Geteuid() == 0 }

func SetSystemProxyElevated(port int) error {
	script := buildSetProxyShellScript(port)
	if script == "" {
		return errors.New("core: no active network services")
	}
	return runMacAdminShell(script)
}

func RestoreSystemProxyElevated(snap *ProxySnapshot) error {
	var services []string
	var svcSnaps map[string]macServiceProxySnapshot
	if snap != nil && len(snap.Services) > 0 {
		svcSnaps = snap.Services
	} else {
		var err error
		services, err = targetMacServices()
		if err != nil {
			return err
		}
	}
	script := buildRestoreProxyShellScript(services, svcSnaps)
	if script == "" {
		return nil
	}
	return runMacAdminShell(script)
}

func RestoreSystemDNSElevated(snapPath string) error {
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		return err
	}
	var snap DNSGuardSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	var cmds []string
	for _, a := range snap.Adapters {
		q := shellQuote(a.Alias)
		var all []string
		if a.Static && len(a.Servers) > 0 {
			all = append(all, a.Servers...)
		}
		if a.V6Static && len(a.V6Servers) > 0 {
			all = append(all, a.V6Servers...)
		}
		if len(all) == 0 {
			cmds = append(cmds, fmt.Sprintf("%s -setdnsservers %s Empty", networksetupBin, q))
		} else {
			qServers := make([]string, len(all))
			for i, s := range all {
				qServers[i] = shellQuote(s)
			}
			cmds = append(cmds, fmt.Sprintf("%s -setdnsservers %s %s", networksetupBin, q, strings.Join(qServers, " ")))
		}
	}
	if len(cmds) == 0 {
		_ = os.Remove(snapPath)
		return nil
	}
	if err := runMacAdminShell(strings.Join(cmds, " && ")); err != nil {
		return err
	}
	_ = os.Remove(snapPath)
	return nil
}

func buildSetProxyShellScript(port int) string {
	services, err := targetMacServices()
	if err != nil || len(services) == 0 {
		return ""
	}
	return buildSetProxyShellScriptForServices(services, port)
}

func runMacAdminShell(script string) error {
	escaped := strings.ReplaceAll(script, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	appleScript := fmt.Sprintf(`do shell script "%s" with administrator privileges`, escaped)
	out, err := exec.Command("/usr/bin/osascript", "-e", appleScript).CombinedOutput()
	if err != nil {
		return fmt.Errorf("core: osascript: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func RunProxyHelper([]string) int { return 0 }

func EnsureLanFirewall(int, string) error { return nil }

func LanFirewallReady(int) bool { return true }

func RemoveLanFirewall(int) {}
