import Foundation
import AVFoundation

/// Speaks a Voice Control command (e.g. "Tap Play") through the iPhone's own
/// speaker, so Voice Control hears it and taps the button in the music app.
final class SpeechTrigger {
    enum Outcome {
        case spoken(route: String)
        case skipped(reason: String)
    }

    private let synthesizer = AVSpeechSynthesizer()

    /// - Parameters:
    ///   - sleepAfter: wrap the phrase in "Wake up" / "Go to sleep" so Voice
    ///     Control stops listening (and stops lowering the music) afterwards.
    ///   - completion: called on the main queue with what happened.
    func trigger(phrase: String,
                 delaySeconds: TimeInterval,
                 sleepAfter: Bool,
                 completion: @escaping (Outcome) -> Void) {
        DispatchQueue.main.asyncAfter(deadline: .now() + delaySeconds) { [weak self] in
            guard let self = self else { return }

            // Voice Control listens through the microphone. If the sound goes
            // to headphones, Bluetooth or AirPlay, the phone cannot hear its
            // own voice, so speaking would only leak the phrase to the listener.
            let route = Self.currentOutputRoute()
            guard route.isBuiltInSpeaker else {
                let reason = route.name == nil
                    ? "Chưa xác định được đường ra âm thanh (route đang chuyển đổi), bỏ qua lệnh Voice Control lần này."
                    : "Âm thanh đang phát qua \(route.name!), micro không nghe được lệnh Voice Control. Hãy rút tai nghe hoặc ngắt Bluetooth/AirPlay."
                completion(.skipped(reason: reason))
                return
            }

            var phrases: [String] = []
            if sleepAfter { phrases.append("Wake up") }
            phrases.append(phrase)
            if sleepAfter { phrases.append("Go to sleep") }

            for (index, text) in phrases.enumerated() {
                let utterance = AVSpeechUtterance(string: text)
                utterance.voice = AVSpeechSynthesisVoice(language: "en-US")
                utterance.rate = 0.45
                // Loud enough for the microphone to pick up over the music;
                // the final level still follows the phone's media volume.
                utterance.volume = 0.8
                // 2.0s after "Wake up" so Voice Control has fully opened the
                // microphone (older iPhones are slow); 1.2s before "Go to sleep".
                if index == 0 {
                    utterance.preUtteranceDelay = 0
                } else if text == "Go to sleep" {
                    utterance.preUtteranceDelay = 1.2
                } else {
                    utterance.preUtteranceDelay = 2.0
                }
                self.synthesizer.speak(utterance)
            }
            completion(.spoken(route: route.name ?? "loa iPhone"))
        }
    }

    /// `name` is nil when iOS reports no output, e.g. while the route is
    /// switching. That case is treated as "not the speaker": allSatisfy on an
    /// empty list would otherwise say yes.
    private static func currentOutputRoute() -> (name: String?, isBuiltInSpeaker: Bool) {
        let outputs = AVAudioSession.sharedInstance().currentRoute.outputs
        guard !outputs.isEmpty else { return (nil, false) }
        let isSpeaker = outputs.allSatisfy { $0.portType == .builtInSpeaker }
        let name = outputs.map { $0.portName }.joined(separator: ", ")
        return (name, isSpeaker)
    }
}
