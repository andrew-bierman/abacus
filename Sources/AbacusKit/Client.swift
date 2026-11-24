import Foundation

public struct ClientSettings: Sendable, Equatable {
    public var trackerDir: String?
    public var readDeadline: TimeInterval = 30
    public var writeDeadline: TimeInterval = 60
    public init(trackerDir: String? = nil, readDeadline: TimeInterval = 30, writeDeadline: TimeInterval = 60) {
        self.trackerDir = trackerDir
        self.readDeadline = readDeadline
        self.writeDeadline = writeDeadline
    }
}

public struct TaskQuery: Sendable, Equatable {
    public var query: String
    public var sort: String?
    public var reverse: Bool
    public var preset: String
    public init(query: String = "", sort: String? = nil, reverse: Bool = false, preset: String = "open") {
        self.query = query
        self.sort = sort
        self.reverse = reverse
        self.preset = preset
    }
    var arguments: [String] {
        var a = ["tasks", "list", "--preset=\(preset)"]
        if !query.isEmpty { a.append("--query=\(query)") }
        if let s = sort, !s.isEmpty { a.append("--sort=\(s)") }
        if reverse { a.append("--reverse") }
        return a
    }
}

/// Typed async API over the CLI. Sorting, filtering and blocked/ready derivation stay in core: the client
/// passes `--query`, `--sort`, `--preset` and renders rows in the order given.
private struct VersionProbe: Decodable { var schemaVersion: Int? }

public actor AbacusClient {
    private let runner: any CommandRunning
    public var settings: ClientSettings
    private var claimedPlans = Set<UUID>()

    public init(runner: any CommandRunning, settings: ClientSettings = .init()) {
        self.runner = runner
        self.settings = settings
    }

    public func update(settings: ClientSettings) { self.settings = settings }

    // MARK: reads

    public func version() async throws -> Report { try await read(["version"]) }
    public func doctor() async throws -> Report { try await read(["doctor"]) }
    public func status() async throws -> Report { try await read(["status"]) }
    public func board() async throws -> BoardReport { try await read(["board"]) }
    public func leases() async throws -> LeasesReport { try await read(["leases"]) }
    public func queues() async throws -> QueuesReport { try await read(["queues"]) }
    public func agents() async throws -> AgentsReport { try await read(["agents"]) }
    public func tasksSummary() async throws -> TasksReport { try await read(["tasks"]) }
    public func taskList(_ q: TaskQuery) async throws -> TaskListReport { try await read(q.arguments) }
    public func taskDetail(id: String) async throws -> TaskDetailReport {
        guard TaskChange.validID(id) else { throw TaskChange.Invalid.id(id) }
        return try await read(["tasks", "show", id])
    }

    func read<T: Decodable>(_ args: [String]) async throws -> T {
        let r = try await runner.run(.init(arguments: args + ["--json"], trackerDir: settings.trackerDir, deadline: settings.readDeadline))
        return try Self.decode(T.self, from: r)
    }

    static func decode<T: Decodable>(_ type: T.Type, from r: CommandResult) throws -> T {
        if r.stdout.isEmpty {
            let msg = r.stderr.split(separator: "\n").first.map(String.init) ?? "exit \(r.exitCode)"
            throw AbacusError.tool(code: r.exitCode == 2 ? .usage : .failed, message: Sanitize.line(msg), retryable: false)
        }
        if let e = ErrorMapping.fromStdout(r.stdout) { throw e }
        if let v = (try? Contract.decoder.decode(VersionProbe.self, from: r.stdout))?.schemaVersion, v > Contract.supportedSchemaVersion {
            throw AbacusError.unsupportedSchema(found: v)
        }
        do { return try Contract.decoder.decode(T.self, from: r.stdout) } catch {
            throw AbacusError.malformedOutput(String(describing: error))
        }
    }

    // MARK: writes

    /// Step 1: `--dry-run --json`. Runs nothing; returns core's plan and its digest.
    public func plan(_ change: TaskChange) async throws -> WritePlan {
        let base = try change.arguments()
        let r = try await runner.run(.init(arguments: base + ["--dry-run", "--json"], trackerDir: settings.trackerDir, deadline: settings.readDeadline))
        let d = try Self.decode(DryRun.self, from: r)
        guard d.dryRun, d.planDigest.range(of: "^[0-9a-f]{64}$", options: .regularExpression) != nil else {
            throw AbacusError.malformedOutput("not a dry-run plan with a digest")
        }
        return WritePlan(change: change, dryRun: d, applyArguments: base + ["--yes", "--expect-digest", d.planDigest, "--json"])
    }

    /// Step 2, after the person confirmed the shown command: `--yes --expect-digest`. Never retries, never
    /// throws: a timeout, a crash or an unreadable answer after launch is `unknown`, not "not applied".
    public func apply(_ plan: WritePlan) async -> WriteOutcome {
        guard claimedPlans.insert(plan.id).inserted else {
            return .notApplied(.tool(code: .alreadyApplied, message: "this plan was already applied", retryable: false))
        }
        let r: CommandResult
        do {
            r = try await runner.run(.init(arguments: plan.applyArguments, trackerDir: settings.trackerDir, deadline: settings.writeDeadline))
        } catch let e as AbacusError {
            switch e {
            case .binaryNotFound, .launchFailed: return .notApplied(e) // it never started
            default: return .unknown(message: e.userMessage)
            }
        } catch {
            return .unknown(message: AbacusError.unknownOutcome(message: "").userMessage) // cancelled mid-write
        }
        if let e = ErrorMapping.fromStdout(r.stdout) {
            if e.isUnknownOutcome { return .unknown(message: Sanitize.line(Self.message(of: e))) }
            return .notApplied(e)
        }
        if let a = try? Contract.decoder.decode(Applied.self, from: r.stdout), a.applied {
            return .applied(a)
        }
        if r.exitCode == 2 { return .notApplied(.tool(code: .usage, message: Sanitize.line(r.stderr), retryable: false)) }
        return .unknown(message: "The answer could not be read, so the result is not known.")
    }

    private static func message(of e: AbacusError) -> String {
        switch e {
        case .unknownOutcome(let m): m
        case .tool(_, let m, _): m
        default: e.userMessage
        }
    }
}
