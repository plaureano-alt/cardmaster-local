import XCTest
@testable import CardMasterLocalCore

final class AppleUrlRouterTests: XCTestCase {
    func testStartURLAndLocalNavigation() {
        XCTAssertEqual(AppleUrlRouter.startURL(port: 1234).absoluteString, "http://127.0.0.1:1234/")
        XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: URL(string: "http://127.0.0.1:1234/a")!, localPort: 1234))
        XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: URL(string: "about:blank")!, localPort: 1234))
    }

    func testExternalHTTPDoesNotTrustDifferentHostOrPort() {
        for value in ["https://plaureano.com/", "http://127.0.0.1:4321/", "https://127.0.0.1:1234/", "http://localhost:1234/"] {
            XCTAssertTrue(AppleUrlRouter.shouldOpenExternally(url: URL(string: value)!, localPort: 1234), value)
        }
        XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: URL(string: "mailto:test@example.com")!, localPort: 1234))
    }

    func testTrustedSiteStaysInWebView() {
        let url = URL(string: "https://cardmaster.plaureano.com/?client=app")!
        XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: url, localPort: 1234))
    }

    func testTrustedDestinationsStayInWebView() {
        let callback = URL(string: "https://cardmaster.plaureano.com")!
            .appendingPathComponent("api").appendingPathComponent("auth")
            .appendingPathComponent("apple").appendingPathComponent("callback")
        let urls = [
            URL(string: "https://cardmaster.plaureano.com/?client=app")!,
            callback,
            URL(string: "https://appleid.apple.com/auth/authorize")!,
            URL(string: "HTTPS://CARDMASTER.PLAUREANO.COM:443/")!
        ]
        for url in urls {
            XCTAssertTrue(AppleUrlRouter.isOnlineURL(url), url.absoluteString)
            XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: url, localPort: 1234), url.absoluteString)
            XCTAssertTrue(AppleUrlRouter.isViewingOnline(url: url, localPort: 1234))
        }
    }

    func testUntrustedDestinationsOpenExternally() {
        for value in [
            "https://plaureano.com/cardmaster/en/",
            "http://cardmaster.plaureano.com/",
            "https://cardmaster.plaureano.com.evil.example/",
            "https://user@cardmaster.plaureano.com/",
            "https://user:password@appleid.apple.com/",
            "https://cardmaster.plaureano.com:444/",
            "https://appleid.apple.com.evil.example/",
            "http://user@127.0.0.1:1234/"
        ] {
            let url = URL(string: value)!
            XCTAssertFalse(AppleUrlRouter.isOnlineURL(url), value)
            XCTAssertTrue(AppleUrlRouter.shouldOpenExternally(url: url, localPort: 1234), value)
            XCTAssertFalse(AppleUrlRouter.isViewingOnline(url: url, localPort: 1234), value)
        }
        XCTAssertFalse(AppleUrlRouter.isViewingOnline(url: URL(string: "http://127.0.0.1:1234/"), localPort: 1234))
        XCTAssertFalse(AppleUrlRouter.isViewingOnline(url: nil, localPort: 1234))
    }

    func testNavigationStateTracksTransitionsIndependentlyPerWindow() {
        let first = WebViewNavigationState()
        let second = WebViewNavigationState()
        let online = URL(string: "https://cardmaster.plaureano.com/?client=app")!
        let local = URL(string: "http://127.0.0.1:1234/")!

        first.beginNavigation(to: online, localPort: 1234)
        XCTAssertTrue(first.isViewingOnline)
        XCTAssertFalse(second.isViewingOnline)
        first.commitNavigation(to: online, localPort: 1234)
        XCTAssertTrue(first.isViewingOnline)
        first.requestBackToLocal()
        XCTAssertEqual(first.backToLocalTrigger, 1)
        XCTAssertEqual(second.backToLocalTrigger, 0)
        first.beginNavigation(to: local, localPort: 1234)
        first.commitNavigation(to: local, localPort: 1234)
        XCTAssertFalse(first.isViewingOnline)
    }

    func testOnlineFailureCanRetryOrReturnToLocal() {
        let state = WebViewNavigationState()
        let online = URL(string: "https://appleid.apple.com/auth/authorize")!
        let local = URL(string: "http://127.0.0.1:1234/")!
        state.beginNavigation(to: online, localPort: 1234)
        state.navigationFailed(url: online, localPort: 1234, cancelled: false)
        XCTAssertTrue(state.isViewingOnline)
        XCTAssertTrue(state.onlineLoadFailed)
        XCTAssertEqual(state.failedOnlineURL, online)
        state.requestOnlineRetry()
        XCTAssertEqual(state.onlineRetryTrigger, 1)
        XCTAssertFalse(state.onlineLoadFailed)
        state.navigationFailed(url: online, localPort: 1234, cancelled: false)
        state.requestBackToLocal()
        XCTAssertFalse(state.onlineLoadFailed)
        XCTAssertNil(state.failedOnlineURL)
        XCTAssertEqual(state.backToLocalTrigger, 1)
        state.beginNavigation(to: local, localPort: 1234)
        state.navigationFailed(url: online, localPort: 1234, cancelled: true)
        XCTAssertFalse(state.isViewingOnline)
        XCTAssertFalse(state.onlineLoadFailed)
    }

    func testLateOnlineFailureDoesNotUndoReturnToLocal() {
        let state = WebViewNavigationState()
        let online = URL(string: "https://cardmaster.plaureano.com/")!
        state.beginNavigation(to: online, localPort: 1234)
        state.requestBackToLocal()
        state.navigationFailed(url: online, localPort: 1234, cancelled: false)
        XCTAssertFalse(state.isViewingOnline)
        XCTAssertFalse(state.onlineLoadFailed)
    }
}
