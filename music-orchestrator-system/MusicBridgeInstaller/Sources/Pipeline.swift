import Foundation

struct PipelineError: LocalizedError {
    enum Kind {
        case other
        /// The bundle ID belongs to another team.
        case bundleIDTaken
        /// The team has no iPhone registered, so no profile can be made.
        case noDevices
        /// Xcode cannot build for this iPhone, so it cannot register it.
        case deviceNotUsable
    }

    let message: String
    var kind = Kind.other
    /// The bundle ID of the last build tried (Pipeline.buildForTeam may
    /// have changed it).
    var bundleID: String?

    init(_ message: String, kind: Kind = .other) {
        self.message = message
        self.kind = kind
    }

    var errorDescription: String? { message }
}

/// What to build: the MusicBridgeApp folder, the team that signs it, the
/// server the app talks to (MB_SERVER_URL) and its bundle ID.
struct BuildConfig {
    var appDir: String
    var teamID: String
    var serverURL: String
    var bundleID = Signing.defaultBundleID
}

/// A built MusicBridgeApp.app, ready to install.
struct BuiltApp {
    var path: String
    var bundleID: String
    var serverURL: String
    var appVersion: String
    var gitCommit: String
    var profile: ProfileInfo?
    /// The tunnel extension's own profile: Xcode makes and refreshes it
    /// apart from the app's, and the iPhone refuses the app unless both
    /// list it.
    var tunnelProfile: ProfileInfo?

    /// Whether both profiles list the iPhone.
    func covers(_ udid: String) -> Bool {
        (profile?.has(udid) ?? false) && (tunnelProfile?.has(udid) ?? true)
    }
}

/// Builds MusicBridgeApp and installs it, as done by hand before:
/// xcodegen, xcodebuild with the team on the command line (the repo is
/// public: no team ID in project.yml), then devicectl (iOS 17+) or
/// pymobiledevice3 (iOS 16).
final class Pipeline: @unchecked Sendable {
    private let log: (String) -> Void
    private let lock = NSLock()
    private var running: Process?
    private var cancelled = false

    init(log: @escaping (String) -> Void) { self.log = log }

    /// Stops the command running now.
    func cancel() {
        lock.lock()
        cancelled = true
        let p = running
        lock.unlock()
        p?.terminate()
    }

    func reset() {
        lock.lock()
        cancelled = false
        lock.unlock()
    }

    var isCancelled: Bool {
        lock.lock()
        defer { lock.unlock() }
        return cancelled
    }

    private func track(_ p: Process?) {
        lock.lock()
        running = p
        lock.unlock()
    }

    private func run(_ exe: String, _ args: [String], cwd: String? = nil, timeout: TimeInterval? = nil,
                     onLine: ((String) -> Void)? = nil) async throws -> ShellResult {
        if isCancelled { throw PipelineError("Đã dừng.") }
        let r = await Shell.run(exe, args, cwd: cwd, timeout: timeout, started: { [weak self] in self?.track($0) },
                                onLine: onLine)
        track(nil)
        if isCancelled { throw PipelineError("Đã dừng.") }
        return r
    }

    static func productPath(_ appDir: String) -> String {
        appDir + "/build/Build/Products/Debug-iphoneos/MusicBridgeApp.app"
    }

    /// Builds the app. With udid, builds for that iPhone so Xcode registers
    /// it to the team and adds it to the profile
    /// (-allowProvisioningDeviceRegistration).
    func build(_ cfg: BuildConfig, registering udid: String? = nil) async throws -> BuiltApp {
        guard FileManager.default.fileExists(atPath: cfg.appDir + "/project.yml") else {
            throw PipelineError("Không thấy \(cfg.appDir)/project.yml: chọn lại thư mục MusicBridgeApp.")
        }
        guard !cfg.teamID.isEmpty else {
            throw PipelineError("Chưa chọn tài khoản: đăng nhập Apple ID trong Xcode › Settings › Accounts rồi chọn team.")
        }
        guard let xcodegen = Tools.xcodegen else {
            throw PipelineError("Không thấy xcodegen (~/.local/bin/xcodegen hoặc Homebrew).")
        }
        log("▶︎ Tạo project (xcodegen)")
        let gen = try await run(xcodegen, ["generate", "--quiet"], cwd: cfg.appDir, timeout: 120)
        guard gen.ok else { throw PipelineError("xcodegen lỗi:\n" + gen.tail()) }

        var args = ["xcodebuild", "-project", "MusicBridgeApp.xcodeproj", "-scheme", "MusicBridgeApp",
                    "-configuration", "Debug", "-derivedDataPath", "build", "-allowProvisioningUpdates"]
        if let udid {
            args += ["-destination", "id=\(udid)", "-allowProvisioningDeviceRegistration"]
            log("▶︎ Build cho máy \(udid) để đăng ký máy vào tài khoản")
        } else {
            args += ["-destination", "generic/platform=iOS"]
            log("▶︎ Build MusicBridgeApp (server \(cfg.serverURL))")
        }
        // APP_ID (not PRODUCT_BUNDLE_IDENTIFIER): the app uses it, the tunnel
        // extension derives $(APP_ID).tunnel, so a global override cannot
        // collapse both targets onto one bundle ID.
        args += ["DEVELOPMENT_TEAM=\(cfg.teamID)", "APP_ID=\(cfg.bundleID)",
                 "MB_SERVER_URL=\(cfg.serverURL)", "build"]

        // When only the profile changed (an iPhone was just registered),
        // Xcode copies the new embedded.mobileprovision into the old bundle
        // but does not sign it again, and the iPhone then refuses the app
        // (0xe8008017, "A signed resource has been added, modified, or
        // deleted"). Without the bundles Xcode has to package and sign them
        // again; the compiled code stays cached, so this costs seconds.
        Pipeline.removeProducts(cfg.appDir)

        let lines = LineBuffer()
        let started = Date()
        let r = try await run(Tools.xcrun, args, cwd: cfg.appDir, timeout: 1200) { [log] line in
            lines.append(line)
            if Pipeline.showBuildLine(line) { log("   " + line.trimmingCharacters(in: .whitespaces)) }
        }
        let logPath = Storage.saveLog(lines.text, prefix: "build")
        guard r.ok else {
            var msg = "Build lỗi" + (r.timedOut ? " (quá 20 phút)" : "") + ". Log đầy đủ: \(logPath)"
            let errors = lines.all.filter { $0.contains("error:") }.suffix(6)
            if !errors.isEmpty { msg += "\n" + errors.joined(separator: "\n") }
            let has = { (text: String) in lines.all.contains { $0.range(of: text, options: .caseInsensitive) != nil } }
            var kind = PipelineError.Kind.other
            if has("No Accounts") || has("No Account for Team") {
                msg += "\nXcode chưa đăng nhập tài khoản của team này (hoặc phiên đăng nhập đã hết): Xcode › Settings › Accounts."
            }
            if has("cannot be registered to your development team") {
                kind = .bundleIDTaken
                msg += "\nBundle ID \(cfg.bundleID) đã thuộc một team khác (ví dụ team miễn phí cũ): đổi ô Bundle ID rồi thử lại."
            } else if has("has no devices") {
                kind = .noDevices
                msg += "\nTeam này chưa có iPhone nào đăng ký: cắm iPhone, mở khoá rồi bấm Cài."
            }
            if udid != nil, has("Unable to find a destination") || has("Unable to find a device matching") {
                kind = .deviceNotUsable
                msg += "\nXcode không build được cho iPhone này nên không đăng ký được nó: mở khoá máy, bấm Tin cậy, bật Developer Mode (Cài đặt › Quyền riêng tư & Bảo mật). iPhone iOS 16 trở xuống thì Xcode bản này không nhận: thêm UDID của máy ở developer.apple.com › Devices."
            }
            throw PipelineError(msg, kind: kind)
        }
        log("   Build xong sau \(Int(Date().timeIntervalSince(started))) giây.")
        try await verifySignature(Pipeline.productPath(cfg.appDir))
        if !FileManager.default.fileExists(atPath: Pipeline.productPath(cfg.appDir) + "/MusicBridgeRunner.shortcut") {
            log("   ⚠️ Bản build không kèm phím tắt MusicBridgeRunner (Mac chưa ký được phím tắt: cần đăng nhập iCloud): app sẽ không tự cài phím tắt cho iPhone.")
        }
        return try describe(cfg)
    }

    static func removeProducts(_ appDir: String) {
        let products = (productPath(appDir) as NSString).deletingLastPathComponent
        for name in ["MusicBridgeApp.app", "MusicBridgeTunnel.appex"] {
            try? FileManager.default.removeItem(atPath: products + "/" + name)
        }
    }

    /// The check the iPhone makes before it installs: catches a bundle whose
    /// files no longer match its signature here, with a clear message,
    /// rather than as 0xe8008017 halfway through the install.
    private func verifySignature(_ path: String) async throws {
        let r = try await run("/usr/bin/codesign", ["--verify", "--deep", "--strict", path], timeout: 120)
        guard r.ok else {
            throw PipelineError("Chữ ký của bản build không khớp với các file trong app, iPhone sẽ từ chối cài:\n"
                                + r.tail(3) + "\nBấm Cài lại để build lại từ đầu.")
        }
    }

    /// Builds for a team, as build does, and gets past what a team new to
    /// MusicBridgeApp runs into: the default bundle ID belongs to another
    /// team (builds again with Signing.teamBundleID), and the team has no
    /// iPhone registered so Xcode cannot make a profile (builds for
    /// firstDevice so Xcode registers it). Returns the config of the build
    /// that worked: its bundle ID may differ from cfg's.
    func buildForTeam(_ start: BuildConfig, firstDevice: PhoneDevice? = nil) async throws -> (BuiltApp, BuildConfig) {
        var cfg = start
        var udid: String?
        while true {
            do {
                return (try await build(cfg, registering: udid), cfg)
            } catch var e as PipelineError {
                if e.kind == .bundleIDTaken && cfg.bundleID == Signing.defaultBundleID {
                    cfg.bundleID = Signing.teamBundleID(cfg.teamID)
                    log("   \(Signing.defaultBundleID) đã thuộc một team khác: team này dùng bundle ID \(cfg.bundleID).")
                    continue
                }
                if e.kind == .noDevices && udid == nil, let d = firstDevice {
                    guard d.viaDevicectl else {
                        var notUsable = PipelineError(Pipeline.notUsable(d), kind: .deviceNotUsable)
                        notUsable.bundleID = cfg.bundleID
                        throw notUsable
                    }
                    udid = d.udid
                    log("   Team này chưa có iPhone nào đăng ký: build cho \(d.name) để Xcode đăng ký máy.")
                    continue
                }
                e.bundleID = cfg.bundleID
                throw e
            }
        }
    }

    /// Xcode builds only for iPhones CoreDevice (devicectl) reaches, so it
    /// can register no other: for them xcodebuild waits a minute, then
    /// fails with "Unable to find a device matching". With Xcode 27 that is
    /// every iPhone on iOS 16 and older.
    static func notUsable(_ d: PhoneDevice) -> String {
        "Xcode không thấy \(d.name) (iOS \(d.iosVersion)) nên không tự đăng ký máy này vào team được. Thêm khoá App Store Connect API (mục Khoá API) để app tự đăng ký, hoặc đăng ký bằng tay trên developer.apple.com (Devices › +), rồi bấm Cài lại."
    }

    /// A team ID none of the Apple IDs has.
    private static let noTeam = "0000000000"

    /// Makes xcodebuild ask Apple for the teams of every Apple ID in Xcode
    /// and keep them where Signing.xcodeTeams reads them. A build for a team
    /// none of them has does that, then stops within seconds, before
    /// compiling and without changing anything on the accounts. Returns nil
    /// when it worked, else what went wrong.
    static func refreshTeams(_ appDir: String) async -> String? {
        let fm = FileManager.default
        if !fm.fileExists(atPath: appDir + "/MusicBridgeApp.xcodeproj") {
            guard fm.fileExists(atPath: appDir + "/project.yml"), let xcodegen = Tools.xcodegen else {
                return "cần thư mục MusicBridgeApp (có project.yml) và xcodegen"
            }
            let gen = await Shell.run(xcodegen, ["generate", "--quiet"], cwd: appDir, timeout: 120)
            guard gen.ok else { return "xcodegen lỗi: " + gen.tail(3) }
        }
        let derived = fm.temporaryDirectory.appendingPathComponent("mbi-teams-\(UUID().uuidString)").path
        defer { try? fm.removeItem(atPath: derived) }
        let r = await Shell.run(Tools.xcrun, [
            "xcodebuild", "-project", "MusicBridgeApp.xcodeproj", "-scheme", "MusicBridgeApp",
            "-configuration", "Debug", "-destination", "generic/platform=iOS", "-derivedDataPath", derived,
            "-allowProvisioningUpdates", "DEVELOPMENT_TEAM=\(noTeam)", "build",
        ], cwd: appDir, timeout: 180)
        let text = r.out + "\n" + r.err
        if text.range(of: "No Account for Team", options: .caseInsensitive) != nil { return nil }
        if r.timedOut { return "xcodebuild chạy quá 3 phút" }
        let errors = text.split(separator: "\n").filter { $0.contains("error:") }.suffix(3)
        return errors.isEmpty ? "xcodebuild không trả lời như mọi khi:\n" + r.tail(3) : errors.joined(separator: "\n")
    }

    /// Reads the built app: bundle ID, server, version, profile.
    func describe(_ cfg: BuildConfig) throws -> BuiltApp {
        let path = Pipeline.productPath(cfg.appDir)
        guard let data = FileManager.default.contents(atPath: path + "/Info.plist"),
              let info = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any] else {
            throw PipelineError("Không đọc được \(path)/Info.plist.")
        }
        let server = info["MBServerURL"] as? String ?? ""
        guard server == cfg.serverURL else {
            throw PipelineError("Bản build trỏ tới \"\(server)\", không phải \(cfg.serverURL): kiểm tra MB_SERVER_URL trong project.yml và Info.plist của MusicBridgeApp.")
        }
        let bundleID = info["CFBundleIdentifier"] as? String ?? ""
        guard bundleID == cfg.bundleID else {
            throw PipelineError("Bản build có bundle ID \"\(bundleID)\", không phải \(cfg.bundleID): kiểm tra CFBundleIdentifier trong Info.plist của MusicBridgeApp.")
        }
        return BuiltApp(path: path,
                        bundleID: bundleID,
                        serverURL: server,
                        appVersion: Pipeline.appVersion(cfg.appDir),
                        gitCommit: "",
                        profile: Signing.readProfile(at: path + "/embedded.mobileprovision"),
                        tunnelProfile: Signing.readProfile(at: path + "/PlugIns/MusicBridgeTunnel.appex/embedded.mobileprovision"))
    }

    /// The git commit of the app's source, "-sửa" when it has local edits.
    func gitCommit(_ appDir: String) async -> String {
        let head = await Shell.run(Tools.git, ["-C", appDir, "rev-parse", "--short", "HEAD"], timeout: 15)
        guard head.ok else { return "" }
        let dirty = await Shell.run(Tools.git, ["-C", appDir, "status", "--porcelain", "--", "."], timeout: 15)
        let commit = head.out.trimmingCharacters(in: .whitespacesAndNewlines)
        return commit + (dirty.out.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "" : "-sửa")
    }

    /// WebSocketManager.appVersion ("4.6"), the version the dashboard shows.
    static func appVersion(_ appDir: String) -> String {
        guard let src = try? String(contentsOfFile: appDir + "/Core/WebSocketManager.swift", encoding: .utf8),
              let m = src.firstMatch(of: #/static let appVersion\s*=\s*"([^"]+)"/#) else { return "?" }
        return String(m.1)
    }

    /// Lines of xcodebuild worth showing: errors, signing, the result.
    static func showBuildLine(_ line: String) -> Bool {
        line.contains("error:") || line.hasPrefix("** ") ||
            (line.contains("warning:") && (line.contains("rovision") || line.contains("ign"))) ||
            line.contains("Signing Identity:") || line.contains("Provisioning Profile:")
    }

    /// Installs the built app on d, then opens it where devicectl can.
    func install(_ app: BuiltApp, on d: PhoneDevice) async throws {
        if d.usesDevicectl {
            log("▶︎ Cài lên \(d.name) (iOS \(d.iosVersion)) bằng devicectl")
            let r = try await run(Tools.xcrun, ["devicectl", "device", "install", "app", "--device", d.udid, app.path],
                                  timeout: 600) { [log] line in
                let t = line.trimmingCharacters(in: .whitespaces)
                if !t.isEmpty { log("   " + t) }
            }
            guard r.ok else {
                throw PipelineError("Cài lỗi trên \(d.name)" + (r.timedOut ? " (quá 10 phút)" : "") + ":\n" + r.tail())
            }
            log("▶︎ Mở MusicBridgeApp trên \(d.name)")
            let open = try await run(Tools.xcrun, ["devicectl", "device", "process", "launch", "--device", d.udid,
                                                   app.bundleID], timeout: 60)
            if !open.ok { log("   Không mở được app (iPhone đang khoá?): mở MusicBridgeApp bằng tay.") }
            return
        }
        guard let pmd3 = Tools.pymobiledevice3 else {
            throw PipelineError("iOS \(d.iosVersion) cần pymobiledevice3 (~/pmd3/bin/pymobiledevice3) để cài, mà Mac này chưa có.")
        }
        log("▶︎ Cài lên \(d.name) (iOS \(d.iosVersion)) bằng pymobiledevice3")
        // The old app keeps itself alive with silent audio, and iOS will not
        // replace it while it runs (see MusicBridgeApp's README).
        let hint = DispatchWorkItem { [log] in
            log("   Lâu quá? Vuốt tắt MusicBridgeApp trên iPhone (app cũ đang chạy nên iOS chưa thay được); cài sẽ xong sau vài giây.")
        }
        DispatchQueue.global().asyncAfter(deadline: .now() + 25, execute: hint)
        defer { hint.cancel() }
        let r = try await run(pmd3, ["apps", "install", "--udid", d.udid, app.path], timeout: 600) { [log] line in
            let t = line.trimmingCharacters(in: .whitespaces)
            if !t.isEmpty && !Shell.isNoise(t) { log("   " + t) }
        }
        guard r.ok else {
            throw PipelineError("Cài lỗi trên \(d.name)" + (r.timedOut ? " (quá 10 phút)" : "") + ":\n" + r.tail())
        }
        log("   Mở MusicBridgeApp trên iPhone bằng tay (iOS \(d.iosVersion) không mở từ Mac được).")
    }
}

/// Lines collected from several threads.
final class LineBuffer: @unchecked Sendable {
    private let lock = NSLock()
    private var lines: [String] = []

    func append(_ line: String) {
        lock.lock()
        lines.append(line)
        lock.unlock()
    }

    var all: [String] {
        lock.lock()
        defer { lock.unlock() }
        return lines
    }

    var text: String { all.joined(separator: "\n") }
}
