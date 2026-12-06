import UIKit

/// Which music apps this iPhone has (app v4.6). iOS opens a Spotify or
/// Amazon Music album link in Safari when the app is missing, and nothing
/// plays there. The backend is told, so it pauses that platform on this
/// phone instead of opening its albums.
///
/// Only apps whose URL scheme is known for sure are checked. Apple Music
/// albums are started by this app itself, not through a link, and the
/// YouTube Music scheme has not been checked on an iPhone yet.
final class PlatformProbe {
    struct MusicApp {
        /// The backend's platform name.
        let platform: String
        let label: String
        /// Must also be listed under LSApplicationQueriesSchemes in
        /// Info.plist, or canOpenURL always answers false.
        let scheme: String
    }

    static let apps = [
        MusicApp(platform: "spotify", label: "Spotify", scheme: "spotify"),
        MusicApp(platform: "amazon_music", label: "Amazon Music", scheme: "amznmp3"),
    ]

    private let lock = NSLock()
    private var installed: [String: Bool] = [:]

    /// Checks which apps are installed and returns the platforms whose
    /// answer changed (all of them the first time). Main thread only:
    /// canOpenURL is a UIApplication call.
    @discardableResult
    func refresh() -> [String: Bool] {
        var found: [String: Bool] = [:]
        for app in Self.apps {
            guard let url = URL(string: app.scheme + "://") else { continue }
            found[app.platform] = UIApplication.shared.canOpenURL(url)
        }
        lock.lock()
        defer { lock.unlock() }
        let changed = found.filter { installed[$0.key] != $0.value }
        installed = found
        return changed
    }

    /// Every platform checked so far, and whether its app is installed.
    var current: [String: Bool] {
        lock.lock()
        defer { lock.unlock() }
        return installed
    }

    /// Whether the app of `platform` was found missing at the last check.
    func isMissing(_ platform: String?) -> Bool {
        guard let platform = platform else { return false }
        lock.lock()
        defer { lock.unlock() }
        return installed[platform] == false
    }

    static func label(of platform: String) -> String {
        apps.first { $0.platform == platform }?.label ?? platform
    }
}
