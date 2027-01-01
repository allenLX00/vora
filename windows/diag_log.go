package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const diagTimeLayout = "15:04:05.000"

var diagLogMu sync.Mutex

// diagNowStamp returns a millisecond-precision local wall-clock timestamp.
func diagNowStamp() string {
	return time.Now().Format(diagTimeLayout)
}

// diagStampLine prefixes a single log line with a millisecond timestamp unless
// it already begins with one.
func diagStampLine(line string) string {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return line
	}
	return diagNowStamp() + " " + line
}

// appendDiagLog appends a diagnostic line with millisecond precision to xehn.log.
// Best-effort and serialized inside the current process; errors never interrupt
// connection or recovery flows.
func appendDiagLog(tag, msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	home, err := appDir()
	if err != nil {
		return
	}
	p := filepath.Join(home, "xehn.log")
	line := diagNowStamp()
	if tag != "" {
		line += " [" + tag + "]"
	}
	line += " " + msg + "\n"
	diagLogMu.Lock()
	defer diagLogMu.Unlock()
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}
