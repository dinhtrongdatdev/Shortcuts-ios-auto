import Foundation

/// "📍 Ping" from the dashboard: show which physical iPhone this is.
/// `{"type":"identify","ping_id":"idf_…","label":"Máy 03","duration_sec":60}`.
/// It never goes to the Shortcuts queue (it has no task_id).
struct IdentifyRequest: Decodable, Identifiable, Equatable {
    static let messageType = "identify"
    static let defaultDurationSec = 60

    var id: String { pingId }
    let type: String
    let pingId: String
    /// The phone's name on the dashboard, e.g. "Máy 03".
    let label: String
    /// How long the alert stays up before it expires on its own.
    let durationSec: Int

    enum CodingKeys: String, CodingKey {
        case type
        case pingId = "ping_id"
        case label
        case durationSec = "duration_sec"
    }

    init(type: String = IdentifyRequest.messageType, pingId: String, label: String, durationSec: Int = IdentifyRequest.defaultDurationSec) {
        self.type = type
        self.pingId = pingId
        self.label = label
        self.durationSec = durationSec
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        type = try c.decode(String.self, forKey: .type)
        pingId = try c.decode(String.self, forKey: .pingId)
        label = (try? c.decodeIfPresent(String.self, forKey: .label)) ?? ""
        let duration = (try? c.decodeIfPresent(Int.self, forKey: .durationSec)) ?? nil
        if let duration = duration, duration > 0 {
            durationSec = duration
        } else {
            durationSec = Self.defaultDurationSec
        }
    }
}
