import Foundation

struct ActionPayload: Codable, Identifiable {
    var id: String { taskId + "_" + String(timestamp ?? 0) }
    let taskId: String
    let action: String
    let platform: String?
    let url: String?
    let triggerAssistivePlay: Bool?
    let assistivePhrase: String?
    let assistiveDelaySec: Double?
    let voiceControlSleep: Bool?
    let nextPollSec: Int
    let timestamp: Int64?

    enum CodingKeys: String, CodingKey {
        case taskId = "task_id"
        case action
        case platform
        case url
        case triggerAssistivePlay = "trigger_assistive_play"
        case assistivePhrase = "assistive_phrase"
        case assistiveDelaySec = "assistive_delay_sec"
        case voiceControlSleep = "voice_control_sleep"
        case nextPollSec = "next_poll_sec"
        case timestamp
    }

    private static func local(_ action: String, taskId: String, pollSec: Int) -> ActionPayload {
        ActionPayload(
            taskId: taskId,
            action: action,
            platform: nil,
            url: nil,
            triggerAssistivePlay: nil,
            assistivePhrase: nil,
            assistiveDelaySec: nil,
            voiceControlSleep: nil,
            nextPollSec: pollSec,
            timestamp: Int64(Date().timeIntervalSince1970 * 1000)
        )
    }

    static func waitDefault(pollSec: Int = 6) -> ActionPayload {
        local("wait", taskId: "idle_wait", pollSec: pollSec)
    }

    /// Answer for a second copy of the Shortcuts runner: it should stop itself
    /// so only one loop consumes commands.
    static func exitDuplicateRunner() -> ActionPayload {
        local("exit", taskId: "duplicate_runner", pollSec: 1)
    }
}
