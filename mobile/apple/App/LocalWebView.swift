import AuthenticationServices
import SwiftUI
import WebKit
#if os(iOS)
import UIKit
typealias NativeWebView = UIViewRepresentable
#else
import AppKit
typealias NativeWebView = NSViewRepresentable
#endif

private final class WeakScriptMessageHandler: NSObject, WKScriptMessageHandler {
    weak var target: WKScriptMessageHandler?
    init(_ target: WKScriptMessageHandler) { self.target = target }
    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        target?.userContentController(userContentController, didReceive: message)
    }
}

private let nativeAppleBridgeScript = """
(() => {
  if (location.origin !== 'https://cardmaster.plaureano.com') return;
  if (window.cardmasterNativeAppleAuth) return;
  const pending = Object.create(null);
  let seq = 0;
  window.__cmAppleNativeCallback = (msg) => {
    if (!msg || typeof msg.id !== 'string') return;
    const entry = pending[msg.id];
    if (!entry) return;
    delete pending[msg.id];
    if (msg.error) entry.reject(new Error(String(msg.error)));
    else entry.resolve(msg);
  };
  window.cardmasterNativeAppleAuth = (opts) => new Promise((resolve, reject) => {
    const handler = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.cardmasterAppleAuth;
    if (!handler || typeof handler.postMessage !== 'function') {
      reject(new Error('unavailable'));
      return;
    }
    const id = 'apple-' + (++seq) + '-' + Date.now();
    pending[id] = { resolve, reject };
    handler.postMessage({ id, nonce: String((opts && opts.nonce) || '') });
  });
})();
"""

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
        let controller = WKUserContentController()
        controller.addUserScript(WKUserScript(
            source: nativeAppleBridgeScript,
            injectionTime: .atDocumentStart,
            forMainFrameOnly: true
        ))
        controller.add(WeakScriptMessageHandler(context.coordinator), name: "cardmasterAppleAuth")
        let config = WKWebViewConfiguration()
        config.userContentController = controller
        let webView = WKWebView(frame: .zero, configuration: config)
        context.coordinator.webView = webView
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

    final class Coordinator: NSObject, WKNavigationDelegate, WKScriptMessageHandler,
                             ASAuthorizationControllerDelegate, ASAuthorizationControllerPresentationContextProviding {
        weak var webView: WKWebView?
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
        private var pendingAppleRequestId: String?
        private var appleAuthController: ASAuthorizationController?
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
            pendingAppleRequestId = nil
            appleAuthController = nil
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
            pendingAppleRequestId = nil
            appleAuthController = nil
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
            guard let navigation else { return }
            requests.startNavigation(navigation, actualURL: webView.url, state: navState, localPort: port)
        }

        func webView(_ webView: WKWebView, didReceiveServerRedirectForProvisionalNavigation navigation: WKNavigation!) {
            guard let navigation else { return }
            let redirected = requests.redirected(navigation, actualURL: webView.url,
                                                  activeNavigationID: navState.activeNavigationID)
            guard let request = redirected, request.id != 0, request.id == navState.activeNavigationID else { return }
            navState.activatePendingNavigation(to: request.url, localPort: port, navigationID: request.id)
        }

        func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
            guard let navigation, let request = requests.request(for: navigation) else { return }
            navState.commitNavigation(to: request.url, localPort: port, navigationID: request.id)
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            guard let navigation, let request = requests.request(for: navigation) else { return }
            defer { requests.remove(navigation) }
            guard request.id != 0, request.id == navState.activeNavigationID else { return }
            if !AppleNativeAuthHelper.isAuthorizedOrigin(url: request.url, isMainFrame: true) {
                pendingAppleRequestId = nil
                appleAuthController = nil
            }
            retryTask?.cancel()
            recovery.state.navigationSucceeded()
            loadFailed.wrappedValue = false
            navState.commitNavigation(to: request.url, localPort: port, navigationID: request.id)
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
            guard request.id != 0, request.id == navState.activeNavigationID else { return }
            let failure = error as NSError
            let errorURL = (failure.userInfo[NSURLErrorFailingURLErrorKey] as? URL) ??
                (failure.userInfo[NSURLErrorFailingURLStringErrorKey] as? String).flatMap(URL.init(string:))
            let url = requests.failureURL(for: navigation, errorURL: errorURL, webViewURL: webView.url)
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

        func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
            guard message.name == "cardmasterAppleAuth",
                  let parsed = AppleNativeAuthHelper.parseRequest(body: message.body),
                  AppleNativeAuthHelper.isAuthorizedOrigin(url: message.frameInfo.request.url, isMainFrame: message.frameInfo.isMainFrame),
                  AppleNativeAuthHelper.isAuthorizedOrigin(url: webView?.url ?? message.frameInfo.request.url, isMainFrame: true) else {
                return
            }
            guard pendingAppleRequestId == nil else {
                sendNativeAppleCallback(requestId: parsed.requestId, payload: ["error": "in_progress"])
                return
            }
            pendingAppleRequestId = parsed.requestId
            let request = ASAuthorizationAppleIDProvider().createRequest()
            request.requestedScopes = [.fullName, .email]
            request.nonce = AppleNativeAuthHelper.sha256Hex(parsed.nonce)
            let controller = ASAuthorizationController(authorizationRequests: [request])
            controller.delegate = self
            controller.presentationContextProvider = self
            appleAuthController = controller
            controller.performRequests()
        }

        func presentationAnchor(for controller: ASAuthorizationController) -> ASPresentationAnchor {
            #if os(iOS)
            return webView?.window ??
                UIApplication.shared.connectedScenes
                    .compactMap { $0 as? UIWindowScene }
                    .flatMap(\.windows)
                    .first { $0.isKeyWindow } ??
                ASPresentationAnchor()
            #else
            return webView?.window ?? NSApplication.shared.keyWindow ?? NSApplication.shared.mainWindow ?? NSWindow()
            #endif
        }

        func authorizationController(controller: ASAuthorizationController,
                                     didCompleteWithAuthorization authorization: ASAuthorization) {
            defer {
                appleAuthController = nil
            }
            guard let requestId = pendingAppleRequestId else { return }
            pendingAppleRequestId = nil
            guard let credential = authorization.credential as? ASAuthorizationAppleIDCredential,
                  let tokenData = credential.identityToken,
                  let idToken = String(data: tokenData, encoding: .utf8), !idToken.isEmpty else {
                sendNativeAppleCallback(requestId: requestId, payload: ["error": "missing_token"])
                return
            }
            let code = credential.authorizationCode.flatMap { String(data: $0, encoding: .utf8) } ?? ""
            let fullName = AppleNativeAuthHelper.formatFullName(credential.fullName)
            sendNativeAppleCallback(requestId: requestId, payload: [
                "id_token": idToken,
                "code": code,
                "full_name": fullName,
            ])
        }

        func authorizationController(controller: ASAuthorizationController, didCompleteWithError error: Error) {
            defer {
                appleAuthController = nil
            }
            guard let requestId = pendingAppleRequestId else { return }
            pendingAppleRequestId = nil
            if (error as? ASAuthorizationError)?.code == .canceled {
                sendNativeAppleCallback(requestId: requestId, payload: ["cancelled": true])
            } else {
                sendNativeAppleCallback(requestId: requestId, payload: ["error": "authorization_failed"])
            }
        }

        private func sendNativeAppleCallback(requestId: String, payload: [String: Any]) {
            guard let json = AppleNativeAuthHelper.encodeResultJSON(requestId: requestId, payload: payload) else { return }
            DispatchQueue.main.async { [weak self] in
                guard let webView = self?.webView,
                      AppleNativeAuthHelper.isAuthorizedOrigin(url: webView.url, isMainFrame: true) else { return }
                webView.evaluateJavaScript("window.__cmAppleNativeCallback && window.__cmAppleNativeCallback(\(json))", completionHandler: nil)
            }
        }
    }
}
