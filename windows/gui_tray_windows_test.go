//go:build windows

package main

import (
	"os"
	"runtime"
	"testing"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

func TestCloseWithoutTray(t *testing.T) {
	for _, u := range []*natUI{{}, {trayFailed: true}, {quitting: true}} {
		canceled := false
		u.closeToTray(&canceled, walk.CloseReasonUser)
		if canceled || !u.quitting || u.trayHinted {
			t.Fatal("close without a working tray must leave no hidden client")
		}
	}
}

// An interactive test needs Explorer and the Common Controls manifest.
// Only a disposable window is created. No connection or proxy code runs.
func TestTrayDesktop(t *testing.T) {
	mode := os.Getenv("XEHN_TEST_TRAY")
	if mode != "normal" && mode != "low" {
		t.Skip("set XEHN_TEST_TRAY on an interactive Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if lowIntegrityProcess() != (mode == "low") {
		t.Fatalf("unexpected integrity for %s", mode)
	}
	mw, err := walk.NewMainWindow()
	if err != nil {
		t.Fatal(err)
	}
	defer mw.Dispose()
	if err := mw.SetLayout(walk.NewVBoxLayout()); err != nil {
		t.Fatal(err)
	}
	if err := mw.SetClientSizePixels(walk.Size{Width: 240, Height: 100}); err != nil {
		t.Fatal(err)
	}
	u := &natUI{mw: mw, m: &natModel{}, trayHinted: true}
	mw.Closing().Attach(u.closeToTray)
	mw.SetTitle("XEHN tray check")
	mw.Show()
	u.setWindowIcon()
	u.initTray()
	if mode == "low" {
		if u.ni != nil || !u.trayFailed || len(u.m.logs) != 1 || u.trayAttempts != 0 {
			t.Fatal("expected one low-integrity diagnostic without a retry loop")
		}
		u.windowAction("cap:min")
		if !win.IsIconic(mw.Handle()) || !win.IsWindowVisible(mw.Handle()) {
			t.Fatal("missing tray must fall back to taskbar minimization")
		}
		return
	}
	if u.ni == nil || !u.ni.Visible() || u.ni.Icon() == nil || u.trayFailed {
		t.Fatal("failed to register a visible tray icon")
	}
	defer u.ni.Dispose()
	for _, button := range []string{"cap:min", "cap:close"} {
		if !u.windowAction(button) || win.IsWindowVisible(mw.Handle()) || u.quitting {
			t.Fatalf("%s failed to park the window", button)
		}
		// Walk sends left clicks to the form via WM_APP.
		win.SendMessage(mw.Handle(), win.WM_APP, 0, win.WM_LBUTTONDOWN)
		if !win.IsWindowVisible(mw.Handle()) || win.IsIconic(mw.Handle()) {
			t.Fatalf("tray click failed after %s", button)
		}
	}
	if err := u.ni.SetVisible(false); err != nil {
		t.Fatal(err)
	}
	if u.hideToTray() || !win.IsWindowVisible(mw.Handle()) {
		t.Fatal("the window was hidden behind an invisible icon")
	}
}
