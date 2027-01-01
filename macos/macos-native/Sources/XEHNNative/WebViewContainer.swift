import AppKit
import SwiftUI
import WebKit

private final class WeakScriptMessageHandler: NSObject, WKScriptMessageHandler {
    private weak var delegate: WKScriptMessageHandler?

    init(_ delegate: WKScriptMessageHandler) {
        self.delegate = delegate
    }

    func userContentController(
        _ userContentController: WKUserContentController,
        didReceive message: WKScriptMessage
    ) {
        delegate?.userContentController(userContentController, didReceive: message)
    }
}

struct WebViewContainer: NSViewRepresentable {
    let url: URL
    let onBridgeMessage: ([String: Any]) -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(onBridgeMessage: onBridgeMessage)
    }

    func makeNSView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        // Loopback-only local UI: non-persistent data store avoids WebKit disk/DB bloat and cuts RAM.
        config.websiteDataStore = .nonPersistent()
        config.allowsAirPlayForMediaPlayback = false
        let contentController = WKUserContentController()
        contentController.add(WeakScriptMessageHandler(context.coordinator), name: "xehnBridge")
        config.userContentController = contentController
        #if DEBUG
        config.preferences.setValue(true, forKey: "developerExtrasEnabled")
        #endif

        let webView = WKWebView(frame: .zero, configuration: config)
        webView.setValue(false, forKey: "drawsBackground")
        webView.navigationDelegate = context.coordinator
        webView.uiDelegate = context.coordinator

        context.coordinator.attach(webView: webView)
        context.coordinator.lastLoadedURL = url
        webView.load(URLRequest(url: url))
        return webView
    }

    func updateNSView(_ webView: WKWebView, context: Context) {
        context.coordinator.onBridgeMessage = onBridgeMessage
        context.coordinator.attach(webView: webView)
        if context.coordinator.lastLoadedURL != url {
            context.coordinator.lastLoadedURL = url
            webView.load(URLRequest(url: url))
        }
    }

    static func dismantleNSView(_ webView: WKWebView, coordinator: Coordinator) {
        coordinator.detach()
        webView.configuration.userContentController.removeScriptMessageHandler(forName: "xehnBridge")
    }

    final class Coordinator: NSObject, WKScriptMessageHandler, WKNavigationDelegate, WKUIDelegate {
        var onBridgeMessage: ([String: Any]) -> Void
        var lastLoadedURL: URL?
        private weak var webView: WKWebView?
        private weak var observedWindow: NSWindow?
        private var windowObservers: [NSObjectProtocol] = []
        private var lastOccluded: Bool?

        init(onBridgeMessage: @escaping ([String: Any]) -> Void) {
            self.onBridgeMessage = onBridgeMessage
        }

        deinit {
            detach()
        }

        func attach(webView: WKWebView) {
            self.webView = webView
            DispatchQueue.main.async { [weak self, weak webView] in
                guard let self, let webView, let win = webView.window else { return }
                if self.observedWindow === win {
                    self.syncOcclusionState(for: win)
                    return
                }
                self.removeWindowObservers()
                self.observedWindow = win
                let nc = NotificationCenter.default
                let names: [Notification.Name] = [
                    NSWindow.didChangeOcclusionStateNotification,
                    NSWindow.didMiniaturizeNotification,
                    NSWindow.didDeminiaturizeNotification,
                    NSWindow.didBecomeKeyNotification
                ]
                for name in names {
                    let obs = nc.addObserver(forName: name, object: win, queue: .main) { [weak self, weak win] _ in
                        guard let self, let win else { return }
                        self.syncOcclusionState(for: win)
                    }
                    self.windowObservers.append(obs)
                }
                self.syncOcclusionState(for: win)
            }
        }

        func detach() {
            removeWindowObservers()
            observedWindow = nil
            webView = nil
        }

        private func removeWindowObservers() {
            let nc = NotificationCenter.default
            for obs in windowObservers {
                nc.removeObserver(obs)
            }
            windowObservers.removeAll()
        }

        private func syncOcclusionState(for window: NSWindow) {
            let occluded = !window.isVisible || window.isMiniaturized || !window.occlusionState.contains(.visible)
            if lastOccluded == occluded { return }
            lastOccluded = occluded
            let flag = occluded ? "true" : "false"
            webView?.evaluateJavaScript("window.__xehnSetOccluded && window.__xehnSetOccluded(\(flag))", completionHandler: nil)
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            lastOccluded = nil
            if let win = webView.window {
                syncOcclusionState(for: win)
            }
        }

        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
            // Auto-recover if macOS jetsams the WebContent process while hidden under memory pressure.
            if let url = lastLoadedURL {
                webView.load(URLRequest(url: url))
            }
        }

        func userContentController(
            _ userContentController: WKUserContentController,
            didReceive message: WKScriptMessage
        ) {
            guard message.name == "xehnBridge",
                  let dict = message.body as? [String: Any] else {
                return
            }
            Task { @MainActor [weak self] in
                self?.onBridgeMessage(dict)
            }
        }

        func webView(
            _ webView: WKWebView,
            decidePolicyFor navigationAction: WKNavigationAction,
            decisionHandler: @escaping (WKNavigationActionPolicy) -> Void
        ) {
            guard let targetURL = navigationAction.request.url else {
                decisionHandler(.allow)
                return
            }
            if isLocalLoopbackURL(targetURL) {
                decisionHandler(.allow)
                return
            }
            if navigationAction.navigationType == .linkActivated,
               let scheme = targetURL.scheme?.lowercased(),
               scheme == "http" || scheme == "https" {
                NSWorkspace.shared.open(targetURL)
                decisionHandler(.cancel)
                return
            }
            decisionHandler(.allow)
        }

        func webView(
            _ webView: WKWebView,
            createWebViewWith configuration: WKWebViewConfiguration,
            for navigationAction: WKNavigationAction,
            windowFeatures: WKWindowFeatures
        ) -> WKWebView? {
            if let targetURL = navigationAction.request.url {
                if isLocalLoopbackURL(targetURL) {
                    webView.load(URLRequest(url: targetURL))
                } else if let scheme = targetURL.scheme?.lowercased(),
                          scheme == "http" || scheme == "https" {
                    NSWorkspace.shared.open(targetURL)
                }
            }
            return nil
        }

        func webView(
            _ webView: WKWebView,
            runJavaScriptAlertPanelWithMessage message: String,
            initiatedByFrame frame: WKFrameInfo,
            completionHandler: @escaping () -> Void
        ) {
            let alert = NSAlert()
            alert.messageText = "XEHN"
            alert.informativeText = message
            alert.addButton(withTitle: "OK")
            if let window = webView.window {
                alert.beginSheetModal(for: window) { _ in
                    completionHandler()
                }
            } else {
                alert.runModal()
                completionHandler()
            }
        }

        func webView(
            _ webView: WKWebView,
            runJavaScriptConfirmPanelWithMessage message: String,
            initiatedByFrame frame: WKFrameInfo,
            completionHandler: @escaping (Bool) -> Void
        ) {
            let alert = NSAlert()
            alert.messageText = "XEHN"
            alert.informativeText = message
            alert.addButton(withTitle: "OK")
            alert.addButton(withTitle: "Cancel")
            if let window = webView.window {
                alert.beginSheetModal(for: window) { response in
                    completionHandler(response == .alertFirstButtonReturn)
                }
            } else {
                completionHandler(alert.runModal() == .alertFirstButtonReturn)
            }
        }

        func webView(
            _ webView: WKWebView,
            runOpenPanelWith parameters: WKOpenPanelParameters,
            initiatedByFrame frame: WKFrameInfo,
            completionHandler: @escaping ([URL]?) -> Void
        ) {
            let panel = NSOpenPanel()
            panel.canChooseFiles = true
            panel.canChooseDirectories = parameters.allowsDirectories
            panel.allowsMultipleSelection = parameters.allowsMultipleSelection
            if let window = webView.window {
                panel.beginSheetModal(for: window) { response in
                    completionHandler(response == .OK ? panel.urls : nil)
                }
            } else {
                completionHandler(panel.runModal() == .OK ? panel.urls : nil)
            }
        }

        private func isLocalLoopbackURL(_ url: URL) -> Bool {
            guard let host = url.host?.lowercased() else { return false }
            return host == "127.0.0.1" || host == "localhost" || host == "::1"
        }
    }
}
