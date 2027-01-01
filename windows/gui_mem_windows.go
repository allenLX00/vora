//go:build windows

package main

import (
	"runtime/debug"

	"golang.org/x/sys/windows"
)

var (
	kernel32Mem   = windows.NewLazySystemDLL("kernel32.dll")
	psapiMem      = windows.NewLazySystemDLL("psapi.dll")
	procSetWSS    = kernel32Mem.NewProc("SetProcessWorkingSetSize")
	procEmptyWS   = psapiMem.NewProc("EmptyWorkingSet")
)

// trimWorkingSet returns unused Go heap pages to the OS and asks Windows to
// trim the process working set. Called when the window hides into the system
// tray or is minimised so the idle footprint stays minimal in Task Manager.
func trimWorkingSet() {
	debug.FreeOSMemory()
	h := windows.CurrentProcess()
	if procSetWSS.Find() == nil {
		// Passing (SIZE_T)-1 for both min and max instructs Windows to remove
		// as many pages as possible from the working set without capping it.
		_, _, _ = procSetWSS.Call(uintptr(h), ^uintptr(0), ^uintptr(0))
		return
	}
	if procEmptyWS.Find() == nil {
		_, _, _ = procEmptyWS.Call(uintptr(h))
	}
}

// onWindowHidden releases transient paint caches and trims memory whenever the
// window is parked in the tray or minimised.
func (u *natUI) onWindowHidden() {
	u.homeVisible.Store(false)
	u.resetDashboardPaint()
	u.textMetrics=nil
	u.vpnPopupWKey=""
	u.chartFloats=nil
	u.chartPoints=nil
	u.spScratch=nil
	u.freeGlowSprites()
	u.freeOrbitalSprites()
	u.flushGDICache()
	go trimWorkingSet()
}
