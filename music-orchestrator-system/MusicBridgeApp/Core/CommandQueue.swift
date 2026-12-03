import Foundation

final class CommandQueue: ObservableObject {
    private var queue: [ActionPayload] = []
    private let lock = NSLock()
    @Published private(set) var pendingCount: Int = 0
    @Published private(set) var lastDispatchedAction: String = "None"

    func enqueue(_ command: ActionPayload) {
        lock.lock()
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
        lock.lock()
        let item: ActionPayload
        if queue.isEmpty {
            item = ActionPayload.waitDefault(pollSec: 6)
        } else {
            item = queue.removeFirst()
        }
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
}
