import Foundation

public protocol AppleUpstreamWebSocketTask: AnyObject {
    func resume()
    func send(_ message: URLSessionWebSocketTask.Message, completionHandler: @escaping @Sendable (Error?) -> Void)
    func receive(completionHandler: @escaping @Sendable (Result<URLSessionWebSocketTask.Message, Error>) -> Void)
    func cancel(with closeCode: URLSessionWebSocketTask.CloseCode, reason: Data?)
}

extension URLSessionWebSocketTask: AppleUpstreamWebSocketTask {}

private final class FetchBox: @unchecked Sendable {
    var outcome: Result<Data, Error>
    init(initial: Result<Data, Error>) { self.outcome = initial }
}

private final class WebSocketStateBox: @unchecked Sendable {
    private let lock = NSLock()
    private var finished = false
    private var outcome: Result<Data, Error>
    private let task: AppleUpstreamWebSocketTask
    private let sem = DispatchSemaphore(value: 0)

    init(task: AppleUpstreamWebSocketTask, initial: Result<Data, Error>) {
        self.task = task
        self.outcome = initial
    }

    var isFinished: Bool {
        lock.lock()
        defer { lock.unlock() }
        return finished
    }

    func finish(_ result: Result<Data, Error>, closeCode: URLSessionWebSocketTask.CloseCode) {
        lock.lock()
        let first = !finished
        if first {
            finished = true
            outcome = result
        }
        lock.unlock()
        if first {
            task.cancel(with: closeCode, reason: nil)
            sem.signal()
        }
    }

    func wait(timeout: TimeInterval) -> Result<Data, Error>? {
        if sem.wait(timeout: .now() + timeout) == .timedOut {
            return nil
        }
        lock.lock()
        defer { lock.unlock() }
        return outcome
    }
}

public final class AppleUpstreamTransport {
    public enum TransportError: Error {
        case invalidURL
        case badStatus(Int)
        case payloadTooLarge
        case timedOut
        case invalidLeaderboard
    }

    private let session: URLSession
    private let timeout: TimeInterval
    private let webSocketFactory: (URLSession, URL) -> AppleUpstreamWebSocketTask

    public init(
        session: URLSession = AppleUpstreamTransport.makeDefaultSession(),
        timeout: TimeInterval = 3.0,
        webSocketFactory: ((URLSession, URL) -> AppleUpstreamWebSocketTask)? = nil
    ) {
        self.session = session
        self.timeout = timeout
        self.webSocketFactory = webSocketFactory ?? { session, url in
            let task = session.webSocketTask(with: url)
            task.maximumMessageSize = 1_048_576
            return task
        }
    }

    public static func makeDefaultSession() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.httpShouldSetCookies = false
        config.httpCookieAcceptPolicy = .never
        config.urlCache = nil
        config.timeoutIntervalForRequest = 3.0
        config.timeoutIntervalForResource = 3.0
        return URLSession(configuration: config)
    }

    public func fetch(rawURL: String, maxBytes: Int64) throws -> Data {
        guard maxBytes >= 0,
              let url = URL(string: rawURL),
              url.scheme?.lowercased() == "https",
              url.host?.isEmpty == false,
              url.user == nil,
              url.password == nil else {
            throw TransportError.invalidURL
        }
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: timeout)
        request.httpMethod = "GET"
        request.httpShouldHandleCookies = false

        let sem = DispatchSemaphore(value: 0)
        let box = FetchBox(initial: .failure(TransportError.timedOut))
        let task = session.dataTask(with: request) { data, response, error in
            defer { sem.signal() }
            if let error {
                box.outcome = .failure(error)
                return
            }
            guard let http = response as? HTTPURLResponse else {
                box.outcome = .failure(TransportError.invalidURL)
                return
            }
            guard http.statusCode == 200 else {
                box.outcome = .failure(TransportError.badStatus(http.statusCode))
                return
            }
            let body = data ?? Data()
            if Int64(body.count) > maxBytes {
                box.outcome = .failure(TransportError.payloadTooLarge)
                return
            }
            box.outcome = .success(body)
        }
        task.resume()
        if sem.wait(timeout: .now() + timeout) == .timedOut {
            task.cancel()
            throw TransportError.timedOut
        }
        return try box.outcome.get()
    }

    public func fetchLeaderboard(wsURL: String, game: String) throws -> Data {
        guard !game.isEmpty,
              let url = URL(string: wsURL),
              url.scheme?.lowercased() == "wss",
              url.host?.isEmpty == false,
              url.user == nil,
              url.password == nil else {
            throw TransportError.invalidURL
        }

        let payloadData = try JSONSerialization.data(withJSONObject: [
            "t": "leaderboard",
            "game": game,
            "anonymous": true,
        ])
        guard let payloadText = String(data: payloadData, encoding: .utf8) else {
            throw TransportError.invalidLeaderboard
        }

        let task = webSocketFactory(session, url)
        task.resume()

        let state = WebSocketStateBox(task: task, initial: .failure(TransportError.timedOut))

        @Sendable func receiveNext() {
            task.receive { result in
                if state.isFinished { return }
                switch result {
                case .failure(let err):
                    state.finish(.failure(err), closeCode: .goingAway)
                case .success(let message):
                    let data: Data?
                    switch message {
                    case .string(let text):
                        data = text.data(using: .utf8)
                    case .data(let raw):
                        data = raw
                    @unknown default:
                        data = nil
                    }
                    if let data,
                       let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                       obj["t"] as? String == "leaderboard" {
                        state.finish(.success(data), closeCode: .normalClosure)
                    } else {
                        receiveNext()
                    }
                }
            }
        }

        task.send(.string(payloadText)) { err in
            if let err {
                state.finish(.failure(err), closeCode: .goingAway)
                return
            }
            receiveNext()
        }

        guard let outcome = state.wait(timeout: timeout) else {
            state.finish(.failure(TransportError.timedOut), closeCode: .goingAway)
            throw TransportError.timedOut
        }
        return try outcome.get()
    }
}
