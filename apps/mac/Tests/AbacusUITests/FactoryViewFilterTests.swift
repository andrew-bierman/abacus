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

    @Test func filterPreservesSpendAndOfflineLanes() {
        var snap = sampleSnapshot()
        snap = FactorySnapshot(
            attention: snap.attention,
            lanes: [
                FactoryHostLane(host: "nucbox", spendSummary: "$12.50 · 150K", activeCount: 1, stalledCount: 1, items: snap.lanes[0].items),
                FactoryHostLane(host: "hetzner-5", offline: true),
            ],
            events: snap.events,
            offlineHosts: ["hetzner-5"],
            totalRuns: snap.totalRuns,
            totalAgents: snap.totalAgents,
            needsYouCount: 2,
            hostCount: 2
        )

        let attn = FactoryView.filter(snapshot: snap, query: "", attentionOnly: true)
        #expect(attn.lanes.count == 2)
        #expect(attn.lanes[0].spendSummary == "$12.50 · 150K")
        #expect(attn.lanes[1].host == "hetzner-5")
        #expect(attn.lanes[1].offline == true)

        let byOffline = FactoryView.filter(snapshot: snap, query: "offline", attentionOnly: false)
        #expect(byOffline.lanes.map(\.host) == ["hetzner-5"])
    }

    @Test func hostsExtractionHostFilterAndCollapseState() {
        let snap = sampleSnapshot()
        #expect(FactoryView.hosts(in: snap) == ["nucbox", "macmini"])

        let macOnly = FactoryView.filter(snapshot: snap, query: "", attentionOnly: false, host: "MACMINI")
        #expect(macOnly.lanes.map(\.host) == ["macmini"])
        #expect(macOnly.attention.isEmpty)
        #expect(macOnly.events.map(\.id) == ["ag-1"])

        let nucOnly = FactoryView.filter(snapshot: snap, query: "", attentionOnly: false, host: "nucbox")
        #expect(nucOnly.lanes.map(\.host) == ["nucbox"])
        #expect(nucOnly.attention.map(\.id) == ["ac-12"])
        #expect(nucOnly.events.map(\.id) == ["ac-12"])

        var collapsed: Set<String> = []
        #expect(!FactoryView.isHostCollapsed("nucbox", in: collapsed))
        FactoryView.toggleHostCollapsed("NucBox", in: &collapsed)
        #expect(FactoryView.isHostCollapsed("nucbox", in: collapsed))
        FactoryView.toggleHostCollapsed("nucbox", in: &collapsed)
        #expect(!FactoryView.isHostCollapsed("nucbox", in: collapsed))
    }

    @Test func inspectorNavigationTargetAndClipboardSummary() {
        let snap = sampleSnapshot()
        let runItem = FactoryInspectorItem(laneItem: snap.lanes[0].items[0])
        #expect(FactoryView.navigationTarget(for: runItem) == .tasks(id: "ac-12"))
        #expect(runItem.clipboardSummary.contains("ac-12"))
        #expect(runItem.clipboardSummary.contains("@nucbox"))

        let agentItem = FactoryInspectorItem(laneItem: snap.lanes[1].items[0])
        #expect(FactoryView.navigationTarget(for: agentItem) == .agents(id: "ag-1"))

        let quotaAttn = FactoryInspectorItem(attention: FactoryAttentionItem(
            kind: "quota", id: "claude-pro", host: "macmini", reason: "97% used", tone: .warn
        ))
        #expect(FactoryView.navigationTarget(for: quotaAttn) == .agents(id: nil))

        let offlineAttn = FactoryInspectorItem(attention: FactoryAttentionItem(
            kind: "unreachable", id: "hetzner-5", host: "hetzner-5", reason: "host unreachable", tone: .fail
        ))
        #expect(FactoryView.navigationTarget(for: offlineAttn) == .queues)

        let eventItem = FactoryInspectorItem(event: snap.events[0])
        #expect(FactoryView.navigationTarget(for: eventItem) == .tasks(id: "ac-12"))
        #expect(eventItem.transition == "In progress → Stalled")
    }

    @Test func agentRowsOpenTheAgentNotItsRepoName() {
        let item = FactoryLaneItem(key: "agent:local:a-7", kind: "agent", id: "abacus", host: "local", state: "waiting", tone: .warn)
        #expect(FactoryView.navigationTarget(for: FactoryInspectorItem(laneItem: item)) == .agents(id: "a-7"))

        let attention = FactoryAttentionItem(kind: "needs-input", id: "abacus", host: "local", reason: "waiting for input", tone: .warn)
        let lanes = [FactoryHostLane(host: "local", items: [item])]
        #expect(FactoryView.navigationTarget(for: FactoryInspectorItem(attention: attention, lanes: lanes)) == .agents(id: "a-7"))
    }
}
