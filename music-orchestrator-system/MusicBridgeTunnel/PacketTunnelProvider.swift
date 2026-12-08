import Darwin
import HevSocks5Tunnel
import NetworkExtension
import os.log

/// Sends all of the iPhone's traffic through the SOCKS5 proxy the backend
/// assigned to it, using hev-socks5-tunnel (Vendor/HevSocks5Tunnel) as the
/// tun2socks engine. The app turns on the kill switch (includeAllNetworks,
/// ProxyTunnelManager): everything but local networks goes through the
/// tunnel, the backend link and DNS included, and nothing leaves natively
/// while the tunnel is down. This extension's own connections, hev's to the
/// proxy, are never sent into its tunnel.
class PacketTunnelProvider: NEPacketTunnelProvider {
    private let logger = Logger(subsystem: "com.musicbridge.tunnel", category: "PacketTunnel")

    /// hev's own copy of the MTU must match the interface's. iOS refuses
    /// hev's usual 8500 on the interface ("failed to set the MTU").
    private static let mtu = 1500
    private static let tunnelIPv4 = "198.18.0.1"
    /// DNS over HTTPS. iOS sends the tunnel's DNS queries through the tunnel
    /// whatever the routes say, and plain DNS is UDP, which many proxies do
    /// not relay: Safari then waits on every name. DoH needs only TCP.
    private static let dnsServers = ["1.1.1.1", "1.0.0.1"]
    private static let dnsURL = URL(string: "https://cloudflare-dns.com/dns-query")

    /// Set while hev runs; cleared by stopTunnel before it asks hev to quit,
    /// so the engine thread can tell a requested stop from a failure.
    private let running = NSLock()
    private var _engineRunning = false
    private var engineRunning: Bool {
        get { running.lock(); defer { running.unlock() }; return _engineRunning }
        set { running.lock(); _engineRunning = newValue; running.unlock() }
    }
    private let engineDone = DispatchSemaphore(value: 0)

    override func startTunnel(options: [String: NSObject]? = nil) async throws {
        // The app saves the proxy in providerConfiguration before it starts
        // the tunnel, and passes it in options too. iOS starting the tunnel by
        // itself (on demand: after a failure, a network change, a reboot)
        // passes no options. Options only for a configuration saved by an app
        // before 5.1.
        var proxy: [String: Any] = (protocolConfiguration as? NETunnelProviderProtocol)?.providerConfiguration ?? [:]
        if proxy["host"] == nil, let options = options {
            proxy = options
        }
        let host = (proxy["host"] as? String ?? "").trimmingCharacters(in: .whitespaces)
        let port = (proxy["port"] as? NSNumber)?.intValue ?? 0
        let username = proxy["username"] as? String ?? ""
        let password = proxy["password"] as? String ?? ""

        guard !host.isEmpty, port > 0, port < 65536 else {
            logger.error("Missing proxy host or port")
            throw NEVPNError(.configurationInvalid)
        }
        // The proxy may be given by name. Resolve it here, before the tunnel
        // owns the routes, and use the address both for the route that keeps
        // the proxy off the tunnel and for hev.
        guard let proxyIP = Self.resolve(host).first(where: { !$0.contains(":") }) else {
            logger.error("Cannot resolve proxy host \(host, privacy: .public)")
            throw NEVPNError(.configurationInvalid)
        }

        let killSwitch = protocolConfiguration.includeAllNetworks
        logger.info("Starting tunnel via \(host, privacy: .public) (\(proxyIP, privacy: .public)):\(port), auth: \(username.isEmpty ? "none" : "user/pass", privacy: .public), kill switch: \(killSwitch ? "on" : "off", privacy: .public), \(options == nil ? "on demand" : "by the app", privacy: .public)")

        try await setTunnelNetworkSettings(Self.networkSettings(proxyIP: proxyIP))

        guard let fd = Self.tunnelFileDescriptor() else {
            logger.error("Tunnel interface not found")
            throw NEVPNError(.connectionFailed)
        }
        startEngine(config: Self.engineConfig(proxyIP: proxyIP, port: port,
                                              username: username, password: password),
                    fd: fd)
    }

    override func stopTunnel(with reason: NEProviderStopReason) async {
        logger.info("Stopping tunnel: \(String(describing: reason), privacy: .public)")
        guard engineRunning else { return }
        engineRunning = false
        hev_socks5_tunnel_quit()
        // Let hev close its sessions before the extension goes away.
        let done = engineDone
        await withCheckedContinuation { (finished: CheckedContinuation<Void, Never>) in
            DispatchQueue.global().async {
                _ = done.wait(timeout: .now() + 3)
                finished.resume()
            }
        }
    }

    /// {"fetch": url}: a GET from here, outside the tunnel. Under the kill
    /// switch the app reaches the backend only through the proxy; with the
    /// proxy dead it asks the backend this way which proxy to use now
    /// (GET /api/v1/device/proxy). Answers {"status": code, "body": text},
    /// status 0 when there was no answer. Anything else: the engine's stats.
    override func handleAppMessage(_ messageData: Data) async -> Data? {
        if let request = try? JSONSerialization.jsonObject(with: messageData) as? [String: Any],
           let target = request["fetch"] as? String, let url = URL(string: target) {
            return await Self.fetchOutsideTunnel(url)
        }
        let isRunning = engineRunning
        var tx = 0, txBytes = 0, rx = 0, rxBytes = 0
        if isRunning { hev_socks5_tunnel_stats(&tx, &txBytes, &rx, &rxBytes) }
        let stats = ["running": isRunning ? 1 : 0,
                     "tx_packets": tx, "tx_bytes": txBytes,
                     "rx_packets": rx, "rx_bytes": rxBytes]
        return try? JSONSerialization.data(withJSONObject: stats)
    }

    /// Connections this extension makes never enter its own tunnel, kill
    /// switch or not: this leaves from the iPhone's own IP.
    private static let directSession: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 10
        config.timeoutIntervalForResource = 15
        config.waitsForConnectivity = false
        return URLSession(configuration: config)
    }()

    private static func fetchOutsideTunnel(_ url: URL) async -> Data? {
        var status = 0
        var body = ""
        do {
            let (data, response) = try await directSession.data(from: url)
            status = (response as? HTTPURLResponse)?.statusCode ?? 0
            body = String(decoding: data.prefix(64 * 1024), as: UTF8.self)
        } catch {
            body = error.localizedDescription
        }
        return try? JSONSerialization.data(withJSONObject: ["status": status, "body": body])
    }

    // MARK: - Routes

    /// Under the kill switch iOS ignores the excluded routes below but for
    /// local networks (excludeLocalNetworks); they keep the same traffic
    /// native should the kill switch be off. Nothing else is kept native:
    /// not DNS, not the backend.
    private static func networkSettings(proxyIP: String) -> NEPacketTunnelNetworkSettings {
        let settings = NEPacketTunnelNetworkSettings(tunnelRemoteAddress: proxyIP)
        settings.mtu = NSNumber(value: mtu)

        // IPv4 only. With IPv6 settings, iOS believes IPv6 works and apps
        // prefer it, but hev completes the TCP handshake itself before the
        // proxy connects: a proxy that cannot reach IPv6 leaves those
        // connections hanging instead of letting the app fall back to IPv4.
        // On a network that has IPv6, IPv6 traffic therefore bypasses the
        // proxy; the fleet's Wi-Fi has none.
        let ipv4 = NEIPv4Settings(addresses: [tunnelIPv4], subnetMasks: ["255.255.255.0"])
        ipv4.includedRoutes = [NEIPv4Route.default()]
        ipv4.excludedRoutes = [
            NEIPv4Route(destinationAddress: "10.0.0.0", subnetMask: "255.0.0.0"),
            NEIPv4Route(destinationAddress: "172.16.0.0", subnetMask: "255.240.0.0"),
            NEIPv4Route(destinationAddress: "192.168.0.0", subnetMask: "255.255.0.0"),
            // No 127/8: loopback never reaches the tunnel, and iOS rejects
            // the route ("Destination address is loopback").
            NEIPv4Route(destinationAddress: "169.254.0.0", subnetMask: "255.255.0.0"),
            NEIPv4Route(destinationAddress: proxyIP, subnetMask: "255.255.255.255"),
        ]
        settings.ipv4Settings = ipv4

        let dns = NEDNSOverHTTPSSettings(servers: dnsServers)
        dns.serverURL = dnsURL
        settings.dnsSettings = dns
        return settings
    }

    // MARK: - hev-socks5-tunnel

    /// Memory settings follow hev's advice for iOS: a packet tunnel
    /// extension is killed past ~50 MB. udp-address: UDP goes to the proxy's
    /// own address, keeping the relay port it names. Many proxies answer
    /// UDP ASSOCIATE with 0.0.0.0 or an internal address, where datagrams
    /// would be lost.
    private static func engineConfig(proxyIP: String, port: Int, username: String, password: String) -> String {
        var config = """
        tunnel:
          mtu: \(mtu)
          ipv4: \(tunnelIPv4)
        socks5:
          address: \(proxyIP)
          port: \(port)
          udp: 'udp'
          udp-address: \(proxyIP)

        """
        if !username.isEmpty {
            config += """
              username: \(yamlQuoted(username))
              password: \(yamlQuoted(password))

            """
        }
        config += """
        misc:
          task-stack-size: 36864
          tcp-buffer-size: 16384
          max-session-count: 512
          connect-timeout: 10000
          log-file: stderr
          log-level: info
        """
        return config
    }

    /// hev logs to stderr, which an extension throws away: send it to the
    /// system log instead (category "hev"), where `log show` or Console can
    /// read how each connection through the proxy went.
    private static let engineLogForwarding: Void = {
        let logger = Logger(subsystem: "com.musicbridge.tunnel", category: "hev")
        var fds: [Int32] = [0, 0]
        guard pipe(&fds) == 0 else { return }
        dup2(fds[1], STDERR_FILENO)
        close(fds[1])
        let reader = FileHandle(fileDescriptor: fds[0], closeOnDealloc: true)
        let thread = Thread {
            var pending = Data()
            while true {
                let chunk = reader.availableData
                if chunk.isEmpty { return }
                pending.append(chunk)
                while let newline = pending.firstIndex(of: 0x0A) {
                    let line = String(decoding: pending[pending.startIndex..<newline], as: UTF8.self)
                    pending.removeSubrange(pending.startIndex...newline)
                    if line.contains("] [E] ") || line.contains("] [W] ") {
                        logger.error("\(line, privacy: .public)")
                    } else {
                        logger.info("\(line, privacy: .public)")
                    }
                }
            }
        }
        thread.name = "hev-log"
        thread.start()
    }()

    private static func yamlQuoted(_ s: String) -> String {
        "'" + s.replacingOccurrences(of: "'", with: "''") + "'"
    }

    private func startEngine(config: String, fd: Int32) {
        _ = Self.engineLogForwarding
        let logger = self.logger
        let done = engineDone
        let thread = Thread { [weak self] in
            let bytes = Array(config.utf8)
            let result = hev_socks5_tunnel_main_from_str(bytes, UInt32(bytes.count), fd)
            done.signal()
            guard let self, self.engineRunning else { return }
            // hev only returns on its own when it failed to start or the
            // tunnel interface broke: end the tunnel so the app sees it.
            logger.error("hev-socks5-tunnel exited (\(result))")
            self.engineRunning = false
            self.cancelTunnelWithError(NEVPNError(.connectionFailed))
        }
        thread.name = "hev-socks5-tunnel"
        thread.qualityOfService = .userInitiated
        engineRunning = true
        thread.start()
        logger.info("hev-socks5-tunnel started on fd \(fd)")
    }

    /// The utun socket NetworkExtension opened for this tunnel. Not exposed
    /// by the API, so look for the control socket named utunN.
    private static func tunnelFileDescriptor() -> Int32? {
        var name = [CChar](repeating: 0, count: 16) // IFNAMSIZ
        for fd: Int32 in 0...1024 {
            var len = socklen_t(name.count)
            // SYSPROTO_CONTROL = 2, UTUN_OPT_IFNAME = 2 (sys/kern_control.h,
            // net/if_utun.h: not in the iOS SDK).
            if getsockopt(fd, 2, 2, &name, &len) == 0, String(cString: name).hasPrefix("utun") {
                return fd
            }
        }
        return nil
    }

    // MARK: - Name resolution

    /// IPv4 and IPv6 addresses for `host` (an address resolves to itself).
    private static func resolve(_ host: String) -> [String] {
        var hints = addrinfo()
        hints.ai_family = AF_UNSPEC
        hints.ai_socktype = SOCK_STREAM
        var result: UnsafeMutablePointer<addrinfo>?
        guard getaddrinfo(host, nil, &hints, &result) == 0 else { return [] }
        defer { freeaddrinfo(result) }
        var ips: [String] = []
        var node = result
        while let n = node {
            var buf = [CChar](repeating: 0, count: Int(NI_MAXHOST))
            if getnameinfo(n.pointee.ai_addr, n.pointee.ai_addrlen, &buf, socklen_t(buf.count),
                           nil, 0, NI_NUMERICHOST) == 0 {
                let ip = String(cString: buf)
                if !ips.contains(ip) { ips.append(ip) }
            }
            node = n.pointee.ai_next
        }
        return ips
    }
}
