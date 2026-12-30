import Foundation
import Testing
@testable import AbacusKit

@Suite struct SandboxFleetBackendTests {
    private final class StubRemoteTransport: RemoteHostHTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private let responses: [String: RemoteHostHTTPResponse]
        private var recordedPaths: [String] = []

        init(_ responses: [String: RemoteHostHTTPResponse]) {
            self.responses = responses
        }

        var paths: [String] {
            lock.withLock { recordedPaths }
        }

        func send(_ request: URLRequest) async throws -> RemoteHostHTTPResponse {
            let path = request.url?.path ?? ""
            lock.withLock { recordedPaths.append(path) }
            if let response = responses[path] {
                return response
            }
            return RemoteHostHTTPResponse(statusCode: 404, body: Data())
        }
    }

    private func makeStore() -> HostConfigSyncStore {
        HostConfigSyncStore(
            kvs: InMemoryKeyValueBacking(),
            secrets: InMemorySecretBacking(),
            bookmarks: InMemoryBookmarkBacking()
        )
    }

    @Test func unconfiguredSandboxBackendReturnsNotConnectedAndNeededSetup() async throws {
        let store = makeStore()
        let backend = SandboxFleetBackend(
            syncStore: store,
            probeClient: RemoteHostProbeClient(transport: StubRemoteTransport([:])),
            githubFetcher: { _, _ in
                TaskSourceSnapshot(tracker: "github", root: "", readAt: Date(), items: [])
            },
            appVersion: "1.5.0"
        )

        await backend.start()
        let version = try await backend.version()
        #expect(version.version == "1.5.0")

        let setup = try await backend.setupState()
        #expect(setup.steps?.first?.state == "needed")

        let list = try await backend.taskList(TaskQuery())
        #expect(list.state == .notConnected && list.rows.isEmpty)

        let doctor = try await backend.doctor()
        #expect(doctor.overview?.onboarding == true && doctor.overview?.ready == false)

        await #expect(throws: AbacusError.self) {
            _ = try await backend.plan(.close(id: "t-1", reason: nil))
        }
        await backend.shutdown()
    }

    @Test func sandboxBackendAggregatesRemoteHostsGitHubReposAndLocalFoldersConcurrently() async throws {
        let store = makeStore()
        let host = try store.addHost(name: "macmini", url: "https://macmini.tail1234.ts.net:9821")
        try store.setHostBearerToken("secret-token", forHostID: host.id)
        _ = try store.addGitHubRepo("andrew-bierman/abacus")
        try store.setGitHubPAT("ghp_example")

        // Create a real temporary task folder with TODO.md and bookmark it.
        let tempDir = FileManager.default.temporaryDirectory.appendingPathComponent("abacus-sandbox-fleet-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tempDir) }
        let todoURL = tempDir.appendingPathComponent("TODO.md")
        try """
        - [ ] Local folder task
        - [x] Finished local task
        """.write(to: todoURL, atomically: true, encoding: .utf8)
        _ = try store.saveFolderBookmark(for: tempDir, bookmarkData: Data("stub".utf8))

        let cardsJSON = #"[{"schema":"abacus.card.v1","id":"gpu-card","title":"Mac Mini GPU","subtitle":"Healthy","collected_at":"2026-12-30T06:00:00Z","blocks":[{"type":"badge","label":"Online","tone":"ok"}]}]"#
        let quotaJSON = #"{"schema":"abacus.quota.v1","collected_at":"2026-12-30T06:00:00Z","entries":[{"provider":"claude","active":true,"windows":[{"name":"5h","used_pct":42.0,"window_minutes":300,"resets_at":"2026-12-30T10:00:00Z"},{"name":"7d","used_pct":18.0,"window_minutes":10080}]}]}"#
        let spendJSON = #"{"schema":"abacus.spend.v1","collected_at":"2026-12-30T06:00:00Z","totals":{"cost_usd":4.25,"burn_rate_usd_per_hour":1.10},"entries":[]}"#
        let tasksJSON = #"{"schema":"abacus.tasks.v1","collected_at":"2026-12-30T06:00:00Z","entries":[{"id":"host-1","title":"Remote build task","status":"in_progress","priority":1,"assignee":"agent-1","created_at":"2026-12-30T05:00:00Z"}]}"#

        let transport = StubRemoteTransport([
            "/healthz": RemoteHostHTTPResponse(statusCode: 200, body: Data(#"{"ok":true}"#.utf8)),
            "/v1/cards": RemoteHostHTTPResponse(statusCode: 200, body: Data(cardsJSON.utf8)),
            "/v1/quota": RemoteHostHTTPResponse(statusCode: 200, body: Data(quotaJSON.utf8)),
            "/v1/spend": RemoteHostHTTPResponse(statusCode: 200, body: Data(spendJSON.utf8)),
            "/v1/tasks": RemoteHostHTTPResponse(statusCode: 200, body: Data(tasksJSON.utf8)),
        ])

        let fixedNow = Date(timeIntervalSince1970: 1_798_610_400)
        let backend = SandboxFleetBackend(
            syncStore: store,
            probeClient: RemoteHostProbeClient(transport: transport, now: { fixedNow }),
            githubFetcher: { repo, token in
                #expect(repo.id == "andrew-bierman/abacus")
                #expect(token == "ghp_example")
                return TaskSourceSnapshot(
                    tracker: "github",
                    root: repo.id,
                    readAt: fixedNow,
                    items: [
                        SourceTaskItem(
                            id: "gh-101",
                            title: "Ship iOS probe deck",
                            body: "Wire live cards",
                            status: .open,
                            priority: 0,
                            labels: ["ios", "swiftui"],
                            createdAt: "2026-12-30T04:00:00Z",
                            updatedAt: "2026-12-30T05:30:00Z",
                            dependsOn: ["host-1"],
                            workspace: repo.id
                        ),
                    ]
                )
            },
            appVersion: "1.5.0",
            cacheTTL: 60,
            now: { fixedNow }
        )

        // Setup flips to done as soon as sources are configured.
        let setup = try await backend.setupState()
        #expect(setup.steps?.first?.state == "done")

        // Task list merges local TODO.md + GitHub + remote host tasks.
        let list = try await backend.taskList(TaskQuery(preset: "all", limit: 0))
        #expect(list.state == .connected)
        #expect(list.total == 4)
        #expect(list.rows.contains { $0.id == "gh-101" })
        #expect(list.rows.contains { $0.id == "host-1" })

        // Task tree, kanban, detail, history, and dependency graph all resolve live items.
        let tree = try await backend.taskTree(TaskQuery(preset: "all", limit: 0))
        #expect(tree.shown == 4)

        let kanban = try await backend.taskBoard(KanbanQuery(group: "status", closed: true))
        #expect(kanban.state == .connected && kanban.total == 4)

        let detail = try await backend.taskDetail(id: "gh-101")
        #expect(detail.row.title == "Ship iOS probe deck")
        #expect(detail.description == "Wire live cards")
        #expect(detail.blockedBy?.map(\.id) == ["host-1"])

        let history = try await backend.taskHistory(id: "gh-101", limit: nil)
        #expect(history.events?.count == 2)

        let graph = try await backend.taskGraph(GraphRequest(id: "gh-101", depth: 2))
        #expect(graph.mode == "focus")
        #expect(graph.edges?.contains(GraphEdge(from: "host-1", to: "gh-101", drawn: true)) == true)
        let ghNode = try #require(graph.nodes?.first { $0.id == "gh-101" })
        let hostNode = try #require(graph.nodes?.first { $0.id == "host-1" })
        #expect(ghNode.layer > hostNode.layer)

        // Search spans both tasks and remote probe cards.
        let taskSearch = try await backend.search(SearchInput(parsing: "probe"), limit: 10)
        #expect(taskSearch.total >= 1)
        let cardSearch = try await backend.search(SearchInput(parsing: "in:agents GPU"), limit: 10)
        #expect(cardSearch.total == 1)
        #expect(cardSearch.groups?.first?.results?.first?.id == "gpu-card")

        // Probe cards, FactorySnapshot, Agents rateLimits, Queues, Workspaces, and Doctor reflect live telemetry.
        let cards = await backend.probeCards()
        #expect(cards.map(\.id) == ["gpu-card"])

        let factory = await backend.factorySnapshot()
        #expect(factory.lanes.count == 1)
        #expect(factory.lanes.first?.quotaSummary == "5h 42% 7d 18%")
        #expect(factory.lanes.first?.spendSummary == "$4.25 ($1.10/h)")

        let agents = try await backend.agents()
        #expect(agents.state == .connected)
        #expect(agents.rateLimits?.first?.fiveHourPct == 42.0)

        let queues = try await backend.queues()
        #expect(queues.state == .connected)
        #expect(queues.runs?.contains { $0.issue == "host-1" } == true)

        let workspaces = try await backend.workspaces()
        #expect(workspaces.workspaces.count == 3)
        #expect(workspaces.workspaces.allSatisfy { $0.state == "ready" })

        let doctor = try await backend.doctor()
        #expect(doctor.overview?.ready == true)

        // Subsequent reads within cacheTTL reuse cached state without repolling transport.
        let callsBefore = transport.paths.count
        _ = try await backend.tasksSummary()
        #expect(transport.paths.count == callsBefore)
    }

    @Test func probeCardsForceAndInvalidateBypassAggregatedCacheWithinTTL() async throws {
        let store = makeStore()
        _ = try store.addHost(name: "macmini", url: "https://macmini.tail1234.ts.net:9821")
        let cardsJSON = #"[{"schema":"abacus.card.v1","id":"gpu-card","title":"Mac Mini GPU","collected_at":"2026-12-30T06:00:00Z","blocks":[{"type":"badge","label":"Online","tone":"ok"}]}]"#
        let transport = StubRemoteTransport([
            "/v1/cards": RemoteHostHTTPResponse(statusCode: 200, body: Data(cardsJSON.utf8)),
        ])
        let fixedNow = Date(timeIntervalSince1970: 1_798_610_400)
        let backend = SandboxFleetBackend(
            syncStore: store,
            probeClient: RemoteHostProbeClient(transport: transport, now: { fixedNow }),
            githubFetcher: { _, _ in
                TaskSourceSnapshot(tracker: "github", root: "", readAt: fixedNow, items: [])
            },
            cacheTTL: 60,
            now: { fixedNow }
        )

        let first = await backend.probeCards()
        #expect(first.map(\.id) == ["gpu-card"])
        let afterFirst = transport.paths.count
        #expect(afterFirst > 0)

        _ = await backend.probeCards()
        #expect(transport.paths.count == afterFirst)

        _ = await backend.probeCards(force: true)
        #expect(transport.paths.count == afterFirst * 2)

        await backend.invalidateCache()
        _ = await backend.probeCards()
        #expect(transport.paths.count == afterFirst * 3)
    }

    @Test func failingSourceDegradesGracefullyWithoutDroppingHealthySources() async throws {
        let store = makeStore()
        _ = try store.addHost(name: "offline-box", url: "https://offline-box.tail1234.ts.net:9821")
        _ = try store.addGitHubRepo("andrew-bierman/abacus")

        let failingTransport = StubRemoteTransport([
            "/healthz": RemoteHostHTTPResponse(statusCode: 503, body: Data()),
        ])
        let fixedNow = Date(timeIntervalSince1970: 1_798_610_400)
        let backend = SandboxFleetBackend(
            syncStore: store,
            probeClient: RemoteHostProbeClient(transport: failingTransport, now: { fixedNow }),
            githubFetcher: { repo, _ in
                TaskSourceSnapshot(
                    tracker: "github",
                    root: repo.id,
                    readAt: fixedNow,
                    items: [
                        SourceTaskItem(id: "ok-1", title: "Still readable", status: .open, workspace: repo.id),
                    ]
                )
            },
            now: { fixedNow }
        )

        let list = try await backend.taskList(TaskQuery(preset: "all"))
        #expect(list.rows.map(\.id) == ["ok-1"])

        let workspaces = try await backend.workspaces()
        #expect(workspaces.workspaces.first(where: { $0.source == "remote-host" })?.state == "error")
        #expect(workspaces.workspaces.first(where: { $0.source == "github" })?.state == "ready")

        let doctor = try await backend.doctor()
        #expect(doctor.overview?.ready == false)
        #expect((doctor.overview?.attention ?? []).isEmpty == false)
    }
}
