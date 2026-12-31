import Foundation

/// Live, zero-subprocess `AbacusAPI` implementation for iOS, iPadOS, and sandboxed Mac App Store
/// builds (Refs #403).
///
/// Aggregates all configured sandbox-safe sources concurrently without spawning any child process:
/// 1. Remote `abacus up` hosts via `RemoteHostProbeClient` (`/healthz`, `/v1/cards`, `/v1/quota`,
///    `/v1/spend`, `/v1/tasks`) using iCloud-synced hosts and Keychain Bearer tokens.
/// 2. GitHub repositories via `GitHubRESTClient` (`GET /repos/{owner}/{repo}/issues` with ETag cache).
/// 3. Local security-scoped task folders via `LocalTasksReader` (`TODO.md` / `TASKS.md` / `.beads`).
public actor SandboxFleetBackend: AbacusAPI {
    public typealias GitHubFetcher = @Sendable (_ repo: SyncedGitHubRepo, _ token: String?) async throws -> TaskSourceSnapshot
    public typealias LocalFolderReader = @Sendable (_ url: URL, _ now: Date) throws -> TaskSourceSnapshot

    /// Point-in-time unified state produced by polling all enabled sandbox sources.
    public struct AggregatedState: Sendable, Equatable {
        public let collectedAt: Date
        public let hasConfiguredSources: Bool
        public let fleet: RemoteFleetSnapshot
        public let tasks: TaskSourceSnapshot
        public let workspaces: [WorkspaceRow]
        public let warnings: [String]
        public let folderPaths: [String]

        public init(
            collectedAt: Date,
            hasConfiguredSources: Bool,
            fleet: RemoteFleetSnapshot,
            tasks: TaskSourceSnapshot,
            workspaces: [WorkspaceRow],
            warnings: [String],
            folderPaths: [String]
        ) {
            self.collectedAt = collectedAt
            self.hasConfiguredSources = hasConfiguredSources
            self.fleet = fleet
            self.tasks = tasks
            self.workspaces = workspaces
            self.warnings = warnings
            self.folderPaths = folderPaths
        }
    }

    public nonisolated let events: AsyncStream<ServeEvent>
    private let eventsOut: AsyncStream<ServeEvent>.Continuation

    private let syncStore: HostConfigSyncStore
    private let probeClient: RemoteHostProbeClient
    private let githubFetcher: GitHubFetcher
    private let localFolderReader: LocalFolderReader
    private let appVersion: String
    private let cacheTTL: TimeInterval
    private let now: @Sendable () -> Date

    private var cachedState: AggregatedState?

    private static let connectHint = "Connect a remote Abacus host, GitHub repository, or local task folder in Settings."

    public init(
        syncStore: HostConfigSyncStore = .shared,
        probeClient: RemoteHostProbeClient = RemoteHostProbeClient(),
        githubClient: GitHubRESTClient = GitHubRESTClient(),
        githubFetcher: GitHubFetcher? = nil,
        localFolderReader: @escaping LocalFolderReader = { url, now in try LocalTasksReader.read(url, now: now) },
        appVersion: String = "0.0.0",
        cacheTTL: TimeInterval = 5.0,
        now: @escaping @Sendable () -> Date = Date.init
    ) {
        self.syncStore = syncStore
        self.probeClient = probeClient
        self.githubFetcher = githubFetcher ?? { repo, token in
            try await githubClient.fetchIssueSnapshot(repoSlug: repo.id, state: .all, token: token)
        }
        self.localFolderReader = localFolderReader
        self.appVersion = appVersion
        self.cacheTTL = max(0, cacheTTL)
        self.now = now
        (events, eventsOut) = AsyncStream.makeStream(bufferingPolicy: .bufferingNewest(16))
    }

    // MARK: - Lifecycle

    public var mode: EngineMode { .spawn }

    public func start() async {
        eventsOut.yield(.state(.ready))
    }

    public func shutdown() async {
        eventsOut.yield(.state(.stopped))
        eventsOut.finish()
    }

    /// Drops the short-lived aggregated cache so the next read polls all enabled sources immediately.
    public func invalidateCache() {
        cachedState = nil
    }

    // MARK: - Live Aggregation & Fleet Projections

    /// Polls all enabled remote hosts, GitHub repositories, and local folder bookmarks concurrently.
    /// Within `cacheTTL`, returns the cached snapshot unless `force == true` or no sources were
    /// configured yet (so adding the first source in Settings takes effect immediately).
    public func aggregatedState(force: Bool = false) async -> AggregatedState {
        let timestamp = now()
        if !force,
           let cached = cachedState,
           cached.hasConfiguredSources,
           cacheTTL > 0,
           timestamp.timeIntervalSince(cached.collectedAt) < cacheTTL {
            return cached
        }

        let config = syncStore.currentConfig()
        let enabledHosts = config.hosts.filter(\.enabled)
        let enabledRepos = config.githubRepos.filter(\.enabled)
        let bookmarks = syncStore.savedFolderBookmarks()
        let hasSources = !enabledHosts.isEmpty || !enabledRepos.isEmpty || !bookmarks.isEmpty
        let folderPaths = bookmarks.map(\.path)

        guard hasSources else {
            let empty = AggregatedState(
                collectedAt: timestamp,
                hasConfiguredSources: false,
                fleet: RemoteFleetSnapshot(hosts: [], cards: [], offlineHosts: [], collectedAt: timestamp),
                tasks: TaskSourceSnapshot(tracker: "sandbox", root: "", readAt: timestamp, items: []),
                workspaces: [],
                warnings: [],
                folderPaths: []
            )
            cachedState = empty
            return empty
        }

        let store = syncStore
        let client = probeClient
        let ghFetch = githubFetcher
        let folderReader = localFolderReader
        let pat = try? store.gitHubPAT()

        async let fleetTask: RemoteFleetSnapshot = Self.pollHosts(
            enabledHosts,
            client: client,
            syncStore: store,
            now: timestamp
        )

        async let githubTask: [RepoFetchOutcome] = Self.fetchGitHubRepos(
            enabledRepos,
            token: pat,
            fetcher: ghFetch
        )

        async let localTask: [LocalFetchOutcome] = Self.readLocalFolders(
            bookmarks,
            syncStore: store,
            now: timestamp,
            reader: folderReader
        )

        let fleet = await fleetTask
        let githubOutcomes = await githubTask
        let localOutcomes = await localTask

        let multipleTaskSources = (enabledRepos.count + bookmarks.count + fleet.hosts.filter { $0.tasks != nil }.count) > 1

        var mergedItems: [SourceTaskItem] = []
        var seenIDs = Set<String>()
        var statusOptions: [String] = []
        var seenOptions = Set<String>()
        var warnings: [String] = []
        var workspaceRows: [WorkspaceRow] = []

        func appendItems(_ rawItems: [SourceTaskItem], workspaceName: String) {
            for item in rawItems {
                let resolvedID = SandboxFleetProjections.deduplicatedID(
                    item.id,
                    workspace: workspaceName,
                    qualifyOnCollision: multipleTaskSources,
                    seen: &seenIDs
                )
                mergedItems.append(SourceTaskItem(
                    id: resolvedID,
                    title: item.title,
                    body: item.body,
                    status: item.status,
                    projectStatus: item.projectStatus,
                    priority: item.priority,
                    type: item.type,
                    assignee: item.assignee,
                    labels: item.labels,
                    createdAt: item.createdAt,
                    updatedAt: item.updatedAt,
                    closedAt: item.closedAt,
                    closeReason: item.closeReason,
                    dependsOn: item.dependsOn,
                    workspace: item.workspace ?? workspaceName,
                    comments: item.comments,
                    deferUntil: item.deferUntil
                ))
            }
        }

        for outcome in localOutcomes {
            switch outcome.result {
            case .success(let snap):
                appendItems(snap.items, workspaceName: outcome.bookmark.displayName)
                for opt in snap.projectStatusOptions where seenOptions.insert(opt).inserted {
                    statusOptions.append(opt)
                }
                warnings.append(contentsOf: snap.warnings)
                let counts = SandboxFleetProjections.counts(for: snap.items)
                workspaceRows.append(WorkspaceRow(
                    name: outcome.bookmark.displayName,
                    dir: outcome.bookmark.path,
                    source: "local-folder",
                    state: "ready",
                    error: nil,
                    problem: nil,
                    suggest: nil,
                    tasks: counts.total,
                    open: counts.open + counts.inProgress,
                    ready: counts.ready,
                    blocked: counts.blocked
                ))
            case .failure(let failure):
                warnings.append("\(outcome.bookmark.displayName): \(failure.message)")
                workspaceRows.append(WorkspaceRow(
                    name: outcome.bookmark.displayName,
                    dir: outcome.bookmark.path,
                    source: "local-folder",
                    state: "error",
                    error: failure.message,
                    problem: nil,
                    suggest: nil,
                    tasks: 0,
                    open: 0,
                    ready: 0,
                    blocked: 0
                ))
            }
        }

        for outcome in githubOutcomes {
            switch outcome.result {
            case .success(let snap):
                appendItems(snap.items, workspaceName: outcome.repo.id)
                for opt in snap.projectStatusOptions where seenOptions.insert(opt).inserted {
                    statusOptions.append(opt)
                }
                warnings.append(contentsOf: snap.warnings)
                let counts = SandboxFleetProjections.counts(for: snap.items)
                workspaceRows.append(WorkspaceRow(
                    name: outcome.repo.id,
                    dir: "github://\(outcome.repo.id)",
                    source: "github",
                    state: "ready",
                    error: nil,
                    problem: nil,
                    suggest: nil,
                    tasks: counts.total,
                    open: counts.open + counts.inProgress,
                    ready: counts.ready,
                    blocked: counts.blocked
                ))
            case .failure(let failure):
                warnings.append("\(outcome.repo.id): \(failure.message)")
                workspaceRows.append(WorkspaceRow(
                    name: outcome.repo.id,
                    dir: "github://\(outcome.repo.id)",
                    source: "github",
                    state: "error",
                    error: failure.message,
                    problem: nil,
                    suggest: nil,
                    tasks: 0,
                    open: 0,
                    ready: 0,
                    blocked: 0
                ))
            }
        }

        for hostResult in fleet.hosts {
            let hostName = Sanitize.line(hostResult.host.name).trimmingCharacters(in: .whitespacesAndNewlines)
            let label = hostName.isEmpty ? hostResult.host.id : hostName
            if hostResult.reachable {
                let converted = (hostResult.tasks?.entries ?? []).map { entry in
                    SandboxFleetProjections.sourceItem(from: entry, hostName: label)
                }
                appendItems(converted, workspaceName: label)
                let counts = SandboxFleetProjections.counts(for: converted)
                workspaceRows.append(WorkspaceRow(
                    name: label,
                    dir: hostResult.host.url,
                    source: "remote-host",
                    state: "ready",
                    error: nil,
                    problem: nil,
                    suggest: nil,
                    tasks: counts.total,
                    open: counts.open + counts.inProgress,
                    ready: counts.ready,
                    blocked: counts.blocked
                ))
            } else {
                let reason = hostResult.error?.userMessage ?? "Host unreachable"
                warnings.append("\(label): \(reason)")
                workspaceRows.append(WorkspaceRow(
                    name: label,
                    dir: hostResult.host.url,
                    source: "remote-host",
                    state: "error",
                    error: reason,
                    problem: "server_down",
                    suggest: nil,
                    tasks: 0,
                    open: 0,
                    ready: 0,
                    blocked: 0
                ))
            }
        }

        let combined = TaskSourceSnapshot(
            tracker: SandboxFleetProjections.trackerLabel(hosts: enabledHosts.count, repos: enabledRepos.count, folders: bookmarks.count),
            root: folderPaths.first ?? enabledRepos.first?.id ?? enabledHosts.first?.url ?? "",
            readAt: timestamp,
            items: mergedItems,
            projectStatusOptions: statusOptions,
            warnings: warnings
        )

        let state = AggregatedState(
            collectedAt: timestamp,
            hasConfiguredSources: true,
            fleet: fleet,
            tasks: combined,
            workspaces: workspaceRows,
            warnings: warnings,
            folderPaths: folderPaths
        )
        cachedState = state
        return state
    }

    /// Returns the merged `abacus.card.v1` probe deck across all reachable remote hosts.
    public func probeCards(force: Bool = false) async -> [ProbeCardPayload] {
        await aggregatedState(force: force).fleet.cards
    }

    /// Returns a live `FactorySnapshot` built directly from all polled remote hosts.
    public func factorySnapshot(force: Bool = false) async -> FactorySnapshot {
        let state = await aggregatedState(force: force)
        let base = FactorySnapshot(
            schemaVersion: Contract.supportedSchemaVersion,
            collectedAt: ProbeRFC3339.format(state.collectedAt)
        )
        return FactorySnapshot.mergeRemote(local: base, fleet: state.fleet)
    }

    // MARK: - AbacusAPI: Version, Doctor, Status

    public func version() async throws -> Report {
        Report(
            schemaVersion: Contract.supportedSchemaVersion,
            version: appVersion,
            modules: [],
            bundled: nil,
            addons: nil,
            overview: nil,
            domains: nil,
            contract: ContractInfo(schemaVersion: Contract.supportedSchemaVersion, errorCodes: nil, planDigest: false, serve: false, capabilities: []),
            demo: false
        )
    }

    public func doctor() async throws -> Report {
        let state = await aggregatedState()
        let checks = SandboxFleetProjections.buildHealthChecks(from: state, connectHint: Self.connectHint)
        let hasFailure = checks.contains { $0.status == .fail }
        let hasWarning = checks.contains { $0.status == .warn }

        let attention = state.warnings.map { "Sources: \($0)" }
        let tasksState: DomainState = state.hasConfiguredSources ? (hasFailure ? .degraded : .connected) : .notConnected
        let hostsState: DomainState = state.fleet.hosts.isEmpty
            ? .notConnected
            : (state.fleet.offlineHosts.isEmpty ? .connected : .degraded)

        let module = Module(
            id: "sandbox-sources",
            name: "Connected Sources",
            detection: Detection(
                state: state.hasConfiguredSources ? (hasFailure ? "degraded" : "ready") : "not-connected",
                version: appVersion,
                apiVersion: Contract.supportedSchemaVersion,
                detail: state.hasConfiguredSources
                    ? "\(state.workspaces.count) configured source(s)"
                    : Self.connectHint,
                ignored: nil,
                path: nil,
                source: "sandbox"
            ),
            checks: checks,
            status: nil
        )

        let headline: String
        if !state.hasConfiguredSources {
            headline = "Connect a host, GitHub repo, or folder to get started"
        } else if hasFailure {
            headline = "Some connected sources could not be reached"
        } else if hasWarning {
            headline = "Connected with warnings"
        } else {
            headline = "All connected sources are healthy"
        }

        let overview = Overview(
            headline: headline,
            ready: state.hasConfiguredSources && !hasFailure,
            onboarding: !state.hasConfiguredSources,
            attention: attention.isEmpty ? nil : attention,
            bundled: Bundled(embedded: true, line: "Sandboxed native sources", total: 0, verified: 0, elsewhere: nil, unusable: nil),
            addons: nil,
            domainLines: [
                DomainLine(
                    domain: "tasks",
                    title: "Tasks",
                    state: tasksState,
                    line: state.hasConfiguredSources ? "\(state.tasks.items.count) tasks synced" : "No task sources connected",
                    guide: nil
                ),
                DomainLine(
                    domain: "agents",
                    title: "Remote Hosts",
                    state: hostsState,
                    line: state.fleet.hosts.isEmpty
                        ? "No remote hosts connected"
                        : "\(state.fleet.hosts.count - state.fleet.offlineHosts.count)/\(state.fleet.hosts.count) hosts online",
                    guide: nil
                ),
            ],
            tools: []
        )

        return Report(
            schemaVersion: Contract.supportedSchemaVersion,
            version: appVersion,
            modules: [module],
            bundled: overview.bundled,
            addons: nil,
            overview: overview,
            domains: nil,
            contract: nil,
            demo: false
        )
    }

    public func status() async throws -> Report {
        try await doctor()
    }

    // MARK: - AbacusAPI: Tasks, Kanban, Tree, Graph, History, Search

    public func tasksSummary() async throws -> TasksReport {
        let state = await aggregatedState()
        guard state.hasConfiguredSources else {
            return TasksReport(
                domain: "tasks",
                title: "Tasks",
                state: .notConnected,
                source: "sandbox",
                summary: nil,
                reason: nil,
                howToConnect: Self.connectHint,
                setup: nil,
                demo: false,
                schemaVersion: Contract.supportedSchemaVersion,
                counts: TasksCounts(blocked: 0, closed: 0, deferred: 0, inProgress: 0, open: 0, ready: 0, total: 0),
                insights: nil,
                recent: []
            )
        }
        let counts = SandboxFleetProjections.counts(for: state.tasks.items)
        let recent = state.tasks.items
            .sorted { ($0.updatedAt ?? $0.createdAt ?? "") > ($1.updatedAt ?? $1.createdAt ?? "") }
            .prefix(10)
            .map { item in
                RecentTask(
                    id: item.id,
                    title: item.title,
                    status: item.status,
                    priority: item.priority,
                    type: item.type,
                    assignee: item.assignee,
                    labels: item.labels.isEmpty ? nil : item.labels,
                    dependsOn: item.dependsOn.isEmpty ? nil : item.dependsOn,
                    updatedAt: item.updatedAt
                )
            }
        return TasksReport(
            domain: "tasks",
            title: "Tasks",
            state: state.warnings.isEmpty ? .connected : .degraded,
            source: "sandbox",
            summary: "\(counts.ready) ready of \(counts.total) tasks",
            reason: state.warnings.isEmpty ? nil : state.warnings.joined(separator: "; "),
            howToConnect: nil,
            setup: nil,
            demo: false,
            schemaVersion: Contract.supportedSchemaVersion,
            counts: counts,
            insights: nil,
            recent: recent
        )
    }

    public func taskList(_ q: TaskQuery) async throws -> TaskListReport {
        let state = await aggregatedState()
        guard state.hasConfiguredSources else {
            return TaskListReport(
                domain: "tasks",
                title: "Task list",
                state: .notConnected,
                source: "sandbox",
                summary: nil,
                reason: nil,
                howToConnect: Self.connectHint,
                setup: nil,
                demo: false,
                schemaVersion: Contract.supportedSchemaVersion,
                depsUnknown: nil,
                descending: nil,
                matched: 0,
                offset: nil,
                limit: nil,
                preset: q.preset,
                query: q.query.isEmpty ? nil : q.query,
                readAt: ProbeRFC3339.format(state.collectedAt),
                ready: 0,
                rows: [],
                sort: q.sort ?? "priority",
                total: 0,
                tracker: "sandbox",
                warnings: nil,
                progress: nil
            )
        }
        return state.tasks.toTaskListReport(query: q)
    }

    public func taskTree(_ q: TaskQuery) async throws -> TaskTreeReport {
        let list = try await taskList(q)
        let treeRows = list.rows.map { row in
            TaskTreeRow(
                id: row.id,
                title: row.title,
                status: row.status,
                priority: row.priority,
                depth: 0,
                type: row.type,
                assignee: row.assignee,
                labels: row.labels,
                createdAt: row.createdAt,
                updatedAt: row.updatedAt,
                deferUntil: row.deferUntil,
                age: row.age,
                blocks: row.blocks,
                blockedBy: row.blockedBy,
                blocked: row.blocked,
                ready: row.ready,
                parent: row.parent,
                childDone: row.childDone,
                childTotal: row.childTotal,
                comments: row.comments,
                heldBy: row.heldBy,
                context: nil,
                workspace: row.workspace,
                folded: nil,
                hasChildren: false,
                hidden: nil
            )
        }
        return TaskTreeReport(
            domain: "tasks",
            title: "Task tree",
            state: list.state,
            source: list.source,
            summary: list.summary,
            reason: list.reason,
            howToConnect: list.howToConnect,
            setup: list.setup,
            demo: list.demo,
            schemaVersion: Contract.supportedSchemaVersion,
            rows: treeRows,
            matched: list.matched,
            preset: list.preset,
            ready: list.ready,
            shown: treeRows.count,
            sort: list.sort,
            total: list.total,
            descending: list.descending,
            folded: 0,
            foldsPaused: nil,
            orphans: 0,
            parentCycles: nil,
            query: list.query,
            readAt: list.readAt,
            tracker: list.tracker,
            warnings: list.warnings
        )
    }

    public func taskBoard(_ q: KanbanQuery) async throws -> KanbanReport {
        let state = await aggregatedState()
        guard state.hasConfiguredSources else {
            return KanbanReport(
                domain: "tasks",
                title: "Task board",
                state: .notConnected,
                source: "sandbox",
                summary: nil,
                reason: nil,
                howToConnect: Self.connectHint,
                setup: nil,
                demo: false,
                schemaVersion: Contract.supportedSchemaVersion,
                columns: [],
                group: q.group,
                shown: 0,
                total: 0,
                closedHidden: nil,
                depsUnknown: nil,
                query: q.query.isEmpty ? nil : q.query,
                readAt: ProbeRFC3339.format(state.collectedAt),
                tracker: "sandbox",
                warnings: nil
            )
        }
        return state.tasks.toKanbanReport(query: q)
    }

    public func taskDetail(id: String) async throws -> TaskDetailReport {
        let state = await aggregatedState()
        let itemsByID = Dictionary(state.tasks.items.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        guard let item = itemsByID[id] ?? state.tasks.items.first(where: { $0.id.hasSuffix(":\(id)") }) else {
            throw AbacusError.tool(code: .notFound, message: "Task \(Sanitize.line(id)) was not found in connected sources.", retryable: false)
        }
        let fullList = state.tasks.toTaskListReport(query: TaskQuery(preset: "all", limit: 0))
        let row = fullList.rows.first(where: { $0.id == item.id }) ?? TaskRow(
            id: item.id,
            title: item.title,
            status: item.status,
            priority: item.priority,
            type: item.type,
            assignee: item.assignee,
            labels: item.labels.isEmpty ? nil : item.labels,
            createdAt: item.createdAt,
            updatedAt: item.updatedAt,
            deferUntil: item.deferUntil,
            age: nil,
            blocks: nil,
            blockedBy: nil,
            blocked: item.status == .blocked,
            ready: item.status == .open,
            parent: nil,
            childDone: nil,
            childTotal: nil,
            comments: item.comments,
            heldBy: nil,
            workspace: item.workspace
        )
        let blockedBy = item.dependsOn.map { depID in
            TaskRef(id: depID, status: itemsByID[depID]?.status ?? .open, title: itemsByID[depID]?.title)
        }
        let blocks = state.tasks.items
            .filter { $0.dependsOn.contains(item.id) }
            .map { TaskRef(id: $0.id, status: $0.status, title: $0.title) }

        return TaskDetailReport(
            domain: "tasks",
            title: item.title,
            state: .connected,
            source: "sandbox",
            summary: nil,
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: false,
            schemaVersion: Contract.supportedSchemaVersion,
            row: row,
            description: item.body.isEmpty ? nil : item.body,
            design: nil,
            notes: nil,
            acceptance: nil,
            closeReason: item.closeReason,
            closedAt: item.closedAt,
            comments: nil,
            parent: nil,
            blockedBy: blockedBy.isEmpty ? nil : blockedBy,
            blocks: blocks.isEmpty ? nil : blocks,
            children: nil
        )
    }

    public func taskGraph(_ r: GraphRequest) async throws -> GraphReport {
        let state = await aggregatedState()
        guard state.hasConfiguredSources else {
            return GraphReport(
                domain: "tasks",
                title: "Task graph",
                state: .notConnected,
                source: "sandbox",
                summary: nil,
                reason: nil,
                howToConnect: Self.connectHint,
                setup: nil,
                demo: false,
                schemaVersion: Contract.supportedSchemaVersion,
                mode: r.id == nil ? "whole" : "focus",
                nodes: [],
                total: 0,
                edges: [],
                layers: nil,
                outline: nil,
                chain: nil,
                components: nil,
                crossLinks: nil,
                cycles: nil,
                depth: r.depth,
                focus: r.id,
                hidden: nil,
                isolated: nil,
                marksSource: nil,
                openBlockers: nil,
                selfDependencies: nil,
                unblocks: nil
            )
        }
        return SandboxFleetProjections.buildGraphReport(items: state.tasks.items, request: r)
    }

    public func taskHistory(id: String, limit: Int?) async throws -> HistoryReport {
        let state = await aggregatedState()
        let item = state.tasks.items.first { $0.id == id || $0.id.hasSuffix(":\(id)") }
        var events: [HistoryEvent] = []
        if let item {
            if let createdAt = item.createdAt, !createdAt.isEmpty {
                events.append(HistoryEvent(at: createdAt, kind: "created", actor: item.assignee, detail: item.title))
            }
            if let updatedAt = item.updatedAt, !updatedAt.isEmpty, updatedAt != item.createdAt {
                events.append(HistoryEvent(at: updatedAt, kind: "updated", actor: item.assignee, detail: "Status: \(item.status.raw)"))
            }
            if let closedAt = item.closedAt, !closedAt.isEmpty {
                events.append(HistoryEvent(at: closedAt, kind: "closed", actor: item.assignee, detail: item.closeReason))
            }
        }
        let sorted = events.sorted { $0.at > $1.at }
        let capped: [HistoryEvent]
        let truncated: Bool?
        if let limit, limit > 0, sorted.count > limit {
            capped = Array(sorted.prefix(limit))
            truncated = true
        } else {
            capped = sorted
            truncated = nil
        }
        return HistoryReport(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: false,
            id: Sanitize.line(id),
            readAt: ProbeRFC3339.format(state.collectedAt),
            events: capped,
            truncated: truncated
        )
    }

    public func search(_ input: SearchInput, limit: Int?) async throws -> SearchReport {
        let state = await aggregatedState()
        return SandboxFleetProjections.search(state: state, input: input, limit: limit)
    }

    // MARK: - AbacusAPI: Fleet Domains (Board, Leases, Queues, Agents)

    public func board() async throws -> BoardReport {
        BoardReport(
            domain: "board",
            title: "Board",
            state: .notConnected,
            source: "sandbox",
            summary: nil,
            reason: nil,
            howToConnect: Self.connectHint,
            setup: nil,
            demo: false,
            schemaVersion: Contract.supportedSchemaVersion,
            channels: [],
            tasks: [],
            threads: [],
            truncated: nil
        )
    }

    public func leases() async throws -> LeasesReport {
        LeasesReport(
            domain: "leases",
            title: "Leases",
            state: .notConnected,
            source: "sandbox",
            summary: nil,
            reason: nil,
            howToConnect: Self.connectHint,
            setup: nil,
            demo: false,
            schemaVersion: Contract.supportedSchemaVersion,
            leases: []
        )
    }

    public func queues() async throws -> QueuesReport {
        let state = await aggregatedState()
        guard !state.fleet.hosts.isEmpty else {
            return QueuesReport(
                domain: "queues",
                title: "Queues",
                state: .notConnected,
                source: "sandbox",
                summary: nil,
                reason: nil,
                howToConnect: Self.connectHint,
                setup: nil,
                demo: false,
                schemaVersion: Contract.supportedSchemaVersion,
                attention: [],
                history: [],
                queue: [],
                runs: []
            )
        }
        let snapshot = FactorySnapshot.mergeRemote(
            local: FactorySnapshot(schemaVersion: Contract.supportedSchemaVersion, collectedAt: ProbeRFC3339.format(state.collectedAt)),
            fleet: state.fleet
        )
        let attention = snapshot.attention.map { item in
            QueueAttention(issue: item.id, reason: item.reason, detail: item.detail)
        }
        let runs = snapshot.lanes.flatMap { lane in
            lane.items.map { item in
                QueueRun(
                    issue: item.id,
                    state: item.state,
                    phase: item.step,
                    machine: lane.host,
                    workflow: item.workflow,
                    stalled: item.stalled
                )
            }
        }
        let domainState: DomainState = state.fleet.offlineHosts.isEmpty ? .connected : .degraded
        return QueuesReport(
            domain: "queues",
            title: "Queues",
            state: domainState,
            source: "remote-host",
            summary: "\(runs.count) active across \(state.fleet.hosts.count) host(s)",
            reason: state.fleet.offlineHosts.isEmpty ? nil : "Offline hosts: \(state.fleet.offlineHosts.joined(separator: ", "))",
            howToConnect: nil,
            setup: nil,
            demo: false,
            schemaVersion: Contract.supportedSchemaVersion,
            attention: attention,
            history: [],
            queue: [],
            runs: runs
        )
    }

    public func agents() async throws -> AgentsReport {
        let state = await aggregatedState()
        guard !state.fleet.hosts.isEmpty else {
            return AgentsReport(
                domain: "agents",
                title: "Agents",
                state: .notConnected,
                source: "sandbox",
                summary: nil,
                reason: nil,
                howToConnect: Self.connectHint,
                setup: nil,
                demo: false,
                schemaVersion: Contract.supportedSchemaVersion,
                agents: [],
                notes: nil,
                orphanPorts: nil,
                rateLimits: nil,
                tokenRate: nil,
                host: nil
            )
        }
        let limits = SandboxFleetProjections.rateLimits(from: state.fleet)
        let domainState: DomainState = state.fleet.offlineHosts.isEmpty ? .connected : .degraded
        return AgentsReport(
            domain: "agents",
            title: "Agents",
            state: domainState,
            source: "remote-host",
            summary: "\(state.fleet.hosts.count - state.fleet.offlineHosts.count)/\(state.fleet.hosts.count) hosts online",
            reason: state.fleet.offlineHosts.isEmpty ? nil : "Offline hosts: \(state.fleet.offlineHosts.joined(separator: ", "))",
            howToConnect: nil,
            setup: nil,
            demo: false,
            schemaVersion: Contract.supportedSchemaVersion,
            agents: [],
            notes: state.warnings.isEmpty ? nil : state.warnings,
            orphanPorts: nil,
            rateLimits: limits.isEmpty ? nil : limits,
            tokenRate: nil,
            host: nil
        )
    }

    // MARK: - AbacusAPI: Setup, Config, Workspaces, Writes

    public func setupState() async throws -> SetupReport {
        let state = await aggregatedState()
        let stepState = state.hasConfiguredSources ? "done" : "needed"
        let message = state.hasConfiguredSources
            ? "Connected \(state.workspaces.count) source(s)."
            : "Choose a local folder, connect a remote host, add a GitHub repo, or explore demo data."
        return SetupReport(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: false,
            planDigest: "",
            steps: [
                SetupStep(
                    domain: "tasks",
                    message: message,
                    state: stepState,
                    step: "workspace",
                    command: nil,
                    plan: nil
                ),
            ],
            results: nil,
            error: nil
        )
    }

    public func configShow() async throws -> ConfigShow {
        let bookmarks = syncStore.savedFolderBookmarks()
        let roots = bookmarks.map(\.path)
        return ConfigShow(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: false,
            path: "",
            actor: nil,
            agentCommand: nil,
            boardUrl: nil,
            lambeConfig: nil,
            searchHistory: nil,
            trackerDir: nil,
            roots: roots.isEmpty ? nil : roots,
            exclude: nil,
            ui: nil,
            sources: nil,
            projectPath: nil
        )
    }

    public func workspaces() async throws -> WorkspacesReport {
        let state = await aggregatedState()
        let totals = SandboxFleetProjections.counts(for: state.tasks.items)
        return WorkspacesReport(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: false,
            roots: state.folderPaths,
            truncated: nil,
            notes: state.warnings.isEmpty ? nil : state.warnings,
            workspaces: state.workspaces,
            totals: totals
        )
    }

    public func suggestedWorkspaces() async throws -> WorkspacesReport {
        try await workspaces()
    }

    public func plan(_ change: TaskChange) async throws -> WritePlan {
        throw AbacusError.tool(code: .unsupported, message: "Local write commands are disabled in sandboxed remote mode.", retryable: false)
    }

    public func apply(_ plan: WritePlan) async -> WriteOutcome {
        .notApplied(.tool(code: .unsupported, message: "Local write commands are disabled in sandboxed remote mode.", retryable: false))
    }

    public func discard(_ plan: WritePlan) async {}

    // MARK: - Private Helpers

    private struct RepoFetchOutcome: Sendable {
        let repo: SyncedGitHubRepo
        let result: Result<TaskSourceSnapshot, FetchFailure>
    }

    private struct LocalFetchOutcome: Sendable {
        let bookmark: LocalFolderBookmark
        let result: Result<TaskSourceSnapshot, FetchFailure>
    }

    private struct FetchFailure: Error, Sendable {
        let message: String
    }

    private static func pollHosts(
        _ hosts: [SyncedHost],
        client: RemoteHostProbeClient,
        syncStore: HostConfigSyncStore,
        now: Date
    ) async -> RemoteFleetSnapshot {
        guard !hosts.isEmpty else {
            return RemoteFleetSnapshot(hosts: [], cards: [], offlineHosts: [], collectedAt: now)
        }
        return await client.pollFleet(using: syncStore)
    }

    private static func fetchGitHubRepos(
        _ repos: [SyncedGitHubRepo],
        token: String?,
        fetcher: @escaping GitHubFetcher
    ) async -> [RepoFetchOutcome] {
        guard !repos.isEmpty else { return [] }
        return await withTaskGroup(of: (Int, RepoFetchOutcome).self) { group in
            for (index, repo) in repos.enumerated() {
                group.addTask {
                    do {
                        let snap = try await fetcher(repo, token)
                        return (index, RepoFetchOutcome(repo: repo, result: .success(snap)))
                    } catch let err as GitHubClientError {
                        return (index, RepoFetchOutcome(repo: repo, result: .failure(FetchFailure(message: err.userMessage))))
                    } catch let err as AbacusError {
                        return (index, RepoFetchOutcome(repo: repo, result: .failure(FetchFailure(message: err.userMessage))))
                    } catch {
                        return (index, RepoFetchOutcome(repo: repo, result: .failure(FetchFailure(message: Sanitize.line(error.localizedDescription)))))
                    }
                }
            }
            var ordered: [(Int, RepoFetchOutcome)] = []
            ordered.reserveCapacity(repos.count)
            for await entry in group { ordered.append(entry) }
            return ordered.sorted { $0.0 < $1.0 }.map(\.1)
        }
    }

    private static func readLocalFolders(
        _ bookmarks: [LocalFolderBookmark],
        syncStore: HostConfigSyncStore,
        now: Date,
        reader: @escaping LocalFolderReader
    ) async -> [LocalFetchOutcome] {
        guard !bookmarks.isEmpty else { return [] }
        return await withTaskGroup(of: (Int, LocalFetchOutcome).self) { group in
            for (index, bookmark) in bookmarks.enumerated() {
                group.addTask {
                    let resolvedURL = syncStore.resolveFolderBookmark(bookmark) ?? URL(fileURLWithPath: bookmark.path)
                    let accessing = resolvedURL.startAccessingSecurityScopedResource()
                    defer { if accessing { resolvedURL.stopAccessingSecurityScopedResource() } }
                    do {
                        let snap = try reader(resolvedURL, now)
                        return (index, LocalFetchOutcome(bookmark: bookmark, result: .success(snap)))
                    } catch let err as LocalTasksError {
                        return (index, LocalFetchOutcome(bookmark: bookmark, result: .failure(FetchFailure(message: err.userMessage))))
                    } catch {
                        return (index, LocalFetchOutcome(bookmark: bookmark, result: .failure(FetchFailure(message: Sanitize.line(error.localizedDescription)))))
                    }
                }
            }
            var ordered: [(Int, LocalFetchOutcome)] = []
            ordered.reserveCapacity(bookmarks.count)
            for await entry in group { ordered.append(entry) }
            return ordered.sorted { $0.0 < $1.0 }.map(\.1)
        }
    }
}
