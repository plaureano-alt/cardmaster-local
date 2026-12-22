import Foundation
import Combine

public enum AppleUrlRouter {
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
}

public final class WebViewNavigationState: ObservableObject {
    @Published public private(set) var isViewingOnline = false
    @Published public private(set) var onlineLoadFailed = false
    @Published public private(set) var backToLocalTrigger = 0
    @Published public private(set) var onlineRetryTrigger = 0
    public private(set) var failedOnlineURL: URL?
    private var pendingURL: URL?

    public init() {}

    public func beginNavigation(to url: URL, localPort: Int) {
        pendingURL = url
        isViewingOnline = AppleUrlRouter.isViewingOnline(url: url, localPort: localPort)
        onlineLoadFailed = false
    }

    public func commitNavigation(to url: URL?, localPort: Int) {
        pendingURL = url
        isViewingOnline = AppleUrlRouter.isViewingOnline(url: url, localPort: localPort)
        onlineLoadFailed = false
    }

    public func navigationFailed(url: URL?, localPort: Int, cancelled: Bool) {
        guard !cancelled, let url, AppleUrlRouter.isOnlineURL(url),
              pendingURL.map(AppleUrlRouter.isOnlineURL) == true else { return }
        pendingURL = url
        failedOnlineURL = url
        isViewingOnline = true
        onlineLoadFailed = true
    }

    public func requestBackToLocal() {
        pendingURL = nil
        failedOnlineURL = nil
        isViewingOnline = false
        onlineLoadFailed = false
        backToLocalTrigger += 1
    }

    public func requestOnlineRetry() {
        guard failedOnlineURL != nil else { return }
        onlineLoadFailed = false
        onlineRetryTrigger += 1
    }
}
