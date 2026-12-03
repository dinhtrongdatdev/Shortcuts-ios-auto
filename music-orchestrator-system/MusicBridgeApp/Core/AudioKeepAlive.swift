import Foundation
import AVFoundation

final class AudioKeepAlive: ObservableObject {
    @Published private(set) var isRunning = false
    private var player: AVAudioPlayer?

    func start() {
        guard !isRunning else { return }
        do {
            let session = AVAudioSession.sharedInstance()
            try session.setCategory(.playback, mode: .default, options: [.mixWithOthers])
            try session.setActive(true)

            guard let url = Bundle.main.url(forResource: "silence", withExtension: "wav") else {
                print("[KeepAlive] silence.wav not found in bundle")
                return
            }

            let audioPlayer = try AVAudioPlayer(contentsOf: url)
            audioPlayer.numberOfLoops = -1
            audioPlayer.volume = 0.01
            audioPlayer.prepareToPlay()
            audioPlayer.play()

            self.player = audioPlayer
            DispatchQueue.main.async {
                self.isRunning = true
            }
        } catch {
            print("[KeepAlive] Failed to start session: \(error)")
        }
    }

    func stop() {
        player?.stop()
        player = nil
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
        DispatchQueue.main.async {
            self.isRunning = false
        }
    }
}
