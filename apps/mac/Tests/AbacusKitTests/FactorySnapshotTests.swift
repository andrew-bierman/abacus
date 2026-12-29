import AbacusKit
import Foundation
import Testing

@Suite struct FactorySnapshotTests {
    private func decodeQueues(_ json: String) throws -> QueuesReport {
        try Contract.decoder.decode(QueuesReport.self, from: Data(json.utf8))
    }

    private func decodeAgents(_ json: String) throws -> AgentsReport {
        try Contract.decoder.decode(AgentsReport.self, from: Data(json.utf8))
    }

    @Test func emptyInputsProduceEmptySnapshot() {
        let snap = FactorySnapshot.build(queues: nil, agents: nil)
        #expect(snap.attention.isEmpty)
        #expect(snap.lanes.isEmpty)
        #expect(snap.events.isEmpty)
        #expect(snap.totalRuns == 0)
        #expect(snap.totalAgents == 0)
        #expect(snap.needsYouCount == 0)
        #expect(snap.hostCount == 0)
    }

    @Test func attentionRailOrdersNeedsInputStalledFailedBlockedAndQuota() throws {
        let queues = try decodeQueues("""
        {
          "domain": "queues",
          "title": "Queues",
          "state": "connected",
          "attention": [
            {"issue": "ab-10", "reason": "Approve deploy", "detail": "Waiting on human"}
          ],
          "queue": [
            {"id": "ab-30", "title": "Blocked item", "blocked": true},
            {"id": "ab-31", "title": "Ready item", "blocked": false}
          ],
          "runs": [
            {"issue": "ab-10", "state": "running", "phase": "pr", "machine": "nucbox", "stalled": false},
            {"issue": "ab-20", "state": "running", "phase": "tests", "machine": "macmini", "stalled": true},
            {"issue": "ab-21", "state": "failed", "phase": "build", "machine": "macmini", "stalled": false}
          ]
        }
        """)
        let agents = try decodeAgents("""
        {
          "domain": "agents",
          "title": "Agents",
          "state": "connected",
          "agents": [
            {"id": "a1", "harness": "codex", "state": "waiting", "source": "local", "repo": "cirque", "task": "Needs approval"},
            {"id": "a2", "harness": "claude", "state": "stopped", "source": "local", "repo": "ignored", "task": "Stopped"}
          ],
          "rate_limits": [
            {"harness": "codex", "five_hour_pct": 96.0, "seven_day_pct": 40.0, "stale": false},
            {"harness": "claude", "five_hour_pct": 99.0, "seven_day_pct": 99.0, "stale": true}
          ]
        }
        """)

        let snap = FactorySnapshot.build(queues: queues, agents: agents)
        #expect(snap.attention.map(\.kind) == ["needs-input", "needs-input", "stalled", "failed", "blocked", "quota"])
        #expect(snap.attention.first?.host == "nucbox")
        #expect(snap.attention.last?.id == "codex")
        #expect(snap.needsYouCount == 6)
        #expect(snap.totalRuns == 3)
        #expect(snap.totalAgents == 1)
    }

    @Test func lanesGroupByHostAndSortByStalledBlockedActive() throws {
        let queues = try decodeQueues("""
        {
          "domain": "queues",
          "title": "Queues",
          "state": "connected",
          "runs": [
            {"issue": "ab-1", "state": "running", "phase": "implement", "machine": "nucbox", "stalled": false},
            {"issue": "ab-2", "state": "running", "phase": "verify", "machine": "macmini", "stalled": true}
          ]
        }
        """)
        let agents = try decodeAgents("""
        {
          "domain": "agents",
          "title": "Agents",
          "state": "connected",
          "agents": [
            {"id": "ag-1", "harness": "claude", "state": "running", "source": "local", "repo": "abacus", "branch": "main", "last_activity": "2026-12-28T23:59:30Z"},
            {"id": "ag-2", "harness": "codex", "state": "stopped", "source": "local", "repo": "done-repo"}
          ]
        }
        """)

        let now = Date(timeIntervalSince1970: 1_798_502_400) // 2026-12-29T00:00:00Z
        let snap = FactorySnapshot.build(queues: queues, agents: agents, now: now)

        #expect(snap.hostCount == 3)
        #expect(snap.lanes.map(\.host) == ["macmini", "local", "nucbox"])
        #expect(snap.lanes[0].stalledCount == 1)
        #expect(snap.lanes[1].items.count == 1)
        #expect(snap.lanes[1].items.first?.duration == "30s")
    }

    @Test func movingCardsAndSanitizationMatchCoreContract() throws {
        let queues = try decodeQueues("""
        {
          "domain": "queues",
          "title": "Queues",
          "state": "connected",
          "attention": [{"issue": "ab-1\\u202E", "reason": "Needs\\u0000 review"}],
          "history": [{"issue": "ab-9", "title": "Shipped", "outcome": "merged", "updated_at": "5m ago"}],
          "queue": [{"id": "ab-12", "title": "Next up", "blocked": false}],
          "runs": [{"issue": "ab-2", "state": "running", "phase": "PR review", "machine": "hetzner"}]
        }
        """)

        let snap = FactorySnapshot.build(queues: queues, agents: nil)
        #expect(snap.events.count == 4)
        #expect(snap.events[0].id == "ab-1")
        #expect(snap.events[0].toStage == "Needs input")
        #expect(snap.events[1].toStage == "PR")
        #expect(snap.events[2].toStage == "Merged/Done")
        #expect(snap.events[2].tone == FactoryTone.ok)
        #expect(snap.events[3].toStage == "Queued")
    }
}
