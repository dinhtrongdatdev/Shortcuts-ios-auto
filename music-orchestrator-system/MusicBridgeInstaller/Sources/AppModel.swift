import AppKit
import Foundation

enum ServerChoice: String, CaseIterable, Identifiable {
    case production, thisMac, custom

    var id: String { rawValue }
    var label: String {
        switch self {
        case .production: return "Production"
        case .thisMac: return "Server thử trên Mac này"
        case .custom: return "Tự nhập"
        }
    }
}

struct LogLine: Identifiable {
    let id = UUID()
    let time: Date
    let text: String
}

/// One iPhone in "iPhone đã cài": installed from this Mac, in the
/// provisioning profile, or plugged in now.
struct InstalledRow: Identifiable, Hashable {
    var udid: String
    var name: String
    var model: String
    var ios: String
    var last: InstallRecord?
    var installs: Int
    var inProfile: Bool
    var connected: Bool

    var id: String { udid }
}

enum Fmt {
    private static func formatter(_ format: String) -> DateFormatter {
        let f = DateFormatter()
        f.dateFormat = format
        return f
    }

    private static let timeF = formatter("HH:mm:ss")
    private static let shortF = formatter("dd/MM HH:mm")
    private static let dayF = formatter("dd/MM/yyyy")

    static func time(_ d: Date) -> String { timeF.string(from: d) }
    static func short(_ d: Date) -> String { shortF.string(from: d) }
    static func day(_ d: Date) -> String { dayF.string(from: d) }

    /// "còn 5 ngày", "hết hạn".
    static func remaining(_ d: Date) -> String {
        let days = Int(ceil(d.timeIntervalSinceNow / 86400))
        return days <= 0 ? "hết hạn" : "còn \(days) ngày"
    }

    /// UDIDs as Apple's developer page shows them: the old 40-character ones
    /// in lower case, the newer ones (00008020-…) in upper case.
    static func udid(_ s: String) -> String { s.count == 40 ? s.lowercased() : s.uppercased() }

    /// The server without the scheme: "music.amz.pw", "192.168.1.20:8090".
    static func server(_ url: String) -> String {
        url.replacingOccurrences(of: "https://", with: "").replacingOccurrences(of: "http://", with: "")
    }
}

@MainActor
final class AppModel: ObservableObject {
    nonisolated static let productionURL = "https://music.amz.pw"

    @Published var teams: [Team] = []
    /// Apple IDs signed in to Xcode, and how many of them have no teams
    /// listed yet.
    @Published var accountCount = 0
    @Published var accountsWithoutTeams = 0
    /// Asking Apple for the teams (Pipeline.refreshTeams).
    @Published var loadingTeams = false
    @Published var teamID: String {
        didSet {
            save()
            refreshProfile()
            if teamID != oldValue { Task { await loadAppleDevices() } }
        }
    }
    @Published var serverChoice: ServerChoice { didSet { save() } }
    @Published var customServer: String { didSet { save() } }
    @Published var macPort: String { didSet { save() } }
    @Published var macIP = ""
    @Published var appDir: String { didSet { save(); refreshProfile() } }
    /// Bundle ID per team, as typed in the Bundle ID field or chosen by
    /// Pipeline.buildForTeam; a team not in it uses the default.
    @Published var bundleIDs: [String: String] { didSet { save(); refreshProfile() } }

    @Published var devices: [PhoneDevice] = []
    @Published var scanProblems: [String] = []
    @Published var scanning = false
    @Published var busy = false
    /// What is happening on each iPhone (by UDID) during and after an install.
    @Published var status: [String: String] = [:]
    @Published var log: [LogLine] = []
    @Published var history: [InstallRecord] = []
    /// Names of iPhones by UDID (upper case): seen plugged in, or named by hand.
    @Published var known: [String: KnownDevice] = [:]
    @Published var profile: ProfileInfo?
    /// App Store Connect API key per team (AppStoreConnect.swift).
    @Published var apiKeys: [String: APIKey] { didSet { save() } }
    /// The iPhones registered to the selected team on Apple's side, read
    /// with its API key; what went wrong reading them.
    @Published var appleDevices: [AppleDevice] = []
    @Published var appleDevicesProblem: String?

    private lazy var pipeline = Pipeline(log: { [weak self] line in self?.logFromAnyThread(line) })
    private var started = false
    /// Sets of Apple IDs whose teams were asked for without the Tải lại
    /// button, so switching back to this app does not ask again and again.
    private var askedTeamsFor: Set<String> = []

    init() {
        let d = UserDefaults.standard
        teamID = d.string(forKey: "teamID") ?? ""
        serverChoice = ServerChoice(rawValue: d.string(forKey: "serverChoice") ?? "") ?? .production
        customServer = d.string(forKey: "customServer") ?? ""
        macPort = d.string(forKey: "macPort") ?? "8090"
        appDir = AppModel.savedAppDir()
        bundleIDs = d.dictionary(forKey: "bundleIDs") as? [String: String] ?? [:]
        apiKeys = Self.loadAPIKeys()
        history = Storage.loadHistory()
        known = Storage.loadKnown()
    }

    private func save() {
        let d = UserDefaults.standard
        d.set(teamID, forKey: "teamID")
        d.set(serverChoice.rawValue, forKey: "serverChoice")
        d.set(customServer, forKey: "customServer")
        d.set(macPort, forKey: "macPort")
        d.set(appDir, forKey: "appDir")
        d.set(bundleIDs, forKey: "bundleIDs")
        d.set(try? JSONEncoder().encode(apiKeys), forKey: "apiKeys")
    }

    /// The folder chosen earlier, unless it is gone (the repo was moved or
    /// renamed): then the default, rather than a path every build fails on.
    nonisolated static func savedAppDir() -> String {
        if let saved = UserDefaults.standard.string(forKey: "appDir"),
           FileManager.default.fileExists(atPath: saved + "/project.yml") {
            return saved
        }
        return defaultAppDir()
    }

    /// The MusicBridgeApp folder next to this app's source, else the usual one.
    nonisolated static func defaultAppDir() -> String {
        if let p = Bundle.main.object(forInfoDictionaryKey: "MBIAppProjectDir") as? String {
            let path = (p as NSString).standardizingPath
            if FileManager.default.fileExists(atPath: path + "/project.yml") { return path }
        }
        return Shell.home + "/Desktop/Shortcuts-ios/music-orchestrator-system/MusicBridgeApp"
    }

    // MARK: Settings

    var selectedTeam: Team? { teams.first { $0.id == teamID } }

    var serverURL: String {
        switch serverChoice {
        case .production:
            return Self.productionURL
        case .thisMac:
            return "http://\(macIP.isEmpty ? "127.0.0.1" : macIP):\(macPort.trimmingCharacters(in: .whitespaces))"
        case .custom:
            var s = customServer.trimmingCharacters(in: .whitespacesAndNewlines)
            while s.hasSuffix("/") { s.removeLast() }
            return s
        }
    }

    /// Why the chosen server cannot be built in, if it cannot.
    var serverProblem: String? {
        guard let u = URL(string: serverURL), let scheme = u.scheme, ["http", "https"].contains(scheme),
              let host = u.host, !host.isEmpty else {
            return "Địa chỉ server phải có dạng http://IP:cổng hoặc https://tên-miền."
        }
        if serverChoice == .thisMac && macIP.isEmpty {
            return "Không tìm thấy IP của Mac trong mạng (Wi-Fi hoặc LAN)."
        }
        let local = host.hasSuffix(".local") || !host.contains(".") || host.allSatisfy { $0.isNumber || $0 == "." }
        if scheme == "http" && !local {
            return "iOS chỉ cho app dùng http với IP trong mạng nội bộ hoặc tên .local; server ngoài phải dùng https."
        }
        return nil
    }

    var isProduction: Bool { serverURL == Self.productionURL }

    /// Whether the Cài buttons work: nothing running, a team and a usable
    /// server chosen.
    var canInstall: Bool {
        !busy && !loadingTeams && !teamID.isEmpty && serverProblem == nil && bundleIDProblem == nil
    }

    /// The bundle ID the selected team builds with.
    var bundleID: String { Self.bundleID(of: teamID, in: bundleIDs) }

    nonisolated static func bundleID(of team: String, in saved: [String: String]) -> String {
        let s = (saved[team] ?? "").trimmingCharacters(in: .whitespaces)
        return s.isEmpty ? Signing.defaultBundleID : s
    }

    var bundleIDProblem: String? {
        Signing.isValidBundleID(bundleID) ? nil
            : "Bundle ID chỉ gồm chữ không dấu, số, dấu - và dấu chấm, ví dụ com.ten.MusicBridgeApp."
    }

    func chooseAppDir() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.directoryURL = URL(fileURLWithPath: appDir)
        panel.message = "Chọn thư mục MusicBridgeApp (có project.yml)"
        if panel.runModal() == .OK, let url = panel.url { appDir = url.path }
    }

    // MARK: Refresh

    func start() async {
        guard !started else { return }
        started = true
        reloadTeams()
        macIP = await Self.findMacIP()
        await loadAppleDevices()
        await scan()
        Task { [weak self] in
            while true {
                try? await Task.sleep(nanoseconds: 4_000_000_000)
                guard let self else { return }
                if !self.busy && !self.scanning { await self.scan() }
            }
        }
    }

    /// Opens Xcode on its Accounts settings, where Apple IDs are added; the
    /// teams show here when this app comes back to the front.
    func openXcodeAccounts() {
        UserDefaults(suiteName: "com.apple.dt.Xcode")?.set("IDEKit.IDESettingsPane.Accounts", forKey: "IDELastViewedSettingsPane")
        NSWorkspace.shared.openApplication(at: URL(fileURLWithPath: "/Applications/Xcode.app"),
                                           configuration: NSWorkspace.OpenConfiguration()) { _, _ in }
        append("Thêm tài khoản: trong Xcode bấm Xcode › Settings… (⌘,) › Accounts › + › Apple ID, đăng nhập, rồi quay lại đây (danh sách tự tải lại).")
    }

    /// Reads the teams Xcode and xcodebuild keep. With askApple (the Tải lại
    /// button), or when an Apple ID in Xcode has no teams listed yet (just
    /// added), also asks Apple for them.
    func reloadTeams(askApple: Bool = false) {
        let list = showTeams(Signing.xcodeTeams())
        let accounts = list.accounts.sorted().joined(separator: ",")
        if askApple || (list.accountsWithoutTeams > 0 && !askedTeamsFor.contains(accounts)) {
            askedTeamsFor.insert(accounts)
            Task { await fetchTeams() }
        }
    }

    @discardableResult
    private func showTeams(_ list: TeamList) -> TeamList {
        teams = list.teams
        accountCount = list.accounts.count
        accountsWithoutTeams = list.accountsWithoutTeams
        if selectedTeam == nil { teamID = teams.first?.id ?? "" }
        refreshProfile()
        return list
    }

    /// Asks Apple, through xcodebuild, for the teams of every Apple ID in
    /// Xcode: an account just added in Xcode › Settings › Accounts has none
    /// listed until then.
    func fetchTeams() async {
        guard !loadingTeams, !busy else { return }
        loadingTeams = true
        defer { loadingTeams = false }
        let before = Set(teams.map(\.id))
        append("▶︎ Hỏi Apple danh sách team của \(accountCount) tài khoản trong Xcode")
        let problem = await Pipeline.refreshTeams(appDir)
        let list = showTeams(Signing.xcodeTeams())
        if let problem { append("   Không tải được danh sách team: \(problem)") }
        let added = list.teams.filter { !before.contains($0.id) }
        added.forEach { append("   Team mới: \($0.label)") }
        if problem == nil && added.isEmpty { append("   Không có team mới (\(list.teams.count) team).") }
        if list.accountsWithoutTeams > 0 {
            append("   \(list.accountsWithoutTeams) tài khoản trong Xcode vẫn chưa có team: mở Xcode › Settings › Accounts xem tài khoản đó còn đăng nhập không.")
        }
    }

    /// The newest profile of the team for MusicBridgeApp: the one in the last
    /// build, or one Xcode keeps.
    func refreshProfile() {
        guard !teamID.isEmpty else {
            profile = nil
            return
        }
        let built = Signing.readProfile(at: Pipeline.productPath(appDir) + "/embedded.mobileprovision")
        let kept = Signing.latestProfile(teamID: teamID, bundleID: bundleID)
        profile = [built, kept].compactMap { $0 }.filter { $0.appID == "\(teamID).\(bundleID)" }
            .max { $0.created < $1.created }
    }

    static func findMacIP() async -> String {
        for iface in ["en0", "en1", "en2"] {
            let r = await Shell.run(Tools.ipconfig, ["getifaddr", iface], timeout: 5)
            let ip = r.out.trimmingCharacters(in: .whitespacesAndNewlines)
            if r.ok && !ip.isEmpty { return ip }
        }
        return ""
    }

    func scan() async {
        scanning = true
        let (found, problems) = await DeviceScanner.scan()
        devices = found
        scanProblems = problems
        scanning = false
        remember(found)
    }

    /// Keeps the name, model and iOS of each iPhone seen, for the rows of
    /// "iPhone đã cài" when it is unplugged.
    private func remember(_ found: [PhoneDevice]) {
        var changed = false
        for d in found {
            let k = d.udid.uppercased()
            var entry = known[k] ?? KnownDevice(name: d.name, model: d.model, iosVersion: d.iosVersion)
            if !entry.custom { entry.name = d.name }
            entry.model = d.model
            entry.iosVersion = d.iosVersion
            if known[k] != entry {
                known[k] = entry
                changed = true
            }
        }
        if changed { Storage.saveKnown(known) }
    }

    /// Names an iPhone by hand ("" goes back to the iPhone's own name).
    func rename(_ udid: String, to name: String) {
        let k = udid.uppercased()
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        var entry = known[k] ?? KnownDevice(name: "", model: "", iosVersion: "")
        entry.custom = !trimmed.isEmpty
        entry.name = trimmed.isEmpty ? (devices.first { $0.udid.uppercased() == k }?.name ?? lastInstall(k)?.name ?? "") : trimmed
        known[k] = entry
        Storage.saveKnown(known)
    }

    // MARK: Log

    func append(_ text: String) {
        log.append(LogLine(time: Date(), text: text))
        if log.count > 3000 { log.removeFirst(log.count - 3000) }
    }

    nonisolated func logFromAnyThread(_ text: String) {
        DispatchQueue.main.async { MainActor.assumeIsolated { self.append(text) } }
    }

    func openLogs() { NSWorkspace.shared.open(Storage.logsDir) }

    // MARK: Install

    func cancel() {
        guard busy else { return }
        append("⏹ Đang dừng…")
        pipeline.cancel()
    }

    func install(_ targets: [PhoneDevice]) {
        guard !busy, !targets.isEmpty else { return }
        if let problem = serverProblem {
            append("❌ " + problem)
            return
        }
        busy = true
        pipeline.reset()
        for d in targets { status[d.udid] = "Chờ build…" }
        Task {
            await runInstall(targets)
            busy = false
            refreshProfile()
            await scan()
        }
    }

    // MARK: App Store Connect API

    nonisolated static func loadAPIKeys() -> [String: APIKey] {
        guard let data = UserDefaults.standard.data(forKey: "apiKeys") else { return [:] }
        return (try? JSONDecoder().decode([String: APIKey].self, from: data)) ?? [:]
    }

    /// The selected team's API key, if its .p8 is still there.
    var apiKey: APIKey? {
        guard let k = apiKeys[teamID], FileManager.default.fileExists(atPath: k.file.path) else { return nil }
        return k
    }

    func loadAppleDevices() async {
        guard let key = apiKey else {
            appleDevices = []
            appleDevicesProblem = nil
            return
        }
        do {
            let list = try await AppStoreConnect.devices(key)
            guard apiKey == key else { return }
            appleDevices = list
            appleDevicesProblem = nil
        } catch {
            appleDevicesProblem = error.localizedDescription
        }
    }

    /// Checks a key with Apple (it reads the team's iPhones, and it belongs
    /// to the selected team), then keeps it for the team: the .p8 copied to
    /// Storage.keysDir, readable by this user only. Returns what is wrong.
    func addAPIKey(file: URL, issuerID: String, keyID: String) async -> String? {
        let issuerID = issuerID.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let keyID = keyID.trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        guard !teamID.isEmpty, selectedTeam?.isFree == false else {
            return "Tài khoản miễn phí không có App Store Connect API: chọn team trả phí trước."
        }
        guard APIKey.isValidIssuerID(issuerID) else { return "Issuer ID có dạng 8-4-4-4-12 ký tự, ví dụ 57246542-96fe-1a63-e053-0824d011072a." }
        guard APIKey.isValidKeyID(keyID) else { return "Key ID gồm 10 chữ hoa và số." }
        guard let pem = try? String(contentsOf: file, encoding: .utf8) else { return "Không đọc được \(file.lastPathComponent)." }
        let key = APIKey(issuerID: issuerID, keyID: keyID, teamID: teamID)
        do {
            let list = try await AppStoreConnect.devices(key, pem: pem)
            if let owner = try await AppStoreConnect.teamOf(bundleID: bundleID, key: key, pem: pem), owner != teamID {
                return "Khoá này thuộc team \(owner), không phải team đang chọn (\(teamID))."
            }
            try FileManager.default.createDirectory(at: Storage.keysDir, withIntermediateDirectories: true)
            try? FileManager.default.removeItem(at: key.file)
            try pem.write(to: key.file, atomically: true, encoding: .utf8)
            try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: key.file.path)
            apiKeys[teamID] = key
            appleDevices = list
            appleDevicesProblem = nil
            append("Đã thêm khoá App Store Connect API \(keyID) cho team \(selectedTeam?.name ?? teamID): \(list.count) iPhone đã đăng ký trên Apple.")
            return nil
        } catch {
            return error.localizedDescription
        }
    }

    func removeAPIKey() {
        guard let key = apiKeys[teamID] else { return }
        try? FileManager.default.removeItem(at: key.file)
        apiKeys[teamID] = nil
        appleDevices = []
        appleDevicesProblem = nil
        append("Đã xoá khoá App Store Connect API \(key.keyID) khỏi Mac này (khoá vẫn còn trên App Store Connect cho tới khi thu hồi ở đó).")
    }

    /// Registers to the team, with its API key, the iPhones of targets the
    /// profile lacks: Xcode registers only the iPhones it can build for.
    /// Returns the UDIDs (upper-cased) registered and enabled on Apple, and
    /// those registered that Apple is still processing (no profile can have
    /// them yet).
    private func registerWithApple(_ targets: [PhoneDevice], key: APIKey) async throws
        -> (ready: Set<String>, waiting: Set<String>) {
        let missing = targets.filter { !(profile?.has($0.udid) ?? false) }
        guard !missing.isEmpty else { return ([], []) }
        append("▶︎ Đăng ký iPhone vào team trên Apple (App Store Connect API)")
        var list = try await AppStoreConnect.devices(key)
        var ready = Set<String>(), waiting = Set<String>()
        for d in missing {
            status[d.udid] = "Đang đăng ký máy vào team…"
            var device: AppleDevice
            if let found = list.first(where: { $0.udid.uppercased() == d.udid.uppercased() }) {
                device = found
                if found.isDisabled {
                    try await AppStoreConnect.enable(key, found)
                    device.status = "ENABLED"
                    append("   \(d.name): đã có trên Apple (\(found.name)) nhưng đang tắt, đã bật lại.")
                } else {
                    append("   \(d.name): đã có trên Apple (\(found.name)).")
                }
            } else {
                device = try await AppStoreConnect.register(key, name: appleName(for: d), udid: Fmt.udid(d.udid))
                list.append(device)
                append("   ✅ Đã đăng ký \(d.name) vào team với tên \"\(device.name)\".")
            }
            if device.isWaiting {
                waiting.insert(d.udid.uppercased())
                append("   ⏳ Apple đang xử lý \(d.name) (\(device.status)). " + AppleDevice.waitingHint)
            } else {
                ready.insert(d.udid.uppercased())
            }
        }
        appleDevices = list
        return (ready, waiting)
    }

    /// The name an iPhone gets on Apple: the one given here, else the
    /// iPhone's own name and its model.
    private func appleName(for d: PhoneDevice) -> String {
        let k = known[d.udid.uppercased()]
        let name = k?.custom == true ? k!.name : (d.name == d.model ? d.name : "\(d.name) (\(d.model))")
        return String(name.prefix(50))
    }

    private func runInstall(_ targets: [PhoneDevice]) async {
        var cfg = BuildConfig(appDir: appDir, teamID: teamID, serverURL: serverURL, bundleID: bundleID)
        append("━━ Cài MusicBridgeApp lên \(targets.map(\.name).joined(separator: ", ")) · server \(Fmt.server(cfg.serverURL))")
        var onApple = Set<String>(), waiting = Set<String>()
        if let key = apiKey {
            do {
                (onApple, waiting) = try await registerWithApple(targets, key: key)
            } catch {
                for d in targets { status[d.udid] = "❌ " + Self.firstLine(error) }
                append("❌ " + error.localizedDescription)
                return
            }
        }
        let waitingStatus = "⏳ Apple đang xử lý máy này (24–72 giờ): cài lại sau"
        if !waiting.isEmpty && targets.allSatisfy({ waiting.contains($0.udid.uppercased()) }) {
            // No profile can have them yet: a build would change nothing.
            for d in targets { status[d.udid] = waitingStatus }
            return
        }
        var app: BuiltApp
        do {
            for d in targets { status[d.udid] = "Đang build…" }
            (app, cfg) = try await pipeline.buildForTeam(cfg, firstDevice: targets[0])
            keep(bundleID: cfg.bundleID, of: cfg.teamID)
        } catch {
            keep(bundleID: (error as? PipelineError)?.bundleID, of: cfg.teamID)
            if (error as? PipelineError)?.kind == .deviceNotUsable && apiKey == nil { registerByHand(targets[0]) }
            for d in targets { status[d.udid] = "❌ " + Self.firstLine(error) }
            append("❌ " + error.localizedDescription)
            return
        }
        let commit = await pipeline.gitCommit(appDir)
        app.gitCommit = commit
        for (i, d) in targets.enumerated() {
            do {
                if !app.covers(d.udid) && waiting.contains(d.udid.uppercased()) {
                    status[d.udid] = waitingStatus
                    append("   ⏳ Bỏ qua \(d.name): Apple chưa xử lý xong máy này. " + AppleDevice.waitingHint)
                    continue
                }
                if !app.covers(d.udid) && onApple.contains(d.udid.uppercased()) {
                    // Registered on Apple after Xcode made the profiles it
                    // keeps: drop them (the app's and the tunnel's) so Xcode
                    // fetches new ones.
                    status[d.udid] = "Đang làm mới profile…"
                    append("   \(d.name) đã đăng ký trên Apple nhưng profile Xcode giữ chưa có máy này: xoá profile cũ (app và tunnel), build lại để lấy profile mới.")
                    for id in [cfg.bundleID, cfg.bundleID + ".tunnel"] {
                        Signing.removeKeptProfiles(teamID: cfg.teamID, bundleID: id)
                    }
                    app = try await pipeline.build(cfg)
                    app.gitCommit = commit
                }
                if !app.covers(d.udid) {
                    guard d.viaDevicectl else {
                        throw PipelineError(onApple.contains(d.udid.uppercased())
                            ? "\(d.name) đã đăng ký trên Apple nhưng profile mới vẫn chưa có máy này: "
                                + (appleDevices.count > 10 ? AppleDevice.waitingHint : "thử lại sau ít phút.")
                            : Pipeline.notUsable(d), kind: apiKey == nil ? .deviceNotUsable : .other)
                    }
                    status[d.udid] = "Đang đăng ký máy vào tài khoản…"
                    append("   \(d.name) chưa có trong provisioning profile: build riêng cho máy này để Xcode đăng ký nó.")
                    app = try await pipeline.build(cfg, registering: d.udid)
                    app.gitCommit = commit
                    guard app.covers(d.udid) else {
                        throw PipelineError("Xcode chưa thêm \(d.name) vào profile: mở khoá iPhone, bật Developer Mode, rồi thử lại.")
                    }
                }
                status[d.udid] = "Đang cài (\(d.installTool))…"
                try await pipeline.install(app, on: d)
                record(d, app)
                status[d.udid] = "✅ Đã cài \(app.appVersion) lúc \(Fmt.time(Date()))"
                append("✅ Đã cài MusicBridgeApp \(app.appVersion) lên \(d.name) (server \(Fmt.server(app.serverURL))).")
            } catch {
                if (error as? PipelineError)?.kind == .deviceNotUsable && apiKey == nil { registerByHand(d) }
                status[d.udid] = "❌ " + Self.firstLine(error)
                append("❌ " + error.localizedDescription)
                if pipeline.isCancelled {
                    for rest in targets[(i + 1)...] { status[rest.udid] = "Đã dừng" }
                    return
                }
            }
        }
    }

    /// Xcode cannot build for d (iPhones with iOS 16 and older, with this
    /// Xcode), so it cannot add d to the team: copies the UDID and opens the
    /// page of developer.apple.com where a device is added by hand. The next
    /// build then makes a profile with it.
    private func registerByHand(_ d: PhoneDevice) {
        let udid = Fmt.udid(d.udid)
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(udid, forType: .string)
        if let url = URL(string: "https://developer.apple.com/account/resources/devices/add") {
            NSWorkspace.shared.open(url)
        }
        append("   ➜ Đăng ký \(d.name) bằng tay: trình duyệt vừa mở trang thêm thiết bị của developer.apple.com. Đăng nhập Apple ID của team \(selectedTeam?.name ?? teamID), chọn iOS, đặt tên \(d.name), dán UDID (đã copy sẵn: \(udid)), bấm Continue rồi Register. Xong quay lại đây bấm Cài.")
    }

    /// Keeps the bundle ID Pipeline.buildForTeam settled on for team.
    private func keep(bundleID: String?, of team: String) {
        guard let bundleID, bundleID != Self.bundleID(of: team, in: bundleIDs) else { return }
        bundleIDs[team] = bundleID
        append("   Từ giờ team này build với bundle ID \(bundleID) (ô Bundle ID).")
    }

    private static func firstLine(_ error: Error) -> String {
        String(error.localizedDescription.split(separator: "\n").first ?? "lỗi")
    }

    private func record(_ d: PhoneDevice, _ app: BuiltApp) {
        history.append(InstallRecord(
            udid: d.udid.uppercased(), name: d.name, model: d.model, iosVersion: d.iosVersion,
            appVersion: app.appVersion, serverURL: app.serverURL, gitCommit: app.gitCommit, teamID: teamID,
            bundleID: app.bundleID, profileExpires: app.profile?.expires, method: d.installTool, installedAt: Date()))
        Storage.saveHistory(history)
    }

    /// The last install on each iPhone, from this Mac's history.
    func lastInstall(_ udid: String) -> InstallRecord? {
        history.filter { $0.udid == udid.uppercased() }.max { $0.installedAt < $1.installedAt }
    }

    var installedRows: [InstalledRow] {
        var latest: [String: InstallRecord] = [:]
        var counts: [String: Int] = [:]
        for r in history {
            counts[r.udid, default: 0] += 1
            if let known = latest[r.udid], known.installedAt > r.installedAt { continue }
            latest[r.udid] = r
        }
        var connected: [String: PhoneDevice] = [:]
        for d in devices { connected[d.udid.uppercased()] = d }
        var keys = Set(latest.keys).union(connected.keys)
        if let p = profile { keys.formUnion(p.devices) }
        return keys.map { k in
            let c = connected[k], l = latest[k], n = known[k]
            let onApple = appleDevices.first { $0.udid.uppercased() == k }?.name
            let name = (n?.custom == true ? n?.name : nil) ?? c?.name ?? n?.name ?? l?.name ?? onApple
            return InstalledRow(udid: k, name: (name ?? "").isEmpty ? "—" : name!,
                                model: c?.model ?? n?.model ?? l?.model ?? "",
                                ios: c?.iosVersion ?? n?.iosVersion ?? l?.iosVersion ?? "", last: l,
                                installs: counts[k] ?? 0, inProfile: profile?.has(k) ?? false, connected: c != nil)
        }.sorted { a, b in
            if (a.last != nil) != (b.last != nil) { return a.last != nil }
            if let x = a.last?.installedAt, let y = b.last?.installedAt, x != y { return x > y }
            return a.name < b.name
        }
    }
}
