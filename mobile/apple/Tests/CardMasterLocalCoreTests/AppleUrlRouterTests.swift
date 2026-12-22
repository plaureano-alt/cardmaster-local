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
}
