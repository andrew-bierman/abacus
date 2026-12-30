import Foundation

public struct ClientSettings: Sendable, Equatable {
    public var trackerDir: String?
    public var readDeadline: TimeInterval = 30
    public var writeDeadline: TimeInterval = 60
    /// `--demo` on every command: invented data, nothing can be changed.
    public var demo = false
    public init(trackerDir: String? = nil, readDeadline: TimeInterval = 30, writeDeadline: TimeInterval = 60, demo: Bool = false) {
        self.demo = demo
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
    /// Read every workspace under the roots instead of the one tracker (read only).
    public var all: Bool
    /// Rows to fetch (0: every row), and how old a read of the tracker may be (0: read fresh). A change of view
    /// (filter, sort, tab) accepts a recent read; a live refresh does not. Only the engine honors them.
    public var limit: Int
    public var maxAgeMS: Int
    /// A first-paint read: with `all`, the engine answers from what it last read of each workspace, at once, and the
    /// client reads again for the real answer. Ignored by an engine (or the command line) that does not know it.
    public var cached: Bool
    public init(query: String = "", sort: String? = nil, reverse: Bool = false, preset: String = "open", all: Bool = false, limit: Int = 0, maxAgeMS: Int = 0, cached: Bool = false) {
        self.all = all
        self.limit = limit
        self.maxAgeMS = maxAgeMS
        self.cached = cached
        self.query = query
        self.sort = sort
        self.reverse = reverse
        self.preset = preset
    }
    /// The same read as a first-paint hint.
    public var hinted: TaskQuery { var q = self; q.cached = true; return q }
    var arguments: [String] {
        var a = ["tasks", "list", "--preset=\(preset)"]
        if !query.isEmpty { a.append("--query=\(query)") }
        if let s = sort, !s.isEmpty { a.append("--sort=\(s)") }
        if reverse { a.append("--reverse") }
        if all { a.append("--all") }
        return a
    }
    var params: Params {
        var p: Params = ["preset": .string(preset)]
        p.put("query", query); p.put("sort", sort)
        if reverse { p["reverse"] = .bool(true) }
        if all { p["scope"] = .string("all") }
        if limit > 0 { p["limit"] = .int(limit) }
        if maxAgeMS > 0 { p["max_age_ms"] = .int(maxAgeMS) }
        if all && cached { p["cached"] = .bool(true) }
        return p
    }
}

public struct KanbanQuery: Sendable, Equatable {
    public var query: String
    public var group: String
    public var closed: Bool
    public var all: Bool
    public init(query: String = "", group: String = "status", closed: Bool = false, all: Bool = false) {
        self.query = query; self.group = group; self.closed = closed; self.all = all
    }
    var arguments: [String] {
        var a = ["tasks", "board", "--group=\(group)"]
        if !query.isEmpty { a.append("--query=\(query)") }
        if closed { a.append("--closed") }
        if all { a.append("--all") }
        return a
    }
    var params: Params {
        var p: Params = ["group": .string(group)]
        p.put("query", query)
        if closed { p["closed"] = .bool(true) }
        if all { p["scope"] = .string("all") }
        return p
    }
}

public struct GraphRequest: Sendable, Equatable {
    /// nil: the whole graph.
    public var id: String?
    public var depth: Int
    public init(id: String? = nil, depth: Int = 2) { self.id = id; self.depth = depth }
    var arguments: [String] { (id.map { ["tasks", "graph", $0] } ?? ["tasks", "graph", "--whole"]) + ["--depth=\(depth)"] }
    var params: Params {
        var p: Params = ["depth": .int(min(6, max(1, depth)))]
        if let id { p["id"] = .string(id) } else { p["whole"] = .bool(true) }
        return p
    }
}

public enum EngineMode: Sendable, Equatable {
    /// One long-lived `abacus serve --stdio`: live refresh by notification.
    case serve
    /// One process per call (the engine has no serve): refresh on demand and by timer.
    case spawn
}

/// What the app needs from an engine, whichever way it is reached. Sorting, filtering, blocked/ready and the
/// write gate all stay in core.
public protocol AbacusAPI: Sendable {
    var events: AsyncStream<ServeEvent> { get }
    var mode: EngineMode { get async }
    func start() async
    func shutdown() async

    func version() async throws -> Report
    func doctor() async throws -> Report
    func status() async throws -> Report
    func board() async throws -> BoardReport
    func leases() async throws -> LeasesReport
    func queues() async throws -> QueuesReport
    func agents() async throws -> AgentsReport
    func tasksSummary() async throws -> TasksReport
    func taskList(_ q: TaskQuery) async throws -> TaskListReport
    func taskTree(_ q: TaskQuery) async throws -> TaskTreeReport
    func taskBoard(_ q: KanbanQuery) async throws -> KanbanReport
    func taskDetail(id: String) async throws -> TaskDetailReport
    func taskGraph(_ r: GraphRequest) async throws -> GraphReport
    func taskHistory(id: String, limit: Int?) async throws -> HistoryReport
    func search(_ input: SearchInput, limit: Int?) async throws -> SearchReport
    func setupState() async throws -> SetupReport
    func configShow() async throws -> ConfigShow
    func workspaces() async throws -> WorkspacesReport
    /// First run, no project folder chosen yet: the trackers found in the usual project folders (reads only, saves nothing).
    func suggestedWorkspaces() async throws -> WorkspacesReport

    func plan(_ change: TaskChange) async throws -> WritePlan
    func apply(_ plan: WritePlan) async -> WriteOutcome
    /// Lets the server forget a plan that will not be applied. Best effort.
    func discard(_ plan: WritePlan) async
}

private struct VersionProbe: Decodable { var schemaVersion: Int? }

/// The spawn-per-call engine: one `abacus ... --json` process per read or write. The fallback when the
/// engine reports `contract.serve` false.
public actor AbacusClient: AbacusAPI {
    private let runner: any CommandRunning
    public var settings: ClientSettings
    private var claimedPlans = Set<UUID>()
    public nonisolated let events: AsyncStream<ServeEvent> = AsyncStream { _ in }

    public init(runner: any CommandRunning, settings: ClientSettings = .init()) {
        self.runner = runner
        self.settings = settings
    }

    public func update(settings: ClientSettings) { self.settings = settings }
    public var mode: EngineMode { .spawn }
    public func start() async {}
    public func shutdown() async {}

    // MARK: reads

    public func version() async throws -> Report { try await read(["version"]) }
    public func doctor() async throws -> Report { try await read(["doctor"]) }
    public func status() async throws -> Report { try await read(["status"]) }
    public func board() async throws -> BoardReport { try await read(["board"]) }
    public func leases() async throws -> LeasesReport { try await read(["leases"]) }
    public func queues() async throws -> QueuesReport { try await read(["queues"]) }
    public func agents() async throws -> AgentsReport { try await read(["agents"]) }
    public func tasksSummary() async throws -> TasksReport { try await read(["tasks"]) }
    public func setupState() async throws -> SetupReport { try await read(["setup"]) }
    public func configShow() async throws -> ConfigShow { try await read(["config", "show"]) }
    public func workspaces() async throws -> WorkspacesReport { try await read(["workspaces"]) }
    public func suggestedWorkspaces() async throws -> WorkspacesReport { try await read(["workspaces"]) } // the spawn path cannot guess folders
    /// A command run keeps nothing between runs, so a first-paint read (`cached`) has nothing to answer from: it is declined.
    public func taskList(_ q: TaskQuery) async throws -> TaskListReport {
        if q.cached { throw CancellationError() }
        return try await read(q.arguments)
    }
    public func taskTree(_ q: TaskQuery) async throws -> TaskTreeReport {
        if q.cached { throw CancellationError() }
        var a = q.arguments; a.insert("--tree", at: 2); return try await read(a)
    }
    public func taskBoard(_ q: KanbanQuery) async throws -> KanbanReport { try await read(q.arguments) }
    public func taskDetail(id: String) async throws -> TaskDetailReport {
        guard TaskChange.validID(id) else { throw TaskChange.Invalid.id(id) }
        return try await read(["tasks", "show", id])
    }
    public func taskGraph(_ r: GraphRequest) async throws -> GraphReport {
        if let id = r.id, !TaskChange.validID(id) { throw TaskChange.Invalid.id(id) }
        return try await read(r.arguments)
    }
    public func taskHistory(id: String, limit: Int?) async throws -> HistoryReport {
        guard TaskChange.validID(id) else { throw TaskChange.Invalid.id(id) }
        return try await read(["tasks", "history", id] + (limit.map { ["--limit=\($0)"] } ?? []))
    }
    public func search(_ input: SearchInput, limit: Int?) async throws -> SearchReport {
        guard !input.query.isEmpty, !input.query.hasPrefix("-") else { throw AbacusError.tool(code: .usage, message: "Enter something to search for.", retryable: false) }
        var a = ["search", input.query]
        if !input.domains.isEmpty { a.append("--domain=" + input.domains.joined(separator: ",")) }
        if let limit { a.append("--limit=\(limit)") }
        return try await read(a)
    }

    func read<T: Decodable>(_ args: [String]) async throws -> T {
        // `version` reports this build and refuses --demo, so it is the one read that never gets the flag.
        let demo = settings.demo && args.first != "version"
        let r = try await runner.run(.init(arguments: args + (demo ? ["--demo"] : []) + ["--json"], trackerDir: settings.trackerDir, deadline: settings.readDeadline))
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
            throw AbacusError.unreadable(String(describing: T.self), error)
        }
    }

    // MARK: writes

    /// Step 1: `--dry-run --json`. Runs nothing; returns core's plan and its digest.
    public func plan(_ change: TaskChange) async throws -> WritePlan {
        if change.needsServe {
            throw AbacusError.tool(code: .unsupported, message: "This engine is too old to change its settings from here. Update it.", retryable: false)
        }
        let base = try change.arguments()
        let r = try await runner.run(.init(arguments: base + (settings.demo ? ["--demo"] : []) + ["--dry-run", "--json"], trackerDir: settings.trackerDir, deadline: settings.readDeadline))
        let apply = base + ["--yes", "--expect-digest"]
        func ok(_ d: String) -> Bool { Self.isLowercaseHexDigest(d) }
        if case .bulk = change {
            let d = try Self.decode(BulkDryRun.self, from: r)
            guard ok(d.planDigest) else { throw AbacusError.malformedOutput("not a dry-run plan with a digest") }
            return WritePlan(change: change, digest: d.planDigest, lines: ["\(d.op) on \(d.items.count == 1 ? "1 task" : "\(d.items.count) tasks")"] + d.items.map(\.change),
                             items: d.items, skipped: d.skipped ?? [], applyArguments: apply + [d.planDigest, "--json"])
        }
        let d = try Self.decode(DryRun.self, from: r)
        guard d.dryRun, ok(d.planDigest) else { throw AbacusError.malformedOutput("not a dry-run plan with a digest") }
        return WritePlan(change: change, digest: d.planDigest, lines: d.change, context: d.context ?? [], argv: d.argv,
                         applyArguments: apply + [d.planDigest, "--json"])
    }

    /// Zero-regex UTF-8 check matching `^[0-9a-f]{64}$`.
    static func isLowercaseHexDigest(_ digest: String) -> Bool {
        let utf8 = digest.utf8
        guard utf8.count == 64 else { return false }
        for b in utf8 {
            let ok = (b >= 0x30 && b <= 0x39) || (b >= 0x61 && b <= 0x66)
            if !ok { return false }
        }
        return true
    }

    public func discard(_ plan: WritePlan) async {}

    /// Step 2, after the person confirmed the shown command: `--yes --expect-digest`. Never retries, never
    /// throws: a timeout, a crash or an unreadable answer after launch is `unknown`, not "not applied".
    public func apply(_ plan: WritePlan) async -> WriteOutcome {
        guard let args = plan.applyArguments else { return .notApplied(.tool(code: .failed, message: "This plan cannot be applied here.", retryable: false)) }
        guard claimedPlans.insert(plan.id).inserted else {
            return .notApplied(.tool(code: .alreadyApplied, message: "this plan was already applied", retryable: false))
        }
        let r: CommandResult
        do {
            r = try await runner.run(.init(arguments: args, trackerDir: settings.trackerDir, deadline: settings.writeDeadline))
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
            return .applied(AppliedSummary(planDigest: a.planDigest, kind: plan.change.targetID == nil ? "board" : "task",
                                           taskID: a.result.id, title: a.result.title, messageID: nil, bulk: nil))
        }
        if let b = try? Contract.decoder.decode(BulkResult.self, from: r.stdout) {
            let s = AppliedSummary(planDigest: b.planDigest ?? plan.digest, kind: "bulk", bulk: b)
            if b.unknown > 0 { return .unknown(message: "Some tasks have an unknown result. Refresh to see what happened.") }
            return (b.failed + b.skipped + b.notRun) > 0 ? .partial(s) : .applied(s)
        }
        if r.exitCode == 2 { return .notApplied(.tool(code: .usage, message: Sanitize.line(r.stderr), retryable: false)) }
        return .unknown(message: "The answer could not be read, so the result is not known. Refresh to see whether the change was made.")
    }

    static func message(of e: AbacusError) -> String {
        switch e {
        case .unknownOutcome(let m): m
        case .tool(_, let m, _): m
        default: e.userMessage
        }
    }
}
