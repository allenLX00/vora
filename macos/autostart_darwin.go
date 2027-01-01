//go:build darwin

package main

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
)

const launchAgentLabel = "io.xehn.client"

func launchAgentPlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist"), nil
}

func autoStartEnabled() bool {
	p, err := launchAgentPlistPath()
	if err != nil {
		return false
	}
	_, serr := os.Stat(p)
	return serr == nil
}

func setAutoStart(enabled bool) error {
	p, err := launchAgentPlistPath()
	if err != nil {
		return err
	}
	if !enabled {
		if rerr := os.Remove(p); rerr != nil && !os.IsNotExist(rerr) {
			return rerr
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if abs, aerr := filepath.Abs(exe); aerr == nil {
		exe = abs
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>gui</string>
		<string>--background</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`, html.EscapeString(launchAgentLabel), html.EscapeString(exe))
	return os.WriteFile(p, []byte(plist), 0o644)
}
