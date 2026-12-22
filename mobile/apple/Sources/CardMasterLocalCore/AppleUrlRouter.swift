import Foundation
import Combine

public enum AppleUrlRouter {
    public static let onlineEntryURL = URL(string: "https://cardmaster.plaureano.com/?client=app")!

    public static func startURL(port: Int) -> URL {
        precondition((1...65535).contains(port))
        return URL(string: "http://127.0.0.1:\(port)/")!
    }

    public static func shouldOpenExternally(url: URL, localPort: Int) -> Bool {
        guard let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https" else {
            return false
        }
        return !(scheme == "http" && url.host == "127.0.0.1" &&
                 url.port == localPort && url.user == nil && url.password == nil) && !isOnlineURL(url)
    }

    public static func isOnlineURL(_ url: URL) -> Bool {
        guard url.scheme?.lowercased() == "https",
              url.user == nil, url.password == nil,
              url.port == nil || url.port == 443,
              let host = url.host?.lowercased() else { return false }
        return host == "cardmaster.plaureano.com" || host == "appleid.apple.com"
    }

    public static func isViewingOnline(url: URL?, localPort: Int) -> Bool {
        guard let url else { return false }
        return isOnlineURL(url)
    }

    public static func retryURL(for failedURL: URL, httpMethod: String?) -> URL {
        let sensitivePrefix = ["/", "api", "/", "auth", "/"].joined()
        if (httpMethod ?? "GET").uppercased() != "GET" || failedURL.path.hasPrefix(sensitivePrefix) {
            return onlineEntryURL
        }
        return failedURL
    }
}

final class WebViewRequestTracker {
    struct Request {
        let id: UInt64
        let url: URL?
        let httpMethod: String?
    }

    private struct Tracked {
        let navigation: AnyObject
        let request: Request
    }

    private(set) var latestAllowedRequest: Request?
    private var requests: [ObjectIdentifier: Tracked] = [:]
    private var latestStarted: ObjectIdentifier?

    func prepare(url: URL, httpMethod: String?, navigationID: UInt64) {
        latestAllowedRequest = Request(id: navigationID, url: url, httpMethod: httpMethod)
    }

    @discardableResult
    func started(_ navigation: AnyObject, actualURL: URL?, activeNavigationID: UInt64) -> Request? {
        guard let request = latestAllowedRequest, let actualURL,
              request.id == activeNavigationID, request.url == actualURL else { return nil }
        requests[ObjectIdentifier(navigation)] = Tracked(navigation: navigation, request: request)
        latestStarted = ObjectIdentifier(navigation)
        latestAllowedRequest = nil
        return request
    }

    private func startedUnknown(_ navigation: AnyObject, navigationID: UInt64, url: URL?) -> Request {
        let request = Request(id: navigationID, url: url, httpMethod: "UNKNOWN")
        requests[ObjectIdentifier(navigation)] = Tracked(navigation: navigation, request: request)
        latestStarted = ObjectIdentifier(navigation)
        return request
    }

    @discardableResult
    func startNavigation(_ navigation: AnyObject, actualURL: URL?, state: WebViewNavigationState,
                         localPort: Int) -> Request {
        if let allowed = latestAllowedRequest {
            if let request = started(navigation, actualURL: actualURL, activeNavigationID: state.activeNavigationID) {
                state.activatePendingNavigation(to: actualURL, localPort: localPort, navigationID: request.id)
                return request
            }
            if allowed.id != state.activeNavigationID {
                latestAllowedRequest = nil
            }
            let retired = Request(id: 0, url: actualURL, httpMethod: "UNKNOWN")
            requests[ObjectIdentifier(navigation)] = Tracked(navigation: navigation, request: retired)
            return retired
        }
        let id = state.beginPendingNavigation()
        state.activatePendingNavigation(to: actualURL, localPort: localPort, navigationID: id)
        return startedUnknown(navigation, navigationID: id, url: actualURL)
    }

    @discardableResult
    func redirected(_ navigation: AnyObject, actualURL: URL?, activeNavigationID: UInt64) -> Request? {
        let key = ObjectIdentifier(navigation)
        guard let tracked = requests[key] else { return nil }
        var id = tracked.request.id
        if key == latestStarted, id != 0, let allowed = latestAllowedRequest, let actualURL,
           allowed.id == activeNavigationID, allowed.url == actualURL {
            id = allowed.id
            latestAllowedRequest = nil
        }
        let request = Request(id: id, url: actualURL ?? tracked.request.url, httpMethod: "UNKNOWN")
        requests[key] = Tracked(navigation: navigation, request: request)
        return request
    }

    func request(for navigation: AnyObject) -> Request? {
        requests[ObjectIdentifier(navigation)]?.request
    }

    func method(for navigation: AnyObject, actualURL: URL?) -> String {
        guard let actualURL, let request = request(for: navigation), request.url == actualURL,
              let method = request.httpMethod else { return "UNKNOWN" }
        return method
    }

    func failureURL(for navigation: AnyObject, errorURL: URL?, webViewURL: URL?) -> URL? {
        errorURL ?? request(for: navigation)?.url ?? webViewURL
    }

    func remove(_ navigation: AnyObject) {
        let key = ObjectIdentifier(navigation)
        requests.removeValue(forKey: key)
        if latestStarted == key { latestStarted = nil }
    }

    func clear() {
        latestAllowedRequest = nil
        latestStarted = nil
        requests.removeAll()
    }
}

public final class WebViewNavigationState: ObservableObject {
    @Published public private(set) var isViewingOnline = false
    @Published public private(set) var onlineLoadFailed = false
    @Published public private(set) var backToLocalTrigger = 0
    @Published public private(set) var onlineRetryTrigger = 0
    public private(set) var failedOnlineURL: URL?
    public private(set) var activeNavigationID: UInt64 = 0
    private var failedHTTPMethod: String?
    public init() {}

    public var onlineRetryURL: URL? {
        failedOnlineURL.map { AppleUrlRouter.retryURL(for: $0, httpMethod: failedHTTPMethod) }
    }

    @discardableResult
    public func beginPendingNavigation() -> UInt64 {
        activeNavigationID += 1
        failedOnlineURL = nil
        failedHTTPMethod = nil
        onlineLoadFailed = false
        return activeNavigationID
    }

    public func activatePendingNavigation(to url: URL?, localPort: Int, navigationID: UInt64) {
        guard navigationID != 0, navigationID == activeNavigationID else { return }
        isViewingOnline = AppleUrlRouter.isViewingOnline(url: url, localPort: localPort)
        onlineLoadFailed = false
    }

    @discardableResult
    public func beginNavigation(to url: URL, localPort: Int) -> UInt64 {
        let id = beginPendingNavigation()
        activatePendingNavigation(to: url, localPort: localPort, navigationID: id)
        return id
    }

    public func commitNavigation(to url: URL?, localPort: Int, navigationID: UInt64) {
        guard navigationID != 0, navigationID == activeNavigationID else { return }
        isViewingOnline = AppleUrlRouter.isViewingOnline(url: url, localPort: localPort)
        onlineLoadFailed = false
    }

    public func navigationFailed(url: URL?, httpMethod: String?, navigationID: UInt64, cancelled: Bool) {
        guard navigationID != 0, navigationID == activeNavigationID, !cancelled,
              let url, AppleUrlRouter.isOnlineURL(url) else { return }
        failedOnlineURL = url
        failedHTTPMethod = httpMethod
        isViewingOnline = true
        onlineLoadFailed = true
    }

    public func requestBackToLocal() {
        activeNavigationID += 1
        failedOnlineURL = nil
        failedHTTPMethod = nil
        isViewingOnline = false
        onlineLoadFailed = false
        backToLocalTrigger += 1
    }

    public func requestOnlineRetry() {
        guard failedOnlineURL != nil else { return }
        activeNavigationID += 1
        onlineLoadFailed = false
        onlineRetryTrigger += 1
    }

    public func invalidateNavigation() {
        activeNavigationID += 1
    }
}
