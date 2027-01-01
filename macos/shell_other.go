//go:build !windows && !darwin

package main

import (
	"errors"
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

func openURL(u string) {
	if u == "" {
		return
	}
	_ = exec.Command("xdg-open", u).Start()
}

func openDir(path string) {
	if path == "" {
		return
	}
	_ = exec.Command("xdg-open", path).Start()
}

func relaunchElevated() error {
	return errors.New("elevation relaunch is only supported on Windows and macOS")
}

func autoStartEnabled() bool { return false }

func setAutoStart(bool) error {
	return errors.New("autostart is only supported on Windows and macOS")
}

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
