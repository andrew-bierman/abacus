@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct WorkAndDomainHotPathTests {
    private static func makeNode(id: String, title: String = "Task", layer: Int = 0, order: Int = 0) -> GraphNode {
        GraphNode(id: id, title: title, status: .open, priority: 1, layer: layer, order: order)
    }

    @Test func graphRenderMemoBuildsPlansAndRevalidatesOnNodeAndEdgeChanges() {
        let memo = GraphRenderMemo()
        let nodes = [
            Self.makeNode(id: "ab-1", title: "Root\nLine", layer: 0, order: 0),
            Self.makeNode(id: "ab-2", title: "Leaf", layer: 1, order: 0),
        ]
        let edges = [
            GraphEdge(from: "ab-1", to: "ab-2", drawn: true),
            GraphEdge(from: "ab-1", to: "missing", drawn: false),
        ]

        let first = memo.plan(nodes: nodes, edges: edges)
        let second = memo.plan(nodes: nodes, edges: edges)
        #expect(second.renderedNodes.count == 2)
        #expect(first.routedEdges.count == 1)
        #expect(first.routedEdges[0].drawn == true)
        #expect(!first.routedEdges[0].points.isEmpty)
        #expect(first.renderedNodes.count == 2)
        #expect(first.renderedNodes[0].title == "Root Line")
        #expect(first.renderedNodes[0].subtitle.contains("ab-1"))
        #expect(first.renderedNodes[0].subtitle.contains("P1"))

        let updatedNodes = nodes + [Self.makeNode(id: "ab-3", title: "Extra", layer: 2, order: 0)]
        let nodePlan = memo.plan(nodes: updatedNodes, edges: edges)
        #expect(nodePlan.renderedNodes.count == 3)

        let updatedEdges = [GraphEdge(from: "ab-1", to: "ab-2", drawn: false)]
        let edgePlan = memo.plan(nodes: nodes, edges: updatedEdges)
        #expect(edgePlan.routedEdges.count == 1)
        #expect(edgePlan.routedEdges[0].drawn == false)
    }

    @Test func historyViewFastPathMatchesKnownAndFallbackKinds() {
        #expect(HistoryView.title("created") == "Created")
        #expect(HistoryView.title("commented") == "Commented")
        #expect(HistoryView.title("status_changed") == "Status Changed")
        #expect(HistoryView.title("assigned") == "Assigned")
        #expect(HistoryView.title("assignee_changed") == "Assignee Changed")
        #expect(HistoryView.title("closed") == "Closed")
        #expect(HistoryView.title("reopened") == "Reopened")
        #expect(HistoryView.title("custom_event\nname") == "Custom Event Name")
    }

    @Test func taskColumnsDisplayIDHandlesUTF8AndBoundaryCases() {
        #expect(TaskColumns.displayID("fleet:ac-12", project: "fleet") == "ac-12")
        #expect(TaskColumns.displayID("fleet:", project: "fleet") == "")
        #expect(TaskColumns.displayID("fleet", project: "fleet") == "fleet")
        #expect(TaskColumns.displayID("fleet-extra:ac-12", project: "fleet") == "fleet-extra:ac-12")
        #expect(TaskColumns.displayID("café:ab-9", project: "café") == "ab-9")
        #expect(TaskColumns.displayID("cafe\u{301}:ab-9", project: "café") == "ab-9")
        #expect(TaskColumns.displayID("fleet:ac-12", project: "") == "fleet:ac-12")
        #expect(TaskColumns.displayID("fleet:ac-12", project: nil) == "fleet:ac-12")
    }

    @Test func queueSplitPreservesFirstRunAndDedupesFlaggedRuns() throws {
        let json = """
        {
          "domain": "queues",
          "title": "Queues",
          "state": "connected",
          "attention": [
            {"issue": "ab-1", "reason": "stalled", "detail": "no heartbeat"},
            {"issue": "ab-3", "reason": "review"}
          ],
          "runs": [
            {"issue": "ab-1", "state": "running", "phase": "verify", "stalled": true},
            {"issue": "ab-1", "state": "queued", "phase": "queued"},
            {"issue": "ab-2", "state": "deferred", "phase": "deferred"},
            {"issue": "ab-4", "state": "running"}
          ]
        }
        """
        let report = try Contract.decoder.decode(QueuesReport.self, from: Data(json.utf8))
        let split = QueueSplit(report)
        #expect(split.attention.count == 2)
        #expect(split.attention[0].0.issue == "ab-1")
        #expect(split.attention[0].1?.phase == "verify")
        #expect(split.attention[1].0.issue == "ab-3")
        #expect(split.attention[1].1 == nil)
        #expect(split.runs.map(\.issue) == ["ab-2", "ab-4"])
        #expect(QueueSplit.runText(split.attention[0].1!) == "running / verify (stalled)")
        #expect(QueueSplit.runText(split.runs[0]) == "deferred")
        #expect(QueueSplit.runText(split.runs[1]) == "running")

        let emptyRun = QueueRun(issue: "ab-9", state: nil, phase: nil, machine: nil, workflow: nil, stalled: true)
        #expect(QueueSplit.runText(emptyRun) == " (stalled)")
    }
}
