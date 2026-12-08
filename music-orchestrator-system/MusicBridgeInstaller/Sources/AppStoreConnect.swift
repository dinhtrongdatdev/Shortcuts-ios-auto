import CryptoKit
import Foundation

/// A Team Key of the App Store Connect API (App Store Connect › Users and
/// Access › Integrations › App Store Connect API). Xcode registers to the
/// team only the iPhones it can build for, and Xcode 27 cannot build for
/// iPhones on iOS 16 and older (devicectl: pairing "unsupported"); with this
/// key the installer registers them itself. The private key (.p8) is copied
/// to Storage.keysDir; the IDs are kept in the app's settings.
struct APIKey: Codable, Hashable {
    var issuerID: String
    var keyID: String
    /// The team the key belongs to (the team selected when it was added).
    var teamID: String

    var file: URL { Storage.keysDir.appendingPathComponent("AuthKey_\(keyID).p8") }

    static func isValidKeyID(_ s: String) -> Bool {
        s.count == 10 && s.allSatisfy { $0.isASCII && ($0.isUppercase || $0.isNumber) }
    }

    static func isValidIssuerID(_ s: String) -> Bool { UUID(uuidString: s) != nil }
}

/// An iPhone registered to the team on Apple's side.
struct AppleDevice: Hashable {
    var id: String
    var name: String
    var udid: String
    /// "ENABLED", "DISABLED", or "PROCESSING": once a team has more than 10
    /// iPhones, Apple takes 24 to 72 hours to process a new one, and until
    /// then no profile has it. A processing device cannot be enabled (the
    /// PATCH answers 409 "A device with number '<id>' already exists").
    var status: String

    var isDisabled: Bool { status == "DISABLED" }
    /// Registered, but not in profiles yet: Apple is still processing it.
    var isWaiting: Bool { status != "ENABLED" && status != "DISABLED" }

    /// What Apple's processing of a new iPhone means here.
    static let waitingHint = "Team đã có hơn 10 iPhone nên Apple cần 24–72 giờ xử lý máy mới rồi mới cho vào profile (xem ở developer.apple.com › Devices: hết \"Processing\" là cài được)."
}

enum AppStoreConnect {
    private static let base = "https://api.appstoreconnect.apple.com/v1/"

    /// A token for the API: a JWT signed with the key (ES256), valid for
    /// 10 minutes.
    static func token(_ key: APIKey, pem: String? = nil) throws -> String {
        let text = try pem ?? String(contentsOf: key.file, encoding: .utf8)
        let privateKey: P256.Signing.PrivateKey
        do {
            privateKey = try P256.Signing.PrivateKey(pemRepresentation: text)
        } catch {
            throw PipelineError("File khoá không đọc được (cần file AuthKey_….p8 tải từ App Store Connect).")
        }
        let now = Int(Date().timeIntervalSince1970)
        let header: [String: Any] = ["alg": "ES256", "kid": key.keyID, "typ": "JWT"]
        let claims: [String: Any] = ["iss": key.issuerID, "iat": now, "exp": now + 600, "aud": "appstoreconnect-v1"]
        let head = try base64URL(JSONSerialization.data(withJSONObject: header, options: .sortedKeys))
        let body = try base64URL(JSONSerialization.data(withJSONObject: claims, options: .sortedKeys))
        let signature = try privateKey.signature(for: Data("\(head).\(body)".utf8))
        return "\(head).\(body).\(base64URL(signature.rawRepresentation))"
    }

    private static func base64URL(_ data: Data) -> String {
        data.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    /// One call to the API; the JSON it answers. pem replaces the key file
    /// (to check a key before it is saved).
    private static func call(_ key: APIKey, _ method: String, _ path: String, query: [URLQueryItem] = [],
                             body: [String: Any]? = nil, pem: String? = nil) async throws -> [String: Any] {
        var parts = URLComponents(string: path.hasPrefix("https://") ? path : base + path)
        if !query.isEmpty { parts?.queryItems = query }
        guard let url = parts?.url else { throw PipelineError("Địa chỉ API sai: \(path)") }
        var request = URLRequest(url: url, timeoutInterval: 30)
        request.httpMethod = method
        request.setValue("Bearer \(try token(key, pem: pem))", forHTTPHeaderField: "Authorization")
        if let body {
            request.httpBody = try JSONSerialization.data(withJSONObject: body)
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        let data: Data, response: URLResponse
        do {
            (data, response) = try await URLSession.shared.data(for: request)
        } catch {
            throw PipelineError("Không gọi được App Store Connect API: \(error.localizedDescription)")
        }
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        let json = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] ?? [:]
        guard (200..<300).contains(status) else {
            let details = (json["errors"] as? [[String: Any]] ?? [])
                .compactMap { ($0["detail"] as? String) ?? ($0["title"] as? String) }
            var msg = "App Store Connect API trả lỗi \(status): "
                + (details.isEmpty ? String(decoding: data.prefix(300), as: UTF8.self) : details.joined(separator: "; "))
            if status == 401 { msg += "\nKiểm tra Issuer ID, Key ID và file .p8 (khoá có thể đã bị thu hồi)." }
            if status == 403 { msg += "\nKhoá không đủ quyền: tạo khoá với quyền Admin." }
            throw PipelineError(msg)
        }
        return json
    }

    /// The iPhones registered to the key's team.
    static func devices(_ key: APIKey, pem: String? = nil) async throws -> [AppleDevice] {
        var out: [AppleDevice] = []
        var next: String? = "devices"
        var query = [URLQueryItem(name: "filter[platform]", value: "IOS"), URLQueryItem(name: "limit", value: "200")]
        while let path = next {
            let json = try await call(key, "GET", path, query: query, pem: pem)
            out += (json["data"] as? [[String: Any]] ?? []).compactMap(device)
            next = (json["links"] as? [String: Any])?["next"] as? String
            query = []  // the next link carries its own query
        }
        return out
    }

    /// Registers an iPhone to the key's team.
    static func register(_ key: APIKey, name: String, udid: String) async throws -> AppleDevice {
        let body: [String: Any] = ["data": ["type": "devices",
                                            "attributes": ["name": name, "platform": "IOS", "udid": udid]]]
        let json = try await call(key, "POST", "devices", body: body)
        guard let d = (json["data"] as? [String: Any]).flatMap(device) else {
            throw PipelineError("App Store Connect API không trả về máy vừa đăng ký.")
        }
        return d
    }

    /// Turns a registered iPhone that was disabled back on.
    static func enable(_ key: APIKey, _ d: AppleDevice) async throws {
        let body: [String: Any] = ["data": ["type": "devices", "id": d.id, "attributes": ["status": "ENABLED"]]]
        _ = try await call(key, "PATCH", "devices/\(d.id)", body: body)
    }

    /// The team (App ID prefix) that has bundleID, if any team of the key has
    /// it: tells whether a key belongs to the selected team.
    static func teamOf(bundleID: String, key: APIKey, pem: String? = nil) async throws -> String? {
        let json = try await call(key, "GET", "bundleIds",
                                  query: [URLQueryItem(name: "filter[identifier]", value: bundleID)], pem: pem)
        for item in json["data"] as? [[String: Any]] ?? [] {
            let a = item["attributes"] as? [String: Any] ?? [:]
            if a["identifier"] as? String == bundleID { return a["seedId"] as? String }
        }
        return nil
    }

    private static func device(_ item: [String: Any]) -> AppleDevice? {
        guard let id = item["id"] as? String, let a = item["attributes"] as? [String: Any],
              let udid = a["udid"] as? String else { return nil }
        return AppleDevice(id: id, name: a["name"] as? String ?? "", udid: udid, status: a["status"] as? String ?? "")
    }
}
