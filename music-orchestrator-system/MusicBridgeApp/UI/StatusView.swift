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
    @StateObject private var identifyAlert: IdentifyAlert
    @StateObject private var proxyTunnel = ProxyTunnelManager()
    @Environment(\.scenePhase) private var scenePhase

    /// Fixed internal backend: the app is only used inside our own setup,
    /// so the address and token are built in instead of typed on the phone.
    private let backendURL = BackendConfig.url
    private let deviceToken = BackendConfig.token
    @AppStorage(ShortcutWatchdog.shortcutNameKey) private var shortcutName = ShortcutWatchdog.defaultShortcutName
    @State private var checking = false
    @State private var checkResult: (ok: Bool, message: String)?

    private var deviceID: String { DeviceIdentity.id }

    init() {
        let queue = CommandQueue()
        let server = LocalHttpServer(port: 8080, commandQueue: queue)
        let socket = WebSocketManager(commandQueue: queue)
        let monitor = PlaybackMonitor()
        let starter = AppleMusicStarter()
        let alert = IdentifyAlert()

        // Report what really happens on the iPhone back to the backend.
        server.onPoll = { [weak socket] in
            ShortcutSetup.markSeen()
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
        // "📍 Ping" from the dashboard: show which phone this is, and tell
        // the dashboard when it was shown, seen or ran out.
        socket.onIdentify = { [weak alert] request in
            DispatchQueue.main.async { alert?.show(request) }
        }
        alert.onState = { [weak socket] pingID, state in
            socket?.sendIdentifyState(pingID: pingID, state: state)
        }

        // Proxy: apply config from backend, report tunnel state changes,
        // and block open_url while the tunnel is not connected.
        socket.onProxyConfig = { config in
            DispatchQueue.main.async {
                // proxyTunnel is a StateObject; wire it after init below
                NotificationCenter.default.post(
                    name: .proxyConfigReceived,
                    object: nil,
                    userInfo: ["config": config]
                )
            }
        }
        server.proxyReady = { true }

        _commandQueue = StateObject(wrappedValue: queue)
        _localServer = StateObject(wrappedValue: server)
        _wsManager = StateObject(wrappedValue: socket)
        _playback = StateObject(wrappedValue: monitor)
        _musicStarter = StateObject(wrappedValue: starter)
        _identifyAlert = StateObject(wrappedValue: alert)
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

                if !ShortcutSetup.seen && localServer.lastPollAt == nil {
                    shortcutSetupSection
                }

                Section(header: Text("Điều khiển")) {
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

                    if wsManager.wantsConnection {
                        Button("Dừng toàn bộ dịch vụ", role: .destructive) {
                            watchdog.stop()
                            playback.stop()
                            networkAlert.stop()
                            identifyAlert.stop()
                            wsManager.disconnect()
                            localServer.stop()
                            keepAlive.stop()
                            checkResult = nil
                        }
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

                if proxyTunnel.state != .disconnected || proxyTunnel.exitIP != nil {
                    Section(header: Text("SOCKS5 Proxy")) {
                        HStack {
                            Text("Tunnel")
                            Spacer()
                            Text(proxyStateLabel)
                                .foregroundColor(proxyStateColor)
                                .bold()
                        }
                        if let error = proxyTunnel.lastError {
                            Text(error)
                                .font(.caption)
                                .foregroundColor(.red)
                        }
                        if let ip = proxyTunnel.exitIP {
                            HStack {
                                Text("Exit IP")
                                Spacer()
                                Text(ip)
                                    .font(.caption.monospaced())
                                    .foregroundColor(.secondary)
                                    .textSelection(.enabled)
                            }
                        }
                    }
                }

                Section(header: Text("Thiết bị")) {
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
                    if ShortcutSetup.bundledFile != nil {
                        // Also for a phone that has it: puts an updated
                        // shortcut back after the app changed it.
                        Button("Cài lại phím tắt \(ShortcutWatchdog.defaultShortcutName)") {
                            ShortcutSetup.presentInstall()
                        }
                    }
                }
            }
            .navigationTitle("MusicBridge Client")
        }
        .overlay {
            if let request = identifyAlert.active {
                IdentifyOverlay(
                    request: request,
                    endsAt: identifyAlert.endsAt,
                    shortDeviceID: IdentifyAlert.shortDeviceID
                ) {
                    identifyAlert.dismiss(seen: true)
                }
                .transition(.opacity)
            }
        }
        .animation(.easeInOut(duration: 0.2), value: identifyAlert.active?.pingId)
        .onReceive(NotificationCenter.default.publisher(for: .proxyConfigReceived)) { note in
            if let config = note.userInfo?["config"] as? ProxyConfig {
                proxyTunnel.apply(config)
            }
        }
        .onAppear {
            proxyTunnel.onStateChange = { [weak wsManager] state, exitIP in
                wsManager?.sendProxyStatus(state: state.rawValue, exitIP: exitIP)
            }
            proxyTunnel.serverLostSince = { [weak wsManager] in
                wsManager?.disconnectedSince
            }
            // The server cannot stop the music while it cannot reach the
            // phone (a dead proxy, say): stop it here, as its Stop would.
            let queue = commandQueue, starter = musicStarter, monitor = playback, socket = wsManager
            networkAlert.onLongDrop = { [weak queue, weak starter, weak monitor, weak socket] since in
                guard let queue = queue, let starter = starter, let monitor = monitor else { return }
                let commands = ActionPayload.offlineStop(pollSec: queue.pollSec)
                queue.enqueue(commands.stop) // drops an album not opened yet
                if starter.stopNow() {
                    monitor.expect(false, for: 8) // Apple Music: paused here
                }
                if monitor.current == true {
                    queue.enqueue(commands.pause) // other apps: Shortcuts presses Play/Pause
                }
                socket?.sendOfflineStop(since: since)
            }
            localServer.proxyReady = { [weak proxyTunnel] in
                guard let tunnel = proxyTunnel else { return true }
                return tunnel.state == .disconnected || tunnel.state == .connected
            }
        }
        .onChange(of: scenePhase) { phase in
            // Opening the app (e.g. from the "Shortcuts stopped" notification)
            // relaunches a stalled runner right away.
            if phase == .active {
                // A music app may have been installed or deleted meanwhile.
                if wsManager.wantsConnection {
                    wsManager.refreshPlatforms()
                }
                watchdog.check()
                networkAlert.check()
                proxyTunnel.resumeIfNeeded()
                musicStarter.refreshAuthorization()
                identifyAlert.checkExpiry()
            }
        }
    }
}

/// Notices when the Shortcuts loop stops polling /next-action and brings it
/// back: directly while the app is in front, through a notification while it
/// runs in the background (iOS does not let a background app open Shortcuts).
final class ShortcutWatchdog: ObservableObject {
    static let shortcutNameKey = "shortcut_name"
    static let defaultShortcutName = "MusicBridgeRunner"
    /// The Shortcuts "Notification" automation filters on this exact text
    /// (shortcuts/SHORTCUT_SETUP_GUIDE.md gives it), so keep both the same.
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
        // Always on: an older build's "off" setting is ignored.
        guard stalled else { return }
        // Never polled on this iPhone: it may not have the shortcut, and
        // opening Shortcuts on one it lacks only shows an error (and would
        // pull the user out of the share sheet that installs it). The app
        // offers to install it instead; the first poll turns this on.
        guard ShortcutSetup.seen else { return }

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

// MARK: - Shortcut setup

extension StatusView {
    /// Shown until the shortcut first polls this app.
    private var shortcutSetupSection: some View {
        Section(header: Text("Phím tắt")) {
            Text("Chưa thấy phím tắt \(ShortcutWatchdog.defaultShortcutName) chạy trên máy này. Máy chưa có phím tắt: bấm Cài phím tắt, chọn Phím tắt (Shortcuts), rồi Thêm phím tắt. Máy đã có: bấm Mở Shortcuts.")
                .font(.callout)
            if ShortcutSetup.bundledFile != nil {
                Button {
                    ShortcutSetup.presentInstall()
                } label: {
                    ButtonLabel(title: "Cài phím tắt", systemImage: "square.and.arrow.down")
                }
                .buttonStyle(.borderedProminent)
                .tint(.purple)
                .controlSize(.large)
                .listRowInsets(EdgeInsets(top: 10, leading: 12, bottom: 10, trailing: 12))
            } else {
                Text("Bản app này không kèm phím tắt (Mac build app chưa ký được phím tắt): tạo tay theo shortcuts/SHORTCUT_SETUP_GUIDE.md.")
                    .font(.caption)
                    .foregroundColor(.orange)
            }
        }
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

    private var proxyStateLabel: String {
        switch proxyTunnel.state {
        case .connected: return "Connected"
        case .connecting: return "Connecting…"
        case .disconnected: return "Disconnected"
        case .error: return "Error"
        }
    }

    private var proxyStateColor: Color {
        switch proxyTunnel.state {
        case .connected: return .green
        case .connecting: return .orange
        case .disconnected: return .secondary
        case .error: return .red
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

/// This iPhone's ID on the dashboard: iOS's vendor ID, which differs on
/// every phone and is not copied to another phone by a backup, so two
/// phones never share one and there is nothing to set or renew. It stays
/// the same across app updates.
enum DeviceIdentity {
    /// Only if iOS has no vendor ID yet (before the first unlock after a
    /// restart): unique for this run, never shared with another phone.
    private static let fallback = UUID().uuidString

    static var id: String {
        UIDevice.current.identifierForVendor?.uuidString ?? fallback
    }
}

/// The internal backend this build talks to.
enum BackendConfig {
    static let defaultURL = "https://music.amz.pw"
    /// MB_SERVER_URL at build time (project.yml sets production; a test build
    /// passes `xcodebuild … MB_SERVER_URL=http://192.168.1.20:8090`, as
    /// MusicBridgeInstaller does), read from Info.plist key MBServerURL.
    static let url: String = {
        let raw = (Bundle.main.object(forInfoDictionaryKey: "MBServerURL") as? String ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        guard raw.hasPrefix("http://") || raw.hasPrefix("https://") else { return defaultURL }
        return raw.hasSuffix("/") ? String(raw.dropLast()) : raw
    }()
    static let token = "dev-token-2026-change-me"
}

extension Notification.Name {
    static let proxyConfigReceived = Notification.Name("proxyConfigReceived")
}
