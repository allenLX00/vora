//go:build darwin

package core

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	TunDNSv4 = "198.18.0.2"
	TunDNSv6 = "fdfe:dcba:9876::2"
)

type DNSGuardSnapshot struct {
	Adapters []DNSGuardAdapter `json:"adapters"`
}

type DNSGuardAdapter struct {
	Alias     string   `json:"alias"`
	Static    bool     `json:"static"`
	Servers   []string `json:"servers,omitempty"`
	V6Guarded bool     `json:"v6_guarded,omitempty"`
	V6Static  bool     `json:"v6_static,omitempty"`
	V6Servers []string `json:"v6_servers,omitempty"`
}

func flushMacDNS() {
	_ = exec.Command("/usr/bin/dscacheutil", "-flushcache").Run()
	_ = exec.Command("/usr/bin/killall", "-HUP", "mDNSResponder").Run()
}

func GuardSystemDNS(snapshotPath string, guardV6 bool) (*DNSGuardSnapshot, error) {
	services, err := targetMacServices()
	if err != nil {
		return nil, err
	}
	snap := &DNSGuardSnapshot{Adapters: make([]DNSGuardAdapter, 0, len(services))}
	for _, svc := range services {
		out, derr := runNetworksetup("-getdnsservers", svc)
		if derr != nil {
			continue
		}
		static, servers := parseMacDNSServers(out)
		var v4, v6 []string
		for _, srv := range servers {
			addr, err := netip.ParseAddr(srv)
			if err != nil {
				continue
			}
			if addr.Is6() {
				v6 = append(v6, addr.String())
			} else {
				v4 = append(v4, addr.String())
			}
		}
		snap.Adapters = append(snap.Adapters, DNSGuardAdapter{
			Alias:     svc,
			Static:    static && len(v4) > 0,
			Servers:   v4,
			V6Guarded: guardV6,
			V6Static:  static && len(v6) > 0,
			V6Servers: v6,
		})
	}
	if err := os.MkdirAll(filepath.Dir(snapshotPath), 0o755); err != nil {
		return nil, err
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, err
	}
	tmp := snapshotPath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, snapshotPath); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}

	var firstErr error
	for _, a := range snap.Adapters {
		args := []string{"-setdnsservers", a.Alias, TunDNSv4}
		if guardV6 {
			args = append(args, TunDNSv6)
		}
		if out, serr := runNetworksetup(args...); serr != nil && firstErr == nil {
			firstErr = fmt.Errorf("core: setdnsservers %s: %w (%s)", a.Alias, serr, strings.TrimSpace(out))
		}
	}
	if firstErr != nil {
		_ = RestoreSystemDNS(snapshotPath)
		return nil, firstErr
	}
	flushMacDNS()
	return snap, nil
}

func RestoreSystemDNS(snapshotPath string) error {
	raw, err := os.ReadFile(snapshotPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var snap DNSGuardSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		_ = os.Remove(snapshotPath)
		return err
	}
	var firstErr error
	for _, a := range snap.Adapters {
		var args []string
		var all []string
		if a.Static && len(a.Servers) > 0 {
			all = append(all, a.Servers...)
		}
		if a.V6Static && len(a.V6Servers) > 0 {
			all = append(all, a.V6Servers...)
		}
		if len(all) == 0 {
			args = []string{"-setdnsservers", a.Alias, "Empty"}
		} else {
			args = append([]string{"-setdnsservers", a.Alias}, all...)
		}
		if out, serr := runNetworksetup(args...); serr != nil && firstErr == nil {
			firstErr = fmt.Errorf("core: restore dns %s: %w (%s)", a.Alias, serr, strings.TrimSpace(out))
		}
	}
	flushMacDNS()
	if firstErr == nil {
		_ = os.Remove(snapshotPath)
	}
	return firstErr
}

func LeakyIPv6Resolvers() []string {
	out, err := exec.Command("/usr/sbin/scutil", "--dns").Output()
	if err != nil {
		return nil
	}
	return parseMacScutilIPv6DNS(string(out))
}
