import Foundation

/// A team of an Apple ID signed in to Xcode (Xcode › Settings › Accounts).
struct Team: Identifiable, Hashable {
    var id: String
    var name: String
    /// Personal Team of a free Apple ID: profiles last 7 days.
    var isFree: Bool

    var label: String { "\(name) — \(id)" + (isFree ? " · miễn phí, profile 7 ngày" : " · trả phí, profile 1 năm") }
}

/// The teams of the Apple IDs in Xcode, and how many of those Apple IDs have
/// none listed yet (just added: nobody has asked Apple for their teams).
struct TeamList {
    var teams: [Team] = []
    /// Identifiers of the Apple IDs signed in to Xcode.
    var accounts: [String] = []
    var accountsWithoutTeams = 0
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
    /// The bundle ID in MusicBridgeApp's project.yml. A bundle ID belongs to
    /// the first team that registers it: another team cannot sign the app
    /// with it ("cannot be registered to your development team because it
    /// is not available"), even after the app is deleted from the iPhones.
    static let defaultBundleID = "com.musicbridge.MusicBridgeApp"

    /// The bundle ID a team builds with when the default one belongs to
    /// another team: no other team has a reason to register it.
    static func teamBundleID(_ teamID: String) -> String {
        "com.musicbridge.\(teamID.lowercased()).MusicBridgeApp"
    }

    /// Letters, digits, "-" and ".", with at least two parts.
    static func isValidBundleID(_ s: String) -> Bool {
        let parts = s.split(separator: ".", omittingEmptySubsequences: false)
        return parts.count >= 2 && parts.allSatisfy { part in
            !part.isEmpty && part.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-") }
        }
    }

    /// Xcode keeps its list of teams per Apple ID in its own settings, and
    /// xcodebuild keeps another in com.apple.dt.xcodebuild: an Apple ID just
    /// added in Xcode › Settings › Accounts shows only in the second, once a
    /// build with -allowProvisioningUpdates has run (Pipeline.refreshTeams).
    static let teamDomains = ["com.apple.dt.Xcode", "com.apple.dt.xcodebuild"]

    /// A value of another app's settings as they are now: Xcode changes them
    /// while this app runs, so the copy this process holds is refreshed first.
    private static func setting(_ key: String, in domain: String) -> Any? {
        CFPreferencesAppSynchronize(domain as CFString)
        return CFPreferencesCopyAppValue(key as CFString, domain as CFString)
    }

    /// Identifiers of the Apple IDs signed in to Xcode.
    static func xcodeAccounts() -> [String] {
        guard let lists = setting("DVTDeveloperAccountManagerAppleIDLists", in: "com.apple.dt.Xcode") as? [String: Any]
        else { return [] }
        var ids: [String] = []
        for case let list as [[String: Any]] in lists.values {
            for case let id as String in list.map({ $0["identifier"] }) where !ids.contains(id) { ids.append(id) }
        }
        return ids
    }

    /// Teams of the Apple IDs signed in to Xcode, paid teams first.
    static func xcodeTeams() -> TeamList {
        var list = TeamList(accounts: xcodeAccounts())
        var listed = Set<String>()
        for domain in teamDomains {
            guard let byAccount = setting("IDEProvisioningTeamByIdentifier", in: domain) as? [String: Any] else { continue }
            for (account, value) in byAccount {
                guard let items = value as? [[String: Any]], !items.isEmpty else { continue }
                listed.insert(account)
                for item in items {
                    guard let id = item["teamID"] as? String, !list.teams.contains(where: { $0.id == id }) else { continue }
                    list.teams.append(Team(id: id, name: item["teamName"] as? String ?? id,
                                           isFree: item["isFreeProvisioningTeam"] as? Bool ?? false))
                }
            }
        }
        list.teams.sort { ($0.isFree ? 1 : 0, $0.name) < ($1.isFree ? 1 : 0, $1.name) }
        list.accountsWithoutTeams = list.accounts.filter { !listed.contains($0) }.count
        return list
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

    /// Deletes the profiles Xcode keeps for MusicBridgeApp of team, so the
    /// next build with -allowProvisioningUpdates fetches a new one from
    /// Apple, with the iPhones registered since. Returns how many.
    @discardableResult
    static func removeKeptProfiles(teamID: String, bundleID: String) -> Int {
        let fm = FileManager.default
        var removed = 0
        for dir in profileDirs {
            for file in (try? fm.contentsOfDirectory(atPath: dir)) ?? [] where file.hasSuffix(".mobileprovision") {
                guard readProfile(at: dir + "/" + file)?.appID == "\(teamID).\(bundleID)" else { continue }
                if (try? fm.removeItem(atPath: dir + "/" + file)) != nil { removed += 1 }
            }
        }
        return removed
    }

    private static var profileDirs: [String] {
        [Shell.home + "/Library/Developer/Xcode/UserData/Provisioning Profiles",
         Shell.home + "/Library/MobileDevice/Provisioning Profiles"]
    }

    /// The newest profile Xcode keeps for MusicBridgeApp of team.
    static func latestProfile(teamID: String, bundleID: String) -> ProfileInfo? {
        let fm = FileManager.default
        var best: ProfileInfo?
        for dir in profileDirs {
            for file in (try? fm.contentsOfDirectory(atPath: dir)) ?? [] where file.hasSuffix(".mobileprovision") {
                guard let p = readProfile(at: dir + "/" + file), p.appID == "\(teamID).\(bundleID)" else { continue }
                if best == nil || p.created > best!.created { best = p }
            }
        }
        return best
    }
}
