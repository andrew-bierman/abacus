import AbacusKit
import SwiftUI
import Testing
@testable import AbacusUI

/// Toolbars and table columns at the window's minimum width, where they used to overflow or cut a column off.
struct ToolbarLayoutTests {
    private func source(_ file: String) throws -> String {
        try String(contentsOf: ViewSource.root.appendingPathComponent("Sources/AbacusUI/\(file)"), encoding: .utf8)
    }

    /// Refresh is each screen's last toolbar action. The root cannot place it (an outer toolbar's items come before the
    /// screen's own, which put Refresh in front of the filter field), so every screen asks for it through `screenToolbar`.
    @Test func everyScreenEndsItsToolbarWithRefresh() throws {
        #expect(!(try source("RootView.swift")).contains("Label(\"Refresh\""), "the root view places Refresh again")
        let views = ["TasksView.swift": ["RefreshToolbarItem(model: model)"],
                     "DomainViews.swift": [".screenToolbar(model)"], "WorkViews.swift": [".screenToolbar(model)"], "DiagnosticsView.swift": [".screenToolbar(model)"]]
        for (file, needles) in views { for n in needles { #expect(try source(file).contains(n), "\(file) lacks \(n)") } }
        // Board, Leases, Queues, Agents, Kanban, Graph, History, Insights, Search and Settings: ten screens, ten calls.
        let calls = try ["DomainViews.swift", "WorkViews.swift", "DiagnosticsView.swift"].reduce(0) { $0 + (try source($1)).components(separatedBy: ".screenToolbar(model").count - 1 }
        #expect(calls >= 10)
    }

    /// The window's second row of controls under the toolbar is gone: History's field lives in the toolbar.
    @Test func noScreenStacksAHeaderRowUnderTheToolbar() throws {
        for (name, text) in try ViewSource.files() { #expect(!text.contains("headerRow()"), "\(name) stacks a header row under the toolbar") }
    }

    /// With the inspector open at the minimum window width the tasks table gets what is left of the window; its core columns
    /// (mark, ID, Title, Status) must fit there with Title at its full minimum width and room to spare.
    @Test func coreTaskColumnsFitTheMinimumWindowWithTheInspector() {
        let pad = ColumnFit.cellPadding
        let core = [IconSize.tableMark, Column.id.min, Column.title.min, Column.state.min].reduce(0) { $0 + $1 + pad }
        let table = Layout.windowMinWidth - Layout.sidebar.ideal - Layout.inspector.ideal
        #expect(core + 80 <= table, "Title keeps 80 points beyond its minimum: core columns need \(core) but the table gets \(table)")
    }

    @Test func tasksTableDropsOptionalColumnsInOrder() {
        #expect(TaskColumns(width: 1000, allWorkspaces: false) == TaskColumns(width: .infinity, allWorkspaces: false))
        let narrow = TaskColumns(width: 540, allWorkspaces: false)
        #expect(!narrow.assignee && !narrow.age && !narrow.priority)
        let narrowAll = TaskColumns(width: 540, allWorkspaces: true)
        #expect(!narrowAll.assignee && !narrowAll.age && !narrowAll.priority)
        let wide = TaskColumns(width: 900, allWorkspaces: true)
        #expect(wide.assignee && wide.age && wide.priority)
        #expect(Column.title.min >= 160, "Title keeps room for about 20 characters at the minimum width")
    }

    @Test func agentsTableKeepsItsCoreColumnsWhenNarrow() {
        let narrow = AgentColumns(width: 520)
        #expect(!narrow.repo && !narrow.branch && narrow.context)
        let wide = AgentColumns(width: 900)
        #expect(wide.repo && wide.branch && wide.context)
        let core = [Column.agent.min, Column.state.min, Column.wide.min, Column.name.min, Column.age.min].reduce(0) { $0 + $1 + ColumnFit.cellPadding }
        #expect(core <= Layout.windowMinWidth - Layout.sidebar.ideal - Layout.inspector.ideal)
    }

    @Test func projectPrefixIsDroppedOnlyWhenTheProjectColumnNamesIt() {
        #expect(TaskColumns.displayID("fleet:ac-12", project: "fleet") == "ac-12")
        #expect(TaskColumns.displayID("fleet:ac-12", project: nil) == "fleet:ac-12")
        #expect(TaskColumns.displayID("ac-12", project: "fleet") == "ac-12")
        #expect(TaskColumns.displayID("fleet:ac-12", project: "other") == "fleet:ac-12")
    }
}

/// The footer names what needs a look and what to do; a bare count read like the project line in Tasks.
@Suite struct HealthFooterTextTests {
    @Test func namesTheAreaAndTheAction() {
        #expect(HealthLevel.footerText(.attention, attention: ["Queues: no supervisor config"], count: 1) == "Set up Queues")
        #expect(HealthLevel.footerText(.attention, attention: ["Queues: a", "Board: b"], count: 2) == "Set up Queues +1")
        #expect(HealthLevel.footerText(.attention, attention: ["Queues: a", "Queues: b"], count: 2) == "Set up Queues")
        #expect(HealthLevel.footerText(.blocked, attention: ["Tasks: cannot read"], count: 1) == "Fix Tasks")
    }
    @Test func fallsBackToACountThatSaysWhatToDo() {
        #expect(HealthLevel.footerText(.attention, attention: [], count: 0) == "1 to set up")
        #expect(HealthLevel.footerText(.blocked, attention: ["no colon here"], count: 1) == "1 to fix")
    }
}

@Suite struct QueueAndGraphLayoutTests {
    private func decode<T: Decodable>(_ json: String) -> T { try! Contract.decoder.decode(T.self, from: Data(json.utf8)) }

    @Test func anIssueNeedingAttentionIsListedOnceNotAlsoUnderRuns() {
        let r: QueuesReport = decode("""
        {"domain":"queues","title":"Queues","state":"connected",
         "attention":[{"issue":"T-2","reason":"stalled"}],
         "runs":[{"issue":"T-2","state":"running","phase":"test","stalled":true},{"issue":"T-3","state":"running"}]}
        """)
        let split = QueueSplit(r)
        #expect(split.attention.map(\.0.issue) == ["T-2"])
        #expect(split.attention.first?.1?.state == "running")
        #expect(split.runs.map(\.issue) == ["T-3"])
    }

    @Test func noEdgeCrossesATaskItIsNotAttachedTo() {
        let nodes: [GraphNode] = ["a", "b", "c", "d"].enumerated().map { i, id in
            decode(#"{"id":"\#(id)","title":"\#(id)","status":"open","priority":2,"layer":\#(i),"order":0}"#)
        }
        let layout = GraphLayout(nodes: nodes)
        let edges: [GraphEdge] = [("a", "b", true), ("d", "a", false), ("a", "d", false), ("c", "a", false), ("c", "c", false)].map {
            decode(#"{"from":"\#($0.0)","to":"\#($0.1)","drawn":\#($0.2)}"#)
        }
        let routes = layout.routes(edges)
        #expect(routes.count == edges.count)
        for (e, points) in zip(edges, routes) {
            for n in nodes where n.id != e.from && n.id != e.to {
                #expect(!GraphLayout.crosses(points, layout.rects[n.id]!), "\(e.from) to \(e.to) crosses \(n.id)")
            }
        }
    }
}
