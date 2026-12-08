import Foundation

struct ProxyConfig: Codable {
    let enabled: Bool
    let host: String?
    let port: Int?
    let username: String?
    let password: String?
    let exitIP: String?

    enum CodingKeys: String, CodingKey {
        case enabled
        case host
        case port
        case username
        case password
        case exitIP = "exit_ip"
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
