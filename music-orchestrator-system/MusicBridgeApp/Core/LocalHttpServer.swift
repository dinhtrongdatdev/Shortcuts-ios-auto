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
    /// Called when a real command (not "wait") is handed to Shortcuts (any thread).
    var onDispatch: ((ActionPayload) -> Void)?
    /// Called on the main queue with the result of a Voice Control trigger.
    var onAssistiveResult: ((ActionPayload, SpeechTrigger.Outcome) -> Void)?

    private let commandQueue: CommandQueue
    private let speechTrigger: SpeechTrigger
    private let port: NWEndpoint.Port

    // Listener lifecycle; only touched on stateQueue.
    private let stateQueue = DispatchQueue(label: "LocalHttpServer.state")
    private var listener: NWListener?
    private var wantRunning = false
    private var retryCount = 0
    private var retryWork: DispatchWorkItem?

    // Only one Shortcuts runner may consume commands at a time.
    private let runnerLock = NSLock()
    private var activeRunnerID: String?
    private var activeRunnerLastPoll = Date.distantPast
    /// A runner that has not polled for this long is replaced by a new one.
    private let runnerTakeoverAfter: TimeInterval = 15

    /// Seconds Shortcuts waits between polls (follows the dashboard setting).
    var pollIntervalSec: Int { commandQueue.pollSec }

    init(port: UInt16 = 8080, commandQueue: CommandQueue, speechTrigger: SpeechTrigger) {
        self.port = NWEndpoint.Port(rawValue: port) ?? 8080
        self.commandQueue = commandQueue
        self.speechTrigger = speechTrigger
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
        connection.receive(minimumIncompleteLength: 1, maximumLength: 8192) { [weak self] data, _, _, _ in
            guard let self = self, let data = data, let requestText = String(data: data, encoding: .utf8) else {
                connection.cancel()
                return
            }

            // "GET /next-action?rid=123 HTTP/1.1"
            let firstLine = requestText.components(separatedBy: "\r\n").first ?? ""
            let parts = firstLine.split(separator: " ")
            let target = parts.count >= 2 ? String(parts[1]) : ""

            let responseBody: String
            if target.hasPrefix("/next-action") {
                responseBody = self.nextActionResponse(target: target)
            } else {
                responseBody = #"{"status":"ok","service":"MusicBridgeLocalHTTP"}"#
            }

            let header = "HTTP/1.1 200 OK\r\nContent-Type: application/json; charset=utf-8\r\nContent-Length: \(responseBody.utf8.count)\r\nConnection: close\r\n\r\n"
            let fullResponse = header + responseBody

            connection.send(content: fullResponse.data(using: .utf8), completion: .contentProcessed { _ in
                connection.cancel()
            })
        }
    }

    private func nextActionResponse(target: String) -> String {
        // Shortcuts v4 sends a random runner id (?rid=...) so a second copy
        // started by an automation can be told to stop. Older shortcuts send
        // none and are served as before.
        let runnerID = URLComponents(string: target)?.queryItems?.first(where: { $0.name == "rid" })?.value
        if let rid = runnerID, !rid.isEmpty, !claimRunner(rid) {
            return encode(ActionPayload.exitDuplicateRunner())
        }

        let now = Date()
        DispatchQueue.main.async { self.lastPollAt = now }
        onPoll?()

        let nextCmd = commandQueue.dequeueOrWait()
        if nextCmd.action != "wait" {
            onDispatch?(nextCmd)
        }

        if nextCmd.action == "open_url",
           nextCmd.triggerAssistivePlay == true,
           let phrase = nextCmd.assistivePhrase, !phrase.isEmpty {
            speechTrigger.trigger(
                phrase: phrase,
                delaySeconds: nextCmd.assistiveDelaySec ?? 4.5,
                sleepAfter: nextCmd.voiceControlSleep == true
            ) { [weak self] outcome in
                self?.onAssistiveResult?(nextCmd, outcome)
            }
        }
        return encode(nextCmd)
    }

    /// Returns true when `rid` is (or may now become) the active runner.
    private func claimRunner(_ rid: String) -> Bool {
        runnerLock.lock()
        defer { runnerLock.unlock() }
        let now = Date()
        if activeRunnerID == nil
            || activeRunnerID == rid
            || now.timeIntervalSince(activeRunnerLastPoll) > runnerTakeoverAfter {
            activeRunnerID = rid
            activeRunnerLastPoll = now
            return true
        }
        return false
    }

    private func encode(_ payload: ActionPayload) -> String {
        if let data = try? JSONEncoder().encode(payload), let text = String(data: data, encoding: .utf8) {
            return text
        }
        return #"{"action":"wait","next_poll_sec":6}"#
    }
}
