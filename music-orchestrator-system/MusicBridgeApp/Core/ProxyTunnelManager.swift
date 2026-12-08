import Foundation
import NetworkExtension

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
                self.manager = managers?.first
                self.observeStatus()
            }
        }
    }

    private func ensureManager(completion: @escaping (NETunnelProviderManager?) -> Void) {
        if let m = manager {
            completion(m)
            return
        }
        let m = NETunnelProviderManager()
        let proto = NETunnelProviderProtocol()
        // Derive from the app's own bundle ID so team-scoped builds
        // (com.musicbridge.<team>.MusicBridgeApp) find their own extension.
        let appID = Bundle.main.bundleIdentifier ?? "com.musicbridge.MusicBridgeApp"
        proto.providerBundleIdentifier = appID + ".tunnel"
        proto.serverAddress = "SOCKS5 Proxy"
        m.protocolConfiguration = proto
        m.localizedDescription = "MusicBridge Proxy"
        m.isEnabled = true

        m.saveToPreferences { [weak self] error in
            DispatchQueue.main.async {
                guard let self = self else { return }
                if let error = error {
                    self.lastError = "Lỗi lưu VPN config: \(error.localizedDescription)"
                    self.updateState(.error)
                    completion(nil)
                    return
                }
                m.loadFromPreferences { _ in
                    DispatchQueue.main.async {
                        self.manager = m
                        self.observeStatus()
                        completion(m)
                    }
                }
            }
        }
    }

    private func observeStatus() {
        if let obs = statusObserver {
            NotificationCenter.default.removeObserver(obs)
        }
        guard let mgr = manager else { return }
        statusObserver = NotificationCenter.default.addObserver(
            forName: .NEVPNStatusDidChange,
            object: mgr.connection,
            queue: .main
        ) { [weak self] _ in
            self?.syncState()
        }
        syncState()
    }

    private func syncState() {
        guard let mgr = manager else {
            updateState(.disconnected)
            return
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
        updateState(.connecting)
        // Resolve the backend on the native network (before the tunnel is up)
        // so the tunnel can exclude it. getaddrinfo blocks, so do it off-main.
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let excludeIPs = Self.resolveBackendIPs()
            DispatchQueue.main.async {
                self?.startVPN(config, excludeIPs: excludeIPs)
            }
        }
    }

    private func startVPN(_ config: ProxyConfig, excludeIPs: [String]) {
        ensureManager { [weak self] mgr in
            guard let self = self, let mgr = mgr else { return }
            do {
                var options: [String: NSObject] = [
                    "host": (config.host ?? "") as NSString,
                    "port": NSNumber(value: config.port ?? 0),
                    "username": (config.username ?? "") as NSString,
                    "password": (config.password ?? "") as NSString,
                ]
                // The app↔backend control channel must stay on the native
                // network: if it went through the proxy, a dead proxy would
                // also kill the channel that carries the "disable proxy"
                // command, leaving the device stuck.
                if !excludeIPs.isEmpty {
                    options["excludeIPs"] = excludeIPs.joined(separator: ",") as NSString
                }
                try mgr.connection.startVPNTunnel(options: options)
            } catch {
                self.lastError = "Lỗi khởi động tunnel: \(error.localizedDescription)"
                self.updateState(.error)
            }
        }
    }

    // MARK: - Backend exclusion

    private static func resolveBackendIPs() -> [String] {
        guard let host = URL(string: BackendConfig.url)?.host, !host.isEmpty else { return [] }
        return resolveIPv4(host)
    }

    /// IPv4 addresses for `host` via the native resolver, or [] on failure.
    static func resolveIPv4(_ host: String) -> [String] {
        var hints = addrinfo()
        hints.ai_family = AF_INET
        hints.ai_socktype = SOCK_STREAM
        var result: UnsafeMutablePointer<addrinfo>?
        guard getaddrinfo(host, nil, &hints, &result) == 0 else { return [] }
        defer { freeaddrinfo(result) }
        var ips: [String] = []
        var node = result
        while let n = node {
            if n.pointee.ai_family == AF_INET, let sa = n.pointee.ai_addr {
                var buf = [CChar](repeating: 0, count: Int(INET_ADDRSTRLEN))
                sa.withMemoryRebound(to: sockaddr_in.self, capacity: 1) { sin in
                    var addr = sin.pointee.sin_addr
                    _ = inet_ntop(AF_INET, &addr, &buf, socklen_t(INET_ADDRSTRLEN))
                }
                let ip = String(cString: buf)
                if !ip.isEmpty, !ips.contains(ip) { ips.append(ip) }
            }
            node = n.pointee.ai_next
        }
        return ips
    }

    private func stopTunnel() {
        manager?.connection.stopVPNTunnel()
        updateState(.disconnected)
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
