//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// healthOwnerFile holds the pid of whoever currently owns this macOS Web UI
// session's health loop. The native SwiftUI shell and the Web UI can both run
// a guard against the same state directory, so the claim keeps exactly one
// process responsible for repair.
const healthOwnerFile = "health-owner"

func ownerClaimPath() (string, error) {
	home, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, healthOwnerFile), nil
}

func currentHealthOwner() (pid int, alive bool) {
	p, err := ownerClaimPath()
	if err != nil {
		return 0, false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return 0, false
	}
	pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	if !processAlive(pid) {
		return pid, false
	}
	return pid, true
}

func claimHealthOwner(pid int) bool {
	p, err := ownerClaimPath()
	if err != nil {
		return false
	}
	for attempt := 0; attempt < 2; attempt++ {
		f, ferr := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if ferr == nil {
			_, _ = fmt.Fprintf(f, "%d\n", pid)
			_ = f.Close()
			return true
		}
		if !os.IsExist(ferr) {
			return false
		}
		if owner, ok := currentHealthOwner(); ok {
			return owner == pid
		}
		_ = os.Remove(p)
	}
	return false
}

func releaseHealthOwner(pid int) {
	p, err := ownerClaimPath()
	if err != nil {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	owner, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || owner != pid {
		return
	}
	_ = os.Remove(p)
}

func lostHealthOwner(pid int) bool {
	owner, alive := currentHealthOwner()
	return alive && owner != pid
}
