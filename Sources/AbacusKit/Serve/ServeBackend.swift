import Foundation

/// The typed API over `ServeCalling` (a real `ServeClient`, or a replay of a transcript in tests).
public actor ServeBackend: AbacusAPI {
    private let serve: any ServeCalling
    private var claimed = Set<UUID>()
    public nonisolated var events: AsyncStream<ServeEvent> { serve.events }

    public init(_ serve: any ServeCalling) { self.serve = serve }

    public var mode: EngineMode { .serve }
    public func start() async { _ = try? await serve.start() }
    public func shutdown() async { await serve.shutdown() }

    private func read<T: Decodable & Sendable>(_ method: String, _ params: Params? = nil) async throws -> T {
        do { return try await serve.call(T.self, method, params) } catch let f as ServeFailure { throw f.error }
    }

    public func version() async throws -> Report { try await read("version") }
    public func doctor() async throws -> Report { try await read("doctor") }
    public func status() async throws -> Report { try await read("status") }
    public func board() async throws -> BoardReport { try await read("board") }
    public func leases() async throws -> LeasesReport { try await read("leases") }
    public func queues() async throws -> QueuesReport { try await read("queues") }
    public func agents() async throws -> AgentsReport { try await read("agents") }
    public func tasksSummary() async throws -> TasksReport { try await read("tasks.summary") }
    public func setupState() async throws -> SetupReport { try await read("setup.state") }
    public func workspace() async throws -> WorkspaceReport { try await read("workspace") }
    public func taskList(_ q: TaskQuery) async throws -> TaskListReport { try await read("tasks.list", q.params) }
    public func taskTree(_ q: TaskQuery) async throws -> TaskTreeReport { try await read("tasks.tree", q.params) }
    public func taskBoard(_ q: KanbanQuery) async throws -> KanbanReport { try await read("tasks.board", q.params) }
    public func taskDetail(id: String) async throws -> TaskDetailReport {
        guard TaskChange.validID(id) else { throw TaskChange.Invalid.id(id) }
        return try await read("tasks.show", ["id": .string(id)])
    }
    public func taskGraph(_ r: GraphRequest) async throws -> GraphReport {
        if let id = r.id, !TaskChange.validID(id) { throw TaskChange.Invalid.id(id) }
        return try await read("tasks.graph", r.params)
    }
    public func taskHistory(id: String, limit: Int?) async throws -> HistoryReport {
        guard TaskChange.validID(id) else { throw TaskChange.Invalid.id(id) }
        var p: Params = ["id": .string(id)]
        p.put("limit", limit)
        return try await read("tasks.history", p)
    }
    public func search(_ input: SearchInput, limit: Int?) async throws -> SearchReport {
        guard !input.query.isEmpty else { throw AbacusError.tool(code: .usage, message: "Enter something to search for.", retryable: false) }
        var p: Params = ["query": .string(input.query)]
        if !input.domains.isEmpty { p["domains"] = .array(input.domains.map { .string($0) }) }
        p.put("limit", limit)
        return try await read("search", p)
    }

    // MARK: writes

    public func plan(_ change: TaskChange) async throws -> WritePlan {
        let (method, params) = try change.serveCall()
        let p: ServePlan = try await read(method, params)
        guard p.planDigest.range(of: "^[0-9a-f]{64}$", options: .regularExpression) != nil, p.planId.hasPrefix("plan_") else {
            throw AbacusError.malformedOutput("not a plan with an id and a digest")
        }
        return WritePlan(change: change, planID: p.planId, generation: await serve.info?.generation, digest: p.planDigest,
                         lines: p.lines ?? [], context: p.context ?? [], warnings: p.warnings ?? [], argv: p.argv ?? [],
                         items: p.items ?? [], skipped: p.skipped ?? [], expiresAt: p.expiresAt)
    }

    public func discard(_ plan: WritePlan) async {
        guard let id = plan.planID, !claimed.contains(plan.id) else { return }
        _ = try? await serve.call("plan.cancel", ["plan_id": .string(id)], timeout: 5, write: false)
    }

    /// Never throws, never retries. A write that was sent and not answered is `unknown`; one that was never
    /// sent (no connection, a plan from a dead connection) is `notApplied`.
    public func apply(_ plan: WritePlan) async -> WriteOutcome {
        guard let planID = plan.planID else { return .notApplied(.tool(code: .failed, message: "This plan cannot be applied here.", retryable: false)) }
        guard claimed.insert(plan.id).inserted else {
            return .notApplied(.tool(code: .alreadyApplied, message: "this plan was already applied", retryable: false))
        }
        if let g = plan.generation, let now = await serve.info?.generation, g != now {
            return .notApplied(.tool(code: .changed, message: "The engine restarted since this change was prepared. Nothing was written. Prepare it again.", retryable: true))
        }
        let timeout: TimeInterval = { if case .bulk = plan.change { 300 } else { 120 } }()
        let line: Data
        do {
            line = try await serve.call("apply", ["plan_id": .string(planID), "expected_digest": .string(plan.digest)], timeout: timeout, write: true)
        } catch let f as ServeFailure {
            return Self.map(f)
        } catch let e as AbacusError {
            return .notApplied(e)
        } catch {
            return .unknown(message: AbacusError.unknownOutcome(message: "").userMessage)
        }
        guard let a = try? Contract.decoder.decode(Reply<ServeApplied>.self, from: line).result else {
            return .unknown(message: "The answer could not be read, so the result is not known.")
        }
        let s = AppliedSummary(planDigest: a.planDigest, kind: a.kind, taskID: a.task?.id, title: a.task?.title,
                               messageID: a.board?.id, bulk: a.bulk)
        switch a.outcome {
        case "applied": return .applied(s)
        case "partial": return .partial(s)
        case "unknown": return .unknown(message: "Some tasks have an unknown result. Refresh to see what happened.")
        default: return .unknown(message: "The result is not known. Refresh to see what happened.")
        }
    }

    static func map(_ f: ServeFailure) -> WriteOutcome {
        if f.error.isUnknownOutcome || f.outcome == "unknown" { return .unknown(message: Sanitize.line(AbacusClient.message(of: f.error))) }
        if f.outcome == "applied_mismatch" { return .mismatch(message: f.error.userMessage) }
        return .notApplied(f.error)
    }
}

/// Chooses the engine once: serve when `version --json` says `contract.serve`, the spawn client otherwise.
public actor AdaptiveBackend: AbacusAPI {
    private let spawn: AbacusClient
    private let makeServe: @Sendable () -> ServeBackend
    private var chosen: (any AbacusAPI)?
    private var choosing: Task<any AbacusAPI, Never>?
    public nonisolated let events: AsyncStream<ServeEvent>
    private let out: AsyncStream<ServeEvent>.Continuation

    public init(spawn: AbacusClient, makeServe: @escaping @Sendable () -> ServeBackend) {
        self.spawn = spawn
        self.makeServe = makeServe
        (events, out) = AsyncStream.makeStream(bufferingPolicy: .bufferingNewest(64))
    }

    /// One probe, however many calls arrive while it runs (actors re-enter at every await).
    private func engine() async -> any AbacusAPI {
        if let c = chosen { return c }
        if let t = choosing { return await t.value }
        let t = Task { [spawn, makeServe, out] () -> any AbacusAPI in
            let useServe: Bool
            if let v = try? await spawn.version() { useServe = v.contract?.serve == true } else { useServe = false }
            guard useServe else { return spawn }
            let s = makeServe()
            Task { for await e in s.events { out.yield(e) } }
            return s
        }
        choosing = t
        let e = await t.value
        chosen = e
        choosing = nil
        return e
    }

    public var mode: EngineMode { get async { await engine().mode } }
    public func start() async { await engine().start() }
    public func shutdown() async { await chosen?.shutdown() }

    public func version() async throws -> Report { try await engine().version() }
    public func doctor() async throws -> Report { try await engine().doctor() }
    public func status() async throws -> Report { try await engine().status() }
    public func board() async throws -> BoardReport { try await engine().board() }
    public func leases() async throws -> LeasesReport { try await engine().leases() }
    public func queues() async throws -> QueuesReport { try await engine().queues() }
    public func agents() async throws -> AgentsReport { try await engine().agents() }
    public func tasksSummary() async throws -> TasksReport { try await engine().tasksSummary() }
    public func taskList(_ q: TaskQuery) async throws -> TaskListReport { try await engine().taskList(q) }
    public func taskTree(_ q: TaskQuery) async throws -> TaskTreeReport { try await engine().taskTree(q) }
    public func taskBoard(_ q: KanbanQuery) async throws -> KanbanReport { try await engine().taskBoard(q) }
    public func taskDetail(id: String) async throws -> TaskDetailReport { try await engine().taskDetail(id: id) }
    public func taskGraph(_ r: GraphRequest) async throws -> GraphReport { try await engine().taskGraph(r) }
    public func taskHistory(id: String, limit: Int?) async throws -> HistoryReport { try await engine().taskHistory(id: id, limit: limit) }
    public func search(_ input: SearchInput, limit: Int?) async throws -> SearchReport { try await engine().search(input, limit: limit) }
    public func setupState() async throws -> SetupReport { try await engine().setupState() }
    public func plan(_ change: TaskChange) async throws -> WritePlan { try await engine().plan(change) }
    public func apply(_ plan: WritePlan) async -> WriteOutcome { await engine().apply(plan) }
    public func discard(_ plan: WritePlan) async { await engine().discard(plan) }
}
