//go:build !windows

package main

import (
	"context"
	"strings"
	"sync"
	"testing"
)

func TestWebCoreLogWriterBufferingAndCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c := &webController{
		ctx:        ctx,
		broadcastQ: make(chan struct{}, 1),
	}
	w := newWebCoreLogWriter(c)

	chunks := []string{
		`time="2026-12-11T00:00:00Z" level=info `,
		"msg=\"tunnel started\"\r\n",
		"level=warning msg=\"slow peer\"\nlevel=error msg=\"handshake",
		" failed\"\n",
	}
	for _, ch := range chunks {
		n, err := w.Write([]byte(ch))
		if err != nil || n != len(ch) {
			t.Fatalf("Write(%q) = (%d, %v), want (%d, nil)", ch, n, err, len(ch))
		}
	}

	// Oversized unterminated chunk must not fail and must keep pending buffer capped.
	huge := strings.Repeat("x", maxWebCoreLogBuf+1024)
	n, err := w.Write([]byte(huge))
	if err != nil || n != len(huge) {
		t.Fatalf("Write(huge) = (%d, %v), want (%d, nil)", n, err, len(huge))
	}
	w.mu.Lock()
	bufLen := len(w.buf)
	w.mu.Unlock()
	if bufLen > maxWebCoreLogBuf {
		t.Fatalf("pending buffer exceeded cap: got %d > %d", bufLen, maxWebCoreLogBuf)
	}

	c.mu.RLock()
	logs := append([]webLogEntry(nil), c.logs...)
	c.mu.RUnlock()

	if len(logs) != 3 {
		t.Fatalf("got %d logs, want 3: %+v", len(logs), logs)
	}
	if logs[0].Level != 0 || logs[0].Text != "tunnel started" || !logs[0].Core {
		t.Fatalf("unexpected log[0]: %+v", logs[0])
	}
	if logs[1].Level != 1 || logs[1].Text != "slow peer" || !logs[1].Core {
		t.Fatalf("unexpected log[1]: %+v", logs[1])
	}
	if logs[2].Level != 2 || logs[2].Text != "handshake failed" || !logs[2].Core {
		t.Fatalf("unexpected log[2]: %+v", logs[2])
	}

	// Concurrent writes remain race-free and never error.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				line := "level=info msg=\"concurrent line\"\n"
				n, werr := w.Write([]byte(line))
				if werr != nil || n != len(line) {
					t.Errorf("concurrent Write failed: (%d, %v)", n, werr)
				}
			}
		}()
	}
	wg.Wait()

	cancel()
	c.mu.RLock()
	beforeCancelCount := len(c.logs)
	c.mu.RUnlock()

	after := "level=info msg=\"after cancel\"\n"
	n, err = w.Write([]byte(after))
	if err != nil || n != len(after) {
		t.Fatalf("Write after cancel = (%d, %v), want (%d, nil)", n, err, len(after))
	}
	c.mu.RLock()
	afterCancelCount := len(c.logs)
	c.mu.RUnlock()
	if afterCancelCount != beforeCancelCount {
		t.Fatalf("expected no logs appended after context cancel: got %d -> %d", beforeCancelCount, afterCancelCount)
	}
}
