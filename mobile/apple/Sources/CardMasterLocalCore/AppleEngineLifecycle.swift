import Foundation

public enum AppleHealthStatus: String {
    case healthy, dead, unknown
}

public protocol AppleEngineBackend: AnyObject {
    func currentPort() -> Int
    func healthStatus() -> AppleHealthStatus
    func start(localhostOnly: Bool) throws -> Int
    func stop() throws
}

public final class AppleEngineLifecycle {
    private let backend: AppleEngineBackend
    private let lock = NSRecursiveLock()
    public private(set) var pendingMode: Bool?
    public private(set) var switchErrorMessage: String?

    public init(backend: AppleEngineBackend) {
        self.backend = backend
    }

    public func start(localhostOnly: Bool) throws -> Int {
        lock.lock()
        defer { lock.unlock() }
        let port = backend.currentPort()
        if port > 0 {
            if backend.healthStatus() != .dead { return port }
            try backend.stop()
        }
        return try validatedStart(localhostOnly: localhostOnly)
    }

    public func stop() throws {
        lock.lock()
        defer { lock.unlock() }
        try backend.stop()
    }

    public func restart(localhostOnly: Bool) throws -> Int {
        lock.lock()
        defer { lock.unlock() }
        try backend.stop()
        return try validatedStart(localhostOnly: localhostOnly)
    }

    public func switchMode(localhostOnly: Bool) throws -> Int {
        lock.lock()
        defer { lock.unlock() }
        pendingMode = localhostOnly
        return try retryPendingSwitch()
    }

    public func revertFailedModeSwitch(previousLocalhostOnly: Bool) throws -> Int {
        lock.lock()
        defer { lock.unlock() }
        precondition(pendingMode != nil && switchErrorMessage != nil, "No failed mode switch")
        pendingMode = previousLocalhostOnly
        return try retryPendingSwitch()
    }

    public func resume(localhostOnly: Bool) throws -> Int {
        lock.lock()
        defer { lock.unlock() }
        if pendingMode != nil { return try retryPendingSwitch() }
        return try start(localhostOnly: localhostOnly)
    }

    private func retryPendingSwitch() throws -> Int {
        guard let mode = pendingMode else { preconditionFailure("No pending mode switch") }
        do {
            let port = try restart(localhostOnly: mode)
            pendingMode = nil
            switchErrorMessage = nil
            return port
        } catch {
            let requested = mode ? "localhost-only" : "LAN-enabled"
            switchErrorMessage = "The switch to \(requested) mode failed: \(error.localizedDescription)"
            throw error
        }
    }

    private func validatedStart(localhostOnly: Bool) throws -> Int {
        let port = try backend.start(localhostOnly: localhostOnly)
        guard (1...65535).contains(port) else {
            throw NSError(domain: "CardMasterLocal", code: 1, userInfo: [NSLocalizedDescriptionKey: "The server did not return a valid port."])
        }
        return port
    }

    public static func requiresRestartConfirmation(activeRooms: Int?) -> Bool {
        true
    }

    public static func parseLANURLsJSON(_ json: String) -> [String] {
        guard let data = json.data(using: .utf8),
              let urls = try? JSONDecoder().decode([String].self, from: data) else { return [] }
        return urls
    }
}

public struct AppleWebContentRecovery {
    public private(set) var isPending = false
    public private(set) var loadFailed = false
    private var retries = 0

    public init() {}

    public mutating func request() {
        isPending = true
    }

    public mutating func navigationSucceeded() {
        clearFailure()
    }

    public mutating func clearFailure() {
        retries = 0
        isPending = false
        loadFailed = false
    }

    public mutating func recoveryFailed() {
        isPending = false
        loadFailed = true
    }

    public mutating func manualRetry() {
        retries = 0
        loadFailed = false
        isPending = true
    }

    public mutating func shouldRetryAfterFailure(url: URL?, localPort: Int, cancelled: Bool) -> Bool {
        guard !cancelled, let url,
              url.scheme?.lowercased() == "http",
              url.host == "127.0.0.1", url.port == localPort,
              url.user == nil, url.password == nil else { return false }
        return consumeRetry()
    }

    public mutating func shouldRetryAfterWebContentTermination() -> Bool {
        consumeRetry()
    }

    private mutating func consumeRetry() -> Bool {
        guard !loadFailed, retries < 2 else {
            recoveryFailed()
            return false
        }
        retries += 1
        return true
    }

    public mutating func engineReady(port: Int) -> URL? {
        guard isPending, (1...65535).contains(port) else { return nil }
        isPending = false
        return AppleUrlRouter.startURL(port: port)
    }
}
