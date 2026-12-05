import Foundation
import AVFoundation

/// Watches whether a music app (Apple Music, Spotify, Amazon Music, YouTube
/// Music...) is playing on this iPhone. The backend shows it on the
/// dashboard, and "play"/"pause" commands only press Play/Pause in Shortcuts
/// when it changes something, so a missed toggle no longer leaves the music
/// in the wrong state.
///
/// iOS does not let one app read another app's player, but it tells an app
/// with an active audio session whether other audio is playing. The silent
/// keep-alive loop (AudioKeepAlive) keeps our session active, so the reading
/// also works in the background. A music app that stopped (paused, or at the
/// end of an album) reads as paused.
final class PlaybackMonitor: ObservableObject {
    /// The settled state; nil until the first reading (main thread).
    @Published private(set) var isPlaying: Bool?

    /// Called on the main thread when the settled state changes.
    var onChange: ((Bool) -> Void)?

    /// Readings (one a second) a change must last before it counts:
    /// skipping to the next track can drop the audio for a moment.
    private let settleReadings = 2

    private var timer: Timer?
    private let lock = NSLock()
    // Under lock.
    private var settled: Bool?
    private var pending: Bool?
    private var pendingCount = 0
    private var expected: (playing: Bool, until: Date)?

    /// What to assume right now, from any thread: the state Shortcuts was
    /// just told to reach (see expect), otherwise the settled reading.
    var current: Bool? {
        lock.lock()
        defer { lock.unlock() }
        if let e = expected, Date() < e.until {
            return e.playing
        }
        return settled
    }

    /// Starts reading once a second. Call on the main thread, after the
    /// audio session is active.
    func start() {
        timer?.invalidate()
        sample()
        timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in
            self?.sample()
        }
    }

    func stop() {
        timer?.invalidate()
        timer = nil
        lock.lock()
        settled = nil
        pending = nil
        pendingCount = 0
        expected = nil
        lock.unlock()
        isPlaying = nil
    }

    /// Shortcuts was just handed a Play/Pause toggle: until the music app
    /// has had time to react, commands are matched against the state it is
    /// about to be in, not the one still being read.
    func expect(_ playing: Bool, for seconds: TimeInterval = 5) {
        lock.lock()
        expected = (playing, Date().addingTimeInterval(seconds))
        lock.unlock()
    }

    private func readNow() -> Bool {
        let session = AVAudioSession.sharedInstance()
        return session.isOtherAudioPlaying || session.secondaryAudioShouldBeSilencedHint
    }

    private func sample() {
        let now = readNow()
        var changedTo: Bool?
        lock.lock()
        if settled == nil {
            settled = now
            changedTo = now
            pending = nil
            pendingCount = 0
        } else if now == settled {
            pending = nil
            pendingCount = 0
        } else {
            if pending == now {
                pendingCount += 1
            } else {
                pending = now
                pendingCount = 1
            }
            if pendingCount >= settleReadings {
                settled = now
                changedTo = now
                pending = nil
                pendingCount = 0
            }
        }
        lock.unlock()

        if let value = changedTo {
            isPlaying = value
            onChange?(value)
        }
    }
}
