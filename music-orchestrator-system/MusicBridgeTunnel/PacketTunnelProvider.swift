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

    /// Set while hev runs; cleared before hev is asked to quit (stopTunnel,
    /// restartEngine), so the engine thread can tell a requested stop from a
    /// failure.
    private let running = NSLock()
    private var _engineRunning = false
    private var engineRunning: Bool {
        get { running.lock(); defer { running.unlock() }; return _engineRunning }
        set { running.lock(); _engineRunning = newValue; running.unlock() }
    }
    private let engineDone = DispatchSemaphore(value: 0)

    /// Stopping and restarting hev happen here, one at a time; the fields
    /// below belong to it.
    private let engineQueue = DispatchQueue(label: "com.musicbridge.tunnel.engine")
    private var engineConfigText: String?
    private var tunnelFD: Int32 = -1
    private var stopRequested = false
    private var memoryTimer: DispatchSourceTimer?
    private var lastEngineRestart = Date.distantPast
    private var lastMemoryRestart = Date.distantPast
    private var lastMemoryLog = Date.distantPast

    /// iOS kills a packet tunnel extension that uses more than 50 MB, and
    /// the kill switch then holds all traffic until the tunnel is started
    /// again. Before that, hev is restarted in place: its sessions and their
    /// memory go, the tunnel and the kill switch stay. Open connections drop
    /// once (apps connect again at once). Checked every memoryCheckSec.
    private static let memoryCheckSec = 5
    /// Restart when iOS would kill the extension within this much more.
    private static let restartBelowLeftMB = 12.0
    /// When iOS does not say how much is left: restart above this.
    private static let restartAboveMB = 38.0
    /// At most one restart for memory per this many seconds.
    private static let memoryRestartCooldown: TimeInterval = 60
    /// Short of memory again this soon after a restart for memory: the
    /// restart did not help, the tunnel ends instead (a fresh process).
    private static let memoryRestartUseless: TimeInterval = 300
    /// How often the memory use goes to the system log (kept, unlike hev's
    /// info lines), to see how it grows.
    private static let memoryLogEvery: TimeInterval = 600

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
        let config = Self.engineConfig(proxyIP: proxyIP, port: port,
                                       username: username, password: password)
        engineQueue.sync {
            engineConfigText = config
            tunnelFD = fd
            stopRequested = false
            startEngine(config: config, fd: fd)
            startMemoryWatch()
        }
    }

    override func stopTunnel(with reason: NEProviderStopReason) async {
        logger.info("Stopping tunnel: \(String(describing: reason), privacy: .public)")
        // Let hev close its sessions before the extension goes away.
        await withCheckedContinuation { (finished: CheckedContinuation<Void, Never>) in
            engineQueue.async {
                self.stopRequested = true
                self.memoryTimer?.cancel()
                self.memoryTimer = nil
                _ = self.stopEngine()
                finished.resume()
            }
        }
    }

    /// {"fetch": url}: a GET from here, outside the tunnel. Under the kill
    /// switch the app reaches the backend only through the proxy; with the
    /// proxy dead it asks the backend this way which proxy to use now
    /// (GET /api/v1/device/proxy). Answers {"status": code, "body": text},
    /// status 0 when there was no answer.
    /// {"restart_engine": why}: restart hev in place (the proxy got a new
    /// IP: its sessions are dead anyway). Answers once it runs again.
    /// Anything else: the engine's stats and memory use.
    override func handleAppMessage(_ messageData: Data) async -> Data? {
        let request = try? JSONSerialization.jsonObject(with: messageData) as? [String: Any]
        if let target = request?["fetch"] as? String, let url = URL(string: target) {
            return await Self.fetchOutsideTunnel(url)
        }
        if let why = request?["restart_engine"] as? String {
            await withCheckedContinuation { (finished: CheckedContinuation<Void, Never>) in
                engineQueue.async {
                    self.restartEngine(reason: why)
                    finished.resume()
                }
            }
        }
        let isRunning = engineRunning
        var tx = 0, txBytes = 0, rx = 0, rxBytes = 0
        if isRunning { hev_socks5_tunnel_stats(&tx, &txBytes, &rx, &rxBytes) }
        let stats: [String: Any] = ["running": isRunning ? 1 : 0,
                                    "tx_packets": tx, "tx_bytes": txBytes,
                                    "rx_packets": rx, "rx_bytes": rxBytes,
                                    "memory_mb": Self.footprintMB()]
        return try? JSONSerialization.data(withJSONObject: stats)
    }

    // MARK: - Engine restarts and memory

    /// Asks hev to quit and waits for it (3 s at most). False if it did not
    /// stop. On engineQueue.
    private func stopEngine() -> Bool {
        guard engineRunning else { return true }
        engineRunning = false
        hev_socks5_tunnel_quit()
        return engineDone.wait(timeout: .now() + 3) == .success
    }

    /// Restarts hev on the same tunnel interface: every session ends and its
    /// memory is freed; the tunnel, its routes and the kill switch stay.
    /// hev never closes an interface it was given. On engineQueue.
    private func restartEngine(reason: String) {
        guard !stopRequested, engineRunning, let config = engineConfigText, tunnelFD >= 0 else { return }
        lastEngineRestart = Date()
        let before = Self.footprintMB()
        guard stopEngine() else {
            // A fresh extension process instead: the app starts the tunnel
            // again (the kill switch holds traffic meanwhile).
            logger.error("hev-socks5-tunnel did not stop for a restart (\(reason, privacy: .public)): ending the tunnel")
            cancelTunnelWithError(NEVPNError(.connectionFailed))
            return
        }
        startEngine(config: config, fd: tunnelFD)
        let line = String(format: "Restarted hev-socks5-tunnel (%@): memory %.1f MB before, %.1f MB after",
                          reason, before, Self.footprintMB())
        logger.notice("\(line, privacy: .public)")
    }

    private func startMemoryWatch() {
        memoryTimer?.cancel()
        let timer = DispatchSource.makeTimerSource(queue: engineQueue)
        timer.schedule(deadline: .now() + .seconds(Self.memoryCheckSec),
                       repeating: .seconds(Self.memoryCheckSec))
        timer.setEventHandler { [weak self] in self?.checkMemory() }
        timer.resume()
        memoryTimer = timer
    }

    /// On engineQueue.
    private func checkMemory() {
        guard engineRunning, !stopRequested else { return }
        let used = Self.footprintMB()
        // What iOS still allows before it kills the extension; 0 if unknown.
        let leftBytes = os_proc_available_memory()
        let left = leftBytes > 0 ? Double(leftBytes) / 1_048_576 : nil
        let now = Date()
        if now.timeIntervalSince(lastMemoryLog) >= Self.memoryLogEvery {
            lastMemoryLog = now
            let line = String(format: "Memory: %.1f MB used, %@ left", used,
                              left.map { String(format: "%.1f MB", $0) } ?? "unknown")
            logger.notice("\(line, privacy: .public)")
        }
        let high = left.map { $0 < Self.restartBelowLeftMB } ?? (used > Self.restartAboveMB)
        guard high, now.timeIntervalSince(lastEngineRestart) >= Self.memoryRestartCooldown else { return }
        let reason = String(format: "memory %.1f MB used, %@ left", used,
                            left.map { String(format: "%.1f MB", $0) } ?? "unknown")
        if now.timeIntervalSince(lastMemoryRestart) < Self.memoryRestartUseless {
            // The last restart did not free enough (the allocator may keep
            // what hev freed): a fresh extension process does. The app
            // starts the tunnel again; the kill switch holds traffic.
            logger.error("Restarting hev did not free enough (\(reason, privacy: .public)): ending the tunnel")
            stopRequested = true
            cancelTunnelWithError(NEVPNError(.connectionFailed))
            return
        }
        lastMemoryRestart = now
        restartEngine(reason: reason)
    }

    /// The extension's memory use as iOS counts it against the limit, in MB.
    private static func footprintMB() -> Double {
        var info = task_vm_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<integer_t>.size)
        let result = withUnsafeMutablePointer(to: &info) {
            $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count)
            }
        }
        return result == KERN_SUCCESS ? Double(info.phys_footprint) / 1_048_576 : 0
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

    /// Memory settings are hev's README advice for iOS ("Low memory usage"),
    /// where a packet tunnel extension is killed past 50 MB: a 4 KB TCP
    /// buffer, and a task stack of 20 KB plus that buffer, per session.
    /// (5.4 and older had a 16 KB buffer and a 36 KB stack, and were killed
    /// after about an hour.) udp-address: UDP goes to the proxy's own
    /// address, keeping the relay port it names. Many proxies answer UDP
    /// ASSOCIATE with 0.0.0.0 or an internal address, where datagrams would
    /// be lost.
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
          task-stack-size: 24576
          tcp-buffer-size: 4096
          max-session-count: 512
          connect-timeout: 10000
          log-file: stderr
          log-level: info
        """
        return config
    }

    /// hev logs to stderr, which an extension throws away: send it to the
    /// system log instead (category "hev"), where `log show` or Console can
    /// read how each connection through the proxy went. iOS keeps info lines
    /// only a few minutes; errors, warnings and the proxy refusing a
    /// connection (isRefusal) stay as long as the rest of the log.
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
                    if line.contains("] [E] ") || line.contains("] [W] ") || PacketTunnelProvider.isRefusal(line) {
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

    /// "… socks5 client res.rep N" with N other than 0 (granted) and 7
    /// (command not supported: how a proxy without UDP answers every UDP
    /// flow, many a minute): the proxy refused a connection.
    private static func isRefusal(_ line: String) -> Bool {
        guard let mark = line.range(of: "res.rep ") else { return false }
        let code = line[mark.upperBound...].prefix(while: { $0.isNumber })
        return !code.isEmpty && code != "0" && code != "7"
    }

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
            // Whether it was asked to stop is read before done is signalled:
            // a restart waiting on done sets engineRunning again at once.
            var failed = false
            if let self {
                self.running.lock()
                failed = self._engineRunning
                self._engineRunning = false
                self.running.unlock()
            }
            done.signal()
            guard failed, let self else { return }
            // hev only returns on its own when it failed to start or the
            // tunnel interface broke: end the tunnel so the app sees it.
            logger.error("hev-socks5-tunnel exited (\(result))")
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

/// Its state is guarded: engineRunning by a lock, the rest by engineQueue.
extension PacketTunnelProvider: @unchecked Sendable {}
