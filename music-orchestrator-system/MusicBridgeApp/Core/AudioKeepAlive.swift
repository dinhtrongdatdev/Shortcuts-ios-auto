import Foundation
import AVFoundation

/// Plays a near-silent loop so iOS keeps the app (and its local server)
/// running in the background, and restarts it after calls or audio resets.
final class AudioKeepAlive: ObservableObject {
    @Published private(set) var isRunning = false
    private var player: AVAudioPlayer?
    private var observers: [NSObjectProtocol] = []

    func start() {
        guard !isRunning else { return }
        registerObservers()
        activateAndPlay()
    }

    func stop() {
        observers.forEach { NotificationCenter.default.removeObserver($0) }
        observers.removeAll()
        player?.stop()
        player = nil
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
        DispatchQueue.main.async { self.isRunning = false }
    }

    /// Sets up the session and (re)starts the silent loop. Safe to call again
    /// after an interruption or a media-services reset.
    private func activateAndPlay() {
        do {
            let session = AVAudioSession.sharedInstance()
            try session.setCategory(.playback, mode: .default, options: [.mixWithOthers])
            try session.setActive(true)

            if player == nil {
                guard let url = Bundle.main.url(forResource: "silence", withExtension: "wav") else {
                    print("[KeepAlive] silence.wav not found in bundle")
                    return
                }
                let audioPlayer = try AVAudioPlayer(contentsOf: url)
                audioPlayer.numberOfLoops = -1
                audioPlayer.volume = 0.01
                audioPlayer.prepareToPlay()
                player = audioPlayer
            }
            let playing = player?.play() ?? false
            if !playing {
                print("[KeepAlive] player refused to start")
            }
            DispatchQueue.main.async { self.isRunning = playing }
        } catch {
            print("[KeepAlive] Error: \(error)")
            DispatchQueue.main.async { self.isRunning = false }
        }
    }

    private func registerObservers() {
        guard observers.isEmpty else { return }
        let nc = NotificationCenter.default
        let session = AVAudioSession.sharedInstance()

        // A phone call, FaceTime or alarm pauses our player. When it ends,
        // resume even without .shouldResume: staying silent means iOS may
        // suspend the app and the Shortcuts loop loses its local server.
        observers.append(nc.addObserver(forName: AVAudioSession.interruptionNotification,
                                        object: session, queue: .main) { [weak self] note in
            guard let info = note.userInfo,
                  let raw = info[AVAudioSessionInterruptionTypeKey] as? UInt,
                  let type = AVAudioSession.InterruptionType(rawValue: raw) else { return }
            switch type {
            case .began:
                DispatchQueue.main.async { self?.isRunning = false }
            case .ended:
                self?.activateAndPlay()
            @unknown default:
                break
            }
        })

        // After the media server restarts, every audio object is invalid and
        // must be rebuilt, including the session category.
        observers.append(nc.addObserver(forName: AVAudioSession.mediaServicesWereResetNotification,
                                        object: session, queue: .main) { [weak self] _ in
            self?.player = nil
            self?.activateAndPlay()
        })
    }
}
