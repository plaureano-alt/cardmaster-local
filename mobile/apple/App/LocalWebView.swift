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
        guard context.coordinator.loadedPort != port else { return }
        context.coordinator.loadedPort = port
        webView.load(URLRequest(url: AppleUrlRouter.startURL(port: port)))
    }

    final class Coordinator: NSObject, WKNavigationDelegate {
        var port: Int
        var loadedPort = 0
        private var recovery = AppleWebContentRecovery()
        private var retryTask: Task<Void, Never>?
        private let engine: AppleEngineService
        init(port: Int, engine: AppleEngineService) {
            self.port = port
            self.engine = engine
        }

        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
            retryTask?.cancel()
            recovery.navigationSucceeded()
            recover(webView)
        }

        private func recover(_ webView: WKWebView) {
            recovery.request()
            engine.ensureHealthyOrRestart { [weak self, weak webView] port in
                guard let self, let webView, let port,
                      let url = self.recovery.engineReady(port: port) else { return }
                self.port = port
                self.loadedPort = port
                webView.load(URLRequest(url: url))
            }
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            retryTask?.cancel()
            recovery.navigationSucceeded()
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            retryLocalFailure(webView, error: error)
        }

        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
            retryLocalFailure(webView, error: error)
        }

        private func retryLocalFailure(_ webView: WKWebView, error: Error) {
            let failure = error as NSError
            let url = (failure.userInfo[NSURLErrorFailingURLErrorKey] as? URL) ??
                (failure.userInfo[NSURLErrorFailingURLStringErrorKey] as? String).flatMap(URL.init(string:)) ??
                webView.url
            let cancelled = failure.domain == NSURLErrorDomain && failure.code == NSURLErrorCancelled
            guard recovery.shouldRetryAfterFailure(url: url, localPort: engine.port, cancelled: cancelled) else { return }
            retryTask?.cancel()
            retryTask = Task { @MainActor [weak self, weak webView] in
                do { try await Task.sleep(nanoseconds: 1_000_000_000) }
                catch { return }
                guard let self, let webView else { return }
                self.recover(webView)
            }
        }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                     decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
            guard let url = action.request.url else { decisionHandler(.cancel); return }
            if action.targetFrame?.isMainFrame == true && action.navigationType != .other {
                retryTask?.cancel()
                recovery.navigationSucceeded()
            }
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
