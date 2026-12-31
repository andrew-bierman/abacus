import Foundation

/// Pipeline stage for simulated cards in `DemoBackend`'s Factory lane feed.
public enum DemoFactoryStage: String, Sendable, Equatable, CaseIterable {
    case queued
    case active
    case review
    case landed

    public var label: String {
        switch self {
        case .queued: "Queued"
        case .active: "Active"
        case .review: "Review"
        case .landed: "Landed"
        }
    }

    public var next: DemoFactoryStage {
        switch self {
        case .queued: .active
        case .active: .review
        case .review: .landed
        case .landed: .queued
        }
    }

    public var taskStatus: TaskStatus {
        switch self {
        case .queued: .open
        case .active, .review: .inProgress
        case .landed: .closed
        }
    }
}

/// One simulated work item moving through `DemoBackend`'s Factory lanes.
public struct DemoFactoryCard: Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String
    public var host: String
    public var stage: DemoFactoryStage
    public var workflow: String
    public var assignee: String
    public var priority: Int
    public var labels: [String]
    public var blockedBy: [String]
    public var needsHumanReason: String?
    public var updatedTick: Int

    public init(
        id: String,
        title: String,
        host: String,
        stage: DemoFactoryStage,
        workflow: String,
        assignee: String,
        priority: Int,
        labels: [String] = [],
        blockedBy: [String] = [],
        needsHumanReason: String? = nil,
        updatedTick: Int = 0
    ) {
        self.id = id
        self.title = title
        self.host = host
        self.stage = stage
        self.workflow = workflow
        self.assignee = assignee
        self.priority = priority
        self.labels = labels
        self.blockedBy = blockedBy
        self.needsHumanReason = needsHumanReason
        self.updatedTick = updatedTick
    }
}

/// One recorded stage transition in `DemoBackend`'s moving-cards event stream.
public struct DemoFactoryEvent: Sendable, Equatable {
    public var cardID: String
    public var title: String
    public var host: String
    public var fromStage: DemoFactoryStage
    public var toStage: DemoFactoryStage
    public var tick: Int

    public init(
        cardID: String,
        title: String,
        host: String,
        fromStage: DemoFactoryStage,
        toStage: DemoFactoryStage,
        tick: Int
    ) {
        self.cardID = cardID
        self.title = title
        self.host = host
        self.fromStage = fromStage
        self.toStage = toStage
        self.tick = tick
    }
}

/// Snapshot of `DemoBackend`'s simulated Factory lanes, moving cards, and transitions.
public struct DemoFactoryState: Sendable, Equatable {
    public var tick: Int
    public var cards: [DemoFactoryCard]
    public var recentEvents: [DemoFactoryEvent]

    public var lanesByHost: [String: [DemoFactoryCard]] {
        Dictionary(grouping: cards, by: \.host)
    }

    public init(tick: Int, cards: [DemoFactoryCard], recentEvents: [DemoFactoryEvent]) {
        self.tick = tick
        self.cards = cards
        self.recentEvents = recentEvents
    }
}

/// Pure in-process Swift implementation of `AbacusAPI` for App Store Review and
/// zero-setup offline demo sessions.
///
/// Spawns zero child processes and touches zero external binaries or files on disk.
/// Advances a realistic Factory pipeline (`Queued -> Active -> Review -> Landed`),
/// live `AgentsReport` heartbeats, and animated quota/pace bars either automatically
/// on `tickInterval` or deterministically via `step()`.
public actor DemoBackend: AbacusAPI {
    public nonisolated let events: AsyncStream<ServeEvent>
    private let continuation: AsyncStream<ServeEvent>.Continuation
    private let tickInterval: Duration?
    private let clock: @Sendable () -> Date

    private var tickerTask: Task<Void, Never>?
    private var started = false
    private var tick = 0
    private var seq = 0
    private var cards: [DemoFactoryCard]
    private var stageByID: [String: DemoFactoryStage]
    private var recentEvents: [DemoFactoryEvent]

    /// Creates an in-process demo engine. Pass `tickInterval: nil` in tests to drive
    /// state transitions deterministically with `step()`.
    public init(
        tickInterval: Duration? = .seconds(3),
        clock: @escaping @Sendable () -> Date = Date.init
    ) {
        let (stream, cont) = AsyncStream.makeStream(of: ServeEvent.self)
        self.events = stream
        self.continuation = cont
        self.tickInterval = tickInterval
        self.clock = clock
        let seeded = Self.initialCards()
        self.cards = seeded
        self.stageByID = Dictionary(uniqueKeysWithValues: seeded.map { ($0.id, $0.stage) })
        self.recentEvents = [
            DemoFactoryEvent(
                cardID: "ac-01",
                title: "Ship sandboxed App Store demo engine",
                host: "macmini",
                fromStage: .active,
                toStage: .review,
                tick: 0
            ),
            DemoFactoryEvent(
                cardID: "ac-05",
                title: "Define abacus.quota.v1 and abacus.spend.v1 schemas",
                host: "nucbox",
                fromStage: .review,
                toStage: .landed,
                tick: 0
            ),
        ]
    }

    deinit {
        tickerTask?.cancel()
        continuation.finish()
    }

    public var mode: EngineMode { .serve }

    public func start() async {
        guard !started else { return }
        started = true
        continuation.yield(.state(.ready))
        if let interval = tickInterval {
            tickerTask?.cancel()
            tickerTask = Task { [weak self] in
                while !Task.isCancelled {
                    do {
                        try await Task.sleep(for: interval)
                    } catch {
                        break
                    }
                    guard let self else { break }
                    await self.step()
                }
            }
        }
    }

    public func shutdown() async {
        tickerTask?.cancel()
        tickerTask = nil
        started = false
        continuation.yield(.state(.stopped))
        continuation.finish()
    }

    /// Advances the simulation by one deterministic tick: moves one card forward across
    /// `Queued -> Active -> Review -> Landed`, pulses agent heartbeats & token telemetry,
    /// animates quota/pace percentages, and emits `ServeEvent.notification` updates.
    public func step() async {
        tick += 1
        let moverIndex = (tick - 1) % cards.count
        let before = cards[moverIndex].stage
        let after = before.next
        cards[moverIndex].stage = after
        cards[moverIndex].updatedTick = tick
        stageByID[cards[moverIndex].id] = after
        if after == .review && cards[moverIndex].id == "ac-01" {
            cards[moverIndex].needsHumanReason = "approval required"
        } else if after == .landed || after == .queued {
            cards[moverIndex].needsHumanReason = nil
        }

        let moved = cards[moverIndex]
        recentEvents.insert(
            DemoFactoryEvent(
                cardID: moved.id,
                title: moved.title,
                host: moved.host,
                fromStage: before,
                toStage: after,
                tick: tick
            ),
            at: 0
        )
        if recentEvents.count > 20 {
            recentEvents.removeLast(recentEvents.count - 20)
        }

        seq += 1
        continuation.yield(
            .notification(
                ServeNotification(
                    method: "changed",
                    topic: "tasks",
                    seq: seq,
                    reason: "\(moved.id): \(before.label) -> \(after.label)",
                    kind: "ids",
                    fingerprint: "demo-\(tick)",
                    changedIds: [moved.id]
                )
            )
        )
        seq += 1
        continuation.yield(
            .notification(
                ServeNotification(
                    method: "changed",
                    topic: "agents",
                    seq: seq,
                    reason: "heartbeat-\(tick)",
                    kind: "full",
                    fingerprint: "demo-agents-\(tick)"
                )
            )
        )
    }

    /// Returns the current simulated Factory lane snapshot (cards, host lanes, and transitions).
    public func factoryState() -> DemoFactoryState {
        DemoFactoryState(tick: tick, cards: cards, recentEvents: recentEvents)
    }

    /// Returns tick-animated, schema-validated `abacus.card.v1` probe cards across simulated hosts
    /// exercising all 8 constrained primitives (`section`, `stat`, `progress`, `badge`, `kv_list`,
    /// `table`, `sparkline`, `action`) with zero external binaries or network calls.
    public func probeCards() -> [ProbeCardPayload] {
        Self.demoProbeCards(tick: tick, now: clock())
    }

    // MARK: - AbacusAPI Reads

    public func version() async throws -> Report {
        Report(
            schemaVersion: Contract.supportedSchemaVersion,
            version: "demo-in-process",
            modules: [],
            bundled: Bundled(
                embedded: true,
                line: "In-process demo mode (zero external binaries)",
                total: 0,
                verified: 0,
                elsewhere: nil,
                unusable: nil
            ),
            addons: nil,
            overview: nil,
            domains: nil,
            contract: ContractInfo(
                schemaVersion: Contract.supportedSchemaVersion,
                errorCodes: ErrorCode.allCases.count,
                planDigest: true,
                serve: true,
                capabilities: ["demo", "factory", "in-process"]
            ),
            demo: true
        )
    }

    public func doctor() async throws -> Report {
        Report(
            schemaVersion: Contract.supportedSchemaVersion,
            version: "demo-in-process",
            modules: [],
            bundled: Bundled(
                embedded: true,
                line: "In-process App Store demo backend",
                total: 0,
                verified: 0,
                elsewhere: nil,
                unusable: nil
            ),
            overview: Overview(
                headline: "Demo mode (invented sample data)",
                ready: true,
                onboarding: false,
                attention: nil,
                bundled: Bundled(
                    embedded: true,
                    line: "In-process App Store demo backend",
                    total: 0,
                    verified: 0,
                    elsewhere: nil,
                    unusable: nil
                ),
                addons: nil,
                domainLines: [
                    DomainLine(domain: "board", title: "Board", state: .connected, line: "2 demo threads", guide: nil),
                    DomainLine(domain: "tasks", title: "Tasks", state: .connected, line: "\(cards.count) demo cards", guide: nil),
                    DomainLine(domain: "leases", title: "Leases", state: .connected, line: "2 demo leases", guide: nil),
                    DomainLine(domain: "queues", title: "Queues", state: .connected, line: "\(activeRunCount) active lanes", guide: nil),
                    DomainLine(domain: "agents", title: "Agents", state: .connected, line: "3 simulated agents", guide: nil),
                ],
                tools: []
            ),
            domains: nil,
            contract: nil,
            demo: true
        )
    }

    public func status() async throws -> Report {
        let domains = StatusDomains(
            agents: try await agents(),
            board: try await board(),
            leases: try await leases(),
            queues: try await queues(),
            tasks: try await tasksSummary(),
            workspace: nil
        )
        return Report(
            schemaVersion: Contract.supportedSchemaVersion,
            version: "demo-in-process",
            modules: [],
            bundled: nil,
            addons: nil,
            overview: nil,
            domains: domains,
            contract: nil,
            demo: true
        )
    }

    public func board() async throws -> BoardReport {
        let stamp = isoTimestamp(clock())
        return BoardReport(
            domain: "board",
            title: "Board",
            state: .connected,
            source: "demo",
            summary: "2 channels, 2 threads (demo data)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            channels: [
                BoardChannel(path: "fleet/factory", messages: 4, threads: 1),
                BoardChannel(path: "fleet/releases", messages: 2, threads: 1),
            ],
            tasks: [
                BoardTask(
                    id: "bt-1",
                    state: "claimed",
                    channel: "fleet/factory",
                    claimant: "claude@macmini",
                    cut: nil,
                    text: "Verify App Sandbox entitlements before TestFlight upload",
                    until: nil
                ),
            ],
            threads: [
                BoardThread(
                    root: BoardMessage(
                        id: "bm-1",
                        at: stamp,
                        author: "ada/claude",
                        channel: "fleet/factory",
                        cut: nil,
                        text: "Factory lanes nominal on macmini, nucbox, and hetzner-1 (tick \(tick))."
                    ),
                    replies: 1,
                    last: BoardMessage(
                        id: "bm-2",
                        at: stamp,
                        author: "mei/codex",
                        channel: "fleet/factory",
                        cut: nil,
                        text: "Card \(recentEvents.first?.cardID ?? "ac-01") moved to \(recentEvents.first?.toStage.label ?? "Review")."
                    )
                ),
            ],
            truncated: nil
        )
    }

    public func leases() async throws -> LeasesReport {
        let activeCards = cards.filter { $0.stage == .active || $0.stage == .review }
        let items = activeCards.map { card in
            Lease(
                resource: card.id,
                state: .held,
                holder: "\(card.assignee)@\(card.host)",
                expiresAt: "12m"
            )
        }
        return LeasesReport(
            domain: "leases",
            title: "Leases",
            state: .connected,
            source: "demo",
            summary: "\(items.count) held (demo data)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            leases: items
        )
    }

    public func queues() async throws -> QueuesReport {
        let nowStr = isoTimestamp(clock())
        let runs = cards.compactMap { card -> QueueRun? in
            guard card.stage == .active || card.stage == .review else { return nil }
            return QueueRun(
                issue: card.id,
                state: "running",
                phase: card.stage == .review ? "pr-review" : "implement",
                machine: card.host,
                workflow: card.workflow,
                stalled: false
            )
        }
        let queued = cards.compactMap { card -> QueueItem? in
            guard card.stage == .queued else { return nil }
            return QueueItem(
                id: card.id,
                title: card.title,
                blocked: !card.blockedBy.isEmpty
            )
        }
        let attention = cards.compactMap { card -> QueueAttention? in
            guard let reason = card.needsHumanReason else { return nil }
            return QueueAttention(
                issue: card.id,
                reason: reason,
                detail: "\(card.title) on \(card.host)"
            )
        }
        let history = cards.compactMap { card -> QueueHistory? in
            guard card.stage == .landed else { return nil }
            return QueueHistory(
                issue: card.id,
                title: card.title,
                outcome: "completed",
                updatedAt: nowStr
            )
        }
        return QueuesReport(
            domain: "queues",
            title: "Queues",
            state: .connected,
            source: "demo",
            summary: "\(runs.count) active, \(queued.count) queued, \(attention.count) need attention (demo data)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            attention: attention,
            history: history,
            queue: queued,
            runs: runs
        )
    }

    public func agents() async throws -> AgentsReport {
        let now = clock()
        let nowStr = isoTimestamp(now)
        let fiveHourReset = isoTimestamp(now.addingTimeInterval(2 * 3600))
        let sevenDayReset = isoTimestamp(now.addingTimeInterval(3 * 24 * 3600))

        // Animated quota percentages smoothly step across ticks while staying within [15, 92].
        let claude5h = Double(28 + (tick * 7) % 64)
        let claude7d = Double(41 + (tick * 3) % 45)
        let codex5h = Double(19 + (tick * 5) % 58)
        let codex30d = Double(33 + (tick * 2) % 42)

        let claudeTokens = 42_000 + tick * 1_850
        let codexTokens = 29_500 + tick * 1_240
        let geminiTokens = 16_200 + tick * 790

        let activeFocus = cards.first(where: { $0.stage == .active }) ?? cards[0]
        let reviewFocus = cards.first(where: { $0.stage == .review }) ?? cards[1]

        let agentList: [Agent] = [
            Agent(
                id: "demo-claude-macmini",
                harness: "Claude Code",
                state: .running,
                source: "demo",
                sources: ["demo"],
                pid: 4101,
                sessionId: "sess-demo-claude",
                repo: "abacus",
                branch: "feat/factory-lanes",
                worktree: nil,
                cwd: "/demo/abacus",
                model: "claude-opus-4-6",
                task: "\(activeFocus.id): \(activeFocus.title)",
                lastActivity: nowStr,
                tokens: claudeTokens,
                contextPct: min(94.0, 32.0 + Double((tick * 4) % 52)),
                contextTokens: claudeTokens,
                contextWindow: 200_000,
                turnTokens: [980, 1_420, 1_190, 1_610 + (tick * 90) % 700],
                git: AgentGit(added: 2, modified: 3),
                costUsd: 1.84 + Double(tick) * 0.06,
                term: AgentTerm(kind: "rex", ref: "macmini:factory-1", command: nil),
                ports: nil,
                children: nil,
                subagents: [
                    AgentSubagent(name: "swift-verifier", state: "running", tokens: 4_200 + tick * 120),
                ]
            ),
            Agent(
                id: "demo-codex-nucbox",
                harness: "Codex",
                state: reviewFocus.needsHumanReason != nil ? .waiting : .running,
                source: "demo",
                sources: ["demo"],
                pid: 4102,
                sessionId: "sess-demo-codex",
                repo: "abacus",
                branch: "feat/probes-http",
                worktree: nil,
                cwd: "/demo/abacus",
                model: "gpt-5.3-codex",
                task: "\(reviewFocus.id): \(reviewFocus.title)",
                lastActivity: nowStr,
                tokens: codexTokens,
                contextPct: min(88.0, 24.0 + Double((tick * 3) % 48)),
                contextTokens: codexTokens,
                contextWindow: 128_000,
                turnTokens: [740, 890, 1_050, 1_120 + (tick * 70) % 500],
                git: AgentGit(added: 1, modified: 2),
                costUsd: 0.92 + Double(tick) * 0.04,
                term: AgentTerm(kind: "rex", ref: "nucbox:probes-2", command: nil),
                ports: nil,
                children: nil,
                subagents: nil
            ),
            Agent(
                id: "demo-gemini-hetzner",
                harness: "Gemini",
                state: tick % 3 == 0 ? .idle : .running,
                source: "demo",
                sources: ["demo"],
                pid: 4103,
                sessionId: "sess-demo-gemini",
                repo: "abacus",
                branch: "docs/rex-probes",
                worktree: nil,
                cwd: "/demo/abacus",
                model: "gemini-2.5-pro",
                task: "Streaming telemetry checks on hetzner-1",
                lastActivity: nowStr,
                tokens: geminiTokens,
                contextPct: min(75.0, 18.0 + Double((tick * 2) % 40)),
                contextTokens: geminiTokens,
                contextWindow: 1_000_000,
                turnTokens: [410, 520, 610, 590 + (tick * 45) % 300],
                git: AgentGit(added: 0, modified: 1),
                costUsd: 0.31 + Double(tick) * 0.02,
                term: AgentTerm(kind: "rex", ref: "hetzner-1:docs-3", command: nil),
                ports: nil,
                children: nil,
                subagents: nil
            ),
        ]

        let rateLimits: [RateLimit] = [
            RateLimit(
                harness: "Claude Code",
                fiveHourPct: claude5h,
                fiveHourResetsAt: fiveHourReset,
                sevenDayPct: claude7d,
                sevenDayResetsAt: sevenDayReset,
                updatedAt: nowStr,
                longWindowMinutes: 10_080,
                shortWindowMinutes: 300,
                stale: false
            ),
            RateLimit(
                harness: "Codex",
                fiveHourPct: codex5h,
                fiveHourResetsAt: fiveHourReset,
                sevenDayPct: codex30d,
                sevenDayResetsAt: sevenDayReset,
                updatedAt: nowStr,
                longWindowMinutes: 43_200,
                shortWindowMinutes: 300,
                stale: false
            ),
        ]

        let tokenRate = 240.0 + Double((tick * 37) % 190)
        return AgentsReport(
            domain: "agents",
            title: "Agents",
            state: .connected,
            source: "demo",
            summary: "\(agentList.count) running agents (demo data)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            agents: agentList,
            notes: ["Demo mode: simulated heartbeats and quota/pace bars (tick \(tick))."],
            orphanPorts: nil,
            rateLimits: rateLimits,
            tokenRate: tokenRate,
            host: HostVitals(
                cpuPercent: 24.0 + Double((tick * 9) % 38),
                memUsed: 9_600_000_000 + Int64(tick % 5) * 128_000_000,
                memTotal: 32_000_000_000,
                load: [1.45, 1.32, 1.18]
            )
        )
    }

    public func tasksSummary() async throws -> TasksReport {
        let counts = computeCounts()
        let nowStr = isoTimestamp(clock())
        let recent = cards.map { card in
            RecentTask(
                id: card.id,
                title: card.title,
                status: effectiveStatus(for: card),
                priority: card.priority,
                type: "feature",
                assignee: card.assignee,
                labels: card.labels,
                dependsOn: card.blockedBy.isEmpty ? nil : card.blockedBy,
                updatedAt: nowStr
            )
        }
        let readyCards = cards.filter { effectiveStatus(for: $0) == .open }
        let topPicks = readyCards.prefix(3).map { card in
            Pick(id: card.id, reasons: ["ready in \(card.host) queue"], score: 1.0, title: card.title, unblocks: 1)
        }
        return TasksReport(
            domain: "tasks",
            title: "Tasks",
            state: .connected,
            source: "demo",
            summary: "\(counts.total) tasks (\(counts.ready) ready, \(counts.inProgress) active, \(counts.closed) landed)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            counts: counts,
            insights: TaskInsights(
                domain: "insights",
                title: "Insights",
                state: .connected,
                source: "demo",
                summary: "\(counts.ready) actionable",
                reason: nil,
                howToConnect: nil,
                setup: nil,
                demo: true,
                blockers: nil,
                bottlenecks: nil,
                criticalPath: nil,
                criticalPathNote: nil,
                cycles: nil,
                empty: false,
                graphEdges: cards.reduce(0) { $0 + $1.blockedBy.count },
                graphNodes: cards.count,
                influencers: nil,
                topPicks: topPicks,
                totalActionable: counts.ready,
                totalBlocked: counts.blocked,
                tracks: nil
            ),
            recent: recent
        )
    }

    public func taskList(_ q: TaskQuery) async throws -> TaskListReport {
        let filtered = filterCards(preset: q.preset, query: q.query)
        let rowsAll = filtered.map(makeTaskRow)
        let sliced = slice(rowsAll, offset: 0, limit: q.limit)
        let counts = computeCounts()
        return TaskListReport(
            domain: "tasks",
            title: "Tasks",
            state: .connected,
            source: "demo",
            summary: "\(rowsAll.count) of \(cards.count) tasks (demo data)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            depsUnknown: false,
            descending: q.reverse,
            matched: rowsAll.count,
            offset: 0,
            limit: q.limit > 0 ? q.limit : nil,
            preset: q.preset,
            query: q.query.isEmpty ? nil : q.query,
            readAt: isoTimestamp(clock()),
            ready: counts.ready,
            rows: sliced,
            sort: q.sort ?? "priority",
            total: cards.count,
            tracker: "demo-fleet",
            warnings: nil,
            progress: nil
        )
    }

    public func taskTree(_ q: TaskQuery) async throws -> TaskTreeReport {
        let filtered = filterCards(preset: q.preset, query: q.query)
        let nowStr = isoTimestamp(clock())
        let rows = filtered.map { card in
            let st = effectiveStatus(for: card)
            return TaskTreeRow(
                id: card.id,
                title: card.title,
                status: st,
                priority: card.priority,
                depth: 0,
                type: "feature",
                assignee: card.assignee,
                labels: card.labels,
                createdAt: nowStr,
                updatedAt: nowStr,
                deferUntil: nil,
                age: "\(max(1, tick - card.updatedTick + 1))m",
                blocks: 0,
                blockedBy: card.blockedBy.count,
                blocked: st == .blocked,
                ready: st == .open,
                parent: nil,
                childDone: nil,
                childTotal: nil,
                comments: 0,
                heldBy: (card.stage == .active || card.stage == .review) ? "\(card.assignee)@\(card.host)" : nil,
                context: nil,
                workspace: "demo-fleet",
                folded: false,
                hasChildren: false,
                hidden: nil
            )
        }
        let counts = computeCounts()
        return TaskTreeReport(
            domain: "tasks",
            title: "Tasks",
            state: .connected,
            source: "demo",
            summary: "\(rows.count) of \(cards.count) tasks (demo data)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            rows: rows,
            matched: rows.count,
            preset: q.preset,
            ready: counts.ready,
            shown: rows.count,
            sort: q.sort ?? "priority",
            total: cards.count,
            descending: q.reverse,
            folded: 0,
            foldsPaused: false,
            orphans: 0,
            parentCycles: nil,
            query: q.query.isEmpty ? nil : q.query,
            readAt: nowStr,
            tracker: "demo-fleet",
            warnings: nil
        )
    }

    public func taskBoard(_ q: KanbanQuery) async throws -> KanbanReport {
        let filtered = filterCards(preset: q.closed ? "all" : "open", query: q.query)
        let stages: [DemoFactoryStage] = q.closed ? DemoFactoryStage.allCases : [.queued, .active, .review]
        var buckets: [DemoFactoryStage: (cards: [KanbanCard], blocked: Int, p0p1: Int)] = Dictionary(
            minimumCapacity: stages.count
        )
        for card in filtered {
            let st = effectiveStatus(for: card)
            let isBlocked = st == .blocked
            let kc = KanbanCard(
                id: card.id,
                title: card.title,
                status: st,
                priority: card.priority,
                type: "feature",
                assignee: "\(card.assignee)@\(card.host)",
                age: "\(max(1, tick - card.updatedTick + 1))m",
                blocked: isBlocked,
                blockedBy: card.blockedBy.count,
                blocks: 0,
                ready: st == .open,
                workspace: "demo-fleet"
            )
            var bucket = buckets[card.stage] ?? ([], 0, 0)
            bucket.cards.append(kc)
            if isBlocked { bucket.blocked += 1 }
            if card.priority <= 1 { bucket.p0p1 += 1 }
            buckets[card.stage] = bucket
        }
        var shown = 0
        let columns: [KanbanColumn] = stages.map { stage in
            let bucket = buckets[stage] ?? ([], 0, 0)
            shown += bucket.cards.count
            return KanbanColumn(
                key: stage.rawValue,
                title: stage.label,
                count: bucket.cards.count,
                cards: bucket.cards,
                blocked: bucket.blocked,
                p0p1: bucket.p0p1,
                folded: false
            )
        }
        let landedHidden = q.closed ? 0 : cards.count { $0.stage == .landed }
        return KanbanReport(
            domain: "tasks",
            title: "Factory Board",
            state: .connected,
            source: "demo",
            summary: "\(filtered.count) cards across \(columns.count) lanes (demo data)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            columns: columns,
            group: q.group,
            shown: shown,
            total: cards.count,
            closedHidden: landedHidden,
            depsUnknown: false,
            query: q.query.isEmpty ? nil : q.query,
            readAt: isoTimestamp(clock()),
            tracker: "demo-fleet",
            warnings: nil
        )
    }

    public func taskDetail(id: String) async throws -> TaskDetailReport {
        guard TaskChange.validID(id) else { throw TaskChange.Invalid.id(id) }
        guard let card = cards.first(where: { $0.id == id }) else {
            throw AbacusError.tool(code: .notFound, message: "No demo task \(id).", retryable: false)
        }
        let row = makeTaskRow(card)
        let blockers = card.blockedBy.compactMap { blockerID -> TaskRef? in
            guard let b = cards.first(where: { $0.id == blockerID }) else { return nil }
            return TaskRef(id: b.id, status: effectiveStatus(for: b), title: b.title)
        }
        let nowStr = isoTimestamp(clock())
        return TaskDetailReport(
            domain: "tasks",
            title: card.title,
            state: .connected,
            source: "demo",
            summary: "\(card.stage.label) on \(card.host)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            row: row,
            description: "Simulated Factory card running workflow '\(card.workflow)' on host '\(card.host)' (stage: \(card.stage.label)).",
            design: nil,
            notes: card.needsHumanReason.map { "Needs input: \($0)" },
            acceptance: "Demo data — zero files or external services touched.",
            closeReason: card.stage == .landed ? "Landed in demo simulation" : nil,
            closedAt: card.stage == .landed ? nowStr : nil,
            comments: [
                TaskComment(
                    author: "\(card.assignee)@\(card.host)",
                    text: "Current stage: \(card.stage.label) (tick \(card.updatedTick))",
                    createdAt: nowStr,
                    age: "1m"
                ),
            ],
            parent: nil,
            blockedBy: blockers.isEmpty ? nil : blockers,
            blocks: nil,
            children: nil
        )
    }

    public func taskGraph(_ r: GraphRequest) async throws -> GraphReport {
        if let id = r.id, !TaskChange.validID(id) { throw TaskChange.Invalid.id(id) }
        var nodes: [GraphNode] = []
        nodes.reserveCapacity(cards.count)
        var edges: [GraphEdge] = []
        var layer0: [String] = []
        var layer1: [String] = []
        for (idx, card) in cards.enumerated() {
            let st = effectiveStatus(for: card)
            let layer = card.blockedBy.isEmpty ? 0 : 1
            nodes.append(GraphNode(
                id: card.id,
                title: card.title,
                status: st,
                priority: card.priority,
                layer: layer,
                order: idx,
                blocked: st == .blocked,
                blockedBy: card.blockedBy.count,
                blocks: 0,
                bottleneck: false,
                focus: r.id == card.id,
                inCycle: false,
                missing: nil,
                onChain: !card.blockedBy.isEmpty,
                ready: st == .open,
                selfDependency: false
            ))
            if layer == 0 {
                layer0.append(card.id)
            } else {
                layer1.append(card.id)
                for dep in card.blockedBy {
                    edges.append(GraphEdge(from: dep, to: card.id, drawn: true))
                }
            }
        }
        return GraphReport(
            domain: "tasks",
            title: "Graph",
            state: .connected,
            source: "demo",
            summary: "\(nodes.count) nodes, \(edges.count) edges (demo data)",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: true,
            schemaVersion: Contract.supportedSchemaVersion,
            mode: r.id == nil ? "whole" : "focus",
            nodes: nodes,
            total: nodes.count,
            edges: edges,
            layers: [
                GraphLayerInfo(layer: 0, nodes: layer0, more: nil),
                GraphLayerInfo(layer: 1, nodes: layer1, more: nil),
            ],
            outline: nil,
            chain: nil,
            components: 1,
            crossLinks: 0,
            cycles: nil,
            depth: r.depth,
            focus: r.id,
            hidden: 0,
            isolated: 0,
            marksSource: "demo",
            openBlockers: edges.count,
            selfDependencies: nil,
            unblocks: nil
        )
    }

    public func taskHistory(id: String, limit: Int?) async throws -> HistoryReport {
        guard TaskChange.validID(id) else { throw TaskChange.Invalid.id(id) }
        let nowStr = isoTimestamp(clock())
        let matching = recentEvents.filter { $0.cardID == id }.map { ev in
            HistoryEvent(
                at: nowStr,
                kind: "stage",
                actor: ev.host,
                detail: "\(ev.fromStage.label) -> \(ev.toStage.label)"
            )
        }
        let all = matching.isEmpty
            ? [HistoryEvent(at: nowStr, kind: "created", actor: "demo", detail: "Seeded in demo mode")]
            : matching
        let limited = limit.map { $0 > 0 ? Array(all.prefix($0)) : all } ?? all
        return HistoryReport(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: true,
            id: id,
            readAt: nowStr,
            events: limited,
            truncated: limited.count < all.count
        )
    }

    public func search(_ input: SearchInput, limit: Int?) async throws -> SearchReport {
        guard !input.query.isEmpty, !input.query.hasPrefix("-") else {
            throw AbacusError.tool(code: .usage, message: "Enter something to search for.", retryable: false)
        }
        let needle = input.query.lowercased()
        let allowed = Set(input.domains.isEmpty ? SearchInput.domains : input.domains)
        var groups: [SearchGroup] = []
        let cap = max(1, limit ?? 20)

        if allowed.contains("tasks") {
            let isASCII = needle.utf8.allSatisfy { $0 < 0x80 }
            var hits: [SearchResult] = []
            hits.reserveCapacity(min(cap, cards.count))
            for card in cards {
                guard Self.containsLowercased(card.id, needle: needle, isASCIINeedle: isASCII)
                    || Self.containsLowercased(card.title, needle: needle, isASCIINeedle: isASCII)
                    || Self.containsLowercased(card.host, needle: needle, isASCIINeedle: isASCII)
                    || Self.containsLowercased(card.stage.label, needle: needle, isASCIINeedle: isASCII)
                else { continue }
                hits.append(SearchResult(
                    domain: "tasks",
                    id: card.id,
                    kind: "task",
                    label: card.stage.label,
                    rank: hits.count,
                    title: card.title,
                    age: "1m",
                    matched: [needle],
                    meta: card.host,
                    snippet: "\(card.stage.label) on \(card.host)",
                    stale: false,
                    status: effectiveStatus(for: card).raw,
                    target: card.id
                ))
                if hits.count >= cap { break }
            }
            if !hits.isEmpty {
                groups.append(SearchGroup(domain: "tasks", title: "Tasks", total: hits.count, results: hits, truncated: nil))
            }
        }

        let total = groups.reduce(0) { $0 + $1.total }
        return SearchReport(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: true,
            query: input.query,
            total: total,
            domains: [
                SearchDomainInfo(
                    domain: "tasks",
                    title: "Tasks",
                    state: "searched",
                    docs: cards.count,
                    age: "0s",
                    readAt: isoTimestamp(clock()),
                    reason: nil,
                    stale: false
                ),
            ],
            groups: groups
        )
    }

    public func setupState() async throws -> SetupReport {
        SetupReport(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: true,
            planDigest: Self.demoDigest,
            steps: [],
            results: nil,
            error: nil
        )
    }

    public func configShow() async throws -> ConfigShow {
        ConfigShow(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: true,
            path: "(in-process demo)",
            actor: "demo-reviewer",
            agentCommand: nil,
            boardUrl: nil,
            lambeConfig: nil,
            searchHistory: nil,
            trackerDir: "/demo/abacus",
            roots: ["/demo"],
            exclude: nil,
            ui: nil,
            sources: nil,
            projectPath: nil
        )
    }

    public func workspaces() async throws -> WorkspacesReport {
        let counts = computeCounts()
        return WorkspacesReport(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: true,
            roots: ["/demo"],
            truncated: false,
            notes: ["Demo mode: invented sample workspaces."],
            workspaces: [
                WorkspaceRow(
                    name: "demo-fleet",
                    dir: "/demo/abacus",
                    source: "demo",
                    state: "ready",
                    error: nil,
                    problem: nil,
                    suggest: nil,
                    tasks: counts.total,
                    open: counts.open,
                    ready: counts.ready,
                    blocked: counts.blocked
                ),
            ],
            totals: counts
        )
    }

    public func suggestedWorkspaces() async throws -> WorkspacesReport {
        try await workspaces()
    }

    // MARK: - AbacusAPI Writes (read-only demo gate)

    public func plan(_ change: TaskChange) async throws -> WritePlan {
        try change.validate()
        return WritePlan(
            change: change,
            planID: "plan_demo_\(tick)",
            generation: 1,
            digest: Self.demoDigest,
            lines: [
                "Demo preview: \(String(describing: change))",
                "Demo mode is read-only — nothing will be written to disk.",
            ],
            context: ["demo-fleet (in-process)"],
            warnings: ["Demo data cannot be modified."],
            argv: [],
            items: [],
            skipped: [],
            expiresAt: isoTimestamp(clock().addingTimeInterval(300)),
            demo: true,
            applyArguments: nil
        )
    }

    public func apply(_ plan: WritePlan) async -> WriteOutcome {
        .notApplied(
            .tool(
                code: .refused,
                message: "Demo data cannot be changed (nothing was written).",
                retryable: false
            )
        )
    }

    public func discard(_ plan: WritePlan) async {}

    // MARK: - Helpers

    private static let demoDigest = String(repeating: "0", count: 64)

    private var activeRunCount: Int {
        cards.count { $0.stage == .active || $0.stage == .review }
    }

    private func effectiveStatus(for card: DemoFactoryCard) -> TaskStatus {
        if card.stage == .queued && !card.blockedBy.isEmpty {
            let hasOpenBlocker = card.blockedBy.contains { blockerID in
                stageByID[blockerID] != .landed
            }
            if hasOpenBlocker {
                return .blocked
            }
        }
        return card.stage.taskStatus
    }

    private func computeCounts() -> TasksCounts {
        var blocked = 0, closed = 0, inProgress = 0, open = 0, ready = 0
        for card in cards {
            switch effectiveStatus(for: card) {
            case .open:
                open += 1
                ready += 1
            case .inProgress:
                inProgress += 1
            case .blocked:
                blocked += 1
            case .closed:
                closed += 1
            default:
                break
            }
        }
        return TasksCounts(
            blocked: blocked,
            closed: closed,
            deferred: 0,
            inProgress: inProgress,
            open: open,
            ready: ready,
            total: cards.count
        )
    }

    private func filterCards(preset: String, query: String) -> [DemoFactoryCard] {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let isASCII = needle.utf8.allSatisfy { $0 < 0x80 }
        let presetLower = preset.lowercased()
        return cards.filter { card in
            let st = effectiveStatus(for: card)
            let matchesPreset: Bool
            switch presetLower {
            case "all": matchesPreset = true
            case "closed": matchesPreset = (st == .closed)
            case "blocked": matchesPreset = (st == .blocked)
            case "ready": matchesPreset = (st == .open)
            default: matchesPreset = (st != .closed)
            }
            guard matchesPreset else { return false }
            guard !needle.isEmpty else { return true }
            return Self.containsLowercased(card.id, needle: needle, isASCIINeedle: isASCII)
                || Self.containsLowercased(card.title, needle: needle, isASCIINeedle: isASCII)
                || Self.containsLowercased(card.host, needle: needle, isASCIINeedle: isASCII)
                || Self.containsLowercased(card.assignee, needle: needle, isASCIINeedle: isASCII)
                || Self.containsLowercased(card.stage.label, needle: needle, isASCIINeedle: isASCII)
        }
    }

    private static func containsLowercased(_ haystack: String, needle: String, isASCIINeedle: Bool) -> Bool {
        if !isASCIINeedle {
            return haystack.lowercased().contains(needle)
        }
        let nBytes = needle.utf8
        let hBytes = haystack.utf8
        let nCount = nBytes.count
        let hCount = hBytes.count
        guard nCount <= hCount else { return false }
        guard let firstTarget = nBytes.first else { return true }
        let firstUpper: UInt8 = (firstTarget >= 0x61 && firstTarget <= 0x7A) ? firstTarget - 32 : firstTarget

        let lastStart = hBytes.index(hBytes.startIndex, offsetBy: hCount - nCount)
        var start = hBytes.startIndex
        while true {
            let b = hBytes[start]
            if b == firstTarget || b == firstUpper {
                var hi = hBytes.index(after: start)
                var ni = nBytes.index(after: nBytes.startIndex)
                var matched = true
                while ni < nBytes.endIndex {
                    let hb = hBytes[hi]
                    let lowered: UInt8 = (hb >= 0x41 && hb <= 0x5A) ? hb + 32 : hb
                    if lowered != nBytes[ni] {
                        matched = false
                        break
                    }
                    hBytes.formIndex(after: &hi)
                    nBytes.formIndex(after: &ni)
                }
                if matched { return true }
            }
            if start == lastStart { break }
            hBytes.formIndex(after: &start)
        }
        return false
    }

    private func makeTaskRow(_ card: DemoFactoryCard) -> TaskRow {
        let st = effectiveStatus(for: card)
        let nowStr = isoTimestamp(clock())
        return TaskRow(
            id: card.id,
            title: card.title,
            status: st,
            priority: card.priority,
            type: "feature",
            assignee: card.assignee,
            labels: card.labels,
            createdAt: nowStr,
            updatedAt: nowStr,
            deferUntil: nil,
            age: "\(max(1, tick - card.updatedTick + 1))m",
            blocks: 0,
            blockedBy: card.blockedBy.count,
            blocked: st == .blocked,
            ready: st == .open,
            parent: nil,
            childDone: nil,
            childTotal: nil,
            comments: 1,
            heldBy: (card.stage == .active || card.stage == .review) ? "\(card.assignee)@\(card.host)" : nil,
            workspace: "demo-fleet"
        )
    }

    private func slice<T>(_ items: [T], offset: Int, limit: Int) -> [T] {
        guard offset < items.count else { return [] }
        let tail = items[offset...]
        if limit > 0 {
            return Array(tail.prefix(limit))
        }
        return Array(tail)
    }

    private func isoTimestamp(_ date: Date) -> String {
        ProbeRFC3339.format(date)
    }

    private static func initialCards() -> [DemoFactoryCard] {
        [
            DemoFactoryCard(
                id: "ac-01",
                title: "Ship sandboxed App Store demo engine",
                host: "macmini",
                stage: .review,
                workflow: "mas-release",
                assignee: "claude",
                priority: 0,
                labels: ["macos", "sandbox"],
                needsHumanReason: "approval required",
                updatedTick: 0
            ),
            DemoFactoryCard(
                id: "ac-02",
                title: "Stream HTTP abacus.quota.v1 probes with TTL cache",
                host: "nucbox",
                stage: .active,
                workflow: "ship",
                assignee: "codex",
                priority: 1,
                labels: ["probes", "quota"],
                updatedTick: 0
            ),
            DemoFactoryCard(
                id: "ac-03",
                title: "Render live Factory host lanes and moving cards",
                host: "hetzner-1",
                stage: .queued,
                workflow: "ui",
                assignee: "gemini",
                priority: 1,
                labels: ["factory", "ui"],
                updatedTick: 0
            ),
            DemoFactoryCard(
                id: "ac-04",
                title: "Evaluate GPU batch worker recovery",
                host: "colab-gpu",
                stage: .queued,
                workflow: "eval",
                assignee: "claude",
                priority: 2,
                labels: ["gpu"],
                blockedBy: ["ac-02"],
                updatedTick: 0
            ),
            DemoFactoryCard(
                id: "ac-05",
                title: "Define abacus.quota.v1 and abacus.spend.v1 schemas",
                host: "nucbox",
                stage: .landed,
                workflow: "contracts",
                assignee: "codex",
                priority: 1,
                labels: ["schema"],
                updatedTick: 0
            ),
        ]
    }
}
