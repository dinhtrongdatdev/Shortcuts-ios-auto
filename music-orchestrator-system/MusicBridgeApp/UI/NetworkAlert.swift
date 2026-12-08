import SwiftUI
import UserNotifications

/// Warns on the iPhone itself when the backend can't be reached: a flashing
/// banner at the top of the app and a local notification, repeated every 10
/// minutes while it lasts, plus one when the connection is back.
final class NetworkAlert: ObservableObject {
    static let notificationID = "network-lost"
    /// Short drops (Wi-Fi handover, server restart) are not reported.
    static let graceSeconds: TimeInterval = 20
    static let repeatEvery: TimeInterval = 600
    /// How long the server may be unreachable before the phone stops its
    /// music itself (onLongDrop): the server cannot stop it then. As long as
    /// the server lets a VPN reconnect mid-album (a new proxy, say).
    static let stopMusicAfter: TimeInterval = 15

    /// Set while the connection has been down longer than graceSeconds.
    @Published private(set) var downSince: Date?
    /// Called once per outage, stopMusicAfter into it, with when it began
    /// (main thread).
    var onLongDrop: ((Date) -> Void)?

    private weak var socket: WebSocketManager?
    private var timer: Timer?
    private var musicStopped = false
    private var notified = false
    private var notifiedAt = Date.distantPast

    private static let clock: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "HH:mm"
        return f
    }()

    func start(socket: WebSocketManager) {
        self.socket = socket
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) { _, _ in }
        timer?.invalidate()
        timer = Timer.scheduledTimer(withTimeInterval: 5, repeats: true) { [weak self] _ in
            self?.check()
        }
    }

    func stop() {
        timer?.invalidate()
        timer = nil
        socket = nil
        downSince = nil
        notified = false
        musicStopped = false
        UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: [Self.notificationID])
    }

    /// Must run on the main thread (reads published socket state).
    func check() {
        guard let socket = socket else { return }
        if socket.wantsConnection, !socket.isConnected, let since = socket.disconnectedSince {
            let down = Date().timeIntervalSince(since)
            if down >= Self.stopMusicAfter, !musicStopped {
                musicStopped = true
                onLongDrop?(since)
            }
            guard down >= Self.graceSeconds else {
                downSince = nil
                notified = false
                return
            }
            downSince = since
            if !notified || Date().timeIntervalSince(notifiedAt) >= Self.repeatEvery {
                notifyDown(since: since, error: socket.lastError)
            }
            return
        }
        musicStopped = false
        if notified, socket.isConnected, let since = downSince {
            notifyRecovered(after: Date().timeIntervalSince(since))
        }
        downSince = nil
        notified = false
    }

    private func notifyDown(since: Date, error: String?) {
        notified = true
        notifiedAt = Date()
        let content = UNMutableNotificationContent()
        // Keep "Shortcuts đã dừng" out of this text: the Shortcuts automation
        // that restarts MusicBridgeRunner filters on that phrase.
        content.title = "MusicBridge: Mất kết nối máy chủ"
        var body = "iPhone không kết nối được tới máy chủ từ \(Self.clock.string(from: since)). Kiểm tra Wi-Fi/4G hoặc máy chủ."
        if musicStopped {
            body += " Đã dừng nhạc trên máy."
        }
        if let error = error, !error.isEmpty {
            body += " Lỗi: \(error)"
        }
        content.body = body
        content.sound = .default
        // Same identifier each time, so repeats replace the earlier banner.
        let request = UNNotificationRequest(identifier: Self.notificationID, content: content, trigger: nil)
        UNUserNotificationCenter.current().add(request)
    }

    private func notifyRecovered(after seconds: TimeInterval) {
        let center = UNUserNotificationCenter.current()
        center.removeDeliveredNotifications(withIdentifiers: [Self.notificationID])
        let minutes = Int((seconds / 60).rounded())
        let content = UNMutableNotificationContent()
        content.title = "MusicBridge: Đã kết nối lại máy chủ"
        content.body = minutes < 1 ? "Mất kết nối dưới 1 phút." : "Mất kết nối khoảng \(minutes) phút."
        center.add(UNNotificationRequest(identifier: "network-back", content: content, trigger: nil))
    }
}

/// The flashing red banner shown at the top of the app while the backend is
/// unreachable. The background pulses between two dark reds (white text stays
/// readable on both); it holds still when Reduce Motion is on.
struct NetworkAlertBanner: View {
    let since: Date
    let error: String?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var pulse = false

    private static let darkRed = Color(red: 0xA3 / 255, green: 0x00 / 255, blue: 0x15 / 255)
    private static let red = Color(red: 0xD7 / 255, green: 0x00 / 255, blue: 0x15 / 255)

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: "wifi.exclamationmark")
                .font(.title2)
                .opacity(pulse ? 0.35 : 1)
            VStack(alignment: .leading, spacing: 3) {
                Text("Mất kết nối máy chủ")
                    .font(.headline)
                (Text("Từ ") + Text(since, style: .time) + Text(" · đã ") + Text(since, style: .relative))
                    .font(.caption)
                if let error = error, !error.isEmpty {
                    Text(error)
                        .font(.caption2)
                        .lineLimit(2)
                }
                Text("Kiểm tra Wi-Fi/4G của iPhone hoặc máy chủ. App vẫn tự thử kết nối lại.")
                    .font(.caption2)
            }
            Spacer(minLength: 0)
        }
        .foregroundColor(.white)
        .padding(14)
        .background(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .fill(pulse ? Self.red : Self.darkRed)
        )
        .onAppear {
            guard !reduceMotion else { return }
            withAnimation(.easeInOut(duration: 0.7).repeatForever(autoreverses: true)) {
                pulse = true
            }
        }
        .accessibilityElement(children: .combine)
    }
}
