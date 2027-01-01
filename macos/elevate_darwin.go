//go:build darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func macShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// relaunchElevated restarts XEHN as root via macOS AppleScript privilege prompt
// while preserving WARP_CLIENT_HOME so the elevated instance reads/writes the
// same user's data directory.
func relaunchElevated() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home, herr := appDir()
	releaseSingleInstance()
	var cmdLine string
	if herr == nil && home != "" {
		cmdLine = fmt.Sprintf("WARP_CLIENT_HOME=%s %s gui >/dev/null 2>&1 &", macShellQuote(home), macShellQuote(exe))
	} else {
		cmdLine = fmt.Sprintf("%s gui >/dev/null 2>&1 &", macShellQuote(exe))
	}
	escaped := strings.ReplaceAll(cmdLine, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	script := fmt.Sprintf(`do shell script "%s" with administrator privileges`, escaped)
	if out, err := exec.Command("/usr/bin/osascript", "-e", script).CombinedOutput(); err != nil {
		// Re-claim lock if user cancelled or authorization failed.
		_ = claimSingleInstance()
		return fmt.Errorf("管理员授权被取消或失败: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
