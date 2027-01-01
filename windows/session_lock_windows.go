//go:build windows

package main

import (
	"os"
	"golang.org/x/sys/windows"
)

// Lock a byte of a persistent file. The kernel releases it on process exit;
// do not unlink the file on unlock (another process could hold its handle).
func trySessionFileLock(path string) (func(), bool, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil { return nil, false, err }
	h := windows.Handle(f.Fd())
	var ov windows.Overlapped
	err = windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov)
	if err != nil {
		_ = f.Close()
		if err == windows.ERROR_LOCK_VIOLATION { return nil, false, nil }
		return nil, false, err
	}
	return func() { _ = windows.UnlockFileEx(h, 0, 1, 0, &ov); _ = f.Close() }, true, nil
}
