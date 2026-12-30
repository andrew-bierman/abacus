import Foundation
import Testing
@testable import AbacusKit

@Suite struct DemoBackendPerfTests {
    @Test func singlePassTaskBoardAndGraphStayConsistentAcrossTicks() async throws {
        let fixed = Date(timeIntervalSince1970: 1_798_567_200)
        let backend = DemoBackend(tickInterval: nil, clock: { fixed })

        let boardOpen = try await backend.taskBoard(KanbanQuery(closed: false))
        #expect(boardOpen.columns?.map(\.key) == ["queued", "active", "review"])
        #expect(boardOpen.closedHidden == 1)
        #expect(boardOpen.shown == 4)
        // ac-04 is queued and blocked by ac-02 (active) at tick 0.
        let queuedCol = try #require(boardOpen.columns?.first { $0.key == "queued" })
        #expect(queuedCol.blocked == 1)

        // Advance until ac-02 lands (initial stage active -> review -> landed = 2 cycles for moverIndex 1).
        for _ in 0..<7 {
            await backend.step()
        }
        let boardAll = try await backend.taskBoard(KanbanQuery(closed: true))
        #expect(boardAll.shown == 5)
        #expect(boardAll.closedHidden == 0)

        let graph = try await backend.taskGraph(GraphRequest(id: nil, depth: 2))
        let layers = try #require(graph.layers)
        #expect(layers.count == 2)
        let layer0Count = layers[0].nodes?.count ?? 0
        let layer1Count = layers[1].nodes?.count ?? 0
        #expect(layer0Count + layer1Count == 5)
        #expect(layers[1].nodes == ["ac-04"])
    }

    @Test func demoProbeCardsModuleAndCaseInsensitiveSearchMatchContract() async throws {
        let fixed = Date(timeIntervalSince1970: 1_798_567_200)
        let cards = DemoBackend.demoProbeCards(tick: 4, now: fixed)
        #expect(cards.count == 3)
        for card in cards {
            #expect(card.collectedAt == "2026-12-29T18:00:00Z")
            try card.validate()
        }

        let backend = DemoBackend(tickInterval: nil, clock: { fixed })
        let byHost = try await backend.search(SearchInput(parsing: "NUCBOX"), limit: 10)
        #expect(byHost.total == 2)

        let byList = try await backend.taskList(TaskQuery(query: "HETZNER-1", preset: "all"))
        #expect(byList.rows.map(\.id) == ["ac-03"])
    }

    @Test func clientDigestValidatorAndRunnerScrubAllowlistStayExact() {
        let valid = String(repeating: "a", count: 32) + String(repeating: "9", count: 32)
        #expect(AbacusClient.isLowercaseHexDigest(valid))
        #expect(!AbacusClient.isLowercaseHexDigest(valid.uppercased()))
        #expect(!AbacusClient.isLowercaseHexDigest(String(valid.dropLast())))
        #expect(!AbacusClient.isLowercaseHexDigest(valid + "0"))
        #expect(!AbacusClient.isLowercaseHexDigest(String(repeating: "g", count: 64)))

        let scrubbed = CLIRunner.scrubbedEnvironment(
            from: [
                "HOME": "/Users/test",
                "USER": "test",
                "LC_ALL": "en_US.UTF-8",
                "XDG_CONFIG_HOME": "/Users/test/.config",
                "DYLD_INSERT_LIBRARIES": "/bad.dylib",
                "ABACUS_BD_BIN": "/evil/bd",
            ],
            trackerDir: "/Users/test/repo"
        )
        #expect(scrubbed["PATH"] == "/usr/bin:/bin:/usr/sbin:/sbin")
        #expect(scrubbed["HOME"] == "/Users/test")
        #expect(scrubbed["USER"] == "test")
        #expect(scrubbed["LC_ALL"] == "en_US.UTF-8")
        #expect(scrubbed["XDG_CONFIG_HOME"] == "/Users/test/.config")
        #expect(scrubbed["ABACUS_BD_DIR"] == "/Users/test/repo")
        #expect(scrubbed["DYLD_INSERT_LIBRARIES"] == nil)
        #expect(scrubbed["ABACUS_BD_BIN"] == nil)
    }
}
