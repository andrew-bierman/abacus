import Foundation
import Testing
@testable import AbacusKit

@Suite struct DemoBackendTests {
    @Test func demoBackendServesAllReportsWithoutExternalProcesses() async throws {
        let fixed = Date(timeIntervalSince1970: 1_798_500_000)
        let backend = DemoBackend(tickInterval: nil, clock: { fixed })
        await backend.start()

        let ver = try await backend.version()
        #expect(ver.demo == true)
        #expect(ver.contract?.serve == true)
        #expect(ver.schemaVersion == Contract.supportedSchemaVersion)

        let doc = try await backend.doctor()
        #expect(doc.demo == true)
        #expect(doc.overview?.ready == true)

        let status = try await backend.status()
        #expect(status.demo == true)
        #expect(status.domains?.tasks.counts.total == 5)
        #expect(status.domains?.agents.agents.count == 3)
        #expect(status.domains?.queues.runs?.isEmpty == false)

        let board = try await backend.board()
        #expect(board.demo == true)
        #expect(board.threads?.isEmpty == false)

        let leases = try await backend.leases()
        #expect(leases.demo == true)
        #expect(!leases.leases.isEmpty)

        let ws = try await backend.workspaces()
        #expect(ws.demo == true)
        #expect(ws.workspaces.count == 1)

        let cfg = try await backend.configShow()
        #expect(cfg.demo == true)

        let setup = try await backend.setupState()
        #expect(setup.demo == true)

        await backend.shutdown()
    }

    @Test func factoryPipelineMovesCardsThroughQueuedActiveReviewLanded() async throws {
        let backend = DemoBackend(tickInterval: nil)
        let before = await backend.factoryState()
        #expect(before.tick == 0)
        #expect(before.cards.count == 5)
        #expect(before.lanesByHost.keys.contains("macmini"))
        #expect(before.lanesByHost.keys.contains("nucbox"))

        let firstID = before.cards[0].id
        let firstStage = before.cards[0].stage

        await backend.step()
        let after = await backend.factoryState()
        #expect(after.tick == 1)
        #expect(after.cards[0].stage == firstStage.next)
        #expect(after.recentEvents.first?.cardID == firstID)
        #expect(after.recentEvents.first?.fromStage == firstStage)
        #expect(after.recentEvents.first?.toStage == firstStage.next)

        // Advance a full cycle across all cards and confirm Queues & Kanban stay consistent.
        for _ in 0..<5 {
            await backend.step()
        }
        let queues = try await backend.queues()
        #expect(queues.demo == true)
        let kanban = try await backend.taskBoard(KanbanQuery(closed: true))
        #expect(kanban.demo == true)
        #expect(kanban.columns?.map(\.key) == ["queued", "active", "review", "landed"])
        #expect(kanban.shown == 5)
    }

    @Test func agentsHeartbeatsAndQuotaPaceBarsAnimateAcrossTicks() async throws {
        let base = Date(timeIntervalSince1970: 1_798_500_000)
        let backend = DemoBackend(tickInterval: nil, clock: { base })

        let a0 = try await backend.agents()
        let q0 = try #require(a0.rateLimits?.first)
        let tokens0 = try #require(a0.agents.first?.tokens)

        await backend.step()

        let a1 = try await backend.agents()
        let q1 = try #require(a1.rateLimits?.first)
        let tokens1 = try #require(a1.agents.first?.tokens)

        #expect(a1.demo == true)
        #expect(tokens1 > tokens0)
        #expect(q1.fiveHourPct != q0.fiveHourPct)
        #expect(q1.sevenDayPct != q0.sevenDayPct)
        #expect(q1.stale == false)
    }

    @Test func taskQueriesDetailsGraphHistorySearchAndReadOnlyWriteGate() async throws {
        let backend = DemoBackend(tickInterval: nil)

        let openList = try await backend.taskList(TaskQuery(preset: "open"))
        #expect(openList.demo == true)
        #expect(openList.rows.allSatisfy { $0.status != .closed })

        let filtered = try await backend.taskList(TaskQuery(query: "macmini", preset: "all"))
        #expect(filtered.rows.count == 1)
        #expect(filtered.rows[0].id == "ac-01")

        let tree = try await backend.taskTree(TaskQuery(preset: "all"))
        #expect(tree.rows?.count == 5)

        let detail = try await backend.taskDetail(id: "ac-01")
        #expect(detail.row.id == "ac-01")
        #expect(detail.demo == true)

        let graph = try await backend.taskGraph(GraphRequest(id: "ac-04", depth: 2))
        #expect(graph.nodes?.count == 5)
        #expect(graph.edges?.isEmpty == false)

        let hist = try await backend.taskHistory(id: "ac-01", limit: 5)
        #expect(hist.events?.isEmpty == false)

        let search = try await backend.search(SearchInput(parsing: "sandbox"), limit: 10)
        #expect(search.total >= 1)

        // Writes produce a read-only demo plan and refuse apply cleanly.
        let plan = try await backend.plan(.setPriority(id: "ac-01", priority: 1))
        #expect(plan.demo == true)
        let outcome = await backend.apply(plan)
        if case .notApplied(.tool(let code, _, _)) = outcome {
            #expect(code == .refused)
        } else {
            Issue.record("expected .notApplied(.tool(.refused)), got \(outcome)")
        }
    }

    @Test func emitsServeEventsOnStartStepAndShutdown() async {
        let backend = DemoBackend(tickInterval: nil)
        let collector = Task<[ServeEvent], Never> {
            var seen: [ServeEvent] = []
            for await ev in backend.events {
                seen.append(ev)
                if seen.count >= 4 { break }
            }
            return seen
        }

        await backend.start()
        await backend.step()
        await backend.shutdown()

        let events = await collector.value
        #expect(events.first == .state(.ready))
        #expect(events.contains { if case .notification(let n) = $0 { return n.topic == "tasks" }; return false })
        #expect(events.contains { if case .notification(let n) = $0 { return n.topic == "agents" }; return false })
        #expect(events.last == .state(.stopped))
    }

    @Test func demoProbeCardsValidateAcrossTicksAndCoverAllBlockPrimitives() async throws {
        let fixed = Date(timeIntervalSince1970: 1_798_567_200)
        let backend = DemoBackend(tickInterval: nil, clock: { fixed })

        let cards0 = await backend.probeCards()
        #expect(cards0.count == 3)
        #expect(Set(cards0.compactMap(\.host)) == ["macmini", "nucbox", "hetzner-1"])

        var seenTypes = Set<ProbeCardBlockType>()
        for card in cards0 {
            try card.validate()
            for block in card.blocks {
                seenTypes.insert(block.type)
                for child in block.blocks ?? [] {
                    seenTypes.insert(child.type)
                }
            }
        }
        #expect(seenTypes == Set(ProbeCardBlockType.supported))

        await backend.step()
        let cards1 = await backend.probeCards()
        for card in cards1 {
            try card.validate()
        }
        #expect(cards1 != cards0)
    }
}
