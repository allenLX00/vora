import AppKit
import Combine
import SwiftUI

final class AppDelegate: NSObject, NSApplicationDelegate {
    // Keeps the app (and its tunnel engine) out of App Nap so background
    // timers / keepalives keep firing; also blocks idle sleep while connected.
    private var napActivity: NSObjectProtocol?
    private var phaseSink: AnyCancellable?

    private func holdActivity(preventSleep: Bool) {
        if let a = napActivity { ProcessInfo.processInfo.endActivity(a) }
        var opts: ProcessInfo.ActivityOptions = [.userInitiatedAllowingIdleSystemSleep, .latencyCritical]
        if preventSleep { opts = [.userInitiated, .idleSystemSleepDisabled, .latencyCritical] }
        napActivity = ProcessInfo.processInfo.beginActivity(options: opts, reason: "XEHN tunnel active")
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.regular)
        NSApp.activate(ignoringOtherApps: true)
        holdActivity(preventSleep: false)
        MainActor.assumeIsolated {
            var last = false
            phaseSink = EngineManager.shared.$phase.receive(on: DispatchQueue.main).sink { [weak self] p in
                let on = (p == "connected" || p == "connecting")
                if on != last { last = on; self?.holdActivity(preventSleep: on) }
            }
        }
    }

    func applicationWillTerminate(_ notification: Notification) {
        MainActor.assumeIsolated {
            EngineManager.shared.stop()
        }
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        sender.activate(ignoringOtherApps: true)
        if !flag {
            for window in sender.windows where window.canBecomeMain {
                if window.isMiniaturized {
                    window.deminiaturize(nil)
                }
                window.makeKeyAndOrderFront(nil)
            }
        }
        return true
    }
}

private enum TrayIconFactory {
    private static let baseImage: NSImage? = {
        if let url = Bundle.main.url(forResource: "xehn-logo", withExtension: "png"),
           let img = NSImage(contentsOf: url) {
            return img
        }
        let cwd = URL(fileURLWithPath: FileManager.default.currentDirectoryPath)
        let devPaths = [
            cwd.appendingPathComponent("webui/assets/branding/xehn-logo.png"),
            cwd.deletingLastPathComponent().appendingPathComponent("webui/assets/branding/xehn-logo.png")
        ]
        for p in devPaths {
            if let img = NSImage(contentsOf: p) {
                return img
            }
        }
        return nil
    }()

    static let connected: NSImage? = makeIcon(alpha: 1.0, badgeColor: nil)
    static let busy: NSImage? = makeIcon(alpha: 0.72, badgeColor: nil)
    static let disconnected: NSImage? = makeIcon(alpha: 0.45, badgeColor: nil)
    static let error: NSImage? = makeIcon(alpha: 0.55, badgeColor: .systemRed)

    private static func makeIcon(alpha: CGFloat, badgeColor: NSColor?) -> NSImage? {
        guard let src = baseImage else { return nil }
        let canvasSize = NSSize(width: 18, height: 18)
        let drawRect = NSRect(x: 1, y: 1, width: 16, height: 16)
        let img = NSImage(size: canvasSize, flipped: false) { _ in
            src.draw(in: drawRect, from: .zero, operation: .sourceOver, fraction: alpha)
            if let dotColor = badgeColor {
                dotColor.setFill()
                let dot = NSBezierPath(ovalIn: NSRect(x: 12.0, y: 0.5, width: 5.5, height: 5.5))
                dot.fill()
            }
            return true
        }
        img.isTemplate = false
        return img
    }
}

@main
struct XEHNApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @StateObject private var engine = EngineManager.shared
    @Environment(\.openWindow) private var openWindow

    var body: some Scene {
        Window("VORA", id: "main") {
            NativeWindowView(engine: engine)
                .frame(minWidth: 760, minHeight: 560)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1220, height: 780)

        MenuBarExtra {
            trayMenuContent
        } label: {
            if let img = trayIconImage {
                Image(nsImage: img)
            } else {
                Label("VORA", systemImage: traySymbol)
            }
        }
    }

    private var trayIconImage: NSImage? {
        switch engine.phase {
        case "connected":
            return TrayIconFactory.connected
        case "connecting", "disconnecting":
            return TrayIconFactory.busy
        case "error":
            return TrayIconFactory.error
        default:
            return TrayIconFactory.disconnected
        }
    }

    private var traySymbol: String {
        switch engine.phase {
        case "connected":
            return "bolt.shield.fill"
        case "error":
            return "exclamationmark.triangle"
        default:
            return "network"
        }
    }

    private var statusTitle: String {
        let isEn = engine.lang == "en"
        switch engine.phase {
        case "connected":
            return isEn ? "Connected" : "已连接"
        case "connecting":
            return isEn ? "Connecting…" : "正在连接…"
        case "disconnecting":
            return isEn ? "Disconnecting…" : "正在断开…"
        case "error":
            return isEn ? "Connection Error" : "连接异常"
        default:
            return isEn ? "Disconnected" : "未连接"
        }
    }

    private var actionTitle: String {
        let isEn = engine.lang == "en"
        if engine.phase == "connected" {
            return isEn ? "Disconnect" : "断开连接"
        }
        if engine.phase == "connecting" {
            return isEn ? "Cancel" : "取消连接"
        }
        return isEn ? "Connect" : "连接"
    }

    private func showMainWindow() {
        NSApp.activate(ignoringOtherApps: true)
        if let win = NSApp.windows.first(where: { $0.canBecomeMain }) {
            if win.isMiniaturized {
                win.deminiaturize(nil)
            }
            win.makeKeyAndOrderFront(nil)
        } else {
            openWindow(id: "main")
        }
    }

    @ViewBuilder
    private var trayMenuContent: some View {
        Text("XEHN · \(statusTitle)")
        if engine.phase == "connected", !engine.exitCountry.isEmpty || !engine.exitIP.isEmpty {
            let summary = [engine.exitCountry, engine.exitIP].filter { !$0.isEmpty }.joined(separator: " · ")
            Text(summary)
        }

        Divider()

        Button(actionTitle) {
            engine.toggleConnection()
        }
        .disabled(engine.readyURL == nil || engine.phase == "disconnecting")

        Button(engine.lang == "en" ? "Show XEHN Window" : "显示主窗口") {
            showMainWindow()
        }

        Divider()

        Button(engine.lang == "en" ? "Quit XEHN" : "退出 XEHN") {
            engine.stop()
            NSApp.terminate(nil)
        }
        .keyboardShortcut("q")
    }
}
