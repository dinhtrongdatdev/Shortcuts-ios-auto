import Foundation

final class CommandQueue: ObservableObject {
    private var queue: [ActionPayload] = []
    private let lock = NSLock()
    /// Poll interval from the dashboard, learned from next_poll_sec of the
    /// latest server command; used for idle "wait" answers.
    private var currentPollSec: Int = 6
    @Published private(set) var pendingCount: Int = 0
    @Published private(set) var lastDispatchedAction: String = "None"

    var pollSec: Int {
        lock.lock()
        defer { lock.unlock() }
        return currentPollSec
    }

    func enqueue(_ command: ActionPayload) {
        lock.lock()
        if command.nextPollSec >= 2 && command.nextPollSec <= 60 {
            currentPollSec = command.nextPollSec
        }
        switch command.action {
        case "stop", "open_url":
            // "stop" cancels everything. A new album also supersedes whatever
            // Shortcuts never picked up for the previous one (a late "next" or
            // play/pause toggle would otherwise fire on the new album).
            queue.removeAll()
        default:
            break
        }
        queue.append(command)
        let count = queue.count
        lock.unlock()

        DispatchQueue.main.async {
            self.pendingCount = count
        }
    }

    func dequeueOrWait() -> ActionPayload {
        dequeueIfAvailable() ?? ActionPayload.waitDefault(pollSec: pollSec)
    }

    /// The next queued command, or nil when there is none.
    func dequeueIfAvailable() -> ActionPayload? {
        lock.lock()
        guard !queue.isEmpty else {
            lock.unlock()
            return nil
        }
        let item = queue.removeFirst()
        let count = queue.count
        lock.unlock()

        DispatchQueue.main.async {
            self.pendingCount = count
            if item.action != "wait" {
                self.lastDispatchedAction = "\(item.action) (\(item.platform ?? "sys"))"
            }
        }
        return item
    }

    /// Puts back, at the front, a command that could not be handed to
    /// Shortcuts (its request was gone). Dropped instead when a newer album
    /// or a stop is already queued, since those replace everything before.
    func putBack(_ command: ActionPayload) {
        lock.lock()
        let superseded = queue.contains { $0.action == "open_url" || $0.action == "stop" }
        if !superseded {
            queue.insert(command, at: 0)
        }
        let count = queue.count
        lock.unlock()

        DispatchQueue.main.async {
            self.pendingCount = count
        }
    }
}
