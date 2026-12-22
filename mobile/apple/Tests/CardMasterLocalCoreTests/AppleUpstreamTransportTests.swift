import XCTest
@testable import CardMasterLocalCore

private final class MockURLProtocol: URLProtocol {
    static var handler: ((URLRequest) throws -> (HTTPURLResponse, Data))?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let handler = Self.handler else {
            client?.urlProtocol(self, didFailWithError: NSError(domain: "MockURLProtocol", code: 1))
            return
        }
        do {
            let (response, data) = try handler(request)
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}
}

private final class FakeWebSocketTask: AppleUpstreamWebSocketTask {
    var sentMessages: [URLSessionWebSocketTask.Message] = []
    var incoming: [Result<URLSessionWebSocketTask.Message, Error>]
    var cancelledWith: URLSessionWebSocketTask.CloseCode?
    var blockForever = false
    private let cancelSignal = DispatchSemaphore(value: 0)

    init(incoming: [Result<URLSessionWebSocketTask.Message, Error>] = []) {
        self.incoming = incoming
    }

    func resume() {}

    func send(_ message: URLSessionWebSocketTask.Message, completionHandler: @escaping (Error?) -> Void) {
        sentMessages.append(message)
        completionHandler(nil)
    }

    func receive(completionHandler: @escaping (Result<URLSessionWebSocketTask.Message, Error>) -> Void) {
        if blockForever {
            DispatchQueue.global().async {
                _ = self.cancelSignal.wait(timeout: .now() + 5)
                completionHandler(.failure(NSError(domain: NSURLErrorDomain, code: NSURLErrorCancelled)))
            }
            return
        }
        if incoming.isEmpty {
            completionHandler(.failure(NSError(domain: "FakeWS", code: 2)))
            return
        }
        completionHandler(incoming.removeFirst())
    }

    func cancel(with closeCode: URLSessionWebSocketTask.CloseCode, reason: Data?) {
        cancelledWith = closeCode
        cancelSignal.signal()
    }
}

final class AppleUpstreamTransportTests: XCTestCase {
    private func makeSession() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [MockURLProtocol.self]
        return URLSession(configuration: config)
    }

    override func tearDown() {
        MockURLProtocol.handler = nil
        super.tearDown()
    }

    func testFetchRejectsNonHTTPSURL() {
        let transport = AppleUpstreamTransport(session: makeSession())
        XCTAssertThrowsError(try transport.fetch(rawURL: "http://cardmaster.plaureano.com/api/home", maxBytes: 1024))
    }

    func testFetchRejectsOversizedBody() {
        let url = URL(string: "https://example.invalid/asset")!
        MockURLProtocol.handler = { _ in
            (HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!, Data(repeating: 65, count: 10))
        }
        let transport = AppleUpstreamTransport(session: makeSession())
        XCTAssertThrowsError(try transport.fetch(rawURL: url.absoluteString, maxBytes: 8))
    }

    func testFetchRejectsNon200Status() {
        let url = URL(string: "https://example.invalid/api/home")!
        MockURLProtocol.handler = { _ in
            (HTTPURLResponse(url: url, statusCode: 503, httpVersion: nil, headerFields: nil)!, Data("busy".utf8))
        }
        let transport = AppleUpstreamTransport(session: makeSession())
        XCTAssertThrowsError(try transport.fetch(rawURL: url.absoluteString, maxBytes: 1024))
    }

    func testFetchReturnsValidBody() throws {
        let url = URL(string: "https://example.invalid/api/home?lang=en")!
        let expected = Data("{\"clippings\":[]}".utf8)
        MockURLProtocol.handler = { req in
            XCTAssertEqual(req.url?.absoluteString, url.absoluteString)
            return (HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!, expected)
        }
        let transport = AppleUpstreamTransport(session: makeSession())
        let got = try transport.fetch(rawURL: url.absoluteString, maxBytes: 1024)
        XCTAssertEqual(got, expected)
    }

    func testFetchLeaderboardRejectsNonWSSURL() {
        let transport = AppleUpstreamTransport(session: makeSession())
        XCTAssertThrowsError(try transport.fetchLeaderboard(wsURL: "ws://cardmaster.plaureano.com/ws", game: "king"))
    }

    func testFetchLeaderboardIgnoresOtherFramesAndReturnsLeaderboard() throws {
        let expectedJSON = "{\"v\":0,\"t\":\"leaderboard\",\"game\":\"king\",\"rows\":[]}"
        let fakeTask = FakeWebSocketTask(incoming: [
            .success(.string("{\"v\":0,\"t\":\"rooms\",\"rooms\":[]}")),
            .success(.string(expectedJSON)),
        ])
        let transport = AppleUpstreamTransport(
            session: makeSession(),
            webSocketFactory: { _, _ in fakeTask }
        )
        let data = try transport.fetchLeaderboard(wsURL: "wss://cardmaster.plaureano.com/ws", game: "king")
        XCTAssertEqual(String(data: data, encoding: .utf8), expectedJSON)
        XCTAssertEqual(fakeTask.cancelledWith, .normalClosure)
        guard case let .string(sent)? = fakeTask.sentMessages.first,
              let sentData = sent.data(using: .utf8),
              let sentObj = try JSONSerialization.jsonObject(with: sentData) as? [String: Any] else {
            return XCTFail("expected JSON leaderboard request")
        }
        XCTAssertEqual(sentObj["t"] as? String, "leaderboard")
        XCTAssertEqual(sentObj["game"] as? String, "king")
        XCTAssertEqual(sentObj["anonymous"] as? Bool, true)
    }

    func testFetchLeaderboardTimesOutWhenServerSilent() {
        let fakeTask = FakeWebSocketTask()
        fakeTask.blockForever = true
        let transport = AppleUpstreamTransport(
            session: makeSession(),
            timeout: 0.15,
            webSocketFactory: { _, _ in fakeTask }
        )
        XCTAssertThrowsError(try transport.fetchLeaderboard(wsURL: "wss://cardmaster.plaureano.com/ws", game: "king"))
        XCTAssertNotNil(fakeTask.cancelledWith)
    }
}
