//go:build darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
)

func openWebUIWindow(u string) {
	browsers := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	}
	profileDir := filepath.Join(os.TempDir(), "xehn-webui-profile")
	if dir, err := appDir(); err == nil {
		profileDir = filepath.Join(dir, "webui-profile")
	}
	for _, bin := range browsers {
		if fi, err := os.Stat(bin); err == nil && !fi.IsDir() {
			cmd := exec.Command(bin,
				"--app="+u,
				"--user-data-dir="+profileDir,
				"--no-first-run",
				"--no-default-browser-check",
				"--window-size=1220,780",
			)
			if cmd.Start() == nil {
				return
			}
		}
	}
	_ = exec.Command("/usr/bin/open", u).Start()
}
