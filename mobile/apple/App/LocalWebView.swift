import SwiftUI
import WebKit
#if os(iOS)
import UIKit
typealias NativeWebView = UIViewRepresentable
#else
import AppKit
typealias NativeWebView = NSViewRepresentable
#endif

struct LocalWebView: NativeWebView {
    let port: Int
    let engine: AppleEngineService
    let reloadGeneration: Int

    func makeCoordinator() -> Coordinator { Coordinator(port: port, engine: engine) }

    #if os(iOS)
    func makeUIView(context: Context) -> WKWebView { createWebView(context: context) }
    func updateUIView(_ webView: WKWebView, context: Context) { update(webView, context: context) }
    #else
    func makeNSView(context: Context) -> WKWebView { createWebView(context: context) }
    func updateNSView(_ webView: WKWebView, context: Context) { update(webView, context: context) }
    #endif

    private func createWebView(context: Context) -> WKWebView {
        let webView = WKWebView()
        webView.navigationDelegate = context.coordinator
        update(webView, context: context)
        return webView
    }

    private func update(_ webView: WKWebView, context: Context) {
        context.coordinator.port = port
        guard context.coordinator.loadedPort != port ||
              context.coordinator.loadedReloadGeneration != reloadGeneration else { return }
        context.coordinator.loadedPort = port
        context.coordinator.loadedReloadGeneration = reloadGeneration
        webView.load(URLRequest(url: AppleUrlRouter.startURL(port: port)))
    }

    final class Coordinator: NSObject, WKNavigationDelegate {
        var port: Int
        var loadedPort = 0
        var loadedReloadGeneration = -1
        private let engine: AppleEngineService
        init(port: Int, engine: AppleEngineService) {
            self.port = port
            self.engine = engine
        }

        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
            engine.handleWebContentTerminated()
        }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                     decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
            guard let url = action.request.url else { decisionHandler(.cancel); return }
            if AppleUrlRouter.shouldOpenExternally(url: url, localPort: port) {
                #if os(iOS)
                UIApplication.shared.open(url)
                #else
                NSWorkspace.shared.open(url)
                #endif
                decisionHandler(.cancel)
                return
            }
            let isBlank = url.absoluteString.lowercased() == "about:blank"
            let isLocal = url.scheme?.lowercased() == "http" && url.host == "127.0.0.1" &&
                url.port == port && url.user == nil && url.password == nil
            guard isBlank || isLocal else { decisionHandler(.cancel); return }
            if action.targetFrame == nil {
                webView.load(action.request)
                decisionHandler(.cancel)
            } else {
                decisionHandler(.allow)
            }
        }
    }
}
