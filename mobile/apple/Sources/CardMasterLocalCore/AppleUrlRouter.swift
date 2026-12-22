import Foundation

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
                 url.port == localPort && url.user == nil && url.password == nil)
    }
}
