package core

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestSafeLogWriterHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	for i := 0; i < 30; i++ {
		_, _ = os.Stdout.WriteString("stdout line " + strconv.Itoa(i) + "\n")
		_, _ = os.Stderr.WriteString("stderr line " + strconv.Itoa(i) + "\n")
		time.Sleep(5 * time.Millisecond)
	}
	os.Exit(0)
}

func TestSafeLogWriterSurvivesClosedPipeNoSIGPIPE(t *testing.T) {
	pr, pw := io.Pipe()
	sw := &safeLogWriter{dst: pw}

	cmd := exec.Command(os.Args[0], "-test.run=^TestSafeLogWriterHelperProcess$")
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
	cmd.Stdout = sw
	cmd.Stderr = sw

	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}

	firstLine := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(pr)
		if sc.Scan() {
			firstLine <- sc.Text()
			return
		}
		firstLine <- ""
	}()

	select {
	case got := <-firstLine:
		if got == "" {
			_ = pr.Close()
			_ = pw.Close()
			t.Fatal("did not receive first line before EOF")
		}
	case <-time.After(5 * time.Second):
		_ = pr.Close()
		_ = pw.Close()
		t.Fatal("timed out waiting for first helper log line")
	}

	// Simulate the downstream GUI pipe closing while the child stays running.
	_ = pw.Close()
	_ = pr.Close()

	if err := cmd.Wait(); err != nil {
		t.Fatalf("helper exited with error after pipe close (possible SIGPIPE): %v", err)
	}
	if !sw.failed.Load() {
		t.Fatalf("expected safeLogWriter.failed to be true after downstream pipe close")
	}
}

func TestCoreLogFileWhenStdoutIsDevNull(t *testing.T) {
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Skipf("open DevNull: %v", err)
	}
	defer devNull.Close()

	origStdout := os.Stdout
	os.Stdout = devNull
	defer func() { os.Stdout = origStdout }()

	if stdoutIsConsole() {
		t.Fatal("stdoutIsConsole() = true when os.Stdout is os.DevNull; want false")
	}

	dir := t.TempDir()
	f := coreLogFile(dir)
	if f == nil {
		t.Fatal("coreLogFile returned nil when stdout is os.DevNull; want non-nil log file")
	}
	_ = f.Close()

	wantPath := filepath.Join(dir, "core.log")
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("expected %s to exist: %v", wantPath, err)
	}
}
