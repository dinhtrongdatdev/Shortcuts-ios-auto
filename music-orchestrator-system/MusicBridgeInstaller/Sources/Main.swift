import AppKit
import SwiftUI

@main
enum Main {
    static func main() {
        let args = Array(CommandLine.arguments.dropFirst())
        if let mode = args.first(where: { CLI.modes.contains($0) }) {
            CLI.run(mode, args: args)
        }
        InstallerApp.main()
    }
}

struct InstallerApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @StateObject private var model = AppModel()

    var body: some Scene {
        Window("MusicBridge Installer", id: "main") {
            ContentView()
                .environmentObject(model)
                .frame(minWidth: 980, minHeight: 760)
        }
        .defaultSize(width: 1120, height: 880)
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    /// MBI_SNAPSHOT=/path/to.png saves the window as an image 8 s after
    /// launch (to check the layout without Screen Recording permission).
    func applicationDidFinishLaunching(_ notification: Notification) {
        guard let path = ProcessInfo.processInfo.environment["MBI_SNAPSHOT"] else { return }
        DispatchQueue.main.asyncAfter(deadline: .now() + 8) {
            guard let view = NSApp.windows.first(where: { $0.isVisible })?.contentView,
                  let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds) else { return }
            view.cacheDisplay(in: view.bounds, to: rep)
            try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: path))
        }
    }
}

/// `MusicBridgeInstaller --check` prints what the app sees (teams, iPhones,
/// profile, history); `--build [--server URL]` builds MusicBridgeApp without
/// installing it. For checking the Mac from Terminal.
enum CLI {
    static let modes: Set<String> = ["--check", "--build"]

    static func run(_ mode: String, args: [String]) -> Never {
        Task.detached {
            switch mode {
            case "--build": await build(args)
            default: await check()
            }
            exit(0)
        }
        dispatchMain()
    }

    private static var appDir: String {
        AppModel.savedAppDir()
    }

    private static var bundleID: String {
        AppModel.bundleID(of: teamID, in: UserDefaults.standard.dictionary(forKey: "bundleIDs") as? [String: String] ?? [:])
    }

    private static var teamID: String {
        let saved = UserDefaults.standard.string(forKey: "teamID") ?? ""
        return saved.isEmpty ? (Signing.xcodeTeams().teams.first?.id ?? "") : saved
    }

    static func check() async {
        print("Thư mục app: \(appDir)")
        print("xcodegen: \(Tools.xcodegen ?? "không có")")
        print("pymobiledevice3: \(Tools.pymobiledevice3 ?? "không có")")
        var list = Signing.xcodeTeams()
        if list.accountsWithoutTeams > 0 || CommandLine.arguments.contains("--refresh-teams") {
            print("Hỏi Apple danh sách team (\(list.accountsWithoutTeams) trong \(list.accounts.count) tài khoản chưa có team)…")
            let started = Date()
            if let problem = await Pipeline.refreshTeams(appDir) { print("  lỗi: \(problem)") }
            print("  xong sau \(Int(Date().timeIntervalSince(started))) giây")
            list = Signing.xcodeTeams()
        }
        let teams = list.teams
        print("Tài khoản trong Xcode: \(list.accounts.count), chưa có team: \(list.accountsWithoutTeams)")
        print("Team: \(teams.count)" + (teams.isEmpty ? "" : " (" + teams.map { $0.isFree ? "miễn phí" : "trả phí" }.joined(separator: ", ") + ")"))
        let (devices, problems) = await DeviceScanner.scan()
        print("iPhone đang cắm: \(devices.count)")
        for d in devices {
            print("  \(d.name) | \(d.model) | iOS \(d.iosVersion) | \(d.connection) | \(Fmt.udid(d.udid)) | cài bằng \(d.installTool) | Developer Mode \(d.developerMode ?? "?")")
        }
        problems.forEach { print("  (\($0))") }
        let team = teamID
        if !team.isEmpty {
            print("Team đang chọn: \(Signing.xcodeTeams().teams.first { $0.id == team }?.name ?? "?"), bundle ID \(bundleID)")
            let built = Signing.readProfile(at: Pipeline.productPath(appDir) + "/embedded.mobileprovision")
            for (label, p) in [("Profile của bản build", built), ("Profile mới nhất Xcode giữ", Signing.latestProfile(teamID: team, bundleID: bundleID))] {
                guard let p else {
                    print("\(label): không có")
                    continue
                }
                print("\(label): \(p.devices.count) máy, tạo \(Fmt.short(p.created)), hết hạn \(Fmt.day(p.expires)) (\(Fmt.remaining(p.expires)))")
                for u in p.devices {
                    let mark = devices.contains { $0.udid.uppercased() == u } ? " (đang cắm)" : ""
                    print("    \(Fmt.udid(u))\(mark)")
                }
            }
        }
        if let key = AppModel.loadAPIKeys()[team], FileManager.default.fileExists(atPath: key.file.path) {
            do {
                let onApple = try await AppStoreConnect.devices(key)
                print("Khoá App Store Connect API \(key.keyID): \(onApple.count) iPhone đăng ký trên Apple")
                for d in devices {
                    let found = onApple.first { $0.udid.uppercased() == d.udid.uppercased() }
                    print("  \(d.name): " + (found.map { "có (\($0.name), \($0.status))" } ?? "chưa đăng ký"))
                }
            } catch {
                print("Khoá App Store Connect API \(key.keyID): lỗi \(error.localizedDescription)")
            }
        } else if !team.isEmpty {
            print("Khoá App Store Connect API: chưa có cho team này")
        }
        let history = Storage.loadHistory()
        print("Lịch sử cài: \(history.count) lần, \(Set(history.map(\.udid)).count) máy (\(Storage.historyURL.path))")
        for r in history.suffix(5) {
            print("  \(Fmt.short(r.installedAt)) \(r.name) \(r.appVersion) \(Fmt.server(r.serverURL)) \(r.method)")
        }
    }

    static func build(_ args: [String]) async {
        var server = AppModel.productionURL
        if let i = args.firstIndex(of: "--server"), i + 1 < args.count { server = args[i + 1] }
        let pipeline = Pipeline(log: { print($0) })
        let start = BuildConfig(appDir: appDir, teamID: teamID, serverURL: server, bundleID: bundleID)
        /// Saves the bundle ID buildForTeam settled on, as the app does.
        func keep(_ used: String?) {
            guard let used, used != start.bundleID else { return }
            var saved = UserDefaults.standard.dictionary(forKey: "bundleIDs") as? [String: String] ?? [:]
            saved[start.teamID] = used
            UserDefaults.standard.set(saved, forKey: "bundleIDs")
            print("Từ giờ team này build với bundle ID \(used)")
        }
        do {
            let (built, used) = try await pipeline.buildForTeam(start)
            keep(used.bundleID)
            var app = built
            app.gitCommit = await pipeline.gitCommit(appDir)
            print("OK: \(app.path)")
            print("    bản \(app.appVersion) (\(app.gitCommit)), server \(app.serverURL), bundle \(app.bundleID)")
            for (label, p) in [("profile", app.profile), ("profile tunnel", app.tunnelProfile)] {
                guard let p else { continue }
                print("    \(label): \(p.devices.count) máy, hết hạn \(Fmt.day(p.expires)) (\(Fmt.remaining(p.expires)))")
            }
        } catch {
            keep((error as? PipelineError)?.bundleID)
            print("LỖI: \(error.localizedDescription)")
            exit(1)
        }
    }
}
