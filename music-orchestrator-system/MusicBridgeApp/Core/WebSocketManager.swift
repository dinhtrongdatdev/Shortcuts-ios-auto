import Foundation
import UIKit

final class WebSocketManager: ObservableObject {
    /// Sent to the backend so it knows this app reports ACKs and heartbeats.
    static let appVersion = "4.3"
    /// "playback": this app reports whether music is playing and turns the
    /// server's "play"/"pause" into a toggle only when needed.
    /// "autoplay": it presses Play for Apple Music albums itself and pauses
    /// Music the moment a "stop" arrives.
    static let capabilities = "ack,heartbeat,playback,autoplay"

    @Published private(set) var isConnected = false
    @Published private(set) var lastError: String?
    /// True between "1. Kết nối" and "Dừng" (main thread).
    @Published private(set) var wantsConnection = false
    /// When the backend became unreachable while a connection was wanted;
    /// nil while connected (main thread).
    @Published private(set) var disconnectedSince: Date?

    /// Every command as it arrives from the backend, before Shortcuts picks
    /// it up; used to stop the music at once on "stop". Set before connect.
    var onCommand: ((ActionPayload) -> Void)?

    private let commandQueue: CommandQueue
    private let session = URLSession(configuration: .default)

    // Everything below is only touched on `queue`.
    private let queue = DispatchQueue(label: "WebSocketManager")
    private var webSocketTask: URLSessionWebSocketTask?
    private var connected = false
    private var generation = 0
    private var serverBaseURL = ""
    private var deviceToken = ""
    private var deviceID = ""
    private var deviceName = "iPhone"
    private var osVersion = ""
    private var reconnectDelay: TimeInterval = 2.0
    private var shouldReconnect = false
    private var lastHeartbeatAt = Date.distantPast
    /// ACKs and telemetry produced while offline, sent after reconnecting.
    private var outbox: [String] = []
    private let outboxLimit = 50
    /// Last playback state reported, sent again after every (re)connect.
    private var lastPlayback: Bool?

    init(commandQueue: CommandQueue) {
        self.commandQueue = commandQueue
    }

    func connect(serverURL: String, token: String, deviceID: String) {
        let name = UIDevice.current.name
        let os = UIDevice.current.systemVersion
        DispatchQueue.main.async {
            self.wantsConnection = true
            if !self.isConnected && self.disconnectedSince == nil {
                self.disconnectedSince = Date()
            }
        }
        queue.async {
            self.serverBaseURL = serverURL.trimmingCharacters(in: CharacterSet(charactersIn: "/ "))
            self.deviceToken = token
            self.deviceID = deviceID
            self.deviceName = name
            self.osVersion = os
            self.shouldReconnect = true
            self.reconnectDelay = 2.0
            self.openSocket()
        }
    }

    func disconnect() {
        // Queued before publish() below, so a deliberate stop never counts
        // as a lost connection.
        DispatchQueue.main.async {
            self.wantsConnection = false
            self.disconnectedSince = nil
        }
        queue.async {
            self.shouldReconnect = false
            self.generation += 1
            self.connected = false
            self.webSocketTask?.cancel(with: .goingAway, reason: nil)
            self.webSocketTask = nil
            self.publish(connected: false, error: nil)
        }
    }

    // MARK: - Reporting to the backend

    /// Tells the backend that Shortcuts really picked up a command, so the
    /// dashboard and scheduler follow what the iPhone did, not just timers.
    func sendAck(for cmd: ActionPayload) {
        send([
            "type": "ack",
            "task_id": cmd.taskId,
            "platform": cmd.platform ?? "",
            "action": "ACK_" + cmd.action.uppercased(),
            "status": "OK",
            "message": "Shortcuts đã lấy lệnh \(cmd.action)",
        ], keepIfOffline: true)
    }

    /// Logs on the dashboard that an album opened but did not start playing.
    func sendAutoplayFailure(for cmd: ActionPayload, message: String) {
        send([
            "task_id": cmd.taskId,
            "platform": cmd.platform ?? "",
            "action": "AUTOPLAY_FAILED",
            "status": "WARN",
            "message": message,
        ], keepIfOffline: true)
    }

    /// Lets the backend know the Shortcuts loop is alive. Throttled to one
    /// message every 10 seconds.
    func sendHeartbeatIfDue() {
        queue.async {
            guard self.connected,
                  Date().timeIntervalSince(self.lastHeartbeatAt) >= 10 else { return }
            self.lastHeartbeatAt = Date()
            self.sendNow(["type": "heartbeat"], keepIfOffline: false)
        }
    }

    /// Tells the backend whether music is playing on this iPhone. The state
    /// is sent again after each reconnect, since the backend forgets it
    /// when the socket drops.
    func sendPlayback(_ playing: Bool) {
        queue.async {
            self.lastPlayback = playing
            self.sendNow(Self.playbackMessage(playing), keepIfOffline: false)
        }
    }

    private static func playbackMessage(_ playing: Bool) -> [String: String] {
        ["type": "playback", "state": playing ? "playing" : "paused"]
    }

    private func send(_ object: [String: String], keepIfOffline: Bool) {
        queue.async { self.sendNow(object, keepIfOffline: keepIfOffline) }
    }

    private func sendNow(_ object: [String: String], keepIfOffline: Bool) {
        guard let data = try? JSONSerialization.data(withJSONObject: object),
              let text = String(data: data, encoding: .utf8) else { return }
        guard connected, let task = webSocketTask else {
            if keepIfOffline {
                outbox.append(text)
                if outbox.count > outboxLimit {
                    outbox.removeFirst(outbox.count - outboxLimit)
                }
            }
            return
        }
        task.send(.string(text)) { error in
            if let error = error {
                print("[WS] send failed: \(error.localizedDescription)")
            }
        }
    }

    private func flushOutbox() {
        guard connected, let task = webSocketTask, !outbox.isEmpty else { return }
        let pending = outbox
        outbox.removeAll()
        for text in pending {
            task.send(.string(text)) { _ in }
        }
    }

    // MARK: - Connection (queue)

    private func openSocket() {
        let wsBase = serverBaseURL
            .replacingOccurrences(of: "https://", with: "wss://")
            .replacingOccurrences(of: "http://", with: "ws://")

        guard var components = URLComponents(string: wsBase + "/ws") else {
            publish(connected: false, error: "Invalid WebSocket URL")
            return
        }
        components.queryItems = [
            URLQueryItem(name: "device_id", value: deviceID),
            URLQueryItem(name: "name", value: deviceName),
            URLQueryItem(name: "os", value: "iOS-" + osVersion),
            URLQueryItem(name: "app_ver", value: Self.appVersion),
            URLQueryItem(name: "caps", value: Self.capabilities),
            URLQueryItem(name: "token", value: deviceToken),
        ]
        guard let url = components.url else {
            publish(connected: false, error: "Invalid WebSocket URL")
            return
        }

        generation += 1
        let myGeneration = generation
        webSocketTask?.cancel()
        connected = false
        let task = session.webSocketTask(with: url)
        webSocketTask = task
        task.resume()

        // Only report "Connected" once the handshake really succeeded.
        task.sendPing { [weak self] error in
            guard let self = self else { return }
            self.queue.async {
                guard myGeneration == self.generation else { return }
                if let error = error {
                    self.handleFailure(error, generation: myGeneration)
                    return
                }
                self.connected = true
                self.reconnectDelay = 2.0
                self.lastHeartbeatAt = .distantPast
                self.publish(connected: true, error: nil)
                self.flushOutbox()
                if let playing = self.lastPlayback {
                    self.sendNow(Self.playbackMessage(playing), keepIfOffline: false)
                }
            }
        }
        receiveLoop(task: task, generation: myGeneration)
    }

    private func receiveLoop(task: URLSessionWebSocketTask, generation myGeneration: Int) {
        task.receive { [weak self] result in
            guard let self = self else { return }
            switch result {
            case .success(let message):
                var data: Data?
                switch message {
                case .string(let text):
                    data = text.data(using: .utf8)
                case .data(let raw):
                    data = raw
                @unknown default:
                    data = nil
                }
                if let data = data, let cmd = try? JSONDecoder().decode(ActionPayload.self, from: data) {
                    self.commandQueue.enqueue(cmd)
                    self.onCommand?(cmd)
                }
                self.receiveLoop(task: task, generation: myGeneration)

            case .failure(let error):
                self.queue.async { self.handleFailure(error, generation: myGeneration) }
            }
        }
    }

    private func handleFailure(_ error: Error, generation failedGeneration: Int) {
        // The ping and the receive loop can both fail for the same socket;
        // only the first report reconnects.
        guard failedGeneration == generation else { return }
        generation += 1
        connected = false
        webSocketTask?.cancel()
        webSocketTask = nil
        publish(connected: false, error: error.localizedDescription)
        scheduleReconnect()
    }

    struct PingError: LocalizedError {
        let errorDescription: String?
    }

    /// Pings the backend over the open socket. Completes on the main thread
    /// with the round-trip time, or an error after at most `timeout`. A failed
    /// ping is treated as a dropped connection, so it also starts a reconnect.
    func ping(timeout: TimeInterval = 8, completion: @escaping (Result<TimeInterval, Error>) -> Void) {
        var finished = false
        let finish: (Result<TimeInterval, Error>) -> Void = { result in
            DispatchQueue.main.async {
                guard !finished else { return }
                finished = true
                completion(result)
            }
        }
        queue.async {
            guard self.connected, let task = self.webSocketTask else {
                finish(.failure(PingError(errorDescription: "Chưa kết nối tới backend")))
                return
            }
            let myGeneration = self.generation
            let start = Date()
            task.sendPing { [weak self] error in
                guard let self = self else { return }
                self.queue.async {
                    if let error = error {
                        self.handleFailure(error, generation: myGeneration)
                        finish(.failure(error))
                    } else {
                        finish(.success(Date().timeIntervalSince(start)))
                    }
                }
            }
            self.queue.asyncAfter(deadline: .now() + timeout) {
                finish(.failure(PingError(errorDescription: "Backend không phản hồi sau \(Int(timeout)) giây")))
            }
        }
    }

    private func scheduleReconnect() {
        guard shouldReconnect else { return }
        let delay = reconnectDelay
        reconnectDelay = min(reconnectDelay * 2.0, 30.0)
        queue.asyncAfter(deadline: .now() + delay) { [weak self] in
            guard let self = self, self.shouldReconnect, self.webSocketTask == nil else { return }
            self.openSocket()
        }
    }

    private func publish(connected: Bool, error: String?) {
        DispatchQueue.main.async {
            self.isConnected = connected
            self.lastError = error
            if connected {
                self.disconnectedSince = nil
            } else if self.wantsConnection && self.disconnectedSince == nil {
                self.disconnectedSince = Date()
            }
        }
    }
}
