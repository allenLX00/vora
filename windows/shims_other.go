//go:build !windows

package main

// Non-Windows builds (Linux test/CI, cross-compile host) have no Walk GUI,
// so the GUI-only helpers defined in _windows.go files are absent here.
// These shims keep the shared code compiling with identical behaviour in
// the only form the CLI/TUI needs:
//
//   - tr is the identity function: Chinese is the source language, so a
//     Chinese UI needs no translation table (same as gui_i18n_windows.go
//     when uiLang == langZH).
//   - shortVersion mirrors gui_dialogs_windows.go: "v" + version, or
//     "开发版" for an untagged local build.
//
// On Windows this file is excluded by the build tag and the _windows.go
// definitions apply instead; there is no duplicate definition.
func tr(s string) string { return s }

func shortVersion() string {
	if v := resolveVersion(); v != "dev" {
		return "v" + v
	}
	return tr("开发版")
}
