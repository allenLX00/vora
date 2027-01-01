//go:build windows

package main

import "testing"

func TestIsXEHNProcessName(t *testing.T) {
	for _, name := range []string{
		"xehn.exe",
		"XEHN.EXE",
		"xehn (1).exe",
		"XEHN-v4.6.17-windows-amd64.exe",
		"XEhn_portable.exe",
	} {
		if !isXEHNProcessName(name) {
			t.Errorf("isXEHNProcessName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{
		"mihomo.exe",
		"notxehn.exe",
		"xehn",
		"",
	} {
		if isXEHNProcessName(name) {
			t.Errorf("isXEHNProcessName(%q) = true, want false", name)
		}
	}
}
