import AppKit
import Foundation

private final class PipeLineCollector: @unchecked Sendable {
    private let lock = NSLock()
    private var buffer = Data()

    func append(_ data: Data) -> [String] {
        lock.lock()
        defer { lock.unlock() }
        buffer.append(data)
        var lines: [String] = []
        while let newlineIndex = buffer.firstIndex(of: 0x0A) {
            let lineData = buffer.subdata(in: 0..<newlineIndex)
            buffer.removeSubrange(0...newlineIndex)
            if let line = String(data: lineData, encoding: .utf8)?
                .trimmingCharacters(in: .whitespacesAndNewlines), !line.isEmpty {
                lines.append(line)
            }
        }
        return lines
    }

    func reset() {
        lock.lock()
        buffer.removeAll(keepingCapacity: false)
        lock.unlock()
    }
}

private final class TailBuffer: @unchecked Sendable {
    private let lock = NSLock()
    private var lines: [String] = []

    func append(_ data: Data) {
        guard let chunk = String(data: data, encoding: .utf8), !chunk.isEmpty else { return }
        lock.lock()
        defer { lock.unlock() }
        let parts = chunk.split(whereSeparator: \.isNewline).map(String.init)
        lines.append(contentsOf: parts)
        if lines.count > 12 {
            lines.removeFirst(lines.count - 12)
        }
    }

    func summary() -> String {
        lock.lock()
        defer { lock.unlock() }
        return lines.joined(separator: "\n")
    }

    func reset() {
        lock.lock()
        lines.removeAll(keepingCapacity: false)
        lock.unlock()
    }
}

@MainActor
final class EngineManager: ObservableObject {
    static let shared = EngineManager()

    @Published private(set) var readyURL: URL?
    @Published private(set) var phase: String = "disconnected"
    @Published private(set) var exitCountry: String = ""
    @Published private(set) var exitIP: String = ""
    @Published private(set) var theme: String = "auto"
    @Published private(set) var lang: String = "zh"
    @Published private(set) var errorMessage: String?
    @Published private(set) var isRunning: Bool = false

    private var process: Process?
    private var stdoutPipe: Pipe?
    private var stderrPipe: Pipe?
    private var baseURL: URL?
    private var apiToken: String?
    private var isStopping = false
    private let stdoutCollector = PipeLineCollector()
    private let stderrTail = TailBuffer()
    private lazy var localSession: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.connectionProxyDictionary = [:]
        return URLSession(configuration: config)
    }()

    private init() {}

    func startIfNeeded() {
        if process != nil || isRunning {
            return
        }
        start()
    }

    func restart() {
        stop()
        start()
    }

    func start() {
        errorMessage = nil
        readyURL = nil
        baseURL = nil
        apiToken = nil
        isStopping = false
        stdoutCollector.reset()
        stderrTail.reset()

        guard let binaryURL = resolveBinaryURL() else {
            errorMessage = "找不到内核引擎二进制文件 (xehn-core)。\nUnable to locate xehn-core binary."
            return
        }

        let proc = Process()
        proc.executableURL = binaryURL
        proc.arguments = ["gui", "--no-open", "--listen", "127.0.0.1:0"]

        let outPipe = Pipe()
        let errPipe = Pipe()
        proc.standardOutput = outPipe
        proc.standardError = errPipe

        outPipe.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let data = handle.availableData
            if data.isEmpty {
                handle.readabilityHandler = nil
                return
            }
            guard let self else { return }
            let lines = self.stdoutCollector.append(data)
            for line in lines where line.hasPrefix("XEHN_READY ") {
                let raw = String(line.dropFirst("XEHN_READY ".count))
                    .trimmingCharacters(in: .whitespacesAndNewlines)
                Task { @MainActor [weak self] in
                    self?.handleReadyURLString(raw)
                }
            }
        }

        errPipe.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let data = handle.availableData
            if data.isEmpty {
                handle.readabilityHandler = nil
                return
            }
            self?.stderrTail.append(data)
        }

        proc.terminationHandler = { [weak self] terminated in
            Task { @MainActor [weak self] in
                guard let self else { return }
                outPipe.fileHandleForReading.readabilityHandler = nil
                errPipe.fileHandleForReading.readabilityHandler = nil
                self.isRunning = false
                if self.process === terminated {
                    self.process = nil
                }
                if !self.isStopping && terminated.terminationStatus != 0 {
                    let tail = self.stderrTail.summary()
                    let detail = tail.isEmpty ? "" : "\n\(tail)"
                    self.errorMessage = "Engine exited with status \(terminated.terminationStatus)\(detail)"
                }
            }
        }

        do {
            try proc.run()
            process = proc
            stdoutPipe = outPipe
            stderrPipe = errPipe
            isRunning = true
        } catch {
            outPipe.fileHandleForReading.readabilityHandler = nil
            errPipe.fileHandleForReading.readabilityHandler = nil
            errorMessage = "Failed to start xehn-core: \(error.localizedDescription)"
        }
    }

    func stop() {
        isStopping = true
        stdoutPipe?.fileHandleForReading.readabilityHandler = nil
        stderrPipe?.fileHandleForReading.readabilityHandler = nil
        stdoutPipe = nil
        stderrPipe = nil

        if let proc = process, proc.isRunning {
            proc.terminate()
            for _ in 0..<50 {
                if !proc.isRunning {
                    break
                }
                Thread.sleep(forTimeInterval: 0.05)
            }
            if proc.isRunning {
                kill(proc.processIdentifier, SIGKILL)
                proc.waitUntilExit()
            }
        }

        process = nil
        isRunning = false
        readyURL = nil
        baseURL = nil
        apiToken = nil
    }

    func applyBridgeMessage(_ body: [String: Any]) {
        guard (body["type"] as? String) == "state" else { return }
        if let p = body["phase"] as? String, !p.isEmpty {
            phase = p
        }
        if let country = body["exitCountry"] as? String {
            exitCountry = country
        }
        if let ip = body["exitIP"] as? String {
            exitIP = ip
        }
        if let t = body["theme"] as? String, !t.isEmpty {
            theme = t
        }
        if let l = body["lang"] as? String, !l.isEmpty {
            lang = l
        }
    }

    func toggleConnection() {
        guard phase != "disconnecting",
              let base = baseURL,
              let token = apiToken else {
            return
        }
        let endpoint = (phase == "connected" || phase == "connecting") ? "api/disconnect" : "api/connect"
        var req = URLRequest(url: base.appendingPathComponent(endpoint))
        req.httpMethod = "POST"
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        req.setValue("xehn-webui", forHTTPHeaderField: "X-Requested-With")

        let session = localSession
        Task {
            _ = try? await session.data(for: req)
        }
    }

    private func handleReadyURLString(_ raw: String) {
        guard var comps = URLComponents(string: raw) else {
            errorMessage = "Invalid engine URL: \(raw)"
            return
        }
        let token = comps.queryItems?.first(where: { $0.name == "token" })?.value
        var baseComps = comps
        baseComps.path = ""
        baseComps.query = nil
        baseComps.fragment = nil
        baseURL = baseComps.url
        apiToken = token

        var items = comps.queryItems ?? []
        if !items.contains(where: { $0.name == "native" }) {
            items.append(URLQueryItem(name: "native", value: "1"))
        }
        comps.queryItems = items
        readyURL = comps.url
    }

    private func resolveBinaryURL() -> URL? {
        let fm = FileManager.default
        if let envPath = ProcessInfo.processInfo.environment["XEHN_CORE_BIN"],
           !envPath.isEmpty,
           fm.isExecutableFile(atPath: envPath) {
            return URL(fileURLWithPath: envPath)
        }

        if let exeDir = Bundle.main.executableURL?.deletingLastPathComponent() {
            let siblingCore = exeDir.appendingPathComponent("xehn-core")
            if fm.isExecutableFile(atPath: siblingCore.path) {
                return siblingCore
            }
            let siblingXehn = exeDir.appendingPathComponent("xehn")
            if fm.isExecutableFile(atPath: siblingXehn.path) {
                return siblingXehn
            }
        }

        if let resCore = Bundle.main.url(forResource: "xehn-core", withExtension: nil),
           fm.isExecutableFile(atPath: resCore.path) {
            return resCore
        }

        let cwd = URL(fileURLWithPath: fm.currentDirectoryPath)
        let devCandidates = [
            cwd.appendingPathComponent("xehn"),
            cwd.deletingLastPathComponent().appendingPathComponent("xehn"),
            cwd.deletingLastPathComponent().appendingPathComponent("dist/XEHN.app/Contents/MacOS/xehn")
        ]
        for candidate in devCandidates where fm.isExecutableFile(atPath: candidate.path) {
            return candidate
        }
        return nil
    }
}
