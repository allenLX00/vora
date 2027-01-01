package core

import (
	"bytes"
	"encoding/xml"
	"strings"
)

// WintunDevice describes one Wintun network adapter returned by pnputil.
type WintunDevice struct {
	InstanceID  string
	Description string
	Status      string
	ConnName    string
}

// IsOwnTunName reports whether an adapter connection name belongs to XEHN.
// Only XEHN's own adapters ("XEHN" or "XEHN-*") may ever be auto-removed;
// third-party adapters (Clash, Mihomo, WireGuard, Tailscale, etc.) are left untouched.
func IsOwnTunName(name string) bool {
	u := strings.ToUpper(strings.TrimSpace(name))
	return u == "XEHN" || strings.HasPrefix(u, "XEHN-")
}

// Ours reports whether this WintunDevice belongs to XEHN.
func (d WintunDevice) Ours() bool {
	return IsOwnTunName(d.ConnName)
}

func isWintunInstanceID(id string) bool {
	u := strings.ToUpper(strings.TrimSpace(id))
	return strings.HasPrefix(u, `ROOT\WINTUN\`) || strings.HasPrefix(u, `SWD\WINTUN\`)
}

// sanitizePnputilXML strips any UTF-8 BOM, localized preamble lines before the
// root XML element, and invalid control characters before XML decoding.
func sanitizePnputilXML(raw []byte) []byte {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if idx := bytes.Index(raw, []byte("<?xml")); idx >= 0 {
		raw = raw[idx:]
	} else if idx := bytes.Index(raw, []byte("<")); idx >= 0 {
		raw = raw[idx:]
	}
	out := make([]byte, 0, len(raw))
	for _, b := range raw {
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
			continue
		}
		out = append(out, b)
	}
	return out
}

type pnputilXML struct {
	Devices []pnputilDeviceXML `xml:"Device"`
}

type pnputilDeviceXML struct {
	InstanceIdAttr string `xml:"InstanceId,attr"`
	InstanceIdElem string `xml:"InstanceId"`
	Description    string `xml:"DeviceDescription"`
	Status         string `xml:"Status"`
}

func parseWintunDevices(xmlData []byte) ([]WintunDevice, error) {
	clean := sanitizePnputilXML(xmlData)
	if len(bytes.TrimSpace(clean)) == 0 {
		return nil, nil
	}
	var doc pnputilXML
	if err := xml.Unmarshal(clean, &doc); err != nil {
		return nil, err
	}
	var out []WintunDevice
	for _, d := range doc.Devices {
		id := strings.TrimSpace(d.InstanceIdAttr)
		if id == "" {
			id = strings.TrimSpace(d.InstanceIdElem)
		}
		desc := strings.TrimSpace(d.Description)
		if !isWintunInstanceID(id) {
			continue
		}
		out = append(out, WintunDevice{
			InstanceID:  id,
			Description: desc,
			Status:      strings.TrimSpace(d.Status),
		})
	}
	return out, nil
}

func cleanStaleWintun(devices []WintunDevice, ownOnly bool, removeFn func(string) error) ([]WintunDevice, []error) {
	var removed []WintunDevice
	var errs []error
	for _, d := range devices {
		if !strings.EqualFold(strings.TrimSpace(d.Status), "Disconnected") {
			continue
		}
		if ownOnly && !d.Ours() {
			continue
		}
		if err := removeFn(d.InstanceID); err != nil {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, d)
	}
	return removed, errs
}
