//go:build darwin

package main

import (
	"os"
	"os/exec"
)

func openURL(u string) {
	if u == "" {
		return
	}
	_ = exec.Command("/usr/bin/open", u).Start()
}

func openDir(path string) {
	if path == "" {
		return
	}
	if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
		_ = exec.Command("/usr/bin/open", "-R", path).Start()
		return
	}
	_ = exec.Command("/usr/bin/open", path).Start()
}
