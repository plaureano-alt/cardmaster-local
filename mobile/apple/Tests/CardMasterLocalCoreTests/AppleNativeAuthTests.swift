import XCTest
@testable import CardMasterLocalCore

final class AppleNativeAuthTests: XCTestCase {
    func testSHA256HexMatchesKnownDigest() {
        XCTAssertEqual(
            AppleNativeAuthHelper.sha256Hex("abc"),
            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
        )
    }

    func testAuthorizedOriginRequiresOnlineMainFrame() {
        let online = URL(string: "https://cardmaster.plaureano.com/?client=app")!
        XCTAssertTrue(AppleNativeAuthHelper.isAuthorizedOrigin(url: online, isMainFrame: true))
        XCTAssertFalse(AppleNativeAuthHelper.isAuthorizedOrigin(url: online, isMainFrame: false))

        let local = URL(string: "http://127.0.0.1:8765/")!
        XCTAssertFalse(AppleNativeAuthHelper.isAuthorizedOrigin(url: local, isMainFrame: true))

        let foreign = URL(string: "https://appleid.apple.com/auth/authorize")!
        XCTAssertFalse(AppleNativeAuthHelper.isAuthorizedOrigin(url: foreign, isMainFrame: true))
        XCTAssertFalse(AppleNativeAuthHelper.isAuthorizedOrigin(url: nil, isMainFrame: true))
    }

    func testParseRequestValidatesRequiredFields() {
        XCTAssertNil(AppleNativeAuthHelper.parseRequest(body: "bad"))
        XCTAssertNil(AppleNativeAuthHelper.parseRequest(body: ["id": "", "nonce": "abc"]))
        XCTAssertNil(AppleNativeAuthHelper.parseRequest(body: ["id": "1", "nonce": ""]))
        XCTAssertNil(AppleNativeAuthHelper.parseRequest(body: ["id": "1", "nonce": String(repeating: "a", count: 300)]))
        let parsed = AppleNativeAuthHelper.parseRequest(body: ["id": "req-1", "nonce": "n-123"])
        XCTAssertEqual(parsed?.requestId, "req-1")
        XCTAssertEqual(parsed?.nonce, "n-123")
    }

    func testFormatFullNameAndEncodeResultJSON() {
        var name = PersonNameComponents()
        name.givenName = "Paulo"
        name.familyName = "Laureano"
        XCTAssertEqual(AppleNativeAuthHelper.formatFullName(name), "Paulo Laureano")
        XCTAssertEqual(AppleNativeAuthHelper.formatFullName(nil), "")

        let encoded = AppleNativeAuthHelper.encodeResultJSON(requestId: "r1", payload: [
            "id_token": "tok\"<>\n1",
            "cancelled": false,
        ])
        XCTAssertNotNil(encoded)
        let data = encoded!.data(using: .utf8)!
        let decoded = try? JSONSerialization.jsonObject(with: data) as? [String: Any]
        XCTAssertEqual(decoded?["id"] as? String, "r1")
        XCTAssertEqual(decoded?["id_token"] as? String, "tok\"<>\n1")
        XCTAssertEqual(decoded?["cancelled"] as? Bool, false)
    }
}
