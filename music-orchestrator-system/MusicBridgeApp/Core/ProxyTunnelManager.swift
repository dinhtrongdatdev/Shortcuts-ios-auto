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
/// - iOS ignores the tunnel's excluded routes then, so the app's link to the
///   backend goes through the proxy too: a dead proxy takes the phone offline
///   until the proxy works again (the backend holds it and alerts either way).
///   Local networks stay native (excludeLocalNetworks), so a backend on the
///   LAN stays reachable. To rescue a phone stuck on a dead proxy, assign a
///   working proxy on the dashboard, then turn the VPN off in Settings: the
///   app reconnects and starts the VPN on the new proxy.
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
    private var statusObserver: NSObjectProtocol?
    private weak var observedConnection: NEVPNConnection?
    /// A new proxy for a tunnel that was running: it is being stopped, and
    /// starts again on this proxy once down.
    private var restartWith: [String: NSObject]?
    private var restartID = 0

    static let vpnName = "MusicBridge Proxy"

    /// App Group shared between the app and the tunnel extension.
    static let appGroupID = "group.com.musicbridge.shared"
    static let configKey = "proxy_config"

    var isActive: Bool { state == .connected }

    var onStateChange: ((TunnelState, String?) -> Void)?

    init() {
        loadManager()
    }

    deinit {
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
                self.manager = self.manager ?? managers?.first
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
            m.loadFromPreferences { [weak self] _ in
                DispatchQueue.main.async {
                    self?.observeStatus()
                    body(m)
                }
            }
            return
        }
        NETunnelProviderManager.loadAllFromPreferences { [weak self] managers, _ in
            DispatchQueue.main.async {
                guard let self = self else { return }
                if let m = self.manager ?? managers?.first {
                    self.manager = m
                    self.observeStatus()
                    body(m)
                } else if create {
                    let m = NETunnelProviderManager()
                    self.manager = m
                    body(m)
                } else {
                    body(nil)
                }
            }
        }
    }

    /// Puts the proxy and the kill switch on mgr. True when anything changed,
    /// to be saved.
    private static func configure(_ mgr: NETunnelProviderManager, proxy: [String: NSObject]) -> Bool {
        var changed = false
        let proto: NETunnelProviderProtocol
        if let p = mgr.protocolConfiguration as? NETunnelProviderProtocol {
            proto = p
        } else {
            proto = NETunnelProviderProtocol()
            mgr.protocolConfiguration = proto
            changed = true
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
            updateState(.connected)
        case .connecting, .reasserting:
            updateState(.connecting)
        case .disconnecting, .disconnected, .invalid:
            if state == .connecting || state == .connected {
                updateState(.disconnected)
            }
        @unknown default:
            break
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
        if let data = try? JSONEncoder().encode(config) {
            defaults.set(data, forKey: Self.configKey)
        }
        exitIP = config.exitIP
        startTunnel(config)
    }

    func clear() {
        if let defaults = UserDefaults(suiteName: Self.appGroupID) {
            defaults.removeObject(forKey: Self.configKey)
        }
        stopTunnel()
        exitIP = nil
    }

    // MARK: - Start / stop

    private func startTunnel(_ config: ProxyConfig) {
        let proxy: [String: NSObject] = [
            "host": (config.host ?? "") as NSString,
            "port": NSNumber(value: config.port ?? 0),
            "username": (config.username ?? "") as NSString,
            "password": (config.password ?? "") as NSString,
        ]
        withManager(create: true) { [weak self] mgr in
            guard let self = self, let mgr = mgr else { return }
            let status = mgr.connection.status
            // Up, or on its way down: a new proxy restarts it.
            let running = Self.isRunning(status) || status == .disconnecting || self.restartWith != nil
            let changed = Self.configure(mgr, proxy: proxy)
            // .invalid: never saved, or removed in Settings.
            guard changed || status == .invalid else {
                if running {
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
                        self.lastError = "Lỗi lưu VPN config: \(error.localizedDescription)"
                        self.updateState(.error)
                        return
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
        }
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
