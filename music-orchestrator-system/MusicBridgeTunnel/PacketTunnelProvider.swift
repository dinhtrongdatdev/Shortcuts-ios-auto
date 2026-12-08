import NetworkExtension
import os.log

class PacketTunnelProvider: NEPacketTunnelProvider {
    private let logger = Logger(subsystem: "com.musicbridge.tunnel", category: "PacketTunnel")

    override func startTunnel(options: [String: NSObject]? = nil) async throws {
        logger.info("Starting SOCKS5 tunnel")

        let host = options?["host"] as? String ?? ""
        let port = (options?["port"] as? NSNumber)?.intValue ?? 0
        let username = options?["username"] as? String ?? ""
        let password = options?["password"] as? String ?? ""

        guard !host.isEmpty, port > 0 else {
            logger.error("Missing proxy host or port")
            throw NEVPNError(.configurationInvalid)
        }

        // Virtual interface: 198.18.0.1 — a documentation/benchmark range
        // that nothing on the local network uses.
        let settings = NEPacketTunnelNetworkSettings(tunnelRemoteAddress: host)
        let ipv4 = NEIPv4Settings(addresses: ["198.18.0.1"], subnetMasks: ["255.254.0.0"])

        // Route everything except local networks through the tunnel.
        ipv4.includedRoutes = [NEIPv4Route.default()]
        var excluded = [
            NEIPv4Route(destinationAddress: "10.0.0.0", subnetMask: "255.0.0.0"),
            NEIPv4Route(destinationAddress: "172.16.0.0", subnetMask: "255.240.0.0"),
            NEIPv4Route(destinationAddress: "192.168.0.0", subnetMask: "255.255.0.0"),
            NEIPv4Route(destinationAddress: "127.0.0.0", subnetMask: "255.0.0.0"),
            // The proxy server itself must bypass the tunnel.
            NEIPv4Route(destinationAddress: host, subnetMask: "255.255.255.255"),
        ]
        // The backend control channel (app↔BE) must stay on the native
        // network, never through the proxy. The app resolves the backend
        // and passes its IPs here.
        let excludeIPs = (options?["excludeIPs"] as? String ?? "")
            .split(separator: ",")
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
        for ip in excludeIPs {
            excluded.append(NEIPv4Route(destinationAddress: ip, subnetMask: "255.255.255.255"))
        }
        logger.info("Excluding backend IPs from tunnel: \(excludeIPs.joined(separator: ", "))")
        ipv4.excludedRoutes = excluded
        settings.ipv4Settings = ipv4

        let dns = NEDNSSettings(servers: ["1.1.1.1", "8.8.8.8"])
        settings.dnsSettings = dns

        try await setTunnelNetworkSettings(settings)

        logger.info("Tunnel network settings applied, connecting to \(host):\(port)")

        // Start the SOCKS5 tunnel process (hev-socks5-tunnel).
        // The C library is started here with the proxy config. The actual
        // hev-socks5-tunnel integration reads packets from the TUN fd and
        // forwards them through the SOCKS5 proxy.
        startSOCKS5Tunnel(host: host, port: port, username: username, password: password)
    }

    override func stopTunnel(with reason: NEProviderStopReason) async {
        logger.info("Stopping SOCKS5 tunnel: \(String(describing: reason))")
        stopSOCKS5Tunnel()
    }

    override func handleAppMessage(_ messageData: Data) async -> Data? {
        // The app can send messages to query tunnel status.
        return "ok".data(using: .utf8)
    }

    // MARK: - hev-socks5-tunnel bridge

    private func startSOCKS5Tunnel(host: String, port: Int, username: String, password: String) {
        // Write the hev-socks5-tunnel config to a temp file and start it.
        // The config format matches hev-socks5-tunnel's YAML config.
        let config = """
        tunnel:
          mtu: 8500
        socks5:
          address: '\(host)'
          port: \(port)
          udp: 'udp'
        \(username.isEmpty ? "" : """
          username: '\(username)'
          password: '\(password)'
        """)
        """

        let configPath = NSTemporaryDirectory() + "hev-socks5-tunnel.yml"
        try? config.write(toFile: configPath, atomically: true, encoding: .utf8)

        // The actual call to hev_socks5_tunnel_main(configPath) would go
        // here. This requires the hev-socks5-tunnel C library to be linked
        // into the tunnel extension target. The library reads packets from
        // the TUN file descriptor (packetFlow.fileDescriptor on older APIs,
        // or packets read via packetFlow.readPackets on newer ones) and
        // tunnels them through the SOCKS5 proxy.
        //
        // For now, the tunnel provider sets up the routing and config.
        // Link hev-socks5-tunnel and call hev_socks5_tunnel_main() to
        // complete the packet forwarding.
        logger.info("SOCKS5 config written to \(configPath)")
    }

    private func stopSOCKS5Tunnel() {
        // hev_socks5_tunnel_quit() would be called here.
    }
}
