import Foundation
import NetworkExtension

/// The VPN that sends the iPhone's traffic through its SOCKS5 proxy, with a
/// kill switch: nothing may leave through the iPhone's own IP while the
/// proxy is on, even when the tunnel fails.
///
/// - includeAllNetworks: every packet goes into the tunnel, and while the
///   tunnel is down (failed, reconnecting) iOS drops traffic instead of
///   sending it out natively. Only a VPN the app (or the user, in Settings)
///   turns off lets traffic out again.
/// - On demand: iOS starts the tunnel again by itself after a failure, a
///   network change or a reboot, reading the proxy from providerConfiguration.
///   Not always after the extension died, so the app does it too
///   (reviveIfStoppedByIOS).
/// - The proxy getting a new IP (rotated_at) restarts the extension's
///   engine in place, freeing the dead sessions (restartEngine).
/// - iOS ignores the tunnel's excluded routes then, so the app's link to the
///   backend goes through the proxy too: a dead proxy cuts it, and set_proxy
///   can no longer come. Only the VPN extension's own connections stay
///   outside the tunnel: while the backend is unreachable, the extension
///   asks it which proxy to use (askServerOutsideTunnel), so a proxy
///   assigned on the dashboard meanwhile, or none, still reaches the phone.
///   Local networks stay native (excludeLocalNetworks), so a backend on the
///   LAN stays reachable.
final class ProxyTunnelManager: ObservableObject {
    enum TunnelState: String {
        case disconnected
        case connecting
        case connected
        case error
    }

    @Published private(set) var state: TunnelState = .disconnected
    @Published private(set) var exitIP: String?
    @Published private(set) var lastError: String?

    private var manager: NETunnelProviderManager?
    /// manager is in the preferences (loaded from them, or saved once).
    private var managerSaved = false
    private var statusObserver: NSObjectProtocol?
    private weak var observedConnection: NEVPNConnection?
    /// A new proxy for a tunnel that was running: it is being stopped, and
    /// starts again on this proxy once down.
    private var restartWith: [String: NSObject]?
    private var restartID = 0

    /// A VPN iOS stopped by itself, with an error (the extension crashed,
    /// or was killed past its 50 MB): started again after reviveDelays, as
    /// on demand does not always do it (2026-12-09: still down 6 minutes
    /// after "Plugin failed", every connection blocked by the kill switch).
    /// A VPN stopped on purpose (by the app, or in Settings) has no error
    /// and stays off.
    private static let reviveDelays: [TimeInterval] = [2, 5, 15, 30, 60]
    private var reviveAttempt = 0
    private var reviving = false
    /// The delays start over once the tunnel has stayed up this long.
    private static let reviveResetAfter: TimeInterval = 120
    private var connectedSince: Date?

    static let vpnName = "MusicBridge Proxy"

    /// App Group shared between the app and the tunnel extension.
    static let appGroupID = "group.com.musicbridge.shared"
    static let configKey = "proxy_config"

    var isActive: Bool { state == .connected }

    var onStateChange: ((TunnelState, String?) -> Void)?

    init() {
        loadManager()
        startServerChecks()
    }

    deinit {
        serverCheckTimer?.invalidate()
        if let obs = statusObserver {
            NotificationCenter.default.removeObserver(obs)
        }
    }

    // MARK: - Manager lifecycle

    private func loadManager() {
        NETunnelProviderManager.loadAllFromPreferences { [weak self] managers, error in
            DispatchQueue.main.async {
                guard let self = self else { return }
                if let error = error {
                    self.lastError = "Không tải được VPN config: \(error.localizedDescription)"
                    return
                }
                // A proxy config may have come first and made one already.
                if self.manager == nil, let m = managers?.first {
                    self.manager = m
                    self.managerSaved = true
                }
                self.observeStatus()
            }
        }
    }

    /// The app's VPN configuration as saved now (the user may have turned it
    /// off in Settings, or another VPN may have taken over), loaded from the
    /// preferences when not known yet. A new, unsaved one when there is none
    /// and create is set; nil otherwise.
    private func withManager(create: Bool, _ body: @escaping (NETunnelProviderManager?) -> Void) {
        if let m = manager {
            m.loadFromPreferences { [weak self] error in
                DispatchQueue.main.async {
                    guard let self = self else { return }
                    // Removed in Settings (then it cannot be saved again):
                    // forget it, and make a new one if wanted. One not
                    // saved yet (its first save is waiting for the user's
                    // OK) is kept.
                    if self.managerSaved, self.manager === m,
                       error != nil || m.connection.status == .invalid {
                        self.forgetManager()
                        self.withManager(create: create, body)
                        return
                    }
                    self.observeStatus()
                    body(m)
                }
            }
            return
        }
        NETunnelProviderManager.loadAllFromPreferences { [weak self] managers, _ in
            DispatchQueue.main.async {
                guard let self = self else { return }
                if let m = self.manager ?? managers?.first {
                    if self.manager == nil {
                        self.managerSaved = true
                    }
                    self.manager = m
                    self.observeStatus()
                    body(m)
                } else if create {
                    let m = NETunnelProviderManager()
                    self.manager = m
                    self.managerSaved = false
                    body(m)
                } else {
                    body(nil)
                }
            }
        }
    }

    private func forgetManager() {
        if let obs = statusObserver {
            NotificationCenter.default.removeObserver(obs)
        }
        statusObserver = nil
        observedConnection = nil
        manager = nil
        managerSaved = false
        restartWith = nil
    }

    /// Starts the VPN again on the proxy the backend last gave, when it is
    /// not up: after iOS refused to save it (the app was in the background,
    /// or the user has not allowed the VPN yet), or after it was removed in
    /// Settings. Called when the app comes to the front.
    func resumeIfNeeded() {
        guard state != .connected,
              let data = UserDefaults(suiteName: Self.appGroupID)?.data(forKey: Self.configKey),
              let config = try? JSONDecoder().decode(ProxyConfig.self, from: data),
              config.isValid else { return }
        startTunnel(config)
    }

    /// Puts the proxy and the kill switch on mgr. True when anything changed,
    /// to be saved.
    private static func configure(_ mgr: NETunnelProviderManager, proxy: [String: NSObject]) -> Bool {
        // Changed on a copy and set back at the end: the manager keeps its
        // own copy of a protocol it is given, so changes made after setting
        // it are lost (iOS then refuses to save: "Missing server address").
        let current = mgr.protocolConfiguration as? NETunnelProviderProtocol
        var changed = current == nil
        let proto = (current?.copy() as? NETunnelProviderProtocol) ?? NETunnelProviderProtocol()
        defer {
            if changed { mgr.protocolConfiguration = proto }
        }
        func set<Value: Equatable>(_ path: ReferenceWritableKeyPath<NETunnelProviderProtocol, Value>, _ value: Value) {
            if proto[keyPath: path] != value {
                proto[keyPath: path] = value
                changed = true
            }
        }
        // Derive from the app's own bundle ID so team-scoped builds
        // (com.musicbridge.<team>.MusicBridgeApp) find their own extension.
        let appID = Bundle.main.bundleIdentifier ?? "com.musicbridge.MusicBridgeApp"
        set(\.providerBundleIdentifier, appID + ".tunnel")
        set(\.serverAddress, "SOCKS5 Proxy")
        set(\.includeAllNetworks, true)
        set(\.excludeLocalNetworks, true)
        if #available(iOS 16.4, *) {
            // Push notifications go to Apple, as Apple Music does: through
            // the proxy as well, not from the iPhone's own IP.
            set(\.excludeAPNs, false)
        }
        // Read by the extension when iOS starts the tunnel by itself (on
        // demand), which passes no options.
        if !NSDictionary(dictionary: proto.providerConfiguration ?? [:]).isEqual(to: proxy) {
            proto.providerConfiguration = proxy
            changed = true
        }
        if mgr.localizedDescription != vpnName {
            mgr.localizedDescription = vpnName
            changed = true
        }
        if !mgr.isEnabled {
            mgr.isEnabled = true
            changed = true
        }
        if !mgr.isOnDemandEnabled {
            mgr.isOnDemandEnabled = true
            changed = true
        }
        if !(mgr.onDemandRules?.count == 1 && mgr.onDemandRules?.first is NEOnDemandRuleConnect) {
            mgr.onDemandRules = [NEOnDemandRuleConnect()] // on any network
            changed = true
        }
        return changed
    }

    private func observeStatus() {
        guard let mgr = manager, observedConnection !== mgr.connection else { return }
        if let obs = statusObserver {
            NotificationCenter.default.removeObserver(obs)
        }
        observedConnection = mgr.connection
        statusObserver = NotificationCenter.default.addObserver(
            forName: .NEVPNStatusDidChange,
            object: mgr.connection,
            queue: .main
        ) { [weak self] _ in
            self?.syncState()
        }
        syncState()
    }

    private static func isRunning(_ status: NEVPNStatus) -> Bool {
        status == .connected || status == .connecting || status == .reasserting
    }

    private func syncState() {
        guard let mgr = manager else {
            updateState(.disconnected)
            return
        }
        if let proxy = restartWith {
            switch mgr.connection.status {
            case .disconnected, .invalid:
                restartWith = nil
                start(mgr, proxy: proxy)
                return
            case .connecting, .reasserting:
                // iOS started it again by itself (on demand), on the new
                // proxy saved in providerConfiguration.
                restartWith = nil
            default: // still stopping
                updateState(.connecting)
                return
            }
        }
        switch mgr.connection.status {
        case .connected:
            if connectedSince == nil {
                connectedSince = Date()
            }
            updateState(.connected)
        case .connecting, .reasserting:
            updateState(.connecting)
        case .disconnecting, .disconnected, .invalid:
            if state == .connecting || state == .connected {
                updateState(.disconnected)
            }
            if mgr.connection.status == .disconnected {
                reviveIfStoppedByIOS(mgr)
            }
        @unknown default:
            break
        }
    }

    /// Starts the VPN again when iOS stopped it with an error and the
    /// backend still wants a proxy (see reviveDelays).
    private func reviveIfStoppedByIOS(_ mgr: NETunnelProviderManager) {
        guard !reviving, savedConfig()?.isValid == true else { return }
        reviving = true
        mgr.connection.fetchLastDisconnectError { [weak self] error in
            DispatchQueue.main.async {
                guard let self = self else { return }
                guard let error = error, self.manager === mgr, mgr.connection.status == .disconnected else {
                    self.reviving = false
                    return
                }
                if let since = self.connectedSince, Date().timeIntervalSince(since) >= Self.reviveResetAfter {
                    self.reviveAttempt = 0
                }
                self.connectedSince = nil
                let delay = Self.reviveDelays[min(self.reviveAttempt, Self.reviveDelays.count - 1)]
                self.reviveAttempt += 1
                self.lastError = "iOS tắt VPN (\(error.localizedDescription)): bật lại sau \(Int(delay))s"
                self.updateState(.error)
                DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
                    guard let self = self else { return }
                    self.reviving = false
                    guard self.manager === mgr, mgr.connection.status == .disconnected,
                          let config = self.savedConfig(), config.isValid else { return }
                    self.start(mgr, proxy: Self.proxySettings(config))
                }
            }
        }
    }

    // MARK: - Apply proxy config

    func apply(_ config: ProxyConfig) {
        guard let defaults = UserDefaults(suiteName: Self.appGroupID) else {
            lastError = "Không mở được App Group"
            updateState(.error)
            return
        }
        if !config.enabled {
            defaults.removeObject(forKey: Self.configKey)
            stopTunnel()
            return
        }
        guard config.isValid else {
            lastError = "Proxy config không hợp lệ"
            updateState(.error)
            return
        }
        // The proxy got a new IP since the config the tunnel runs on.
        let previous = savedConfig()
        let newIP = previous != nil && (config.rotatedAt ?? 0) > (previous?.rotatedAt ?? 0)
        if let data = try? JSONEncoder().encode(config) {
            defaults.set(data, forKey: Self.configKey)
        }
        exitIP = config.exitIP
        startTunnel(config, newIP: newIP)
    }

    /// The proxy config last applied, as saved in the App Group.
    private func savedConfig() -> ProxyConfig? {
        guard let data = UserDefaults(suiteName: Self.appGroupID)?.data(forKey: Self.configKey) else { return nil }
        return try? JSONDecoder().decode(ProxyConfig.self, from: data)
    }

    func clear() {
        if let defaults = UserDefaults(suiteName: Self.appGroupID) {
            defaults.removeObject(forKey: Self.configKey)
        }
        stopTunnel()
        exitIP = nil
    }

    // MARK: - Start / stop

    /// The proxy as the extension reads it (options, providerConfiguration).
    private static func proxySettings(_ config: ProxyConfig) -> [String: NSObject] {
        [
            "host": (config.host ?? "") as NSString,
            "port": NSNumber(value: config.port ?? 0),
            "username": (config.username ?? "") as NSString,
            "password": (config.password ?? "") as NSString,
        ]
    }

    /// newIP: the proxy got a new IP since the tunnel's config (a running
    /// tunnel on the same proxy restarts its engine).
    private func startTunnel(_ config: ProxyConfig, newIP: Bool = false) {
        let proxy = Self.proxySettings(config)
        withManager(create: true) { [weak self] mgr in
            guard let self = self, let mgr = mgr else { return }
            let status = mgr.connection.status
            // Up, or on its way down: a new proxy restarts it.
            let running = Self.isRunning(status) || status == .disconnecting || self.restartWith != nil
            let changed = Self.configure(mgr, proxy: proxy)
            // .invalid: never saved, or removed in Settings.
            guard changed || status == .invalid else {
                if running {
                    if newIP {
                        self.restartEngine(mgr)
                    }
                    // The backend sends the proxy again on every reconnect:
                    // the tunnel runs on it already. Say where it stands.
                    self.syncState()
                    self.onStateChange?(self.state, self.exitIP)
                } else {
                    self.start(mgr, proxy: proxy)
                }
                return
            }
            self.updateState(.connecting)
            mgr.saveToPreferences { [weak self] error in
                DispatchQueue.main.async {
                    guard let self = self else { return }
                    if let error = error {
                        // Tried again when the app comes to the front
                        // (resumeIfNeeded): iOS asks the user's OK for a
                        // new VPN only then.
                        self.lastError = "Lỗi lưu VPN config: \(error.localizedDescription)"
                        self.updateState(.error)
                        return
                    }
                    if self.manager === mgr {
                        self.managerSaved = true
                    }
                    mgr.loadFromPreferences { [weak self] _ in
                        DispatchQueue.main.async {
                            guard let self = self else { return }
                            if running {
                                self.restart(mgr, proxy: proxy)
                            } else {
                                self.start(mgr, proxy: proxy)
                                self.observeStatus()
                            }
                        }
                    }
                }
            }
        }
    }

    private func start(_ mgr: NETunnelProviderManager, proxy: [String: NSObject]) {
        updateState(.connecting)
        do {
            try mgr.connection.startVPNTunnel(options: proxy)
        } catch {
            if Self.isRunning(mgr.connection.status) {
                return // iOS started it already (on demand)
            }
            lastError = "Lỗi khởi động tunnel: \(error.localizedDescription)"
            updateState(.error)
        }
    }

    /// The proxy got a new IP: every connection through it is dead, and
    /// sessions the tunnel engine still holds for them only use memory
    /// (iOS kills the extension past 50 MB). The extension restarts its
    /// engine in place: the tunnel and the kill switch stay.
    private func restartEngine(_ mgr: NETunnelProviderManager) {
        guard let session = mgr.connection as? NETunnelProviderSession, session.status == .connected,
              let message = try? JSONSerialization.data(withJSONObject: ["restart_engine": "the proxy got a new IP"])
        else { return }
        try? session.sendProviderMessage(message) { _ in }
    }

    /// A running tunnel moves to a new proxy: stopped, then started on it
    /// (syncState). Meanwhile the kill switch holds all traffic. iOS may
    /// start it again first, on demand, which reads the new proxy too.
    private func restart(_ mgr: NETunnelProviderManager, proxy: [String: NSObject]) {
        restartWith = proxy
        restartID += 1
        let id = restartID
        mgr.connection.stopVPNTunnel()
        DispatchQueue.main.asyncAfter(deadline: .now() + 15) { [weak self] in
            // Should the stop never be seen, on demand starts it anyway.
            guard let self = self, self.restartID == id, self.restartWith != nil else { return }
            self.restartWith = nil
            self.syncState()
        }
    }

    /// Turns the VPN off for good: on demand first, or iOS would start it
    /// again at once.
    private func stopTunnel() {
        restartWith = nil
        withManager(create: false) { [weak self] mgr in
            guard let mgr = mgr, mgr.isOnDemandEnabled else {
                mgr?.connection.stopVPNTunnel()
                self?.updateState(.disconnected)
                return
            }
            mgr.isOnDemandEnabled = false
            mgr.saveToPreferences { [weak self] _ in
                DispatchQueue.main.async {
                    mgr.connection.stopVPNTunnel()
                    self?.updateState(.disconnected)
                }
            }
        }
    }

    private func updateState(_ newState: TunnelState) {
        let changed = state != newState
        state = newState
        if newState != .error {
            lastError = nil
        }
        if changed {
            onStateChange?(newState, exitIP)
            if newState == .connected {
                // Lets the backend know the phone's own IP, which it no
                // longer sees on the socket (through the proxy now).
                DispatchQueue.main.asyncAfter(deadline: .now() + 2) { [weak self] in
                    self?.askServerOutsideTunnel()
                }
            }
        }
    }

    // MARK: - The backend, outside the tunnel

    /// Since when the backend has been unreachable; nil while connected or
    /// when no connection is wanted. Set by StatusView (WebSocketManager).
    var serverLostSince: (() -> Date?)?
    /// How long the backend may be unreachable while the tunnel runs before
    /// it is asked outside the tunnel, and how often after.
    static let serverCheckSec: TimeInterval = 15
    private var serverCheckTimer: Timer?
    private var askingServer = false

    private func startServerChecks() {
        serverCheckTimer = Timer.scheduledTimer(withTimeInterval: Self.serverCheckSec, repeats: true) { [weak self] _ in
            guard let self = self, let since = self.serverLostSince?(),
                  Date().timeIntervalSince(since) >= Self.serverCheckSec else { return }
            self.askServerOutsideTunnel()
        }
    }

    /// Under the kill switch the app reaches the backend only through the
    /// proxy, so with the proxy dead it can no longer receive set_proxy. The
    /// VPN extension, whose own connections stay outside the tunnel, asks
    /// the backend which proxy to use now (GET /api/v1/device/proxy); a new
    /// one is applied as if set_proxy had come, and "none" turns the VPN off.
    func askServerOutsideTunnel() {
        guard !askingServer, let session = manager?.connection as? NETunnelProviderSession,
              Self.isRunning(session.status),
              var url = URLComponents(string: BackendConfig.url + "/api/v1/device/proxy") else { return }
        url.queryItems = [
            URLQueryItem(name: "device_id", value: DeviceIdentity.id),
            URLQueryItem(name: "token", value: BackendConfig.token),
        ]
        guard let target = url.url?.absoluteString,
              let message = try? JSONSerialization.data(withJSONObject: ["fetch": target]) else { return }
        askingServer = true
        do {
            try session.sendProviderMessage(message) { [weak self] reply in
                DispatchQueue.main.async {
                    self?.askingServer = false
                    self?.serverAnswered(reply)
                }
            }
        } catch {
            askingServer = false
        }
    }

    private func serverAnswered(_ reply: Data?) {
        // 204: the phone's proxy does not work now and none other is
        // assigned: keep the tunnel and the kill switch as they are.
        guard let reply = reply,
              let answer = try? JSONSerialization.jsonObject(with: reply) as? [String: Any],
              answer["status"] as? Int == 200,
              let body = (answer["body"] as? String)?.data(using: .utf8),
              let config = try? JSONDecoder().decode(ProxyConfig.self, from: body) else { return }
        if config.enabled,
           let saved = (manager?.protocolConfiguration as? NETunnelProviderProtocol)?.providerConfiguration,
           NSDictionary(dictionary: saved).isEqual(to: Self.proxySettings(config)) {
            // The proxy in use; with a new IP since, its engine restarts.
            if (config.rotatedAt ?? 0) > (savedConfig()?.rotatedAt ?? 0) {
                apply(config)
            }
            return
        }
        apply(config)
    }

    // MARK: - Exit IP verification

    func verifyExitIP(completion: @escaping (String?) -> Void) {
        guard state == .connected else {
            completion(nil)
            return
        }
        let url = URL(string: "https://api.ipify.org?format=json")!
        URLSession.shared.dataTask(with: url) { [weak self] data, _, error in
            guard let data = data, error == nil else {
                DispatchQueue.main.async { completion(nil) }
                return
            }
            struct IPResponse: Decodable { let ip: String }
            let ip = (try? JSONDecoder().decode(IPResponse.self, from: data))?.ip
            DispatchQueue.main.async {
                self?.exitIP = ip
                completion(ip)
            }
        }.resume()
    }
}
