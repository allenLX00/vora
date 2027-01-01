# XEHN Native macOS Shell (Plan B)

SwiftUI native desktop wrapper around the Go `xehn` engine (`WKWebView` + `.hiddenTitleBar` + `MenuBarExtra`).

## Features / 特性

- **macOS 26 / 27 (Golden Gate) Liquid Glass Sidebar**: Uses native `.glassEffect(.regular, in: Rectangle())` when compiled with Swift 6.2+ / macOS 26+ SDK, and gracefully falls back to `NSVisualEffectView(.sidebar)` on macOS 13–15.
- **Pixel-Aligned Responsive Backdrop**: Tracks `.nav-rail` widths (`248px` at window width ≥ 1180, `78px` compact rail at 760–1179) so translucent sidebar depth aligns cleanly under `WKWebView` (`drawsBackground = false`, `?native=1`).
- **Menu Bar Extra (`MenuBarExtra`)**: Shows live connection phase (`bolt.shield.fill` / `network`), exit country & IP, quick Connect / Disconnect control, and Show / Quit actions.
- **Clean Lifecycle Shutdown**: Launches embedded `xehn-core gui --no-open --listen 127.0.0.1:0`, reads `XEHN_READY <url>` from stdout, and sends `SIGTERM` on quit so macOS system proxy / DNS settings are always restored.

## Local Build on macOS / 本地构建

1. Build the release bundle (Go `xehn-core` + SwiftUI shell + `mihomo` + Geo data):

   ```bash
   bash scripts/build-macos-native.sh
   ```

   Output bundle: `dist/XEHN-Native.app` and `dist/XEHN-Native-v4.3.0-macos-arm64.zip`.

2. Or run in development after building `xehn`:

   ```bash
   go build -o xehn .
   cd macos-native
   XEHN_CORE_BIN=../xehn swift run
   ```

## CI Build Matrix

Use `.github/workflows/build-macos-native.yml` via `workflow_dispatch` (selecting `macos-15` for Xcode 16 or `macos-26` / `macos-27` when available on GitHub Runners for native Liquid Glass SDK compilation) or push a `v*` tag.
