import AppKit
import SwiftUI

private final class HideOnCloseWindowDelegate: NSObject, NSWindowDelegate {
    static let shared = HideOnCloseWindowDelegate()

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        // Hide window instead of destroying WKWebView so reopening from Dock / Menu Bar is instant (0ms blank).
        sender.orderOut(nil)
        return false
    }
}

private struct WindowCloseHider: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView {
        let v = NSView()
        DispatchQueue.main.async {
            if let win = v.window {
                win.isReleasedWhenClosed = false
                if win.delegate !== HideOnCloseWindowDelegate.shared {
                    win.delegate = HideOnCloseWindowDelegate.shared
                }
            }
        }
        return v
    }

    func updateNSView(_ nsView: NSView, context: Context) {
        DispatchQueue.main.async {
            if let win = nsView.window {
                win.isReleasedWhenClosed = false
                if win.delegate !== HideOnCloseWindowDelegate.shared {
                    win.delegate = HideOnCloseWindowDelegate.shared
                }
            }
        }
    }
}

private struct VisualEffectSidebar: NSViewRepresentable {
    func makeNSView(context: Context) -> NSVisualEffectView {
        let view = NSVisualEffectView()
        view.material = .sidebar
        view.blendingMode = .behindWindow
        view.state = .followsWindowActiveState
        return view
    }

    func updateNSView(_ nsView: NSVisualEffectView, context: Context) {
        nsView.material = .sidebar
        nsView.blendingMode = .behindWindow
        nsView.state = .followsWindowActiveState
    }
}

private struct SidebarBackdropView: View {
    var body: some View {
        #if compiler(>=6.2)
        if #available(macOS 26.0, *) {
            Color.clear
                .glassEffect(.regular, in: Rectangle())
        } else {
            VisualEffectSidebar()
        }
        #else
        VisualEffectSidebar()
        #endif
    }
}

private final class WindowDragNSView: NSView {
    override var mouseDownCanMoveWindow: Bool { true }
}

private struct WindowDragHandle: NSViewRepresentable {
    func makeNSView(context: Context) -> WindowDragNSView {
        WindowDragNSView()
    }

    func updateNSView(_ nsView: WindowDragNSView, context: Context) {}
}

struct NativeWindowView: View {
    @ObservedObject var engine: EngineManager
    @Environment(\.colorScheme) private var systemScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private static let lightCanvas = Color(red: 0.961, green: 0.957, blue: 0.945) // #F5F4F1
    private static let darkCanvas = Color(red: 0.043, green: 0.051, blue: 0.071)  // #0B0D12

    private var resolvedScheme: ColorScheme {
        switch engine.theme {
        case "dark":
            return .dark
        case "light":
            return .light
        default:
            return systemScheme
        }
    }

    private var preferredScheme: ColorScheme? {
        switch engine.theme {
        case "dark":
            return .dark
        case "light":
            return .light
        default:
            return nil
        }
    }

    private var canvasColor: Color {
        resolvedScheme == .dark ? Self.darkCanvas : Self.lightCanvas
    }

    private var fluidSpring: Animation? {
        reduceMotion ? nil : .spring(response: 0.40, dampingFraction: 0.84)
    }

    var body: some View {
        GeometryReader { geo in
            let sidebarWidth: CGFloat = geo.size.width >= 1020 ? 176 : (geo.size.width >= 760 ? 72 : 0)

            ZStack(alignment: .topLeading) {
                WindowCloseHider()
                    .frame(width: 0, height: 0)

                HStack(spacing: 0) {
                    if sidebarWidth > 0 {
                        SidebarBackdropView()
                            .frame(width: sidebarWidth)
                            .transition(.opacity)
                    }
                    canvasColor
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
                .ignoresSafeArea()
                .animation(fluidSpring, value: sidebarWidth)
                .animation(fluidSpring, value: resolvedScheme)

                ZStack {
                    if let url = engine.readyURL {
                        WebViewContainer(url: url) { message in
                            engine.applyBridgeMessage(message)
                        }
                        .ignoresSafeArea()
                        .transition(.opacity.combined(with: .scale(scale: 0.988)))
                    } else {
                        statusOverlay
                            .transition(.opacity)
                    }
                }
                .animation(fluidSpring, value: engine.readyURL != nil)

                WindowDragHandle()
                    .frame(width: max(sidebarWidth, 176), height: 38)
                    .ignoresSafeArea()
            }
        }
        .preferredColorScheme(preferredScheme)
        .onAppear {
            engine.startIfNeeded()
        }
    }

    @ViewBuilder
    private var statusOverlay: some View {
        VStack(spacing: 14) {
            if let err = engine.errorMessage {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 30))
                    .foregroundColor(.orange)
                Text(engine.lang == "en" ? "XEHN Service Failed to Start" : "XEHN 服务启动失败")
                    .font(.headline)
                Text(err)
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: 440)
                Button(engine.lang == "en" ? "Retry" : "重试") {
                    engine.restart()
                }
                .buttonStyle(.borderedProminent)
            } else {
                ProgressView()
                    .controlSize(.regular)
                Text(engine.lang == "en" ? "Starting XEHN Engine…" : "正在启动 XEHN 引擎…")
                    .font(.callout)
                    .foregroundColor(.secondary)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
