//go:build darwin

package core

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func hideConsole(*exec.Cmd) {}

func spawnWatchdog(corePID int) {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("core: watchdog: resolve executable: %v", err)
		return
	}
	cmd := exec.Command(exe, "watchdog",
		"--client-pid", strconv.Itoa(os.Getpid()),
		"--core-pid", strconv.Itoa(corePID))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		log.Printf("core: watchdog: spawn: %v", err)
		return
	}
	wdPID := cmd.Process.Pid
	_ = cmd.Process.Release()
	log.Printf("core: watchdog active: pid %d guards core pid %d until client pid %d dies",
		wdPID, corePID, os.Getpid())
}

func processExistsDarwin(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func WaitClientOrCore(clientPID, corePID int) (bool, error) {
	if clientPID <= 0 || corePID <= 0 {
		return false, errors.New("core: watchdog: invalid pids")
	}
	for {
		if !processExistsDarwin(clientPID) {
			return true, nil
		}
		if !processExistsDarwin(corePID) {
			return false, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func processCommDarwin(pid int) string {
	out, err := exec.Command("/bin/ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func KillByPID(pid int, expectExe string) error {
	if pid <= 0 {
		return errors.New("core: kill: no pid")
	}
	if !processExistsDarwin(pid) {
		return nil
	}
	if expectExe != "" {
		comm := processCommDarwin(pid)
		if comm != "" {
			wantAbs, _ := filepath.Abs(expectExe)
			if comm != expectExe && comm != wantAbs && filepath.Base(comm) != filepath.Base(expectExe) {
				return fmt.Errorf("core: pid %d is %s, not %s - refusing to kill", pid, comm, expectExe)
			}
		}
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("core: kill pid %d: permission denied (try administrator rights)", pid)
		}
		return fmt.Errorf("core: kill pid %d: %w", pid, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !processExistsDarwin(pid) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if !processExistsDarwin(pid) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	if processExistsDarwin(pid) {
		return fmt.Errorf("core: kill pid %d: process did not exit in time", pid)
	}
	return nil
}

func KillStaleCores(exe string) int {
	wantAbs, err := filepath.Abs(exe)
	if err != nil || wantAbs == "" {
		return 0
	}
	out, err := exec.Command("/bin/ps", "-ax", "-o", "pid=,comm=").Output()
	if err != nil {
		return 0
	}
	self := os.Getpid()
	killed := 0
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, perr := strconv.Atoi(fields[0])
		if perr != nil || pid <= 0 || pid == self {
			continue
		}
		comm := strings.Join(fields[1:], " ")
		if comm == wantAbs || comm == exe {
			if KillByPID(pid, wantAbs) == nil {
				killed++
			}
		}
	}
	return killed
}

func KillStalePortableCores() int {
	wantName := ExeName()
	if wantName == "" {
		return 0
	}
	out, err := exec.Command("/bin/ps", "-ax", "-o", "pid=,comm=").Output()
	if err != nil {
		return 0
	}
	self := os.Getpid()
	killed := 0
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, perr := strconv.Atoi(fields[0])
		if perr != nil || pid <= 0 || pid == self {
			continue
		}
		comm := strings.Join(fields[1:], " ")
		low := strings.ToLower(comm)
		if filepath.Base(comm) == wantName && strings.Contains(low, "xehn") {
			if KillByPID(pid, comm) == nil {
				killed++
			}
		}
	}
	return killed
}

// PIDMatchesExecutable reports whether pid is alive and its recorded command
// still resolves to the expected core binary. Used by coreSession hot-reuse
// to make sure a recycled PID is never mistaken for the mihomo we started.
func PIDMatchesExecutable(pid int, exe string) bool {
	if pid <= 0 || exe == "" {
		return false
	}
	comm := processCommDarwin(pid)
	if comm == "" {
		return false
	}
	wantAbs, _ := filepath.Abs(exe)
	return comm == exe || comm == wantAbs || filepath.Base(comm) == filepath.Base(exe)
}
