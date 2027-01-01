//go:build darwin

package main

import (
	"os/exec"
	"path/filepath"
	"strings"
)

func restartDetached(exe string) error {
	clean := filepath.ToSlash(exe)
	if idx := strings.Index(clean, ".app/Contents/MacOS/"); idx >= 0 {
		bundle := clean[:idx+len(".app")]
		return exec.Command("/usr/bin/open", "-n", bundle).Start()
	}
	return exec.Command(exe).Start()
}
