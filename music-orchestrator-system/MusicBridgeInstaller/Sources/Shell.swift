import Foundation

/// What a command printed and how it ended.
struct ShellResult {
    var status: Int32
    var out: String
    var err: String
    var timedOut = false

    var ok: Bool { status == 0 && !timedOut }

    /// The last lines of stderr, else of stdout: enough to say what failed.
    func tail(_ n: Int = 8) -> String {
        let text = err.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? out : err
        let lines = text.split(separator: "\n", omittingEmptySubsequences: true)
            .map(String.init)
            .filter { !Shell.isNoise($0) }
        return lines.suffix(n).joined(separator: "\n")
    }
}

/// Runs the command-line tools the installer drives. A Mac app started from
/// Finder does not get the shell's PATH, so tools are called by full path and
/// PATH gets the usual folders added.
enum Shell {
    static let home = NSHomeDirectory()

    static func environment() -> [String: String] {
        var env = ProcessInfo.processInfo.environment
        var path = (env["PATH"] ?? "").split(separator: ":").map(String.init)
        for dir in ["/usr/bin", "/bin", "/usr/sbin", "/sbin", "/opt/homebrew/bin", "/usr/local/bin", home + "/.local/bin"]
        where !path.contains(dir) {
            path.append(dir)
        }
        env["PATH"] = path.joined(separator: ":")
        env["PYTHONWARNINGS"] = "ignore"
        return env
    }

    /// Python warnings pymobiledevice3 prints on every run.
    static func isNoise(_ line: String) -> Bool {
        line.contains("NotOpenSSLWarning") || line.contains("warnings.warn(")
    }

    /// Runs exe with args. onLine gets each line of stdout and stderr as it
    /// comes, on a background queue; started gets the process (to stop it).
    /// A command still running after timeout seconds is stopped.
    static func run(_ exe: String, _ args: [String], cwd: String? = nil, timeout: TimeInterval? = nil,
                    started: ((Process) -> Void)? = nil,
                    onLine: ((String) -> Void)? = nil) async -> ShellResult {
        await withCheckedContinuation { (cont: CheckedContinuation<ShellResult, Never>) in
            let process = Process()
            process.executableURL = URL(fileURLWithPath: exe)
            process.arguments = args
            if let cwd { process.currentDirectoryURL = URL(fileURLWithPath: cwd) }
            process.environment = environment()
            process.standardInput = FileHandle.nullDevice
            let outPipe = Pipe(), errPipe = Pipe()
            process.standardOutput = outPipe
            process.standardError = errPipe
            let output = OutputCollector(onLine: onLine)
            outPipe.fileHandleForReading.readabilityHandler = { output.add($0.availableData, isErr: false) }
            errPipe.fileHandleForReading.readabilityHandler = { output.add($0.availableData, isErr: true) }
            process.terminationHandler = { proc in
                outPipe.fileHandleForReading.readabilityHandler = nil
                errPipe.fileHandleForReading.readabilityHandler = nil
                output.add(outPipe.fileHandleForReading.readDataToEndOfFile(), isErr: false)
                output.add(errPipe.fileHandleForReading.readDataToEndOfFile(), isErr: true)
                let (out, err) = output.finish()
                cont.resume(returning: ShellResult(status: proc.terminationStatus, out: out, err: err,
                                                   timedOut: output.timedOut))
            }
            do {
                try process.run()
            } catch {
                outPipe.fileHandleForReading.readabilityHandler = nil
                errPipe.fileHandleForReading.readabilityHandler = nil
                cont.resume(returning: ShellResult(status: -1, out: "",
                                                   err: "Không chạy được \(exe): \(error.localizedDescription)"))
                return
            }
            started?(process)
            if let timeout {
                DispatchQueue.global().asyncAfter(deadline: .now() + timeout) {
                    if process.isRunning {
                        output.timedOut = true
                        process.terminate()
                    }
                }
            }
        }
    }
}

/// Collects a command's output and splits it into lines for onLine.
private final class OutputCollector: @unchecked Sendable {
    private let lock = NSLock()
    private var out = Data()
    private var err = Data()
    private var pending: [Bool: Data] = [false: Data(), true: Data()]
    private let onLine: ((String) -> Void)?
    var timedOut = false

    init(onLine: ((String) -> Void)?) { self.onLine = onLine }

    func add(_ data: Data, isErr: Bool) {
        guard !data.isEmpty else { return }
        var lines: [String] = []
        lock.lock()
        if isErr { err.append(data) } else { out.append(data) }
        if onLine != nil {
            var buf = pending[isErr, default: Data()]
            buf.append(data)
            while let nl = buf.firstIndex(where: { $0 == 0x0A || $0 == 0x0D }) {
                let line = String(decoding: buf[buf.startIndex..<nl], as: UTF8.self)
                if !line.isEmpty { lines.append(line) }
                buf = Data(buf[(nl + 1)...])
            }
            pending[isErr] = buf
        }
        lock.unlock()
        lines.forEach { onLine?($0) }
    }

    func finish() -> (String, String) {
        lock.lock()
        let rest = [pending[false] ?? Data(), pending[true] ?? Data()]
            .map { String(decoding: $0, as: UTF8.self) }
            .filter { !$0.isEmpty }
        pending = [false: Data(), true: Data()]
        let result = (String(decoding: out, as: UTF8.self), String(decoding: err, as: UTF8.self))
        lock.unlock()
        rest.forEach { onLine?($0) }
        return result
    }
}

/// Where the tools are on this Mac.
enum Tools {
    static let xcrun = "/usr/bin/xcrun"
    static let git = "/usr/bin/git"
    static let ipconfig = "/usr/sbin/ipconfig"

    private static func first(_ paths: [String]) -> String? {
        paths.first { FileManager.default.isExecutableFile(atPath: $0) }
    }

    static var xcodegen: String? {
        first([Shell.home + "/.local/bin/xcodegen", "/opt/homebrew/bin/xcodegen", "/usr/local/bin/xcodegen"])
    }

    /// Installs on iPhones with iOS 16 and older, which devicectl cannot reach.
    static var pymobiledevice3: String? {
        first([Shell.home + "/pmd3/bin/pymobiledevice3", "/opt/homebrew/bin/pymobiledevice3",
               "/usr/local/bin/pymobiledevice3", Shell.home + "/.local/bin/pymobiledevice3"])
    }
}
