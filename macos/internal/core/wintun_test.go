package core

import "testing"

func TestIsOwnTunName(t *testing.T) {
	for _, yes := range []string{"XEHN", "xehn", "XEHN-1", " XEHN-tun "} {
		if !IsOwnTunName(yes) {
			t.Errorf("IsOwnTunName(%q) = false, want true", yes)
		}
	}
	for _, no := range []string{"", "Clash", "Mihomo", "XEHN2", "WireGuard"} {
		if IsOwnTunName(no) {
			t.Errorf("IsOwnTunName(%q) = true, want false", no)
		}
	}
}

func TestParseWintunDevices(t *testing.T) {
	raw := append([]byte{0xEF, 0xBB, 0xBF}, []byte("Microsoft PnP 实用工具\r\n"+
		"<Devices>\r\n"+
		"  <Device>\r\n"+
		"    <InstanceId>ROOT\\WINTUN\\0000</InstanceId>\r\n"+
		"    <DeviceDescription>Wintun Userspace Tunnel</DeviceDescription>\r\n"+
		"    <Status>Disconnected</Status>\r\n"+
		"  </Device>\r\n"+
		"  <Device>\r\n"+
		"    <InstanceId>SWD\\WINTUN\\0001</InstanceId>\r\n"+
		"    <DeviceDescription>Wintun Userspace Tunnel #2</DeviceDescription>\r\n"+
		"    <Status>Started</Status>\r\n"+
		"  </Device>\r\n"+
		"  <Device>\r\n"+
		"    <InstanceId>PCI\\VEN_8086&amp;DEV_100E\\0000</InstanceId>\r\n"+
		"    <DeviceDescription>Intel PRO/1000</DeviceDescription>\r\n"+
		"    <Status>Disconnected</Status>\r\n"+
		"  </Device>\r\n"+
		"</Devices>\r\n")...)

	devs, err := parseWintunDevices(raw)
	if err != nil {
		t.Fatalf("parseWintunDevices: %v", err)
	}
	if len(devs) != 2 {
		t.Fatalf("got %d devices, want 2: %+v", len(devs), devs)
	}
	if devs[0].InstanceID != `ROOT\WINTUN\0000` || devs[0].Description != "Wintun Userspace Tunnel" || devs[0].Status != "Disconnected" {
		t.Errorf("dev[0] = %+v, unexpected", devs[0])
	}
	if devs[1].InstanceID != `SWD\WINTUN\0001` || devs[1].Description != "Wintun Userspace Tunnel #2" || devs[1].Status != "Started" {
		t.Errorf("dev[1] = %+v, unexpected", devs[1])
	}
}

func TestCleanStaleWintun(t *testing.T) {
	devs := []WintunDevice{
		{InstanceID: `ROOT\WINTUN\0000`, Status: "Disconnected", ConnName: "XEHN"},
		{InstanceID: `ROOT\WINTUN\0001`, Status: "Started", ConnName: "XEHN-1"},
		{InstanceID: `SWD\WINTUN\0002`, Status: "Disconnected", ConnName: "Clash"},
	}

	var ownRemoved []string
	removed, errs := cleanStaleWintun(devs, true, func(id string) error {
		ownRemoved = append(ownRemoved, id)
		return nil
	})
	if len(errs) != 0 {
		t.Fatalf("unexpected errs: %v", errs)
	}
	if len(removed) != 1 || len(ownRemoved) != 1 || ownRemoved[0] != `ROOT\WINTUN\0000` {
		t.Fatalf("ownOnly=true removed %+v, want only ROOT\\WINTUN\\0000", ownRemoved)
	}

	var allRemoved []string
	removedAll, errsAll := cleanStaleWintun(devs, false, func(id string) error {
		allRemoved = append(allRemoved, id)
		return nil
	})
	if len(errsAll) != 0 {
		t.Fatalf("unexpected errs: %v", errsAll)
	}
	if len(removedAll) != 2 || allRemoved[0] != `ROOT\WINTUN\0000` || allRemoved[1] != `SWD\WINTUN\0002` {
		t.Fatalf("ownOnly=false removed %+v, want both Disconnected devices", allRemoved)
	}
}
