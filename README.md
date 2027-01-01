# VORA — Cross-Platform Two-Hop Network Client

> **Two hops, zero friction.**  
> 面向 **Windows / macOS / Android** 三端的统一客户端，采用低眩光护眼的 **VORA 曜石翡翠（Obsidian Slate & Calm Emerald）** 设计语言与极简几何 `V` 标，保留并升级矢量世界地图两跳航线可视化，支持跟随系统自动切换明暗主题。

## 仓库结构

| 目录 | 平台与技术栈 | 核心说明 |
| :--- | :--- | :--- |
| `windows/` | Windows（Go 原生 Win32/GDI + `mihomo`） | WARP / AWG / MASQUE 隧道 + 端点测速优选 + 自定义 HTTP/SOCKS5 出口 + IPPure 风险检测 |
| `macos/` | macOS（Go + WKWebView WebUI + Swift 原生壳） | 原生菜单栏托盘 + 两跳世界地图 + 智能分流 |
| `android/` | Android（Flutter UI + Rust `usque` 核心） | 含 HTTP 链式出口兼容性修复（`proxy_exit.rs`）与 Android 64 位 L4 流窗口调优（`l4/mod.rs`） |
| `brand-assets/` | 全套矢量与多尺寸图标 | `vora-logo.svg`、`vora.ico`、macOS 菜单栏模板、Android Adaptive Icon 前景 |
| `docs/` | 架构与移植文档 | 含 `ANDROID_WARP_WG_AND_ENDPOINT_SCAN_SPEC.md` |

## 云端自动构建（GitHub Actions）

推送至 `main` 分支或手动触发 `.github/workflows/build-vora.yml`，将并行产出三端构建产物：
- **Windows**：`VORA-Windows-amd64`（Lite & Portable ZIP）
- **macOS**：`VORA-macOS-Native`
- **Android**：`VORA-Android-arm64-v8a`（`app-release.apk`）
