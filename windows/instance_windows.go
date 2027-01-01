//go:build windows

package main

import (
	"strings"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// One client per desktop. The window hides into the tray instead of exiting, so
// launching the exe again must raise that window rather than start a second
// instance — two clients share one mixed port and one health-owner claim, and
// the second one always loses in ways that look like a broken program.
const instanceMutexName = "xehn-single-instance"

var (
	instanceMutex      windows.Handle
	user32DLL          = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows    = user32DLL.NewProc("EnumWindows")
	procGetWindowTextW = user32DLL.NewProc("GetWindowTextW")
)

// claimSingleInstance reports whether this process may run the GUI. A false
// return means another instance owns the mutex and has been asked to show
// itself.
func claimSingleInstance() bool {
	name, err := windows.UTF16PtrFromString(instanceMutexName)
	if err != nil {
		return true
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err == nil {
		instanceMutex = h
		return true
	}
	if err != windows.ERROR_ALREADY_EXISTS {
		// Without a usable mutex the safe choice is to start: refusing would
		// make the program unlaunchable for a reason the user cannot see.
		if h != 0 {
			windows.CloseHandle(h)
		}
		return true
	}
	if h != 0 {
		windows.CloseHandle(h)
	}

	// Another instance already owns the mutex. Usually it is simply parked in
	// the tray (or hidden), so bring its window back. Poll briefly too: an
	// instance being handed over to an elevated relaunch or a self-update may
	// be seconds away from exiting and releasing the mutex.
	deadline := time.Now().Add(2 * time.Second)
	for {
		if hwnd := findExistingXEHNWindow(); hwnd != 0 {
			restoreExistingWindow(hwnd)
			return false
		}
		if h := tryClaimInstanceMutex(); h != 0 {
			instanceMutex = h
			return true
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}

	// The mutex is held but no window exists. Instead of the old dead-end
	// message pointing at a tray icon that may not be there, identify the
	// leftover process and give the user a way to recover.
	return recoverFromStaleInstance()
}

// tryClaimInstanceMutex attempts to become the single instance owner and
// returns the mutex handle on success, or 0 if another process still owns it.
func tryClaimInstanceMutex() windows.Handle {
	name, err := windows.UTF16PtrFromString(instanceMutexName)
	if err != nil {
		return 0
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err == nil {
		return h
	}
	if h != 0 {
		windows.CloseHandle(h)
	}
	return 0
}

// releaseSingleInstance closes the instance mutex early when handing off to a
// new copy of the program (elevated relaunch or self-update), so the new
// process does not race the exiting one and mistake it for a running instance.
func releaseSingleInstance() {
	if instanceMutex != 0 {
		_ = windows.CloseHandle(instanceMutex)
		instanceMutex = 0
	}
}

// findExistingXEHNWindow locates the main window of an already running XEHN
// instance. It no longer relies only on FindWindow with a fixed title: it
// enumerates top-level windows and also accepts any titled window owned by a
// xehn executable, so a hidden/minimized window or a renamed copy still works.
func findExistingXEHNWindow() uintptr {
	xehnPIDs := make(map[uint32]bool)
	for _, pid := range otherXEHNProcessIDs() {
		xehnPIDs[pid] = true
	}
	var exact, fallback uintptr
	cb := windows.NewCallback(func(hwnd, lparam uintptr) uintptr {
		title := strings.TrimSpace(windowText(hwnd))
		if title == "" {
			return 1
		}
		if strings.EqualFold(title, "XEHN VPN Client") {
			exact = hwnd
			return 0
		}
		if strings.EqualFold(title, productName) {
			if fallback == 0 {
				fallback = hwnd
			}
			return 1
		}
		var pid uint32
		win.GetWindowThreadProcessId(win.HWND(hwnd), &pid)
		if xehnPIDs[pid] && (fallback == 0 || !win.IsWindowVisible(win.HWND(fallback))) {
			fallback = hwnd
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	if exact != 0 {
		return exact
	}
	return fallback
}

// windowText reads a top-level window's caption. GetWindowText works across
// processes for top-level windows and does not block on a hung owner.
func windowText(hwnd uintptr) string {
	if hwnd == 0 {
		return ""
	}
	buf := make([]uint16, 256)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	if int(n) > len(buf) {
		n = uintptr(len(buf))
	}
	return windows.UTF16ToString(buf[:int(n)])
}

// restoreExistingWindow shows a hidden or minimized window and raises it to the
// foreground even when the launching process does not own foreground rights.
func restoreExistingWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	h := win.HWND(hwnd)
	if win.IsIconic(h) {
		win.ShowWindow(h, win.SW_RESTORE)
	} else {
		win.ShowWindow(h, win.SW_SHOW)
		win.ShowWindow(h, win.SW_RESTORE)
	}
	// Attach to the current foreground thread's input queue so the foreground
	// lock does not swallow SetForegroundWindow.
	cur := win.GetCurrentThreadId()
	if fg := win.GetForegroundWindow(); fg != 0 {
		if fgThread := win.GetWindowThreadProcessId(fg, nil); fgThread != 0 && fgThread != cur {
			if win.AttachThreadInput(int32(cur), int32(fgThread), true) {
				defer win.AttachThreadInput(int32(cur), int32(fgThread), false)
			}
		}
	}
	win.BringWindowToTop(h)
	win.SetForegroundWindow(h)
	// Brief topmost toggle: brings the window to the front even when another
	// window is full-screen or the shell refuses normal activation.
	win.SetWindowPos(h, win.HWND_TOPMOST, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_SHOWWINDOW)
	win.SetWindowPos(h, win.HWND_NOTOPMOST, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE)
}

// recoverFromStaleInstance handles a held mutex with no visible window: offer
// to terminate the leftover xehn process(es) and claim the mutex for this
// launch, or start anyway when the stale owner belongs to another privilege
// level and cannot be terminated.
func recoverFromStaleInstance() bool {
	caption, _ := windows.UTF16PtrFromString(productName)
	pids := otherXEHNProcessIDs()
	if len(pids) > 0 {
		text, _ := windows.UTF16PtrFromString("检测到后台残留的 XEHN 进程，但窗口无法显示。\r\n\r\n是否结束残留进程并重新打开 XEHN？")
		if win.MessageBox(0, text, caption, win.MB_YESNO|win.MB_ICONQUESTION) != win.IDYES {
			return false
		}
		if terminateProcesses(pids) == 0 {
			text2, _ := windows.UTF16PtrFromString("检测到残留的 XEHN 进程（可能以管理员身份运行），当前权限无法结束它。\r\n\r\n请右键 XEHN 选择「以管理员身份运行」，或在任务管理器结束 xehn*.exe 后重试。\r\n\r\n是否仍要尝试打开新窗口？")
			return win.MessageBox(0, text2, caption, win.MB_OKCANCEL|win.MB_ICONINFORMATION) == win.IDOK
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			if h := tryClaimInstanceMutex(); h != 0 {
				instanceMutex = h
				return true
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
		// Old processes are gone; if something else still holds the named
		// mutex, opening the window anyway beats refusing to start.
		return true
	}
	text, _ := windows.UTF16PtrFromString("检测到 XEHN 已在后台运行，但找不到窗口。\r\n\r\n是否强制打开新窗口？")
	return win.MessageBox(0, text, caption, win.MB_OKCANCEL|win.MB_ICONQUESTION) == win.IDOK
}

// otherXEHNProcessIDs returns other running xehn executable processes (plain
// xehn.exe, portable copies, renamed downloads) excluding this process.
func otherXEHNProcessIDs() []uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil
	}
	cur := windows.GetCurrentProcessId()
	var pids []uint32
	for {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if entry.ProcessID != 0 && entry.ProcessID != cur && isXEHNProcessName(name) {
			pids = append(pids, entry.ProcessID)
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return pids
}

// isXEHNProcessName recognizes xehn.exe and common renamed/versioned copies
// such as "xehn (1).exe" or "XEHN-v4.6.17-windows-amd64.exe".
func isXEHNProcessName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if !strings.HasSuffix(n, ".exe") {
		return false
	}
	return n == "xehn.exe" || strings.HasPrefix(n, "xehn-") || strings.HasPrefix(n, "xehn_") ||
		strings.HasPrefix(n, "xehn ") || strings.HasPrefix(n, "xehn(")
}

// terminateProcesses asks Windows to terminate each pid and reports how many
// requests succeeded. Access is denied for elevated owners when running
// unelevated, which the caller handles.
func terminateProcesses(pids []uint32) int {
	n := 0
	for _, pid := range pids {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
		if err != nil {
			continue
		}
		err = windows.TerminateProcess(h, 1)
		_ = windows.CloseHandle(h)
		if err == nil {
			n++
		}
	}
	return n
}
