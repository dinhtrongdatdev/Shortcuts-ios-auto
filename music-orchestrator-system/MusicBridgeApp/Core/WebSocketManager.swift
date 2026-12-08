import Foundation
import Network
import UIKit

final class WebSocketManager: ObservableObject {
    /// Sent to the backend so it knows this app reports ACKs and heartbeats.
    static let appVersion = "5.5"
    /// "playback": this app reports whether music is playing and turns the
    /// server's "play"/"pause" into a toggle only when needed.
    /// "autoplay": it presses Play for Apple Music albums itself and pauses
    /// Music the moment a "stop" arrives.
    /// "identify": it shows the dashboard's "📍 Ping" full screen and answers
    /// with "identify" messages (shown / seen / expired).
    /// "platform_status": it says which music apps are installed, and never
    /// hands Shortcuts a link of an app that is missing (see PlatformProbe).
    static let capabilities = "ack,heartbeat,playback,autoplay,identify,platform_status,proxy"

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
    /// The dashboard's "📍 Ping" for this phone. Runs on URLSession's
    /// thread; never reaches the Shortcuts queue. Set before connect.
    var onIdentify: ((IdentifyRequest) -> Void)?
    /// A set_proxy command from the backend. Set before connect.
    var onProxyConfig: ((ProxyConfig) -> Void)?

    private let commandQueue: CommandQueue
    private let session = URLSession(configuration: .default)
    /// Which music apps are installed; read when the socket opens and before
    /// a link is handed to Shortcuts.
    let platformProbe = PlatformProbe()
    /// Checks the music apps again every 10 minutes (main thread), so one
    /// installed or deleted meanwhile is noticed without opening the app.
    private var platformTimer: Timer?

    /// An attempt that has not finished its handshake after this long is
    /// dropped and retried, so a dead network (Wi-Fi without internet) does
    /// not hold up the next attempt for URLSession's 60-second timeout.
    private let connectTimeout: TimeInterval = 15
    /// How often the open socket is pinged, and how long a pong may take,
    /// so a socket that died silently is noticed without waiting for a
    /// send to fail.
    private let keepAliveInterval: TimeInterval = 25
    private let keepAliveTimeout: TimeInterval = 10
    /// Wait this long after the network changes before reconnecting, so a
    /// burst of changes (Wi-Fi joins, 4G drops) leads to one attempt.
    private let pathSettleDelay: TimeInterval = 1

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
    /// When the socket being opened now was started (to tell an attempt
    /// made on the new network from one started before it came back).
    private var attemptStartedAt = Date.distantPast
    /// Watches Wi-Fi/4G while a connection is wanted, so the app reconnects
    /// as soon as the network is back instead of waiting out its backoff.
    private var pathMonitor: NWPathMonitor?
    /// "offline", or which interface the network uses; nil before the
    /// monitor's first report.
    private var lastPathKey: String?
    /// Bumped on every network change; a delayed reconnect runs only if no
    /// newer change came in meanwhile.
    private var pathChangeToken = 0
    /// Numbers the keep-alive pings; the highest one answered by a pong.
    private var pingSeq = 0
    private var lastAnsweredPing = 0
    private var lastHeartbeatAt = Date.distantPast
    /// ACKs and telemetry produced while offline, sent after reconnecting.
    private var outbox: [String] = []
    private let outboxLimit = 50
    /// Last playback state reported, sent again after every (re)connect.
    private var lastPlayback: Bool?

    init(commandQueue: CommandQueue) {
        self.commandQueue = commandQueue
    }

    /// Main thread (UIDevice, and the music app check).
    func connect(serverURL: String, token: String, deviceID: String) {
        let name = UIDevice.current.name
        let os = UIDevice.current.systemVersion
        // Known before the socket opens, so the first message says it.
        platformProbe.refresh()
        platformTimer?.invalidate()
        platformTimer = Timer.scheduledTimer(withTimeInterval: 600, repeats: true) { [weak self] _ in
            self?.refreshPlatforms()
        }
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
            self.startPathMonitor()
        }
    }

    func disconnect() {
        // Queued before publish() below, so a deliberate stop never counts
        // as a lost connection.
        DispatchQueue.main.async {
            self.platformTimer?.invalidate()
            self.platformTimer = nil
            self.wantsConnection = false
            self.disconnectedSince = nil
        }
        queue.async {
            self.shouldReconnect = false
            self.stopPathMonitor()
            self.generation += 1
            self.connected = false
            self.webSocketTask?.cancel(with: .goingAway, reason: nil)
            self.webSocketTask = nil
            self.publish(connected: false, error: nil)
        }
    }

    // MARK: - Reporting to the backend

    /// Checks the music apps again and tells the backend about any that was
    /// installed or deleted since the last check. Main thread.
    func refreshPlatforms() {
        let changed = platformProbe.refresh()
        guard !changed.isEmpty else { return }
        queue.async { self.sendPlatformStatus(changed) }
    }

    /// One "platform_status" message per music app checked (queue). Not
    /// kept while offline: every reconnect sends them all again.
    private func sendPlatformStatus(_ statuses: [String: Bool]) {
        for (platform, installed) in statuses.sorted(by: { $0.key < $1.key }) {
            sendNow(Self.platformStatusMessage(platform, installed: installed), keepIfOffline: false)
        }
    }

    private static func platformStatusMessage(_ platform: String, installed: Bool) -> [String: String] {
        if installed {
            return ["type": "platform_status", "platform": platform, "state": "ok"]
        }
        return [
            "type": "platform_status",
            "platform": platform,
            "state": "error",
            "reason": "not_installed",
            "message": "Chưa cài app \(PlatformProbe.label(of: platform)) trên iPhone này",
        ]
    }

    /// An album link of an app that is missing is not handed to Shortcuts:
    /// iOS would open it in Safari. The backend hears that the app is
    /// missing (it pauses the platform), then gets an ACK marked SKIP so it
    /// stops waiting for Shortcuts and moves on at once.
    private func skipMissingApp(_ cmd: ActionPayload) {
        let platform = cmd.platform ?? ""
        let label = PlatformProbe.label(of: platform)
        send(Self.platformStatusMessage(platform, installed: false), keepIfOffline: true)
        send([
            "type": "ack",
            "task_id": cmd.taskId,
            "platform": platform,
            "action": "SKIP_OPEN_URL",
            "status": "WARN",
            "message": "Không mở album: chưa cài app \(label) trên iPhone này",
        ], keepIfOffline: true)
    }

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

    /// Logs on the dashboard, once the server is reached again, that the
    /// phone stopped its music itself while the server was unreachable.
    func sendOfflineStop(since: Date) {
        let clock = DateFormatter()
        clock.dateFormat = "HH:mm:ss"
        send([
            "action": "OFFLINE_MUSIC_STOPPED",
            "status": "WARN",
            "message": "Mất kết nối máy chủ từ \(clock.string(from: since)): iPhone tự dừng nhạc và bỏ album chờ mở, vì máy chủ không điều khiển được máy.",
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

    /// Answers an identify ping: "shown", then "seen" (tapped "Đã thấy") or
    /// "expired". Kept while offline, like an ACK, but never sent as one.
    func sendIdentifyState(pingID: String, state: String) {
        send([
            "type": IdentifyRequest.messageType,
            "ping_id": pingID,
            "state": state,
        ], keepIfOffline: true)
    }

    func sendProxyStatus(state: String, exitIP: String?) {
        var msg: [String: String] = ["type": "proxy_status", "state": state]
        if let ip = exitIP { msg["exit_ip"] = ip }
        send(msg, keepIfOffline: true)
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

        // A new generation also voids any delayed retry still pending.
        generation += 1
        let myGeneration = generation
        webSocketTask?.cancel()
        connected = false
        attemptStartedAt = Date()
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
                self.sendPlatformStatus(self.platformProbe.current)
                if let playing = self.lastPlayback {
                    self.sendNow(Self.playbackMessage(playing), keepIfOffline: false)
                }
                self.scheduleKeepAlive(generation: myGeneration)
            }
        }
        receiveLoop(task: task, generation: myGeneration)

        let timeout = connectTimeout
        queue.asyncAfter(deadline: .now() + timeout) { [weak self] in
            guard let self = self, myGeneration == self.generation, !self.connected else { return }
            let error = PingError(errorDescription: "Backend không phản hồi sau \(Int(timeout)) giây")
            self.handleFailure(error, generation: myGeneration)
        }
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
                // An identify ping is for the person holding the phone, not
                // for Shortcuts: it must never be queued as a command.
                if let data = data,
                   let ping = try? JSONDecoder().decode(IdentifyRequest.self, from: data),
                   ping.type == IdentifyRequest.messageType {
                    self.onIdentify?(ping)
                } else if let data = data,
                          let proxy = try? JSONDecoder().decode(ProxyPayload.self, from: data),
                          proxy.action == "set_proxy", let cfg = proxy.proxy {
                    self.onProxyConfig?(cfg)
                } else if let data = data, let cmd = try? JSONDecoder().decode(ActionPayload.self, from: data) {
                    if cmd.action == "open_url", self.platformProbe.isMissing(cmd.platform) {
                        self.skipMissingApp(cmd)
                    } else {
                        self.commandQueue.enqueue(cmd)
                        self.onCommand?(cmd)
                    }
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

    /// Retries after 2 s, 4 s, 8 s… up to 30 s while the server stays out of
    /// reach. The network coming back skips the wait (see `pathChanged`).
    private func scheduleReconnect() {
        guard shouldReconnect else { return }
        let delay = reconnectDelay
        reconnectDelay = min(reconnectDelay * 2.0, 30.0)
        let scheduledGeneration = generation
        queue.asyncAfter(deadline: .now() + delay) { [weak self] in
            // Anything that opened or closed a socket meanwhile (network
            // back, connect, disconnect) bumped the generation: this retry
            // is stale and must not open a second socket.
            guard let self = self, self.shouldReconnect,
                  scheduledGeneration == self.generation,
                  self.webSocketTask == nil else { return }
            self.openSocket()
        }
    }

    // MARK: - Keep-alive (queue)

    /// Pings the open socket every `keepAliveInterval` for as long as this
    /// connection (generation) lives.
    private func scheduleKeepAlive(generation myGeneration: Int) {
        queue.asyncAfter(deadline: .now() + keepAliveInterval) { [weak self] in
            guard let self = self, myGeneration == self.generation, self.connected else { return }
            self.checkAlive(timeout: self.keepAliveTimeout)
            self.scheduleKeepAlive(generation: myGeneration)
        }
    }

    /// Pings the open socket; an error, or no pong within `timeout`, counts
    /// as a dropped connection and starts a reconnect.
    private func checkAlive(timeout: TimeInterval) {
        guard connected, let task = webSocketTask else { return }
        let myGeneration = generation
        pingSeq += 1
        let seq = pingSeq
        task.sendPing { [weak self] error in
            guard let self = self else { return }
            self.queue.async {
                if let error = error {
                    self.handleFailure(error, generation: myGeneration)
                } else if myGeneration == self.generation {
                    self.lastAnsweredPing = max(self.lastAnsweredPing, seq)
                }
            }
        }
        queue.asyncAfter(deadline: .now() + timeout) { [weak self] in
            // A later ping answered also proves the socket is alive.
            guard let self = self, self.lastAnsweredPing < seq else { return }
            let error = PingError(errorDescription: "Backend không phản hồi sau \(Int(timeout)) giây")
            self.handleFailure(error, generation: myGeneration)
        }
    }

    // MARK: - Network changes (queue)

    private func startPathMonitor() {
        guard pathMonitor == nil else { return }
        let monitor = NWPathMonitor()
        monitor.pathUpdateHandler = { [weak self, weak monitor] path in
            // Runs on `queue`. Ignore a monitor that was already replaced.
            guard let self = self, let monitor = monitor, self.pathMonitor === monitor else { return }
            self.pathChanged(path)
        }
        pathMonitor = monitor
        lastPathKey = nil
        monitor.start(queue: queue)
    }

    private func stopPathMonitor() {
        pathMonitor?.cancel()
        pathMonitor = nil
        lastPathKey = nil
        pathChangeToken += 1
    }

    /// "offline", or "online:" plus the interface the network goes through.
    private static func pathKey(_ path: NWPath) -> String {
        guard path.status == .satisfied else { return "offline" }
        let types: [NWInterface.InterfaceType] = [.wifi, .cellular, .wiredEthernet, .other]
        return "online:" + types.filter { path.usesInterfaceType($0) }
            .map { "\($0)" }
            .joined(separator: ",")
    }

    /// When the network comes back (or moves between Wi-Fi and 4G), connect
    /// within about a second instead of waiting out the backoff, which may
    /// have grown to 30 s while the phone was offline.
    private func pathChanged(_ path: NWPath) {
        guard shouldReconnect else { return }
        let key = Self.pathKey(path)
        let previous = lastPathKey
        lastPathKey = key
        // The first report is just the state at start: `connect` has
        // already opened a socket.
        guard let previous = previous, key != previous else { return }
        pathChangeToken += 1

        if connected {
            // The socket may be tied to the interface that just went away
            // (or the phone just went offline): check it now rather than
            // at the next keep-alive.
            checkAlive(timeout: 5)
            return
        }
        guard path.status == .satisfied else { return }

        print("[WS] network changed (\(previous) -> \(key)), reconnecting now")
        reconnectDelay = 2.0
        let token = pathChangeToken
        let changedAt = Date()
        queue.asyncAfter(deadline: .now() + pathSettleDelay) { [weak self] in
            guard let self = self, token == self.pathChangeToken,
                  self.shouldReconnect, !self.connected else { return }
            // A retry already started on the new network: let it finish.
            if self.webSocketTask != nil && self.attemptStartedAt >= changedAt { return }
            // Bumps the generation, so the pending backoff retry is dropped.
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
