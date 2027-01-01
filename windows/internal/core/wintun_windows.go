//go:build windows

package core

import (
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func runPnputil(args ...string) ([]byte, error) {
	cmd := hiddenCmd("pnputil", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("pnputil %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// RemoveWintunDevice deletes one orphaned virtual adapter device node silently.
func RemoveWintunDevice(instanceID string) error {
	if strings.TrimSpace(instanceID) == "" {
		return nil
	}
	_, err := runPnputil("/remove-device", instanceID)
	return err
}

const netClassRegPath = `SYSTEM\CurrentControlSet\Control\Network\{4d36e972-e325-11ce-bfc1-08002be10318}`

func readConnectionNames() map[string]string {
	out := map[string]string{}
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, netClassRegPath, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return out
	}
	defer root.Close()
	subkeys, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return out
	}
	for _, guid := range subkeys {
		ck, err := registry.OpenKey(registry.LOCAL_MACHINE, netClassRegPath+`\`+guid+`\Connection`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		pnpID, _, err1 := ck.GetStringValue("PnpInstanceID")
		connName, _, err2 := ck.GetStringValue("Name")
		ck.Close()
		if err1 == nil && err2 == nil {
			pnpID = strings.ToUpper(strings.TrimSpace(pnpID))
			if pnpID != "" {
				out[pnpID] = strings.TrimSpace(connName)
			}
		}
	}
	return out
}

// WintunAdapters enumerates installed Wintun devices along with their Windows
// network connection names from the registry.
func WintunAdapters() ([]WintunDevice, error) {
	raw, err := runPnputil("/enum-devices", "/class", "Net", "/format", "xml")
	if err != nil {
		return nil, err
	}
	devs, err := parseWintunDevices(raw)
	if err != nil {
		return nil, err
	}
	names := readConnectionNames()
	for i := range devs {
		if name, ok := names[strings.ToUpper(devs[i].InstanceID)]; ok {
			devs[i].ConnName = name
		}
	}
	return devs, nil
}

// CleanStaleWintun removes Disconnected Wintun adapters; when ownOnly is true,
// only XEHN/XEHN-* adapters are touched.
func CleanStaleWintun(ownOnly bool) ([]WintunDevice, []error) {
	devs, err := WintunAdapters()
	if err != nil {
		return nil, []error{err}
	}
	return cleanStaleWintun(devs, ownOnly, RemoveWintunDevice)
}
