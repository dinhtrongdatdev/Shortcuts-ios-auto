import AppKit
import SwiftUI

struct ContentView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            SettingsSection()
            DevicesSection()
            VSplitView {
                LogSection().frame(minHeight: 120)
                InstalledSection().frame(minHeight: 170)
            }
        }
        .padding(16)
        .task { await model.start() }
        // Back from Xcode › Settings › Accounts: show the teams added there.
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            if !model.busy { model.reloadTeams() }
        }
    }
}

// MARK: - Settings

private struct SettingsSection: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        GroupBox {
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 14, verticalSpacing: 10) {
                GridRow {
                    Text("Tài khoản").foregroundStyle(.secondary)
                    team
                }
                GridRow {
                    Text("Bundle ID").foregroundStyle(.secondary)
                    bundle
                }
                if model.selectedTeam?.isFree == false {
                    GridRow {
                        Text("Khoá API").foregroundStyle(.secondary)
                        apiKey
                    }
                }
                GridRow {
                    Text("Server").foregroundStyle(.secondary)
                    server
                }
                GridRow {
                    Text("Mã nguồn app").foregroundStyle(.secondary)
                    HStack {
                        Text(model.appDir)
                            .font(.system(.body, design: .monospaced))
                            .lineLimit(1).truncationMode(.middle)
                            .textSelection(.enabled)
                        Button("Chọn…") { model.chooseAppDir() }
                    }
                }
                GridRow {
                    Text("Profile").foregroundStyle(.secondary)
                    profile
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(6)
        } label: {
            Text("Thiết lập").font(.headline)
        }
        .disabled(model.busy)
    }

    @ViewBuilder private var team: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                if model.teams.isEmpty {
                    Text(model.loadingTeams ? "Đang hỏi Apple danh sách team…"
                         : model.accountCount == 0 ? "Xcode chưa đăng nhập Apple ID." : "Chưa đọc được team nào.")
                        .foregroundStyle(model.loadingTeams ? Color.secondary : Color.orange)
                } else {
                    Picker("", selection: $model.teamID) {
                        ForEach(model.teams) { Text($0.label).tag($0.id) }
                    }
                    .labelsHidden()
                    .frame(maxWidth: 480)
                }
                Button("Tải lại") { model.reloadTeams(askApple: true) }
                    .disabled(model.loadingTeams)
                    .help("Hỏi Apple danh sách team của các tài khoản đã đăng nhập trong Xcode (vài giây)")
                Button("Thêm tài khoản…") { model.openXcodeAccounts() }
                    .help("Mở Xcode › Settings › Accounts để đăng nhập thêm Apple ID")
                if model.loadingTeams { ProgressView().controlSize(.small) }
            }
            if model.accountsWithoutTeams > 0 && !model.loadingTeams {
                Text("\(model.accountsWithoutTeams) trong \(model.accountCount) tài khoản của Xcode chưa có team trong danh sách: bấm Tải lại.")
                    .font(.caption).foregroundStyle(.orange)
            }
        }
    }

    /// The selected team's bundle ID: the default one belongs to the team
    /// that registered it first.
    private var bundle: some View {
        VStack(alignment: .leading, spacing: 4) {
            TextField(Signing.defaultBundleID, text: Binding(
                get: { model.bundleIDs[model.teamID] ?? Signing.defaultBundleID },
                set: { model.bundleIDs[model.teamID] = $0.trimmingCharacters(in: .whitespaces) }))
                .font(.system(.body, design: .monospaced))
                .frame(maxWidth: 480)
                .disabled(model.teamID.isEmpty)
            if let problem = model.bundleIDProblem {
                Text(problem).foregroundStyle(.red)
            } else if model.bundleID != Signing.defaultBundleID {
                Text("Riêng của team này (\(Signing.defaultBundleID) thuộc team khác). Trên iPhone đây là một app khác: các automation trong Phím tắt phải chọn lại app MusicBridgeApp.")
                    .font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    /// The team's App Store Connect API key: lets the app register iPhones
    /// Xcode cannot see (iOS 16 and older with Xcode 27).
    @ViewBuilder private var apiKey: some View {
        VStack(alignment: .leading, spacing: 4) {
            if let key = model.apiKey {
                HStack {
                    Text("App Store Connect API · Key \(key.keyID)")
                    if model.appleDevicesProblem == nil {
                        let waiting = model.appleDevices.filter(\.isWaiting).count
                        Text("· \(model.appleDevices.count) iPhone đã đăng ký trên Apple"
                             + (waiting > 0 ? " (\(waiting) máy Apple đang xử lý, 24–72 giờ)" : ""))
                            .foregroundStyle(.secondary)
                    }
                    Button("Xoá khoá") { confirmRemoveKey(key) }
                }
                if let problem = model.appleDevicesProblem {
                    Text(problem).font(.caption).foregroundStyle(.red)
                }
            } else {
                HStack {
                    Text("Chưa có").foregroundStyle(.orange)
                    Button("Thêm khoá…") { askAPIKey() }
                    Button("Mở App Store Connect") {
                        if let url = URL(string: "https://appstoreconnect.apple.com/access/integrations/api") {
                            NSWorkspace.shared.open(url)
                        }
                    }
                }
                Text("Để app tự đăng ký iPhone vào team, kể cả iPhone iOS 16 mà Xcode không thấy. Tạo ở App Store Connect › Users and Access › Integrations › App Store Connect API › Team Keys (quyền Admin), tải file .p8.")
                    .font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    /// Asks for the .p8 file, then its Issuer ID and Key ID.
    private func askAPIKey() {
        let panel = NSOpenPanel()
        panel.message = "Chọn file AuthKey_XXXXXXXXXX.p8 tải từ App Store Connect"
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.directoryURL = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first
        guard panel.runModal() == .OK, let file = panel.url else { return }
        let stem = file.deletingPathExtension().lastPathComponent
        let issuer = NSTextField(frame: NSRect(x: 0, y: 32, width: 340, height: 24))
        issuer.placeholderString = "Issuer ID (8-4-4-4-12 ký tự)"
        let keyID = NSTextField(frame: NSRect(x: 0, y: 0, width: 340, height: 24))
        keyID.placeholderString = "Key ID (10 ký tự)"
        keyID.stringValue = stem.hasPrefix("AuthKey_") ? String(stem.dropFirst("AuthKey_".count)) : ""
        let box = NSView(frame: NSRect(x: 0, y: 0, width: 340, height: 56))
        box.addSubview(issuer)
        box.addSubview(keyID)
        let alert = NSAlert()
        alert.messageText = "Khoá App Store Connect API cho team \(model.selectedTeam?.name ?? model.teamID)"
        alert.informativeText = "Issuer ID ở đầu trang Team Keys của App Store Connect; Key ID ở cột Key ID của khoá (\(file.lastPathComponent))."
        alert.accessoryView = box
        alert.addButton(withTitle: "Kiểm tra và lưu")
        alert.addButton(withTitle: "Huỷ")
        alert.window.initialFirstResponder = issuer
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        Task {
            if let problem = await model.addAPIKey(file: file, issuerID: issuer.stringValue, keyID: keyID.stringValue) {
                let failed = NSAlert()
                failed.alertStyle = .warning
                failed.messageText = "Chưa lưu được khoá"
                failed.informativeText = problem
                failed.runModal()
            }
        }
    }

    private func confirmRemoveKey(_ key: APIKey) {
        let alert = NSAlert()
        alert.messageText = "Xoá khoá \(key.keyID) khỏi Mac này?"
        alert.informativeText = "App sẽ không tự đăng ký iPhone được nữa. Khoá vẫn còn hiệu lực trên App Store Connect cho tới khi bạn thu hồi (Revoke) ở đó."
        alert.addButton(withTitle: "Xoá")
        alert.addButton(withTitle: "Huỷ")
        if alert.runModal() == .alertFirstButtonReturn { model.removeAPIKey() }
    }

    private var server: some View {
        VStack(alignment: .leading, spacing: 6) {
            Picker("", selection: $model.serverChoice) {
                ForEach(ServerChoice.allCases) { Text($0.label).tag($0) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .frame(maxWidth: 480)
            switch model.serverChoice {
            case .production:
                Text(model.serverURL).font(.system(.body, design: .monospaced))
            case .thisMac:
                HStack(spacing: 4) {
                    Text("http://\(model.macIP.isEmpty ? "?" : model.macIP):").font(.system(.body, design: .monospaced))
                    TextField("cổng", text: $model.macPort).frame(width: 70)
                    Text("server Go chạy trên Mac này").foregroundStyle(.secondary)
                }
            case .custom:
                TextField("http://192.168.1.20:8090 hoặc https://…", text: $model.customServer)
                    .frame(maxWidth: 480)
            }
            if let problem = model.serverProblem {
                Text(problem).foregroundStyle(.red)
            } else if !model.isProduction {
                Text("⚠️ Bản thử: iPhone sẽ nói chuyện với \(Fmt.server(model.serverURL)), không phải music.amz.pw. Thử xong thì cài lại bằng Production.")
                    .foregroundStyle(.orange)
            }
        }
    }

    @ViewBuilder private var profile: some View {
        if let p = model.profile {
            VStack(alignment: .leading, spacing: 2) {
                Text("\(p.devices.count) iPhone đã đăng ký · hết hạn \(Fmt.day(p.expires)) (\(Fmt.remaining(p.expires)))")
                    .foregroundStyle(p.expires < Date() ? .red : .primary)
                if model.selectedTeam?.isFree == true {
                    Text("Tài khoản miễn phí: app trên iPhone ngừng mở khi profile hết hạn (7 ngày). Bấm Cài lại để gia hạn.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            }
        } else {
            Text("Chưa có: lần cài đầu tiên sẽ tạo.").foregroundStyle(.secondary)
        }
    }
}

// MARK: - Plugged iPhones

private struct DevicesSection: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        GroupBox {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text("iPhone đang cắm (\(model.devices.count))").font(.headline)
                    if model.scanning { ProgressView().controlSize(.small) }
                    Spacer()
                    Button("Quét lại") { Task { await model.scan() } }
                        .disabled(model.scanning || model.busy)
                    if model.busy {
                        Button("Dừng", role: .destructive) { model.cancel() }
                    } else if model.devices.count > 1 {
                        Button("Cài tất cả (\(model.devices.count))") { model.install(model.devices) }
                            .disabled(!model.canInstall)
                    }
                }
                Divider()
                if model.devices.isEmpty {
                    Text(model.scanning && model.log.isEmpty
                         ? "Đang tìm iPhone…"
                         : "Chưa thấy iPhone nào. Cắm cáp, mở khoá iPhone và bấm Tin cậy (Trust) nếu được hỏi.")
                        .foregroundStyle(.secondary)
                        .padding(.vertical, 6)
                } else {
                    ForEach(model.devices) { d in
                        DeviceRow(device: d)
                        if d.id != model.devices.last?.id { Divider() }
                    }
                }
                if model.devices.isEmpty {
                    ForEach(model.scanProblems, id: \.self) {
                        Text($0).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(6)
        }
    }
}

private struct DeviceRow: View {
    @EnvironmentObject var model: AppModel
    let device: PhoneDevice

    var body: some View {
        HStack(alignment: .center, spacing: 14) {
            Image(systemName: "iphone")
                .font(.system(size: 28))
                .foregroundStyle(.secondary)
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                    Text(device.name).font(.headline)
                    Text("\(device.model) · iOS \(device.iosVersion) · \(device.connection)")
                        .foregroundStyle(.secondary)
                }
                Text(Fmt.udid(device.udid))
                    .font(.system(.callout, design: .monospaced))
                    .textSelection(.enabled)
                HStack(spacing: 12) {
                    if model.profile?.has(device.udid) == true {
                        Text("✓ Có trong profile").foregroundStyle(.green)
                    } else {
                        Text("Chưa có trong profile: lần cài đầu sẽ đăng ký máy").foregroundStyle(.orange)
                    }
                    if !device.usesDevicectl && Tools.pymobiledevice3 == nil {
                        Text("❌ iOS \(device.iosVersion) cần pymobiledevice3").foregroundStyle(.red)
                    } else {
                        Text("cài bằng \(device.installTool)").foregroundStyle(.secondary)
                    }
                    if device.developerMode == "disabled" {
                        Text("⚠️ Developer Mode đang tắt").foregroundStyle(.orange)
                    }
                    if let last = model.lastInstall(device.udid) {
                        Text("Lần cài trước: \(last.appVersion) · \(Fmt.short(last.installedAt)) · \(Fmt.server(last.serverURL))")
                            .foregroundStyle(.secondary)
                    }
                }
                .font(.caption)
                if let s = model.status[device.udid] {
                    Text(s)
                        .font(.callout)
                        .foregroundStyle(s.hasPrefix("❌") ? Color.red : s.hasPrefix("✅") ? Color.green : Color.primary)
                }
            }
            Spacer()
            Button {
                model.install([device])
            } label: {
                Label("Cài", systemImage: "arrow.down.app").frame(minWidth: 70)
            }
            .controlSize(.large)
            .buttonStyle(.borderedProminent)
            .disabled(!model.canInstall)
            .help("Build MusicBridgeApp (server \(Fmt.server(model.serverURL))) và cài lên \(device.name)")
        }
        .padding(.vertical, 4)
    }
}

// MARK: - Log

private struct LogSection: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text("Nhật ký").font(.headline)
                Spacer()
                Button("Mở thư mục log build") { model.openLogs() }
                Button("Xoá") { model.log.removeAll() }.disabled(model.busy)
            }
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 1) {
                        ForEach(model.log) { line in
                            Text("\(Fmt.time(line.time))  \(line.text)")
                                .font(.system(size: 11, design: .monospaced))
                                .foregroundStyle(color(line.text))
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .textSelection(.enabled)
                                .id(line.id)
                        }
                    }
                    .padding(6)
                }
                .background(Color(nsColor: .textBackgroundColor))
                .clipShape(RoundedRectangle(cornerRadius: 6))
                .overlay(RoundedRectangle(cornerRadius: 6).stroke(Color.secondary.opacity(0.3)))
                .onChange(of: model.log.count) { _, _ in
                    if let last = model.log.last { proxy.scrollTo(last.id, anchor: .bottom) }
                }
            }
        }
        .padding(.vertical, 6)
    }

    private func color(_ text: String) -> Color {
        if text.hasPrefix("❌") || text.contains("error:") { return .red }
        if text.hasPrefix("✅") { return .green }
        if text.hasPrefix("▶︎") || text.hasPrefix("━━") { return .accentColor }
        return .primary
    }
}

// MARK: - Installed iPhones

private struct InstalledSection: View {
    @EnvironmentObject var model: AppModel
    @State private var selection = Set<String>()

    var body: some View {
        let rows = model.installedRows
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline) {
                Text("iPhone đã cài (\(rows.filter { $0.last != nil }.count))").font(.headline)
                Text("Lịch sử cài từ Mac này, cùng các máy có trong provisioning profile. Chuột phải để đặt tên hoặc copy mã.")
                    .font(.caption).foregroundStyle(.secondary)
            }
            Table(rows, selection: $selection) {
                TableColumn("Tên") { (r: InstalledRow) in
                    HStack(spacing: 4) {
                        if r.connected {
                            Image(systemName: "cable.connector").foregroundStyle(.green).help("Đang cắm")
                        }
                        Text(r.name)
                    }
                }
                .width(min: 80, ideal: 100)
                TableColumn("Mã (UDID)") { (r: InstalledRow) in
                    Text(Fmt.udid(r.udid)).font(.system(size: 11, design: .monospaced))
                }
                .width(min: 200, ideal: 270)
                TableColumn("Máy") { (r: InstalledRow) in Text(r.model) }
                    .width(min: 70, ideal: 100)
                TableColumn("iOS") { (r: InstalledRow) in Text(r.ios) }
                    .width(min: 40, ideal: 50)
                TableColumn("Bản app") { (r: InstalledRow) in
                    Text(r.last.map { $0.appVersion + ($0.gitCommit.isEmpty ? "" : " · \($0.gitCommit)") } ?? "—")
                }
                .width(min: 60, ideal: 95)
                TableColumn("Server") { (r: InstalledRow) in
                    Text(r.last.map { Fmt.server($0.serverURL) } ?? "—")
                }
                .width(min: 80, ideal: 110)
                TableColumn("Cài lúc") { (r: InstalledRow) in
                    if let last = r.last {
                        Text(Fmt.short(last.installedAt) + (r.installs > 1 ? " (\(r.installs) lần)" : ""))
                    } else {
                        Text("chưa cài").foregroundStyle(.secondary).help("Chưa cài từ Mac này")
                    }
                }
                .width(min: 80, ideal: 115)
                TableColumn("App hết hạn") { (r: InstalledRow) in
                    if let e = r.last?.profileExpires {
                        Text("\(Fmt.day(e)) (\(Fmt.remaining(e)))")
                            .foregroundStyle(e < Date() ? Color.red : e.timeIntervalSinceNow < 2 * 86400 ? Color.orange : Color.primary)
                    } else {
                        Text("—").foregroundStyle(.secondary)
                    }
                }
                .width(min: 90, ideal: 120)
                TableColumn("Profile") { (r: InstalledRow) in
                    Text(r.inProfile ? "✓" : "—").foregroundStyle(r.inProfile ? Color.green : Color.secondary)
                }
                .width(min: 40, ideal: 50)
            }
            .contextMenu(forSelectionType: String.self) { ids in
                if ids.count == 1, let row = rows.first(where: { ids.contains($0.id) }) {
                    Button("Đặt tên…") { askName(row) }
                }
                Button("Copy mã (UDID)") {
                    let text = rows.filter { ids.contains($0.id) }.map { Fmt.udid($0.udid) }.joined(separator: "\n")
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(text, forType: .string)
                }
                Button("Copy tên và mã") {
                    let text = rows.filter { ids.contains($0.id) }.map { "\($0.name)\t\(Fmt.udid($0.udid))" }.joined(separator: "\n")
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(text, forType: .string)
                }
            }
        }
        .padding(.top, 6)
    }

    /// Names an iPhone the profile lists only by UDID (kept on this Mac).
    private func askName(_ row: InstalledRow) {
        let alert = NSAlert()
        alert.messageText = "Đặt tên cho iPhone"
        alert.informativeText = "Mã \(Fmt.udid(row.udid)). Để trống để dùng lại tên của iPhone."
        let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 280, height: 24))
        field.stringValue = row.name == "—" ? "" : row.name
        alert.accessoryView = field
        alert.addButton(withTitle: "Lưu")
        alert.addButton(withTitle: "Huỷ")
        alert.window.initialFirstResponder = field
        if alert.runModal() == .alertFirstButtonReturn {
            model.rename(row.udid, to: field.stringValue)
        }
    }
}
