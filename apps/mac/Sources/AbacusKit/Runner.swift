import Foundation

public struct CommandRequest: Sendable, Equatable {
    public var arguments: [String]
    /// Becomes `ABACUS_BD_DIR` for this one process. No global config is written.
    public var trackerDir: String?
    public var deadline: TimeInterval
    public init(arguments: [String], trackerDir: String? = nil, deadline: TimeInterval = 30) {
        self.arguments = arguments
        self.trackerDir = trackerDir
        self.deadline = deadline
    }
}

public struct CommandResult: Sendable, Equatable {
    public var exitCode: Int32
    public var stdout: Data
    public var stderr: String
    public init(exitCode: Int32, stdout: Data, stderr: String = "") {
        self.exitCode = exitCode
        self.stdout = stdout
        self.stderr = stderr
    }
}

/// The seam between the client and a process. Fakes implement it in tests.
public protocol CommandRunning: Sendable {
    /// Throws `AbacusError` (`binaryNotFound`, `launchFailed`, `timedOut`, `outputTooLarge`, `crashed`)
    /// or `CancellationError`. A non-zero exit is a result, not a throw.
    func run(_ request: CommandRequest) async throws -> CommandResult
}

/// Finds the abacus binary. Never searches PATH: nothing on the user's machine can stand in for it.
public struct BinaryLocator: Sendable {
    public var configuredPath: String?
    public var bundleURL: URL?
    public init(configuredPath: String? = nil, bundleURL: URL? = Bundle.main.bundleURL) {
        self.configuredPath = configuredPath
        self.bundleURL = bundleURL
    }

    /// `Contents/Helpers/abacus` inside the app bundle.
    public static func bundledHelper(in bundleURL: URL) -> URL {
        bundleURL.appendingPathComponent("Contents/Helpers/abacus")
    }

    public func resolve() throws -> URL {
        var searched: [String] = []
        // A configured path is a deliberate choice: when it is wrong, say so instead of using another binary.
        let candidates: [String]
        if let p = configuredPath?.trimmingCharacters(in: .whitespaces), !p.isEmpty {
            candidates = [(p as NSString).expandingTildeInPath]
        } else if let b = bundleURL {
            candidates = [Self.bundledHelper(in: b).path]
        } else {
            candidates = []
        }
        for c in candidates {
            searched.append(c)
            var isDir: ObjCBool = false
            if FileManager.default.fileExists(atPath: c, isDirectory: &isDir), !isDir.boolValue,
               FileManager.default.isExecutableFile(atPath: c) {
                return URL(fileURLWithPath: c)
            }
        }
        throw AbacusError.binaryNotFound(searched: searched)
    }
}

/// Spawns `abacus` once per call with a scrubbed environment, a deadline and an output bound.
public struct CLIRunner: CommandRunning {
    public var locator: BinaryLocator
    /// The environment the scrub starts from (the app's own by default; tests pass an isolated one).
    public var baseEnvironment: [String: String]
    public var maxOutputBytes: Int

    public init(locator: BinaryLocator, baseEnvironment: [String: String] = ProcessInfo.processInfo.environment,
                maxOutputBytes: Int = 16 * 1024 * 1024) {
        self.locator = locator
        self.baseEnvironment = baseEnvironment
        self.maxOutputBytes = maxOutputBytes
    }

    private static let allowedEnvKeys: Set<String> = ["HOME", "TMPDIR", "USER", "LANG", "SHELL"]

    /// Allowlist, never the app's own environment. No `ABACUS_*_BIN`, `DYLD_*`, `LD_*`, `BASH_ENV`, `ENV`.
    /// PATH is the system's minimal one on purpose: the engine asks the user's login shell for the real one itself
    /// (`SHELL` is passed so it asks the right shell), see `core.ApplyLoginPath`.
    public static func scrubbedEnvironment(from base: [String: String], trackerDir: String?) -> [String: String] {
        var env: [String: String] = Dictionary(minimumCapacity: min(base.count, 16) + 2)
        env["PATH"] = "/usr/bin:/bin:/usr/sbin:/sbin"
        for (k, v) in base {
            if Self.allowedEnvKeys.contains(k) || k.hasPrefix("LC_") || k.hasPrefix("XDG_") {
                env[k] = v
            }
        }
        if let t = trackerDir, !t.isEmpty { env["ABACUS_BD_DIR"] = t }
        return env
    }

    public func run(_ request: CommandRequest) async throws -> CommandResult {
        #if os(macOS)
        let exe = try locator.resolve()
        let proc = Process()
        proc.executableURL = exe
        proc.arguments = request.arguments
        proc.environment = Self.scrubbedEnvironment(from: baseEnvironment, trackerDir: request.trackerDir)
        // "/" has no .beads: the tracker is chosen by ABACUS_BD_DIR or the saved setting, never by accident.
        proc.currentDirectoryURL = URL(fileURLWithPath: "/")
        proc.standardInput = FileHandle.nullDevice
        let outPipe = Pipe(), errPipe = Pipe()
        proc.standardOutput = outPipe
        proc.standardError = errPipe

        let state = RunState(limit: maxOutputBytes, process: proc)
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (cont: CheckedContinuation<CommandResult, Error>) in
                // Each pipe is read to its end by one thread, and the answer is given only when the process has exited AND both
                // reads have ended. (Reading from a readability handler and finishing on exit lost the last chunk when the exit was
                // reported while a handler had already taken the bytes from the pipe but not yet stored them.)
                let drained = DispatchGroup()
                drained.enter(); drained.enter()
                proc.terminationHandler = { p in
                    DispatchQueue.global().async {
                        // A grandchild that keeps a pipe open after the process is gone must not hold the answer back.
                        _ = drained.wait(timeout: .now() + Self.drainGrace)
                        cont.resume(with: state.finish(status: p.terminationStatus, reason: p.terminationReason, deadline: request.deadline))
                    }
                }
                do {
                    try proc.run()
                } catch {
                    drained.leave(); drained.leave()
                    cont.resume(throwing: AbacusError.launchFailed(error.localizedDescription))
                    return
                }
                state.startDeadline(request.deadline)
                for (h, toErr) in [(outPipe.fileHandleForReading, false), (errPipe.fileHandleForReading, true)] {
                    DispatchQueue.global().async {
                        while let d = try? h.read(upToCount: 64 * 1024), !d.isEmpty { state.append(d, toErr: toErr) }
                        drained.leave()
                    }
                }
            }
        } onCancel: {
            state.cancel()
        }
        #else
        throw AbacusError.tool(
            code: .unsupported,
            message: "Local subprocess execution is unavailable on this platform.",
            retryable: false
        )
        #endif
    }

    /// How long the pipes get to reach their end once the process has exited.
    private static let drainGrace: TimeInterval = 2
}

#if os(macOS)
/// Mutable state of one process run. Locked; the pipe handlers and termination handler run on other threads.
private final class RunState: @unchecked Sendable {
    private let lock = NSLock()
    private let limit: Int
    private let process: Process
    private var out = Data(), err = Data()
    private var overflow = false, timedOut = false, cancelled = false, finished = false

    init(limit: Int, process: Process) {
        self.limit = limit
        self.process = process
    }

    func append(_ d: Data, toErr: Bool) {
        guard !d.isEmpty else { return }
        lock.lock()
        if finished { lock.unlock(); return }
        if toErr { err.append(d) } else { out.append(d) }
        let tooBig = out.count > limit || err.count > limit
        if tooBig { overflow = true }
        lock.unlock()
        if tooBig { kill() }
    }

    func startDeadline(_ seconds: TimeInterval) {
        DispatchQueue.global().asyncAfter(deadline: .now() + seconds) { [self] in
            lock.lock()
            let running = process.isRunning
            if running { timedOut = true }
            lock.unlock()
            if running { kill() }
        }
    }

    func cancel() {
        lock.lock()
        cancelled = true
        lock.unlock()
        kill()
    }

    /// SIGTERM, then SIGKILL two seconds later if it is still there.
    private func kill() {
        guard process.isRunning else { return }
        process.terminate()
        let pid = process.processIdentifier
        DispatchQueue.global().asyncAfter(deadline: .now() + 2) { [process] in
            if process.isRunning { Foundation.kill(pid, SIGKILL) }
        }
    }

    func finish(status: Int32, reason: Process.TerminationReason, deadline: TimeInterval) -> Result<CommandResult, Error> {
        lock.lock()
        defer { lock.unlock() }
        finished = true
        if cancelled { return .failure(CancellationError()) }
        if overflow { return .failure(AbacusError.outputTooLarge(limit: limit)) }
        if timedOut { return .failure(AbacusError.timedOut(seconds: deadline)) }
        if reason == .uncaughtSignal { return .failure(AbacusError.crashed(signal: status)) }
        return .success(CommandResult(exitCode: status, stdout: out, stderr: String(decoding: err, as: UTF8.self)))
    }
}
#endif
