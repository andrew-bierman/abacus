@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct FactoryViewFilterTests {
    private func sampleSnapshot() -> FactorySnapshot {
        let stalledItem = FactoryLaneItem(
            key: "run:nucbox:ac-12",
            kind: "run",
            id: "ac-12",
            title: "Fix queue",
            host: "nucbox",
            step: "verify",
            state: "stalled",
            stalled: true,
            tone: .fail
        )
        let activeItem = FactoryLaneItem(
            key: "agent:macmini:ag-1",
            kind: "agent",
            id: "ag-1",
            title: "Polish UI",
            host: "macmini",
            step: "main",
            state: "running",
            tone: .ok
        )
        return FactorySnapshot(
            attention: [
                FactoryAttentionItem(kind: "stalled", id: "ac-12", host: "nucbox", reason: "stalled", tone: .fail),
            ],
            lanes: [
                FactoryHostLane(host: "nucbox", activeCount: 0, stalledCount: 1, items: [stalledItem]),
                FactoryHostLane(host: "macmini", activeCount: 1, items: [activeItem]),
            ],
            events: [
                FactoryEvent(id: "ac-12", title: "Fix queue", fromStage: "In progress", toStage: "Stalled", host: "nucbox", tone: .fail),
                FactoryEvent(id: "ag-1", title: "Polish UI", fromStage: "Queued", toStage: "In progress", host: "macmini", tone: .info),
            ],
            totalRuns: 1,
            totalAgents: 1,
            needsYouCount: 1,
            hostCount: 2
        )
    }

    @Test func filterByQueryAndAttentionOnly() {
        let snap = sampleSnapshot()

        let all = FactoryView.filter(snapshot: snap, query: "", attentionOnly: false)
        #expect(all.lanes.count == 2)
        #expect(all.events.count == 2)

        let attn = FactoryView.filter(snapshot: snap, query: "", attentionOnly: true)
        #expect(attn.lanes.map(\.host) == ["nucbox"])
        #expect(attn.events.map(\.id) == ["ac-12"])

        let byHost = FactoryView.filter(snapshot: snap, query: "macmini", attentionOnly: false)
        #expect(byHost.lanes.map(\.host) == ["macmini"])
        #expect(byHost.attention.isEmpty)
        #expect(byHost.events.map(\.id) == ["ag-1"])
    }
}
