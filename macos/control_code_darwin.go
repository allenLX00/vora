//go:build darwin

package main

import (
	"os/exec"
	"strings"
)

// machineSeed reads IOPlatformUUID from IOKit on macOS so control codes stay
// stable across restarts and settings wipes, matching Windows' MachineGuid.
func machineSeed() string {
	out, err := exec.Command("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, "IOPlatformUUID") {
			continue
		}
		_, rhs, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		val := strings.TrimSpace(rhs)
		val = strings.Trim(val, `"`)
		if val != "" {
			return val
		}
	}
	return ""
}
