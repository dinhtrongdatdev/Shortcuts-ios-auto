import Foundation

/// One install of MusicBridgeApp on one iPhone, kept on this Mac.
struct InstallRecord: Codable, Identifiable, Hashable {
    var id = UUID()
    var udid: String
    var name: String
    var model: String
    var iosVersion: String
    var appVersion: String
    var serverURL: String
    var gitCommit: String
    var teamID: String
    /// nil in records from before the bundle ID could change per team: the
    /// default one.
    var bundleID: String?
    /// When the provisioning profile the app was signed with ends: after it
    /// the app no longer opens on the iPhone until it is installed again.
    var profileExpires: Date?
    /// "devicectl" or "pymobiledevice3".
    var method: String
    var installedAt: Date
}

/// An iPhone this Mac has seen plugged in, or named by hand: the profile
/// lists only UDIDs.
struct KnownDevice: Codable, Hashable {
    var name: String
    var model: String
    var iosVersion: String
    /// Named by hand ("Đặt tên…"): the iPhone's own name does not replace it.
    var custom = false
}

/// ~/Library/Application Support/MusicBridgeInstaller: the install history
/// (history.json) and the full build logs (logs/).
enum Storage {
    static let dir: URL = {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        let dir = base.appendingPathComponent("MusicBridgeInstaller", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir.appendingPathComponent("logs"), withIntermediateDirectories: true)
        return dir
    }()

    static var historyURL: URL { dir.appendingPathComponent("history.json") }
    static var logsDir: URL { dir.appendingPathComponent("logs", isDirectory: true) }

    static var knownURL: URL { dir.appendingPathComponent("known-devices.json") }

    /// App Store Connect API keys (.p8), readable by this user only.
    static let keysDir: URL = {
        let keys = dir.appendingPathComponent("keys", isDirectory: true)
        try? FileManager.default.createDirectory(at: keys, withIntermediateDirectories: true,
                                                 attributes: [.posixPermissions: 0o700])
        return keys
    }()

    static func loadKnown() -> [String: KnownDevice] {
        guard let data = try? Data(contentsOf: knownURL) else { return [:] }
        return (try? JSONDecoder().decode([String: KnownDevice].self, from: data)) ?? [:]
    }

    static func saveKnown(_ known: [String: KnownDevice]) {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        if let data = try? encoder.encode(known) {
            try? data.write(to: knownURL, options: .atomic)
        }
    }

    static func loadHistory() -> [InstallRecord] {
        guard let data = try? Data(contentsOf: historyURL) else { return [] }
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        return (try? decoder.decode([InstallRecord].self, from: data)) ?? []
    }

    static func saveHistory(_ records: [InstallRecord]) {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
        if let data = try? encoder.encode(records) {
            try? data.write(to: historyURL, options: .atomic)
        }
    }

    /// Saves a full build log and returns its path.
    static func saveLog(_ text: String, prefix: String) -> String {
        let f = DateFormatter()
        f.dateFormat = "yyyyMMdd-HHmmss"
        let url = logsDir.appendingPathComponent("\(prefix)-\(f.string(from: Date())).log")
        try? text.write(to: url, atomically: true, encoding: .utf8)
        return url.path
    }
}
