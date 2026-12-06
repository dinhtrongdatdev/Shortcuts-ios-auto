import SwiftUI
import UIKit
import UserNotifications
import os

/// The dashboard's "📍 Ping": shows which physical iPhone this is, so the
/// operator can find it among the others. While the app is in front a
/// flashing full-screen overlay shows the dashboard name; in the background
/// (Shortcuts or a music app in front) a local notification does, and
/// tapping it opens the app on the overlay. It ends when someone taps
/// "Đã thấy" or after the ping's duration, and each step is reported back.
final class IdentifyAlert: ObservableObject {
    static let notificationID = "identify-ping"

    /// What is reported to the backend for the ping.
    enum State {
        static let shown = "shown"
        static let seen = "seen"
        static let expired = "expired"
    }

    /// The ping on screen now (main thread).
    @Published private(set) var active: IdentifyRequest?
    /// When the ping on screen expires on its own.
    @Published private(set) var endsAt: Date?

    /// (pingID, state) for each change: shown, then seen or expired.
    var onState: ((String, String) -> Void)?

    private var timer: Timer?
    private let log = Logger(subsystem: "com.musicbridge.MusicBridgeApp", category: "identify")

    /// The last 6 characters of this phone's Device ID, as on the dashboard.
    static var shortDeviceID: String {
        String(DeviceIdentity.id.suffix(6)).uppercased()
    }

    /// The dashboard name, or a stand-in if the server sent none.
    static func displayLabel(_ request: IdentifyRequest) -> String {
        let label = request.label.trimmingCharacters(in: .whitespacesAndNewlines)
        return label.isEmpty ? "Máy này" : label
    }

    /// Main thread. A new ping while one is up replaces it and restarts
    /// the countdown.
    func show(_ request: IdentifyRequest) {
        dispatchPrecondition(condition: .onQueue(.main))
        let duration = TimeInterval(request.durationSec)
        if let previous = active, previous.pingId != request.pingId {
            log.info("ping \(previous.pingId, privacy: .public) replaced by \(request.pingId, privacy: .public)")
        }
        active = request
        endsAt = Date().addingTimeInterval(duration)

        timer?.invalidate()
        let timer = Timer(timeInterval: duration, repeats: false) { [weak self] _ in
            self?.dismiss(seen: false)
        }
        // .common: keeps counting while the user scrolls.
        RunLoop.main.add(timer, forMode: .common)
        self.timer = timer

        // Keep the screen lit while the operator walks over to the phone.
        UIApplication.shared.isIdleTimerDisabled = true
        notify(request)
        log.info("show ping \(request.pingId, privacy: .public) label \(request.label, privacy: .public) for \(request.durationSec)s")
        onState?(request.pingId, State.shown)
    }

    /// Main thread. `seen`: "Đã thấy" was tapped; otherwise the ping ran out.
    func dismiss(seen: Bool) {
        guard let request = active else { return }
        clear()
        log.info("ping \(request.pingId, privacy: .public) \(seen ? State.seen : State.expired, privacy: .public)")
        onState?(request.pingId, seen ? State.seen : State.expired)
    }

    /// Ends a ping whose time passed while the app was not running its
    /// timers (call when the app comes to the front).
    func checkExpiry() {
        if let endsAt = endsAt, Date() >= endsAt {
            dismiss(seen: false)
        }
    }

    /// "Dừng toàn bộ dịch vụ": clear without reporting anything.
    func stop() {
        guard active != nil else { return }
        log.info("stopped with the other services")
        clear()
    }

    private func clear() {
        timer?.invalidate()
        timer = nil
        active = nil
        endsAt = nil
        UIApplication.shared.isIdleTimerDisabled = false
        let center = UNUserNotificationCenter.current()
        center.removePendingNotificationRequests(withIdentifiers: [Self.notificationID])
        center.removeDeliveredNotifications(withIdentifiers: [Self.notificationID])
    }

    private func notify(_ request: IdentifyRequest) {
        let content = UNMutableNotificationContent()
        // Keep ShortcutWatchdog.stalledPhrase out of this text: the Shortcuts
        // automation that restarts MusicBridgeRunner filters on that phrase.
        content.title = "📍 MusicBridge: Đây là \(Self.displayLabel(request))"
        content.body = "Dashboard đang tìm máy này · ID …\(Self.shortDeviceID). Mở app và bấm Đã thấy."
        content.sound = .default
        // Same identifier each time, so a new ping replaces the old banner.
        let note = UNNotificationRequest(identifier: Self.notificationID, content: content, trigger: nil)
        UNUserNotificationCenter.current().add(note) { [log] error in
            if let error = error {
                log.error("notification failed: \(error.localizedDescription, privacy: .public)")
            }
        }
    }
}

/// Full-screen, flashing "this is the phone" overlay. The background cycles
/// through three bright colours every half second; the text is black on all
/// of them. It holds still on yellow when Reduce Motion is on.
///
/// The colour comes from a TimelineView rather than a repeatForever
/// animation: the ping usually arrives while the app is in the background,
/// and an animation started then does not run once the app is opened.
struct IdentifyOverlay: View {
    let request: IdentifyRequest
    let endsAt: Date?
    let shortDeviceID: String
    let onSeen: () -> Void

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private static let interval: TimeInterval = 0.5
    /// Black text is at least 5:1 on each of these.
    private static let colors: [Color] = [
        Color(red: 1.00, green: 0.84, blue: 0.04), // yellow
        Color(red: 0.39, green: 0.82, blue: 1.00), // cyan
        Color(red: 1.00, green: 0.42, blue: 0.62), // pink
    ]

    var body: some View {
        TimelineView(.periodic(from: .now, by: Self.interval)) { context in
            ZStack {
                Self.colors[colorIndex(at: context.date)]
                    .ignoresSafeArea()
                    .animation(.easeInOut(duration: 0.1), value: colorIndex(at: context.date))
                content
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityAddTraits(.isModal)
    }

    private func colorIndex(at date: Date) -> Int {
        guard !reduceMotion else { return 0 }
        return Int(date.timeIntervalSinceReferenceDate / Self.interval) % Self.colors.count
    }

    private var content: some View {
        VStack(spacing: 20) {
            Spacer(minLength: 0)

            Label("Dashboard đang tìm máy này", systemImage: "mappin.and.ellipse")
                .font(.title3.weight(.bold))
                .multilineTextAlignment(.center)

            Text(IdentifyAlert.displayLabel(request))
                .font(.system(size: 120, weight: .black, design: .rounded))
                .lineLimit(2)
                .minimumScaleFactor(0.2)
                .multilineTextAlignment(.center)
                .accessibilityAddTraits(.isHeader)

            Text("ID …\(shortDeviceID)")
                .font(.system(size: 40, weight: .bold, design: .monospaced))
                .lineLimit(1)
                .minimumScaleFactor(0.5)

            if let endsAt = endsAt {
                (Text("Tự tắt sau ") + Text(endsAt, style: .timer))
                    .font(.title3.weight(.semibold).monospacedDigit())
            }

            Spacer(minLength: 0)

            Button(action: onSeen) {
                Label("Đã thấy", systemImage: "checkmark.circle.fill")
                    .font(.system(size: 34, weight: .bold, design: .rounded))
                    .foregroundColor(.white)
                    .frame(maxWidth: .infinity, minHeight: 88)
                    .background(
                        RoundedRectangle(cornerRadius: 24, style: .continuous)
                            .fill(Color.black)
                    )
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
        .foregroundColor(.black)
        .padding(.horizontal, 24)
        .padding(.vertical, 20)
    }
}
