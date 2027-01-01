//go:build windows

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	TunDNSv4 = "198.18.0.2"
	TunDNSv6 = "fdfe:dcba:9876::2"
)

// DNSGuardSnapshot stores pre-guard DNS settings for each UP physical adapter
// so disconnect, crash recovery, or daemon teardown can restore the host cleanly.
type DNSGuardSnapshot struct {
	Adapters []DNSGuardAdapter `json:"adapters"`
}

// DNSGuardAdapter records one physical interface's original IPv4 and IPv6 DNS state.
type DNSGuardAdapter struct {
	Alias     string   `json:"alias"`
	Static    bool     `json:"static"`
	Servers   []string `json:"servers,omitempty"`
	V6Guarded bool     `json:"v6_guarded,omitempty"`
	V6Static  bool     `json:"v6_static,omitempty"`
	V6Servers []string `json:"v6_servers,omitempty"`
}

type upAdapter struct {
	alias     string
	guid      string
	liveV6DNS []string
}

func isWindowsSiteLocalDNSv6(ip netip.Addr) bool {
	if !ip.Is6() {
		return false
	}
	b := ip.As16()
	// fec0:0:0:ffff::/64 (Windows default stateless site-local DNS placeholders)
	return b[0] == 0xfe && b[1] == 0xc0 && b[2] == 0 && b[3] == 0 && b[4] == 0 && b[5] == 0 && b[6] == 0xff && b[7] == 0xff
}

func listUpAdapters() ([]upAdapter, error) {
	const flags = windows.GAA_FLAG_INCLUDE_PREFIX
	var size uint32 = 16 * 1024
	var buf []byte
	for tries := 0; tries < 4; tries++ {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			return nil, fmt.Errorf("GetAdaptersAddresses: %w", err)
		}
	}
	var out []upAdapter
	for aa := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); aa != nil; aa = aa.Next {
		if aa.OperStatus != windows.IfOperStatusUp {
			continue
		}
		if aa.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK || aa.IfType == windows.IF_TYPE_TUNNEL {
			continue
		}
		alias := strings.TrimSpace(windows.UTF16PtrToString(aa.FriendlyName))
		if alias == "" || IsOwnTunName(alias) {
			continue
		}
		desc := strings.ToLower(windows.UTF16PtrToString(aa.Description))
		if strings.Contains(desc, "wintun") || strings.Contains(strings.ToLower(alias), "wintun") {
			continue
		}
		guid := strings.TrimSpace(windows.BytePtrToString(aa.AdapterName))
		var v6DNS []string
		seenV6 := map[string]bool{}
		for d := aa.FirstDnsServerAddress; d != nil; d = d.Next {
			ip := d.Address.IP()
			if ip == nil {
				continue
			}
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			if !addr.Is6() || addr.IsLoopback() || addr.IsUnspecified() || isWindowsSiteLocalDNSv6(addr) {
				continue
			}
			s := addr.String()
			if !seenV6[s] {
				seenV6[s] = true
				v6DNS = append(v6DNS, s)
			}
		}
		out = append(out, upAdapter{
			alias:     alias,
			guid:      guid,
			liveV6DNS: v6DNS,
		})
	}
	return out, nil
}

func readRegistryDNS(service, guid string) (bool, []string) {
	if guid == "" {
		return false, nil
	}
	path := `SYSTEM\CurrentControlSet\Services\` + service + `\Parameters\Interfaces\` + guid
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return false, nil
	}
	defer k.Close()
	raw, _, err := k.GetStringValue("NameServer")
	if err != nil {
		return false, nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false, nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	})
	var servers []string
	for _, p := range parts {
		if p != "" {
			servers = append(servers, p)
		}
	}
	if len(servers) == 0 {
		return false, nil
	}
	return true, servers
}

func setAdapterDNSFamily(family, alias string, servers []string) error {
	if len(servers) == 0 {
		return resetAdapterDNSFamily(family, alias)
	}
	out, err := hiddenCmd("netsh", "interface", family, "set", "dnsservers",
		"name="+alias, "source=static", "address="+servers[0], "validate=no").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	for i := 1; i < len(servers); i++ {
		_ = hiddenCmd("netsh", "interface", family, "add", "dnsservers",
			"name="+alias, "address="+servers[i], fmt.Sprintf("index=%d", i+1), "validate=no").Run()
	}
	return nil
}

func resetAdapterDNSFamily(family, alias string) error {
	out, err := hiddenCmd("netsh", "interface", family, "set", "dnsservers",
		"name="+alias, "source=dhcp").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func flushDNS() {
	_ = hiddenCmd("ipconfig", "/flushdns").Run()
}

// GuardSystemDNS snapshots physical UP adapters' IPv4 and IPv6 DNS settings to
// snapPath before pointing them at the TUN link-local resolvers (198.18.0.2 /
// fdfe:dcba:9876::2), closing the Windows IP_UNICAST_IF DNS leak vector.
func GuardSystemDNS(snapPath string, guardV6 bool) (*DNSGuardSnapshot, error) {
	adapters, err := listUpAdapters()
	if err != nil {
		return nil, fmt.Errorf("enumerate adapters: %w", err)
	}
	snap := &DNSGuardSnapshot{Adapters: make([]DNSGuardAdapter, 0, len(adapters))}
	for _, a := range adapters {
		v4Static, v4Servers := readRegistryDNS("Tcpip", a.guid)
		v6Static, v6Servers := readRegistryDNS("Tcpip6", a.guid)
		needV6 := guardV6 || v6Static || len(a.liveV6DNS) > 0
		snap.Adapters = append(snap.Adapters, DNSGuardAdapter{
			Alias:     a.alias,
			Static:    v4Static,
			Servers:   v4Servers,
			V6Guarded: needV6,
			V6Static:  v6Static,
			V6Servers: v6Servers,
		})
	}
	if err := os.MkdirAll(filepath.Dir(snapPath), 0o755); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(snapPath, data, 0o600); err != nil {
		return nil, fmt.Errorf("write %s: %w", snapPath, err)
	}
	if len(snap.Adapters) == 0 {
		return snap, nil
	}

	applied := 0
	var errs []error
	for _, a := range snap.Adapters {
		if err := setAdapterDNSFamily("ipv4", a.Alias, []string{TunDNSv4}); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.Alias, err))
			continue
		}
		applied++
		if a.V6Guarded {
			if err := setAdapterDNSFamily("ipv6", a.Alias, []string{TunDNSv6}); err != nil {
				errs = append(errs, fmt.Errorf("%s (IPv6): %w", a.Alias, err))
			}
		}
	}
	flushDNS()
	if applied == 0 {
		_ = RestoreSystemDNS(snapPath)
		return nil, errors.Join(errs...)
	}
	return snap, nil
}

// RestoreSystemDNS restores every adapter recorded in snapPath and deletes the
// snapshot file once restoration succeeds.
func RestoreSystemDNS(snapPath string) error {
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var snap DNSGuardSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		_ = os.Remove(snapPath)
		return fmt.Errorf("parse %s: %w", snapPath, err)
	}
	var errs []error
	for _, a := range snap.Adapters {
		if a.Alias == "" {
			continue
		}
		var r4 error
		if a.Static && len(a.Servers) > 0 {
			r4 = setAdapterDNSFamily("ipv4", a.Alias, a.Servers)
		} else {
			r4 = resetAdapterDNSFamily("ipv4", a.Alias)
		}
		if r4 != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.Alias, r4))
		}
		if a.V6Guarded {
			var r6 error
			if a.V6Static && len(a.V6Servers) > 0 {
				r6 = setAdapterDNSFamily("ipv6", a.Alias, a.V6Servers)
			} else {
				r6 = resetAdapterDNSFamily("ipv6", a.Alias)
			}
			if r6 != nil {
				errs = append(errs, fmt.Errorf("%s (IPv6): %w", a.Alias, r6))
			}
		}
	}
	flushDNS()
	if len(errs) == 0 {
		_ = os.Remove(snapPath)
		return nil
	}
	return errors.Join(errs...)
}

// LeakyIPv6Resolvers returns any non-link-local IPv6 DNS servers active on
// UP physical adapters other than TunDNSv6.
func LeakyIPv6Resolvers() []string {
	adapters, err := listUpAdapters()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, a := range adapters {
		for _, ip := range a.liveV6DNS {
			if ip == TunDNSv6 || seen[ip] {
				continue
			}
			seen[ip] = true
			out = append(out, ip)
		}
	}
	return out
}
