//go:build windows

package main

import (
	"log"
	"strings"
	"time"
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// The tray icon is what makes "close the window" mean "keep the tunnel up".
// A VPN client that exits when its window closes drops the system proxy and
// every connection with it, so the X button parks the window here and the tray
// menu is the only place that really quits — the behaviour v2rayN users expect.

// initTray creates the icon, its menu and the click handler. Called once, after
// the window exists; a failure is logged and the client keeps working with the
// plain close-to-exit behaviour.
func (u *natUI) initTray() {
	u.trayAttempts = 0
	u.tryInitTray()
}

// tryInitTray creates the icon, retrying a few times: Shell_NotifyIcon fails
// when the shell is still starting up (a fresh logon, an Explorer restart, a
// busy taskbar), and the failure is transient in exactly those cases. If every
// attempt fails the client keeps working, but closing the window then exits for
// real — hiding a window that has no icon anywhere would leave a process the
// user cannot reach.
func (u *natUI) tryInitTray() {
	if u.ni != nil || u.quitting {
		return
	}
	ni, err := walk.NewNotifyIcon(u.mw)
	if err != nil {
		u.trayRetry(err)
		return
	}

	// Reuse the window's logo. Never hide a window behind a blank icon.
	if err := ni.SetIcon(u.mw.Icon()); err != nil || ni.Icon() == nil {
		_ = ni.Dispose()
		u.trayRetry(err)
		return
	}
	_ = ni.SetToolTip(productName)

	// Left click (and the double click Explorer synthesises) brings the window
	// back; the menu is on the right button, which walk shows by itself.
	ni.MouseDown().Attach(func(x, y int, btn walk.MouseButton) {
		if btn == walk.LeftButton {
			u.showFromTray()
		}
	})

	actions := ni.ContextMenu().Actions()
	show := walk.NewAction()
	_ = show.SetText(tr("显示主窗口"))
	show.Triggered().Attach(u.showFromTray)
	actions.Add(show)

	quit := walk.NewAction()
	_ = quit.SetText(tr("退出"))
	quit.Triggered().Attach(u.quitApp)
	actions.Add(quit)

	if err := ni.SetVisible(true); err != nil {
		_ = ni.Dispose()
		u.trayRetry(err)
		return
	}
	recovered := u.trayAttempts > 0
	u.ni = ni
	u.trayAttempts = 0
	u.trayFailed = false
	if recovered {
		u.addLog(tr("系统托盘图标已创建"), false)
	}
}

// trayRetry backs off through the fast attempts (covering Explorer starting
// up or restarting), then keeps retrying slowly. A desktop without Explorer
// (for example a remote/automation session) has no notification area at all;
// the GUI must stay usable there, and closing the window must still exit
// because there is no tray icon to restore it from.
func (u *natUI) trayRetry(err error) {
	// Explorer startup can be retried. The process integrity level is fixed
	// at launch, so repeated requests cannot repair this failure.
	if u.trayAttempts == 0 && lowIntegrityProcess() {
		u.trayFailed = true
		msg := tr("XEHN 正以低完整性运行，托盘和系统代理可能受限。请将可信的原版压缩包重新解压到用户目录后启动。关闭窗口将退出程序。")
		log.Printf("[tray] %s (%s)", msg, shortTrayError(err))
		u.addLog(msg, true)
		return
	}
	u.trayAttempts++
	n := u.trayAttempts
	if n <= 6 {
		delay := 400 * time.Millisecond
		for i := 1; i < n; i++ {
			delay *= 2
			if delay >= 5*time.Second {
				delay = 5 * time.Second
				break
			}
		}
		time.AfterFunc(delay, func() { u.sync(u.tryInitTray) })
		return
	}
	if !u.trayFailed {
		u.trayFailed = true
		reason := shortTrayError(err)
		if !shellTaskbarAvailable() {
			reason = tr("未检测到 Windows 任务栏（Explorer 未运行）")
		}
		log.Printf("[tray] %s", reason)
		u.addLog(tr("创建托盘图标失败: ")+reason+tr("；将在后台继续重试，成功前关闭窗口会直接退出程序"), true)
	}
	time.AfterFunc(5*time.Second, func() { u.sync(u.tryInitTray) })
}

func shortTrayError(err error) string {
	if err == nil {
		return "missing window icon"
	}
	s := err.Error()
	if i := strings.Index(s, "\nStack:"); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, " Stack:"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func shellTaskbarAvailable() bool {
	cls, err := windows.UTF16PtrFromString("Shell_TrayWnd")
	if err != nil {
		return false
	}
	return win.FindWindow(cls, nil) != 0
}

// Read the actual token, since the executable can inherit a low label
// from its directory even when Explorer has a normal user token.
func lowIntegrityProcess() bool {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer token.Close()
	var buf [64]uint64 // aligned space for TOKEN_MANDATORY_LABEL and its SID
	var used uint32
	err = windows.GetTokenInformation(token, windows.TokenIntegrityLevel,
		(*byte)(unsafe.Pointer(&buf[0])), uint32(unsafe.Sizeof(buf)), &used)
	if err != nil {
		return false
	}
	sid := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0])).Label.Sid
	return sid != nil && sid.SubAuthorityCount() == 1 && sid.SubAuthority(0) < 0x2000 // SECURITY_MANDATORY_MEDIUM_RID
}

// closeToTray only cancels WM_CLOSE after the window has a way back.
func (u *natUI) closeToTray(canceled *bool, _ walk.CloseReason) {
	if u.quitting {
		return
	}
	if u.hideToTray() {
		*canceled = true
	} else {
		u.quitting = true
	}
}

func (u *natUI) hideToTray() bool {
	if u.quitting || u.trayFailed || u.ni == nil || !u.ni.Visible() || u.ni.Icon() == nil || !shellTaskbarAvailable() {
		return false
	}
	u.mw.Hide()
	u.onWindowHidden()
	if !u.trayHinted {
		u.trayHinted = true
		u.trayHint()
	}
	return true
}

// showFromTray restores the window and brings it to the foreground. Show alone
// is not enough once another window has focus: the taskbar button comes back
// but the window can stay behind, so it is activated explicitly.
func (u *natUI) showFromTray() {
	if u.mw == nil {
		return
	}
	u.mw.Show()
	_ = u.mw.Activate()
	u.wakeAnimation()
	u.invalidate()
}

// trayHint tells the user where the window went the first time they close it,
// so "the program disappeared" never becomes a support question.
func (u *natUI) trayHint() {
	if u.ni == nil {
		return
	}
	_ = u.ni.ShowInfo(tr("仍在后台运行"), tr("窗口已收进系统托盘，隧道保持连接；右键托盘图标可以退出。"))
}

// quitApp is the tray menu's exit action.
func (u *natUI) quitApp() { u.quitNow() }

// quitNow is the only path that really exits: it sets the flag the closing
// handler checks, drops the tray icon and closes the window, after which the
// normal teardown (proxy restore, core stop) runs.
//
// The dispose and the close happen after this handler returns, on the next
// turn of the GUI loop. Doing them inline deadlocked: Disposing the NotifyIcon
// destroys the popup menu TrackPopupMenu is still pumping, that loop never
// comes back, and the process stayed in Task Manager with no window and no
// icon — exactly the reported "退出 didn't quit".
func (u *natUI) quitNow() {
	u.quitting = true
	if u.ni != nil {
		// Hide first: the shell drops the icon at once, so the click has a
		// visible effect even if the teardown takes a moment.
		_ = u.ni.SetVisible(false)
	}
	if u.quitScheduled {
		return
	}
	u.quitScheduled = true
	go func() {
		time.Sleep(150 * time.Millisecond)
		u.sync(func() {
			if u.ni != nil {
				u.ni.Dispose()
				u.ni = nil
			}
			if u.mw != nil {
				u.mw.Close()
			}
		})
	}()
}
