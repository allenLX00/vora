//go:build darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

var (
	instanceLockMu sync.Mutex
	instanceLockFD *os.File
)

func instanceLockPath() string {
	dir, err := appDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "xehn.lock")
	}
	return filepath.Join(dir, "xehn.lock")
}

func instanceURLPath() string {
	dir, err := appDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "xehn-gui.url")
	}
	return filepath.Join(dir, "gui.url")
}

func claimSingleInstance() bool {
	instanceLockMu.Lock()
	defer instanceLockMu.Unlock()
	if instanceLockFD != nil {
		return true
	}
	p := instanceLockPath()
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return true
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		focusExistingWindow()
		return false
	}
	instanceLockFD = f
	return true
}

func releaseSingleInstance() {
	instanceLockMu.Lock()
	defer instanceLockMu.Unlock()
	if instanceLockFD != nil {
		_ = syscall.Flock(int(instanceLockFD.Fd()), syscall.LOCK_UN)
		_ = instanceLockFD.Close()
		instanceLockFD = nil
	}
}

func writeRunningUIURL(u string) {
	p := instanceURLPath()
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	data := []byte(strings.TrimSpace(u))
	if f, err := os.CreateTemp(filepath.Dir(p), ".gui.url.tmp-*"); err == nil {
		tmp := f.Name()
		_, werr := f.Write(data)
		cerr := f.Close()
		_ = os.Chmod(tmp, 0o600)
		if werr == nil && cerr == nil && os.Rename(tmp, p) == nil {
			return
		}
		_ = os.Remove(tmp)
	}
	_ = os.WriteFile(p, data, 0o600)
}

func clearRunningUIURL() {
	_ = os.Remove(instanceURLPath())
}

func readRunningUIURL() string {
	b, err := os.ReadFile(instanceURLPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func focusExistingWindow() {
	if u := readRunningUIURL(); u != "" {
		openWebUIWindow(u)
		return
	}
	_ = exec.Command("/usr/bin/osascript", "-e", `display notification "XEHN 已在后台运行" with title "XEHN"`).Start()
}
