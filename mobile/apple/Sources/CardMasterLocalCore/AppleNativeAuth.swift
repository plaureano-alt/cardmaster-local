import CryptoKit
import Foundation

public enum AppleNativeAuthHelper {
    public static func sha256Hex(_ input: String) -> String {
        let digest = SHA256.hash(data: Data(input.utf8))
        return digest.map { String(format: "%02x", $0) }.joined()
    }

    public static func isAuthorizedOrigin(url: URL?, isMainFrame: Bool) -> Bool {
        guard isMainFrame, let url else { return false }
        guard url.scheme?.lowercased() == "https",
              url.user == nil, url.password == nil,
              url.port == nil || url.port == 443,
              url.host?.lowercased() == "cardmaster.plaureano.com" else {
            return false
        }
        return true
    }

    public static func parseRequest(body: Any) -> (requestId: String, nonce: String)? {
        guard let dict = body as? [String: Any],
              let requestId = dict["id"] as? String, !requestId.isEmpty, requestId.count <= 128,
              let nonce = dict["nonce"] as? String, !nonce.isEmpty, nonce.count <= 256 else {
            return nil
        }
        return (requestId, nonce)
    }

    public static func formatFullName(_ components: PersonNameComponents?) -> String {
        guard let components else { return "" }
        let parts = [components.givenName, components.familyName]
            .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        return parts.joined(separator: " ")
    }

    public static func encodeResultJSON(requestId: String, payload: [String: Any]) -> String? {
        var object = payload
        object["id"] = requestId
        guard JSONSerialization.isValidJSONObject(object),
              let data = try? JSONSerialization.data(withJSONObject: object, options: []),
              let json = String(data: data, encoding: .utf8) else {
            return nil
        }
        return json
    }
}
