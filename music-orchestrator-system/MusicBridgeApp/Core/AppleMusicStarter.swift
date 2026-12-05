import Foundation
import MediaPlayer
import UIKit

/// Starts the Apple Music album or playlist the backend sent.
///
/// Opening a music.apple.com link only shows the album page: nothing plays
/// until someone presses Play. The system music player drives the Music app's
/// own player, so queueing the album's store ID there plays exactly that
/// album, and the shortcut's later Play/Pause and Skip Forward act on it.
final class AppleMusicStarter: ObservableObject {
    /// Library access, which the system music player needs (main thread).
    @Published private(set) var authorization = MPMediaLibrary.authorizationStatus()

    /// The start waiting for the shortcut to open Music; a newer album
    /// replaces it. Main thread only.
    private var pending: DispatchWorkItem?

    private let lock = NSLock()
    /// Whether the last album handed to the shortcut was an Apple Music one,
    /// i.e. whether Music is the app playing. Under lock.
    private var appleMusicIsCurrent = false

    /// Gives the shortcut time to open the link, so Music is up and showing
    /// the album when its queue is replaced.
    static let startDelay: TimeInterval = 2.5
    /// How long after play() to check that Music really plays.
    static let verifyDelay: TimeInterval = 6

    /// What to queue for a link, or nil when it is not an Apple Music album,
    /// playlist or song link.
    struct QueueTarget: Equatable {
        /// Album or song ID (digits) or playlist ID ("pl.…").
        let storeID: String
        /// The song to start with, from "?i=" on an album link.
        let startItemID: String?
    }

    static func queueTarget(for link: String) -> QueueTarget? {
        guard let components = URLComponents(string: link.trimmingCharacters(in: .whitespacesAndNewlines)),
              let host = components.host?.lowercased(),
              host.hasSuffix("music.apple.com") || host.hasSuffix("itunes.apple.com") else { return nil }
        let parts = components.path.split(separator: "/").map(String.init)
        guard let kindIndex = parts.firstIndex(where: { ["album", "playlist", "song"].contains($0) }),
              kindIndex + 1 < parts.count,
              let last = parts.last else { return nil }

        // iTunes links end in "id1440857781".
        var id = last
        if id.hasPrefix("id"), id.dropFirst(2).allSatisfy(\.isNumber) {
            id = String(id.dropFirst(2))
        }
        switch parts[kindIndex] {
        case "playlist":
            guard id.hasPrefix("pl."), id.count > 3 else { return nil }
            return QueueTarget(storeID: id, startItemID: nil)
        default:
            guard !id.isEmpty, id.allSatisfy(\.isNumber) else { return nil }
            var start: String?
            if parts[kindIndex] == "album",
               let song = components.queryItems?.first(where: { $0.name == "i" })?.value,
               !song.isEmpty, song.allSatisfy(\.isNumber) {
                start = song
            }
            return QueueTarget(storeID: id, startItemID: start)
        }
    }

    // MARK: - Permission

    func refreshAuthorization() {
        let status = MPMediaLibrary.authorizationStatus()
        DispatchQueue.main.async { self.authorization = status }
    }

    /// Asks once; iOS only shows the prompt while the app is in front.
    func requestAuthorizationIfNeeded() {
        guard MPMediaLibrary.authorizationStatus() == .notDetermined else {
            refreshAuthorization()
            return
        }
        MPMediaLibrary.requestAuthorization { status in
            DispatchQueue.main.async { self.authorization = status }
        }
    }

    // MARK: - Playing

    /// Plays the album behind an open_url command a moment after the shortcut
    /// picked it up. Calls `report` (main thread) with a message only when
    /// starting failed, so the dashboard log does not fill with successes.
    func startSoon(_ command: ActionPayload, report: @escaping (_ message: String) -> Void) {
        guard command.action == "open_url" else { return }
        let isAppleMusic = command.platform == nil || command.platform == "apple_music"
        lock.lock()
        appleMusicIsCurrent = isAppleMusic
        lock.unlock()
        guard isAppleMusic else {
            leaveAppleMusic()
            return
        }
        guard let link = command.url,
              let target = Self.queueTarget(for: link) else { return }
        DispatchQueue.main.async {
            self.pending?.cancel()
            let work = DispatchWorkItem { [weak self] in
                self?.start(target, report: report)
            }
            self.pending = work
            DispatchQueue.main.asyncAfter(deadline: .now() + Self.startDelay, execute: work)
        }
    }

    /// The dashboard's Stop, run as soon as the command arrives over the
    /// socket rather than at the shortcut's next poll: drops a start that has
    /// not run yet, makes one in progress give up, and pauses Music.
    ///
    /// Returns (at once, from any thread) whether this pauses the music that
    /// is playing: the last album was Apple Music and the app may control
    /// it. Then the "pause" the server sends right behind the stop must not
    /// press Play/Pause in Shortcuts, which would start the music again.
    @discardableResult
    func stopNow() -> Bool {
        lock.lock()
        let pausesMusic = appleMusicIsCurrent && MPMediaLibrary.authorizationStatus() == .authorized
        lock.unlock()
        DispatchQueue.main.async {
            self.pending?.cancel()
            self.pending = nil
            self.generation += 1
            MPMusicPlayerController.systemMusicPlayer.pause()
        }
        return pausesMusic
    }

    /// Another platform's album is being opened: an Apple Music start still
    /// waiting must not fire under it, and Music must not keep playing
    /// beside it (opening a link does not stop the app that plays). The
    /// server also sends "pause" on a platform switch, but only to apps that
    /// report their playback state, and it goes through Shortcuts.
    private func leaveAppleMusic() {
        DispatchQueue.main.async {
            self.pending?.cancel()
            self.pending = nil
            self.generation += 1
            guard MPMediaLibrary.authorizationStatus() == .authorized else { return }
            let player = MPMusicPlayerController.systemMusicPlayer
            if player.playbackState == .playing {
                player.pause()
            }
        }
    }

    /// Bumped by every start and by stopNow, so a start that a Stop overtook
    /// (still preparing) neither plays nor reports. Main thread only.
    private var generation = 0

    /// Main thread.
    private func start(_ target: QueueTarget, report: @escaping (String) -> Void) {
        pending = nil
        generation += 1
        let myGeneration = generation
        let status = MPMediaLibrary.authorizationStatus()
        authorization = status
        guard status == .authorized else {
            report("Chưa cấp quyền Apple Music cho app (mở app, bấm Cho phép) nên album chỉ mở mà không phát.")
            return
        }

        let player = MPMusicPlayerController.systemMusicPlayer
        let descriptor = MPMusicPlayerStoreQueueDescriptor(storeIDs: [target.storeID])
        if let start = target.startItemID {
            descriptor.startItemID = start
        }
        player.setQueue(with: descriptor)
        player.prepareToPlay { [weak self] error in
            DispatchQueue.main.async {
                guard let self = self, self.generation == myGeneration else { return }
                // Play even when preparing failed: Music sometimes reports an
                // error yet plays; the check below decides.
                player.play()
                let prepareError = error?.localizedDescription
                DispatchQueue.main.asyncAfter(deadline: .now() + Self.verifyDelay) { [weak self] in
                    guard let self = self, self.generation == myGeneration,
                          player.playbackState != .playing else { return }
                    var message = "Music không phát album \(target.storeID) sau khi mở"
                    if let prepareError = prepareError {
                        message += ": \(prepareError)"
                    }
                    report(message)
                }
            }
        }
    }
}
