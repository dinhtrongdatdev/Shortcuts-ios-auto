import Foundation

/// A team of an Apple ID signed in to Xcode (Xcode › Settings › Accounts).
struct Team: Identifiable, Hashable {
    var id: String
    var name: String
    /// Personal Team of a free Apple ID: profiles last 7 days.
    var isFree: Bool

    var label: String { "\(name) — \(id)" + (isFree ? " · miễn phí, profile 7 ngày" : "") }
}

/// The provisioning profile MusicBridgeApp is signed with: which iPhones it
/// may run on (the devices registered to the team) and until when.
struct ProfileInfo: Equatable {
    var name: String
    var teamID: String
    var appID: String
    var created: Date
    var expires: Date
    /// UDIDs, upper-cased.
    var devices: [String]

    func has(_ udid: String) -> Bool { devices.contains(udid.uppercased()) }
}

enum Signing {
    static let appBundleID = "com.musicbridge.MusicBridgeApp"

    /// Teams of the Apple IDs signed in to Xcode, paid teams first.
    static func xcodeTeams() -> [Team] {
        guard let byAccount = UserDefaults(suiteName: "com.apple.dt.Xcode")?
            .dictionary(forKey: "IDEProvisioningTeamByIdentifier") else { return [] }
        var teams: [Team] = []
        for case let list as [[String: Any]] in byAccount.values {
            for item in list {
                guard let id = item["teamID"] as? String, !teams.contains(where: { $0.id == id }) else { continue }
                teams.append(Team(id: id, name: item["teamName"] as? String ?? id,
                                  isFree: item["isFreeProvisioningTeam"] as? Bool ?? false))
            }
        }
        return teams.sorted { ($0.isFree ? 1 : 0, $0.name) < ($1.isFree ? 1 : 0, $1.name) }
    }

    /// Reads a .mobileprovision: the plist inside the CMS envelope is plain
    /// text, so no `security cms` is needed.
    static func readProfile(at path: String) -> ProfileInfo? {
        guard let data = FileManager.default.contents(atPath: path),
              let start = data.range(of: Data("<?xml".utf8)),
              let end = data.range(of: Data("</plist>".utf8), in: start.lowerBound..<data.endIndex),
              let plist = try? PropertyListSerialization.propertyList(
                  from: data.subdata(in: start.lowerBound..<end.upperBound), format: nil) as? [String: Any]
        else { return nil }
        let entitlements = plist["Entitlements"] as? [String: Any] ?? [:]
        return ProfileInfo(
            name: plist["Name"] as? String ?? "",
            teamID: (plist["TeamIdentifier"] as? [String])?.first ?? "",
            appID: entitlements["application-identifier"] as? String ?? "",
            created: plist["CreationDate"] as? Date ?? .distantPast,
            expires: plist["ExpirationDate"] as? Date ?? .distantPast,
            devices: (plist["ProvisionedDevices"] as? [String] ?? []).map { $0.uppercased() })
    }

    /// The newest profile Xcode keeps for MusicBridgeApp of team.
    static func latestProfile(teamID: String) -> ProfileInfo? {
        let home = Shell.home
        let dirs = [home + "/Library/Developer/Xcode/UserData/Provisioning Profiles",
                    home + "/Library/MobileDevice/Provisioning Profiles"]
        let fm = FileManager.default
        var best: ProfileInfo?
        for dir in dirs {
            for file in (try? fm.contentsOfDirectory(atPath: dir)) ?? [] where file.hasSuffix(".mobileprovision") {
                guard let p = readProfile(at: dir + "/" + file), p.appID == "\(teamID).\(appBundleID)" else { continue }
                if best == nil || p.created > best!.created { best = p }
            }
        }
        return best
    }
}
