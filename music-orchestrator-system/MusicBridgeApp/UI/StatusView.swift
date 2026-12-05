import SwiftUI
import UIKit
import UserNotifications

struct StatusView: View {
    @StateObject private var keepAlive = AudioKeepAlive()
    @StateObject private var commandQueue: CommandQueue
    @StateObject private var localServer: LocalHttpServer
    @StateObject private var wsManager: WebSocketManager
    @StateObject private var playback: PlaybackMonitor
    @StateObject private var watchdog = ShortcutWatchdog()
    @StateObject private var networkAlert = NetworkAlert()
    @StateObject private var musicStarter: AppleMusicStarter
    @Environment(\.scenePhase) private var scenePhase

    /// Fixed internal backend: the app is only used inside our own setup,
    /// so the address and token are built in instead of typed on the phone.
    private let backendURL = BackendConfig.url
    private let deviceToken = BackendConfig.token
    @AppStorage("device_id") private var deviceID = UIDevice.current.identifierForVendor?.uuidString ?? "iphone-01"
    @AppStorage(ShortcutWatchdog.shortcutNameKey) private var shortcutName = ShortcutWatchdog.defaultShortcutName
    @AppStorage(ShortcutWatchdog.autoRelaunchKey) private var autoRelaunch = true
    @State private var checking = false
    @State private var checkResult: (ok: Bool, message: String)?
    @State private var confirmNewDeviceID = false

    init() {
        let queue = CommandQueue()
        let server = LocalHttpServer(port: 8080, commandQueue: queue)
        let socket = WebSocketManager(commandQueue: queue)
        let monitor = PlaybackMonitor()
        let starter = AppleMusicStarter()

        // Report what really happens on the iPhone back to the backend.
        server.onPoll = { [weak socket] in
            socket?.sendHeartbeatIfDue()
        }
        server.onDispatch = { [weak socket, weak starter] cmd in
            socket?.sendAck(for: cmd)
            // The shortcut only opens the album page; press Play for it.
            starter?.startSoon(cmd) { message in
                socket?.sendAutoplayFailure(for: cmd, message: message)
            }
        }
        // Stop must not wait for the shortcut's next poll (or for a shortcut
        // that has stopped): pause Music as soon as the command arrives.
        socket.onCommand = { [weak starter, weak monitor] cmd in
            guard cmd.action == "stop", let starter = starter else { return }
            if starter.stopNow() {
                // The server's "pause" follows the stop: Music is being
                // paused already, so it must not toggle it back on.
                monitor?.expect(false, for: 8)
            }
        }
        // Whether music is playing: shown on the dashboard, and used to
        // press Play/Pause only when "play" or "pause" needs it.
        server.playbackState = { [weak monitor] in
            monitor?.current
        }
        server.onToggle = { [weak monitor] playing in
            monitor?.expect(playing)
        }
        monitor.onChange = { [weak socket] playing in
            socket?.sendPlayback(playing)
        }

        _commandQueue = StateObject(wrappedValue: queue)
        _localServer = StateObject(wrappedValue: server)
        _wsManager = StateObject(wrappedValue: socket)
        _playback = StateObject(wrappedValue: monitor)
        _musicStarter = StateObject(wrappedValue: starter)
    }

    var body: some View {
        NavigationView {
            Form {
                if let since = networkAlert.downSince {
                    Section {
                        NetworkAlertBanner(since: since, error: wsManager.lastError)
                            .listRowInsets(EdgeInsets())
                            .listRowBackground(Color.clear)
                    }
                }

                Section(header: Text("Điều khiển"),
                        footer: Text("Khi bật tự chạy lại, app mở lại phím tắt nếu nó ngừng lấy lệnh quá 45 giây (lâu hơn nếu chu kỳ poll dài) khi app đang mở, hoặc gửi thông báo \"Shortcuts đã dừng\" khi app chạy nền.")) {
                    VStack(spacing: 10) {
                        connectButton
                        Button {
                            watchdog.launchShortcut()
                        } label: {
                            ButtonLabel(title: "Mở Shortcuts", systemImage: "arrow.up.forward.app")
                        }
                        .buttonStyle(.bordered)
                        .tint(.purple)
                    }
                    .controlSize(.large)
                    .listRowInsets(EdgeInsets(top: 10, leading: 12, bottom: 10, trailing: 12))

                    if let check = checkResult {
                        Label(check.message, systemImage: check.ok ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                            .font(.caption)
                            .foregroundColor(check.ok ? .green : .orange)
                    }

                    Toggle("Tự chạy lại phím tắt khi bị dừng", isOn: $autoRelaunch)

                    if wsManager.wantsConnection {
                        Button("Dừng toàn bộ dịch vụ", role: .destructive) {
                            watchdog.stop()
                            playback.stop()
                            networkAlert.stop()
                            wsManager.disconnect()
                            localServer.stop()
                            keepAlive.stop()
                            checkResult = nil
                        }
                    }
                }

                Section(footer: Text("Bắt buộc thiết lập cả Apple Shortcuts: app chạy nền không tự mở được ứng dụng nhạc. Trong hướng dẫn có nút sao chép URL, tên phím tắt và các khoá cần gõ.")) {
                    NavigationLink(destination: SetupGuideView(shortcutName: shortcutName,
                                                               backendURL: backendURL,
                                                               localServer: localServer)) {
                        Label("Hướng dẫn thiết lập iPhone (3 bước)", systemImage: "list.number")
                    }
                }

                Section(header: Text("Trạng thái Hệ thống")) {
                    HStack {
                        Text("WebSocket Backend")
                        Spacer()
                        Text(wsManager.isConnected ? "Connected" : "Disconnected")
                            .foregroundColor(wsManager.isConnected ? .green : .red)
                            .bold()
                    }
                    if let error = wsManager.lastError, !wsManager.isConnected {
                        Text(error)
                            .font(.caption)
                            .foregroundColor(.red)
                    }

                    HStack {
                        Text("Local Server (127.0.0.1:8080)")
                        Spacer()
                        Text(localServer.isListening ? "Ready" : (localServer.lastError == nil ? "Stopped" : "Lỗi"))
                            .foregroundColor(localServer.isListening ? .green : (localServer.lastError == nil ? .orange : .red))
                    }
                    if let error = localServer.lastError {
                        Text(error)
                            .font(.caption)
                            .foregroundColor(.red)
                    }

                    HStack {
                        Text("Shortcuts poll gần nhất")
                        Spacer()
                        if let last = localServer.lastPollAt {
                            Text(last, style: .relative)
                                .foregroundColor(watchdog.stalled ? .red : .green)
                        } else {
                            Text("Chưa có")
                                .foregroundColor(.secondary)
                        }
                    }
                    if watchdog.stalled {
                        Text("Shortcuts đã ngừng lấy lệnh. Bấm \"Mở Shortcuts\" để chạy lại \(shortcutName).")
                            .font(.caption)
                            .foregroundColor(.red)
                    }

                    musicAccessRow

                    HStack {
                        Text("Background Keep-Alive")
                        Spacer()
                        Text(keepAlive.isRunning ? "Active (0dB)" : "Inactive")
                            .foregroundColor(keepAlive.isRunning ? .green : .gray)
                    }
                    HStack {
                        Text("Nhạc trên máy")
                        Spacer()
                        Text(playbackLabel)
                            .foregroundColor(playbackColor)
                    }
                    HStack {
                        Text("Hàng đợi lệnh")
                        Spacer()
                        Text("\(commandQueue.pendingCount) pending")
                    }
                    HStack {
                        Text("Lệnh gần nhất")
                        Spacer()
                        Text(commandQueue.lastDispatchedAction)
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                }

                // The ID is kept in the app's settings, which a backup
                // carries: phones set up from one backup share it, and the
                // dashboard then asks to change it on one of them.
                Section(header: Text("Thiết bị"),
                        footer: Text("Chỉ tạo ID mới khi Dashboard báo hai iPhone dùng chung Device ID (thường do cài máy từ cùng một bản sao lưu).")) {
                    HStack {
                        Text("Device ID")
                        Spacer()
                        Text(deviceID)
                            .font(.caption.monospaced())
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                            .minimumScaleFactor(0.6)
                            .textSelection(.enabled)
                    }
                    Button("Tạo Device ID mới") {
                        confirmNewDeviceID = true
                    }
                }
            }
            .navigationTitle("MusicBridge Client")
            .alert("Tạo Device ID mới?", isPresented: $confirmNewDeviceID) {
                Button("Tạo mới", role: .destructive, action: renewDeviceID)
                Button("Huỷ", role: .cancel) {}
            } message: {
                Text("Dashboard sẽ thấy máy này là một thiết bị mới; dòng của ID cũ còn lại ở trạng thái offline.")
            }
        }
        .onChange(of: scenePhase) { phase in
            // Opening the app (e.g. from the "Shortcuts stopped" notification)
            // relaunches a stalled runner right away.
            if phase == .active {
                watchdog.check()
                networkAlert.check()
                musicStarter.refreshAuthorization()
            }
        }
    }
}

/// Notices when the Shortcuts loop stops polling /next-action and brings it
/// back: directly while the app is in front, through a notification while it
/// runs in the background (iOS does not let a background app open Shortcuts).
final class ShortcutWatchdog: ObservableObject {
    static let shortcutNameKey = "shortcut_name"
    static let autoRelaunchKey = "auto_relaunch_shortcut"
    static let defaultShortcutName = "MusicBridgeRunner"
    /// The Shortcuts "Notification" automation filters on this exact text,
    /// and the setup guide copies it, so both always match.
    static let stalledPhrase = "Shortcuts đã dừng"

    @Published private(set) var stalled = false

    private weak var server: LocalHttpServer?
    private var timer: Timer?
    private var startedAt = Date()
    private var lastNotifiedAt = Date.distantPast
    private var lastLaunchAt = Date.distantPast
    private var wasListening = false

    private var shortcutName: String {
        let name = UserDefaults.standard.string(forKey: Self.shortcutNameKey) ?? ""
        return name.isEmpty ? Self.defaultShortcutName : name
    }

    private var autoRelaunch: Bool {
        UserDefaults.standard.object(forKey: Self.autoRelaunchKey) as? Bool ?? true
    }

    func start(server: LocalHttpServer) {
        self.server = server
        startedAt = Date()
        wasListening = false
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) { _, _ in }
        timer?.invalidate()
        timer = Timer.scheduledTimer(withTimeInterval: 15, repeats: true) { [weak self] _ in
            self?.check()
        }
    }

    func stop() {
        timer?.invalidate()
        timer = nil
        server = nil
        stalled = false
        wasListening = false
    }

    /// Same rule as the backend: two poll intervals plus margin, at least 45s.
    private func staleAfter(pollSec: Int) -> TimeInterval {
        TimeInterval(max(45, 2 * pollSec + 20))
    }

    /// Must run on the main thread (reads UIApplication state).
    func check() {
        guard let server = server, server.isListening else {
            wasListening = false
            stalled = false
            return
        }
        if !wasListening {
            // Port 8080 just became ready (possibly after retries): give
            // Shortcuts a full grace period from now, not from the Start tap.
            wasListening = true
            startedAt = Date()
        }
        // A poll from before the server restarted must not count as stalled.
        let lastPoll = max(server.lastPollAt ?? .distantPast, startedAt)
        stalled = Date().timeIntervalSince(lastPoll) > staleAfter(pollSec: server.pollIntervalSec)
        guard stalled, autoRelaunch else { return }

        if UIApplication.shared.applicationState == .active {
            // At most once a minute, so a shortcut that fails to start does
            // not keep pulling the user into the Shortcuts app.
            if Date().timeIntervalSince(lastLaunchAt) > 60 {
                launchShortcut()
            }
        } else if Date().timeIntervalSince(lastNotifiedAt) > 300 {
            lastNotifiedAt = Date()
            notifyStalled()
        }
    }

    func launchShortcut() {
        guard let encoded = shortcutName.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed),
              let url = URL(string: "shortcuts://run-shortcut?name=\(encoded)") else { return }
        lastLaunchAt = Date()
        UIApplication.shared.open(url)
    }

    private func notifyStalled() {
        let content = UNMutableNotificationContent()
        // The Shortcuts "Notification" automation matches on stalledPhrase;
        // title and body both carry it so either filter works.
        content.title = "MusicBridge: \(Self.stalledPhrase)"
        content.body = "\(Self.stalledPhrase): phím tắt \(shortcutName) không còn lấy lệnh. Chạm để mở app và chạy lại."
        content.sound = .default
        let request = UNNotificationRequest(identifier: "shortcut-stalled", content: content, trigger: nil)
        UNUserNotificationCenter.current().add(request)
    }
}

// MARK: - Connect / check

extension StatusView {
    /// "Kết nối" before connecting, "Đang kết nối…" while the socket is
    /// (re)connecting, and "Kiểm tra" once connected.
    @ViewBuilder
    private var connectButton: some View {
        if wsManager.isConnected {
            Button(action: runCheck) {
                ButtonLabel(title: "Kiểm tra kết nối", systemImage: "checkmark.shield", busy: checking)
            }
            .buttonStyle(.borderedProminent)
            .tint(.green)
            .disabled(checking)
        } else if wsManager.wantsConnection {
            Button(action: startServices) {
                ButtonLabel(title: "Đang kết nối…", systemImage: "link", busy: true)
            }
            .buttonStyle(.bordered)
            .tint(.orange)
        } else {
            Button(action: startServices) {
                ButtonLabel(title: "Kết nối", systemImage: "link")
            }
            .buttonStyle(.borderedProminent)
            .tint(.blue)
        }
    }

    /// Gives this phone a fresh ID and, when connected, reconnects with it
    /// (connect replaces the open socket).
    private func renewDeviceID() {
        deviceID = UUID().uuidString
        checkResult = nil
        if wsManager.wantsConnection {
            wsManager.connect(serverURL: backendURL, token: deviceToken, deviceID: deviceID)
        }
    }

    private var playbackLabel: String {
        switch playback.isPlaying {
        case .some(true): return "Đang phát"
        case .some(false): return "Đang dừng"
        case .none: return "Chưa rõ"
        }
    }

    private var playbackColor: Color {
        switch playback.isPlaying {
        case .some(true): return .green
        case .some(false): return .orange
        case .none: return .secondary
        }
    }

    /// Apple Music access, which the app needs to press Play on the album
    /// the shortcut opened.
    @ViewBuilder
    private var musicAccessRow: some View {
        let status = musicStarter.authorization
        HStack {
            Text("Quyền Apple Music")
            Spacer()
            switch status {
            case .authorized:
                Text("Đã cho phép").foregroundColor(.green)
            case .notDetermined:
                Text("Chưa cấp").foregroundColor(.orange)
            default:
                Text("Bị từ chối").foregroundColor(.red)
            }
        }
        switch status {
        case .authorized:
            EmptyView()
        case .notDetermined:
            Button("Cho phép app tự phát album") {
                musicStarter.requestAuthorizationIfNeeded()
            }
        default:
            VStack(alignment: .leading, spacing: 6) {
                Text("Thiếu quyền này, album chỉ mở ra mà không phát. Bật lại: Cài đặt → MusicBridgeApp → Phương tiện & Apple Music.")
                    .font(.caption)
                    .foregroundColor(.red)
                Button("Mở Cài đặt") {
                    if let url = URL(string: UIApplication.openSettingsURLString) {
                        UIApplication.shared.open(url)
                    }
                }
            }
        }
    }

    private func startServices() {
        checkResult = nil
        musicStarter.requestAuthorizationIfNeeded()
        keepAlive.start()
        // After keepAlive: the reading needs our audio session active.
        playback.start()
        localServer.start()
        wsManager.connect(serverURL: backendURL, token: deviceToken, deviceID: deviceID)
        watchdog.start(server: localServer)
        networkAlert.start(socket: wsManager)
    }

    /// Pings the backend and sums up the local side in one line.
    private func runCheck() {
        checking = true
        if !keepAlive.isRunning { keepAlive.start() }
        if !localServer.isListening { localServer.start() }
        wsManager.ping { result in
            checking = false
            var problems: [String] = []
            var parts: [String] = []
            switch result {
            case .success(let rtt):
                parts.append("Backend phản hồi \(Int((rtt * 1000).rounded())) ms")
            case .failure(let error):
                problems.append("Backend: \(error.localizedDescription)")
            }
            if !localServer.isListening {
                problems.append("Local server chưa sẵn sàng")
            }
            if let last = localServer.lastPollAt, !watchdog.stalled {
                parts.append("Shortcuts lấy lệnh \(Int(Date().timeIntervalSince(last))) giây trước")
            } else if localServer.lastPollAt == nil {
                problems.append("Shortcuts chưa chạy: bấm Mở Shortcuts")
            } else {
                problems.append("Shortcuts đã dừng: bấm Mở Shortcuts")
            }
            checkResult = problems.isEmpty
                ? (true, parts.joined(separator: " · "))
                : (false, (problems + parts).joined(separator: " · "))
        }
    }
}

/// Icon (or spinner) and one line of text, filling the button's width.
private struct ButtonLabel: View {
    let title: String
    let systemImage: String
    var busy = false

    var body: some View {
        HStack(spacing: 8) {
            if busy {
                ProgressView()
            } else {
                Image(systemName: systemImage)
            }
            Text(title)
                .lineLimit(1)
                .minimumScaleFactor(0.7)
        }
        .font(.headline)
        .frame(maxWidth: .infinity)
    }
}

/// The internal backend this build talks to.
enum BackendConfig {
    static let url = "https://music.amz.pw"
    static let token = "dev-token-2026-change-me"
}
