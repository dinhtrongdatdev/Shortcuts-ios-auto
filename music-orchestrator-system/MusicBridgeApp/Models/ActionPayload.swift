import Foundation

struct ActionPayload: Codable, Identifiable {
    var id: String { taskId + "_" + String(timestamp ?? 0) }
    let taskId: String
    let action: String
    let platform: String?
    let url: String?
    let nextPollSec: Int
    let timestamp: Int64?

    enum CodingKeys: String, CodingKey {
        case taskId = "task_id"
        case action
        case platform
        case url
        case nextPollSec = "next_poll_sec"
        case timestamp
    }

    private static func local(_ action: String, taskId: String, pollSec: Int) -> ActionPayload {
        ActionPayload(
            taskId: taskId,
            action: action,
            platform: nil,
            url: nil,
            nextPollSec: pollSec,
            timestamp: Int64(Date().timeIntervalSince1970 * 1000)
        )
    }

    /// The same command with another action word (the server's "play" and
    /// "pause" reach Shortcuts as the play_pause toggle).
    func withAction(_ newAction: String) -> ActionPayload {
        ActionPayload(
            taskId: taskId,
            action: newAction,
            platform: platform,
            url: url,
            nextPollSec: nextPollSec,
            timestamp: timestamp
        )
    }

    /// The phone's own Stop when the server cannot be reached (it cannot
    /// stop the music then): "stop" drops what Shortcuts has not taken yet,
    /// "pause" has it press Play/Pause if music still plays. Queued like the
    /// server's Stop and pause.
    static func offlineStop(pollSec: Int) -> (stop: ActionPayload, pause: ActionPayload) {
        let id = "offline_stop_\(Int64(Date().timeIntervalSince1970 * 1000))"
        return (local("stop", taskId: id, pollSec: pollSec), local("pause", taskId: id, pollSec: pollSec))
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
