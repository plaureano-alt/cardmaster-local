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
        let url: URL
        let httpMethod: String?
    }

    struct Pending {
        let url: URL
        let httpMethod: String?
        let mayBeRedirect: Bool
    }

    private struct Tracked {
        let navigation: AnyObject
        let request: Request
    }

    private(set) var pending: Pending?
    private var requests: [ObjectIdentifier: Tracked] = [:]

    func prepare(url: URL, httpMethod: String?, mayBeRedirect: Bool) {
        pending = Pending(url: url, httpMethod: httpMethod, mayBeRedirect: mayBeRedirect)
    }

    func started(_ navigation: AnyObject, navigationID: UInt64) {
        guard let pending else { return }
        let request = Request(id: navigationID, url: pending.url, httpMethod: pending.httpMethod)
        requests[ObjectIdentifier(navigation)] = Tracked(navigation: navigation, request: request)
        self.pending = nil
    }

    func redirected(_ navigation: AnyObject, activeNavigationID: UInt64) {
        let key = ObjectIdentifier(navigation)
        guard let pending, pending.mayBeRedirect,
              requests[key]?.request.id == activeNavigationID else { return }
        let request = Request(id: activeNavigationID, url: pending.url, httpMethod: pending.httpMethod)
        requests[key] = Tracked(navigation: navigation, request: request)
        self.pending = nil
    }

    func request(for navigation: AnyObject) -> Request? {
        requests[ObjectIdentifier(navigation)]?.request
    }

    func remove(_ navigation: AnyObject) {
        requests.removeValue(forKey: ObjectIdentifier(navigation))
    }

    func clear() {
        pending = nil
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
    private var pendingURL: URL?

    public init() {}

    public var onlineRetryURL: URL? {
        failedOnlineURL.map { AppleUrlRouter.retryURL(for: $0, httpMethod: failedHTTPMethod) }
    }

    @discardableResult
    public func beginNavigation(to url: URL, localPort: Int) -> UInt64 {
        activeNavigationID += 1
        pendingURL = url
        failedOnlineURL = nil
        failedHTTPMethod = nil
        isViewingOnline = AppleUrlRouter.isViewingOnline(url: url, localPort: localPort)
        onlineLoadFailed = false
        return activeNavigationID
    }

    public func commitNavigation(to url: URL?, localPort: Int, navigationID: UInt64) {
        guard navigationID == activeNavigationID else { return }
        pendingURL = url
        isViewingOnline = AppleUrlRouter.isViewingOnline(url: url, localPort: localPort)
        onlineLoadFailed = false
    }

    public func navigationFailed(url: URL?, httpMethod: String?, navigationID: UInt64, cancelled: Bool) {
        guard navigationID == activeNavigationID, !cancelled, let url, AppleUrlRouter.isOnlineURL(url),
              pendingURL.map(AppleUrlRouter.isOnlineURL) == true else { return }
        pendingURL = url
        failedOnlineURL = url
        failedHTTPMethod = httpMethod
        isViewingOnline = true
        onlineLoadFailed = true
    }

    public func requestBackToLocal() {
        activeNavigationID += 1
        pendingURL = nil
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
}
