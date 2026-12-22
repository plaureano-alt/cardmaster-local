import SwiftUI
import WebKit
#if os(iOS)
import UIKit
typealias NativeWebView = UIViewRepresentable
#else
import AppKit
typealias NativeWebView = NSViewRepresentable
#endif

final class WebViewRecovery: ObservableObject {
    var state = AppleWebContentRecovery()
}

struct LocalWebView: NativeWebView {
    let port: Int
    let engine: AppleEngineService
    @Binding var loadFailed: Bool
    let retryGeneration: Int
    let recovery: WebViewRecovery
    @ObservedObject var navState: WebViewNavigationState

    func makeCoordinator() -> Coordinator {
        Coordinator(port: port, engine: engine, loadFailed: $loadFailed,
                    retryGeneration: retryGeneration, recovery: recovery, navState: navState)
    }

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
        context.coordinator.loadFailed = $loadFailed
        if context.coordinator.backToLocalTrigger != navState.backToLocalTrigger {
            context.coordinator.backToLocalTrigger = navState.backToLocalTrigger
            context.coordinator.backToLocal(webView)
            return
        }
        if context.coordinator.onlineRetryTrigger != navState.onlineRetryTrigger {
            context.coordinator.onlineRetryTrigger = navState.onlineRetryTrigger
            if let url = navState.onlineRetryURL {
                webView.load(URLRequest(url: url))
            }
            return
        }
        if context.coordinator.retryGeneration != retryGeneration {
            context.coordinator.retryGeneration = retryGeneration
            context.coordinator.manualRetry(webView)
            return
        }
        guard !recovery.state.loadFailed else { return }
        guard context.coordinator.loadedPort != port ||
                context.coordinator.loadedInstanceID != engine.instanceID else { return }
        context.coordinator.loadedPort = port
        context.coordinator.loadedInstanceID = engine.instanceID
        let url = AppleUrlRouter.startURL(port: port)
        context.coordinator.lastLocalURL = url
        webView.load(URLRequest(url: url))
    }

    final class Coordinator: NSObject, WKNavigationDelegate {
        var port: Int
        var loadedPort = 0
        var loadedInstanceID = ""
        var loadFailed: Binding<Bool>
        var retryGeneration: Int
        var backToLocalTrigger: Int
        var onlineRetryTrigger: Int
        var lastLocalURL: URL?
        private let recovery: WebViewRecovery
        private let navState: WebViewNavigationState
        private let requests = WebViewRequestTracker()
        private var retryTask: Task<Void, Never>?
        private let engine: AppleEngineService
        init(port: Int, engine: AppleEngineService, loadFailed: Binding<Bool>,
             retryGeneration: Int, recovery: WebViewRecovery, navState: WebViewNavigationState) {
            self.port = port
            self.engine = engine
            self.loadFailed = loadFailed
            self.retryGeneration = retryGeneration
            self.recovery = recovery
            self.navState = navState
            self.backToLocalTrigger = navState.backToLocalTrigger
            self.onlineRetryTrigger = navState.onlineRetryTrigger
        }

        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
            requests.clear()
            retryTask?.cancel()
            guard recovery.state.shouldRetryAfterWebContentTermination() else {
                loadFailed.wrappedValue = true
                return
            }
            recover(webView)
        }

        private func recover(_ webView: WKWebView) {
            recovery.state.request()
            engine.ensureHealthyOrRestart { [weak self, weak webView] port in
                guard let self, let webView, self.recovery.state.isPending else { return }
                guard let port else {
                    self.recovery.state.recoveryFailed()
                    self.loadFailed.wrappedValue = true
                    return
                }
                guard let url = self.recovery.state.engineReady(port: port) else { return }
                self.port = port
                self.loadedPort = port
                self.loadedInstanceID = self.engine.instanceID
                self.lastLocalURL = url
                webView.load(URLRequest(url: url))
            }
        }

        func manualRetry(_ webView: WKWebView) {
            retryTask?.cancel()
            recovery.state.manualRetry()
            recover(webView)
        }

        func backToLocal(_ webView: WKWebView) {
            retryTask?.cancel()
            recovery.state.clearFailure()
            loadFailed.wrappedValue = false
            let url = AppleUrlRouter.startURL(port: port)
            loadedPort = port
            loadedInstanceID = engine.instanceID
            lastLocalURL = url
            webView.load(URLRequest(url: url))
        }

        func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
            guard let navigation else {
                navState.invalidateNavigation()
                requests.discardPending()
                return
            }
            if let pending = requests.latestAllowedRequest, pending.id != navState.activeNavigationID {
                requests.discardPending()
                return
            }
            if let request = requests.started(navigation, actualURL: webView.url,
                                              activeNavigationID: navState.activeNavigationID) {
                navState.activatePendingNavigation(to: webView.url, localPort: port, navigationID: request.id)
            } else if let url = webView.url {
                requests.discardPending()
                let id = navState.beginNavigation(to: url, localPort: port)
                requests.startedUnknown(navigation, navigationID: id, url: url)
            } else {
                requests.discardPending()
                navState.invalidateNavigation()
            }
        }

        func webView(_ webView: WKWebView, didReceiveServerRedirectForProvisionalNavigation navigation: WKNavigation!) {
            guard let navigation else { return }
            let redirected = requests.redirected(navigation, actualURL: webView.url,
                                                  activeNavigationID: navState.activeNavigationID)
            guard let request = redirected ?? requests.request(for: navigation) else { return }
            navState.commitNavigation(to: webView.url, localPort: port, navigationID: request.id)
        }

        func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
            guard let navigation, let request = requests.request(for: navigation) else { return }
            navState.commitNavigation(to: webView.url, localPort: port, navigationID: request.id)
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            guard let navigation, let request = requests.request(for: navigation) else { return }
            defer { requests.remove(navigation) }
            guard request.id == navState.activeNavigationID else { return }
            retryTask?.cancel()
            recovery.state.navigationSucceeded()
            loadFailed.wrappedValue = false
            navState.commitNavigation(to: webView.url, localPort: port, navigationID: request.id)
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            handleFailure(webView, navigation: navigation, error: error)
        }

        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
            handleFailure(webView, navigation: navigation, error: error)
        }

        private func handleFailure(_ webView: WKWebView, navigation: WKNavigation?, error: Error) {
            guard let navigation, let request = requests.request(for: navigation) else { return }
            defer { requests.remove(navigation) }
            guard request.id == navState.activeNavigationID else { return }
            let failure = error as NSError
            let url = (failure.userInfo[NSURLErrorFailingURLErrorKey] as? URL) ??
                (failure.userInfo[NSURLErrorFailingURLStringErrorKey] as? String).flatMap(URL.init(string:)) ??
                webView.url
            let cancelled = failure.domain == NSURLErrorDomain && failure.code == NSURLErrorCancelled
            navState.navigationFailed(url: url, httpMethod: requests.method(for: navigation, actualURL: url),
                                      navigationID: request.id, cancelled: cancelled)
            let shouldRetry = recovery.state.shouldRetryAfterFailure(url: url, localPort: engine.port, cancelled: cancelled)
            if recovery.state.loadFailed {
                retryTask?.cancel()
                loadFailed.wrappedValue = true
            }
            guard shouldRetry else { return }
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
                recovery.state.navigationSucceeded()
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
            let isOnline = AppleUrlRouter.isOnlineURL(url)
            guard isBlank || isLocal || isOnline else { decisionHandler(.cancel); return }
            if isLocal { lastLocalURL = url }
            if action.targetFrame == nil {
                webView.load(action.request)
                decisionHandler(.cancel)
            } else {
                if action.targetFrame?.isMainFrame == true {
                    let id = navState.beginPendingNavigation()
                    requests.prepare(url: url, httpMethod: action.request.httpMethod, navigationID: id)
                }
                decisionHandler(.allow)
            }
        }
    }
}
