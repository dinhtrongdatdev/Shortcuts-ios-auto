import Foundation
import Network

final class LocalHttpServer: ObservableObject {
    @Published private(set) var isListening = false
    /// Why the listener is not ready (port busy, failed, retrying...).
    @Published private(set) var lastError: String?
    /// When Shortcuts last called /next-action.
    @Published private(set) var lastPollAt: Date?

    /// Called on every /next-action poll from the active runner (any thread).
    var onPoll: (() -> Void)?
    /// Called when a real command (not "wait") is handed to Shortcuts, or
    /// found to need nothing from it (any thread). It sends the ACK.
    var onDispatch: ((ActionPayload) -> Void)?
    /// Whether music is playing on the iPhone (PlaybackMonitor), nil while
    /// unknown (any thread).
    var playbackState: (() -> Bool?)?
    /// Called when Shortcuts is handed a Play/Pause toggle, with the state
    /// the music should end up in (any thread).
    var onToggle: ((Bool) -> Void)?
    /// Whether the proxy tunnel is required and ready. Returns true if no
    /// proxy is assigned, or the tunnel is connected. When false, open_url
    /// commands are held (fail-closed).
    var proxyReady: (() -> Bool)?

    private let commandQueue: CommandQueue
    private let port: NWEndpoint.Port

    // Listener lifecycle; only touched on stateQueue.
    private let stateQueue = DispatchQueue(label: "LocalHttpServer.state")
    private var listener: NWListener?
    private var wantRunning = false
    private var retryCount = 0
    private var retryWork: DispatchWorkItem?

    // Only one Shortcuts runner may consume commands at a time. The newest
    // runner wins; the ones it replaced get "exit" if they poll again.
    private let runnerLock = NSLock()
    private var activeRunnerID: String?
    private var retiredRunnerIDs: [String] = []
    private let retiredRunnerLimit = 20

    // A request whose headers are not complete by this size is answered as is.
    private let maxRequestBytes = 16 * 1024
    private static let headerTerminator = Data("\r\n\r\n".utf8)

    /// Seconds Shortcuts waits between polls (follows the dashboard setting).
    var pollIntervalSec: Int { commandQueue.pollSec }

    /// The local port Shortcuts must call (shown in the setup guide).
    var portNumber: UInt16 { port.rawValue }

    init(port: UInt16 = 8080, commandQueue: CommandQueue) {
        self.port = NWEndpoint.Port(rawValue: port) ?? 8080
        self.commandQueue = commandQueue
    }

    func start() {
        stateQueue.async {
            self.wantRunning = true
            self.retryCount = 0
            self.retryWork?.cancel()
            self.retryWork = nil
            self.startListener()
        }
    }

    func stop() {
        stateQueue.async {
            self.wantRunning = false
            self.retryWork?.cancel()
            self.retryWork = nil
            self.listener?.cancel()
            self.listener = nil
            self.publish(listening: false, error: nil)
        }
    }

    // MARK: - Listener lifecycle (stateQueue)

    private func startListener() {
        guard wantRunning, listener == nil else { return }
        do {
            let params = NWParameters.tcp
            params.allowLocalEndpointReuse = true
            // Loopback only: other devices on the Wi-Fi must not be able to
            // read (and so steal) the commands meant for Shortcuts.
            params.requiredLocalEndpoint = NWEndpoint.hostPort(host: .ipv4(.loopback), port: port)
            let newListener = try NWListener(using: params)

            newListener.stateUpdateHandler = { [weak self, weak newListener] state in
                guard let self = self, let source = newListener else { return }
                self.stateQueue.async { self.handleState(state, of: source) }
            }
            newListener.newConnectionHandler = { [weak self] connection in
                self?.handleConnection(connection)
            }
            listener = newListener
            newListener.start(queue: .global(qos: .userInitiated))
        } catch {
            scheduleRetry(reason: "Không mở được cổng \(port.rawValue): \(error.localizedDescription)")
        }
    }

    private func handleState(_ state: NWListener.State, of source: NWListener) {
        // Ignore late events from a listener we already cancelled or replaced.
        guard let current = listener, current === source else { return }
        switch state {
        case .ready:
            retryCount = 0
            publish(listening: true, error: nil)
        case .waiting(let error):
            // Usually the previous socket still holds the port right after a
            // quick stop/start. Drop this listener and retry with backoff.
            current.cancel()
            listener = nil
            scheduleRetry(reason: "Cổng \(port.rawValue) đang bận: \(error.localizedDescription)")
        case .failed(let error):
            current.cancel()
            listener = nil
            scheduleRetry(reason: "Local server lỗi: \(error.localizedDescription)")
        case .cancelled:
            listener = nil
            publish(listening: false, error: nil)
        default:
            break
        }
    }

    private func scheduleRetry(reason: String) {
        guard wantRunning else {
            publish(listening: false, error: reason)
            return
        }
        retryCount += 1
        let delay = min(pow(2.0, Double(retryCount - 1)), 30.0) // 1, 2, 4, 8, 16, 30s
        publish(listening: false, error: "\(reason). Thử lại sau \(Int(delay))s (lần \(retryCount)).")
        let work = DispatchWorkItem { [weak self] in
            self?.retryWork = nil
            self?.startListener()
        }
        retryWork = work
        stateQueue.asyncAfter(deadline: .now() + delay, execute: work)
    }

    private func publish(listening: Bool, error: String?) {
        DispatchQueue.main.async {
            self.isListening = listening
            self.lastError = error
        }
    }

    // MARK: - HTTP

    private func handleConnection(_ connection: NWConnection) {
        connection.start(queue: .global(qos: .userInitiated))
        receiveRequest(on: connection, buffer: Data())
    }

    /// TCP may deliver the request in several pieces: keep reading until the
    /// blank line that ends the HTTP headers (or the size cap) is reached.
    private func receiveRequest(on connection: NWConnection, buffer: Data) {
        connection.receive(minimumIncompleteLength: 1, maximumLength: 8192) { [weak self] data, _, isComplete, error in
            guard let self = self else {
                connection.cancel()
                return
            }
            var current = buffer
            if let data = data {
                current.append(data)
            }

            let headersDone = current.range(of: Self.headerTerminator) != nil
            if headersDone || current.count >= self.maxRequestBytes {
                self.processRequest(current, on: connection)
            } else if error != nil {
                // The connection broke before the request was complete.
                connection.cancel()
            } else if isComplete {
                // The client closed its side early; answer what we have.
                self.processRequest(current, on: connection)
            } else {
                self.receiveRequest(on: connection, buffer: current)
            }
        }
    }

    private func processRequest(_ raw: Data, on connection: NWConnection) {
        guard let requestText = String(data: raw, encoding: .utf8), !requestText.isEmpty else {
            connection.cancel()
            return
        }

        // "GET /next-action?rid=123 HTTP/1.1"
        let firstLine = requestText.components(separatedBy: "\r\n").first ?? ""
        let parts = firstLine.split(separator: " ")
        let target = parts.count >= 2 ? String(parts[1]) : ""

        if target.hasPrefix("/next-action") {
            respond(nextActionResponse(target: target), contentType: "application/json", on: connection)
        } else if target.hasPrefix("/next") {
            handleNextText(target: target, on: connection)
        } else {
            respond(#"{"status":"ok","service":"MusicBridgeLocalHTTP"}"#, contentType: "application/json", on: connection)
        }
    }

    /// Sends the answer and closes the connection. `sent` gets whether the
    /// send went through (false when the client had already gone away).
    private func respond(_ body: String, contentType: String, on connection: NWConnection,
                         sent: ((Bool) -> Void)? = nil) {
        let header = "HTTP/1.1 200 OK\r\nContent-Type: \(contentType); charset=utf-8\r\nContent-Length: \(body.utf8.count)\r\nConnection: close\r\n\r\n"
        connection.send(content: Data((header + body).utf8), completion: .contentProcessed { error in
            sent?(error == nil)
            connection.cancel()
        })
    }

    // MARK: - /next (plain text, for the short Shortcuts runner)

    /// Answers one line of plain text so the shortcut needs no dictionary
    /// steps: the album link itself for open_url, otherwise the action word
    /// (play_pause, next, exit, ...). With nothing queued the request is held
    /// open for up to one poll interval and a command that arrives meanwhile
    /// is answered at once; then "wait" is returned and the shortcut simply
    /// calls again, so it needs no Wait action of its own.
    private func handleNextText(target: String, on connection: NWConnection) {
        let rid = runnerID(in: target)
        if let rid = rid, !claimRunner(rid) {
            respond("exit", contentType: "text/plain", on: connection)
            return
        }
        notePoll()
        let deadline = Date().addingTimeInterval(TimeInterval(commandQueue.pollSec))
        let held = HeldRequest()
        watchForClose(connection, held: held)
        holdForCommand(rid: rid, until: deadline, held: held, on: connection)
    }

    /// Whether the client closed a held request. A closed socket does not
    /// change NWConnection.state by itself; only a pending receive sees it.
    private final class HeldRequest {
        private let lock = NSLock()
        private var closed = false

        var isClosed: Bool {
            lock.lock()
            defer { lock.unlock() }
            return closed
        }

        func markClosed() {
            lock.lock()
            closed = true
            lock.unlock()
        }
    }

    /// Shortcuts sends nothing after its GET, so the next receive only ends
    /// when the shortcut stops or is killed (end of stream or an error).
    private func watchForClose(_ connection: NWConnection, held: HeldRequest) {
        connection.receive(minimumIncompleteLength: 1, maximumLength: 1024) { [weak self] data, _, isComplete, error in
            if isComplete || error != nil {
                held.markClosed()
            } else if data != nil {
                self?.watchForClose(connection, held: held)
            }
        }
    }

    private func holdForCommand(rid: String?, until deadline: Date, held: HeldRequest, on connection: NWConnection) {
        switch connection.state {
        case .cancelled, .failed:
            return
        default:
            break
        }
        if held.isClosed {
            // The shortcut stopped while waiting. Leave the queue untouched:
            // taking a command now would report it as delivered (ACK) while
            // nobody runs it.
            connection.cancel()
            return
        }
        if let rid = rid, !isActiveRunner(rid) {
            respond("exit", contentType: "text/plain", on: connection)
            return
        }
        if let command = commandQueue.dequeueIfAvailable() {
            if shouldHoldBack(command) {
                commandQueue.putBack(command)
                if Date() >= deadline {
                    respond("wait", contentType: "text/plain", on: connection)
                    return
                }
                DispatchQueue.global(qos: .userInitiated).asyncAfter(deadline: .now() + 1) { [weak self] in
                    self?.holdForCommand(rid: rid, until: deadline, held: held, on: connection)
                }
                return
            }
            guard let line = shortcutLine(for: command) else {
                // Nothing for Shortcuts to do (e.g. "pause" while already
                // paused): report it done and keep holding for the next one.
                dispatch(command)
                holdForCommand(rid: rid, until: deadline, held: held, on: connection)
                return
            }
            respond(line, contentType: "text/plain", on: connection) { [weak self] delivered in
                guard let self = self else { return }
                if delivered {
                    // ACK only once Shortcuts has the command.
                    self.noteToggle(command, line: line)
                    self.dispatch(command)
                } else {
                    self.commandQueue.putBack(command)
                }
            }
            return
        }
        if Date() >= deadline {
            respond("wait", contentType: "text/plain", on: connection)
            return
        }
        DispatchQueue.global(qos: .userInitiated).asyncAfter(deadline: .now() + 0.5) { [weak self] in
            self?.holdForCommand(rid: rid, until: deadline, held: held, on: connection)
        }
    }

    /// The line to hand Shortcuts for a command, or nil when it has nothing
    /// to do. "play" and "pause" press the Play/Pause toggle only when the
    /// music is in the other state (or the state is unknown). "stop" only
    /// clears the queue, which CommandQueue already did.
    /// Whether this command should be held back (put back in the queue)
    /// rather than served or dispatched. True when open_url needs a proxy
    /// tunnel that is not connected yet.
    private func shouldHoldBack(_ command: ActionPayload) -> Bool {
        command.action == "open_url" && proxyReady?() == false
    }

    private func shortcutLine(for command: ActionPayload) -> String? {
        switch command.action {
        case "open_url":
            return command.url ?? "wait"
        case "play", "pause":
            let wantPlaying = command.action == "play"
            if let playing = playbackState?(), playing == wantPlaying {
                return nil
            }
            return "play_pause"
        case "stop":
            return nil
        default:
            return command.action
        }
    }

    /// Tells the playback monitor which state a toggle handed to Shortcuts
    /// is about to bring, so a command right after it is not matched against
    /// the old state.
    private func noteToggle(_ command: ActionPayload, line: String) {
        guard line == "play_pause" else { return }
        switch command.action {
        case "play":
            onToggle?(true)
        case "pause":
            onToggle?(false)
        default:
            if let playing = playbackState?() {
                onToggle?(!playing)
            }
        }
    }

    private func runnerID(in target: String) -> String? {
        guard let rid = URLComponents(string: target)?.queryItems?.first(where: { $0.name == "rid" })?.value,
              !rid.isEmpty else { return nil }
        return rid
    }

    private func notePoll() {
        let now = Date()
        DispatchQueue.main.async { self.lastPollAt = now }
        onPoll?()
    }

    /// Reports a real command handed to Shortcuts.
    private func dispatch(_ command: ActionPayload) {
        onDispatch?(command)
    }

    private func nextActionResponse(target: String) -> String {
        // Shortcuts v4 sends a random runner id (?rid=...) so that only one
        // copy of the loop consumes commands. Older shortcuts send none and
        // are served as before.
        if let rid = runnerID(in: target), !claimRunner(rid) {
            return encode(ActionPayload.exitDuplicateRunner())
        }
        notePoll()
        while let cmd = commandQueue.dequeueIfAvailable() {
            if shouldHoldBack(cmd) {
                commandQueue.putBack(cmd)
                return encode(ActionPayload.waitDefault(pollSec: commandQueue.pollSec))
            }
            guard let line = shortcutLine(for: cmd) else {
                dispatch(cmd)
                continue
            }
            noteToggle(cmd, line: line)
            dispatch(cmd)
            // The JSON shortcut knows play_pause, not play or pause.
            return encode(line == "play_pause" ? cmd.withAction("play_pause") : cmd)
        }
        return encode(ActionPayload.waitDefault(pollSec: commandQueue.pollSec))
    }

    private func isActiveRunner(_ rid: String) -> Bool {
        runnerLock.lock()
        defer { runnerLock.unlock() }
        return rid == activeRunnerID
    }

    /// Returns true when `rid` may consume commands.
    ///
    /// The newest runner always wins. MusicBridgeRunner calls itself at the
    /// end of its loop with a fresh id while the caller stays blocked, and an
    /// automation may start a fresh copy while an old one still runs: in both
    /// cases the new id takes over at once and the replaced one is told to
    /// exit if it ever polls again.
    private func claimRunner(_ rid: String) -> Bool {
        runnerLock.lock()
        defer { runnerLock.unlock() }
        if rid == activeRunnerID {
            return true
        }
        if retiredRunnerIDs.contains(rid) {
            return false
        }
        if let previous = activeRunnerID {
            retiredRunnerIDs.append(previous)
            if retiredRunnerIDs.count > retiredRunnerLimit {
                retiredRunnerIDs.removeFirst(retiredRunnerIDs.count - retiredRunnerLimit)
            }
        }
        activeRunnerID = rid
        return true
    }

    private func encode(_ payload: ActionPayload) -> String {
        if let data = try? JSONEncoder().encode(payload), let text = String(data: data, encoding: .utf8) {
            return text
        }
        return #"{"action":"wait","next_poll_sec":6}"#
    }
}
