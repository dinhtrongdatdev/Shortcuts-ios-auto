import Foundation

struct ProxyConfig: Codable {
    let enabled: Bool
    let host: String?
    let port: Int?
    let username: String?
    let password: String?
    let exitIP: String?
    /// When the backend last gave the proxy a new IP (Unix seconds); nil
    /// from a backend that does not say. A later one than the tunnel's
    /// means the sessions through the proxy are dead.
    let rotatedAt: Int64?

    enum CodingKeys: String, CodingKey {
        case enabled
        case host
        case port
        case username
        case password
        case exitIP = "exit_ip"
        case rotatedAt = "rotated_at"
    }

    var isValid: Bool {
        guard enabled, let host = host, !host.isEmpty, let port = port, port > 0 else { return false }
        return true
    }
}

struct ProxyPayload: Codable {
    let taskId: String
    let action: String
    let proxy: ProxyConfig?
    let timestamp: Int64?

    enum CodingKeys: String, CodingKey {
        case taskId = "task_id"
        case action
        case proxy
        case timestamp
    }
}
