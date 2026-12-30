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

    /// With the inspector open at the minimum window width the sidebar is away and the tasks table gets what is left of the
    /// window; its core columns (mark, Title, Status) fit there with Title at its full minimum width.
    @Test func coreTaskColumnsFitTheMinimumWindowWithTheInspector() {
        let table = TaskColumns.tableWidth(window: Layout.windowMinWidth, inspectorOpen: true)
        #expect(TaskColumns.core + TaskColumns.slack <= table, "core columns need \(TaskColumns.core) but the table gets \(table)")
        #expect(TaskColumns.tableWidth(window: Layout.windowMinWidth, inspectorOpen: false) >= Layout.contentMinWidth)
    }

    /// The whole plan as a string, so a table of cases reads at a glance: P priority, I id, J project, A age, S assignee.
    private func plan(_ c: TaskColumns) -> String {
        (c.priority ? "P" : "") + (c.id ? "I" : "") + (c.project ? "J" : "") + (c.age ? "A" : "") + (c.assignee ? "S" : "")
    }

    /// Optional columns join in one fixed order as the table widens, and never leave a gap (no Project without its ID).
    @Test func tasksTableAddsColumnsInOrderAsItWidens() {
        let core = TaskColumns.core + TaskColumns.slack
        #expect(plan(TaskColumns(width: core - 1, allWorkspaces: true)) == "")
        var seen: [String] = []
        for w in stride(from: core, through: 1200, by: 1) {
            let p = plan(TaskColumns(width: w, allWorkspaces: true))
            if seen.last != p { seen.append(p) }
        }
        #expect(seen == ["", "P", "PI", "PIJ", "PIJA", "PIJAS"])
        var one: [String] = []
        for w in stride(from: core, through: 1200, by: 1) {
            let p = plan(TaskColumns(width: w, allWorkspaces: false))
            if one.last != p { one.append(p) }
        }
        #expect(one == ["", "P", "PI", "PIA", "PIAS"])
        #expect(TaskColumns(width: .infinity, allWorkspaces: true) == TaskColumns(width: 5000, allWorkspaces: true))
        #expect(Column.title.min >= 160, "Title keeps room for about 20 characters at the minimum width")
    }

    /// Title and Status always fit: for every window width from the minimum up, with the sidebar and with or without the
    /// inspector, in either scope, the chosen columns (at their minimums) fit the table with the slack left over.
    @Test func chosenTaskColumnsAlwaysFitTheTable() {
        let cell = { (b: Column.Bounds) in b.min + ColumnFit.cellPadding }
        for window in stride(from: Layout.windowMinWidth, through: 2400, by: 20) {
            for inspector in [false, true] {
                for all in [false, true] {
                    let table = TaskColumns.tableWidth(window: window, inspectorOpen: inspector)
                    let c = TaskColumns(width: table, allWorkspaces: all)
                    var need = TaskColumns.core
                    if c.priority { need += cell(Column.sortable) }
                    if c.id { need += cell(Column.id) }
                    if c.project { need += cell(Column.name) }
                    if c.age { need += cell(Column.age) }
                    if c.assignee { need += cell(Column.person) }
                    #expect(need + TaskColumns.slack <= table, "window \(window), inspector \(inspector), all workspaces \(all): needs \(need) of \(table)")
                }
            }
        }
    }

    /// With both panes open in the narrowest window that shows both, All workspaces keeps the Project column and the default
    /// sort's column (Priority), so the header can show the sort arrow; one workspace also keeps ID.
    @Test func twoPaneWindowKeepsProjectAndTheSortedColumn() {
        let table = TaskColumns.tableWidth(window: 1240, inspectorOpen: true)
        let all = TaskColumns(width: table, allWorkspaces: true)
        #expect(all.priority && all.id && all.project)
        let one = TaskColumns(width: table, allWorkspaces: false)
        #expect(one.priority && one.id)
        #expect(TaskColumns.tableWidth(window: 1180, inspectorOpen: false) == 1180 - Layout.sidebar.ideal)
    }

    /// The default sort is Priority, so the table has to draw that column whenever the sorted column is one of the optional ones.
    @Test func headerSortNamesAColumnTheTableDraws() {
        let c = TaskColumns(width: TaskColumns.tableWidth(window: Layout.windowMinWidth, inspectorOpen: false), allWorkspaces: true)
        #expect(c.priority, "the default (priority) sort has a column to carry the arrow")
    }

    /// Agent, State and Task are never dropped; the rest join Last activity, Context, Branch, Repo and always fit.
    @Test func agentsTableKeepsItsCoreColumnsAndNeverOverflows() {
        let core = AgentColumns.core.reduce(0, +) + ColumnFit.slack
        let none = AgentColumns(width: core - 1)
        #expect(!none.age && !none.context && !none.branch && !none.repo)
        var seen: [String] = []
        for w in stride(from: core, through: 1600, by: 1) {
            let c = AgentColumns(width: w)
            let p = (c.age ? "A" : "") + (c.context ? "C" : "") + (c.branch ? "B" : "") + (c.repo ? "R" : "")
            if seen.last != p { seen.append(p) }
        }
        #expect(seen == ["", "A", "AC", "ACB", "ACBR"])
        for window in stride(from: Layout.windowMinWidth, through: 2400, by: 20) {
            for inspector in [false, true] {
                let table = TaskColumns.tableWidth(window: window, inspectorOpen: inspector)
                let c = AgentColumns(width: table)
                var need = AgentColumns.core.reduce(0, +)
                if c.age { need += ColumnFit.need(Column.age) }
                if c.context { need += ColumnFit.need(Column.name) }
                if c.branch { need += ColumnFit.need(Column.branch) }
                if c.repo { need += ColumnFit.need(Column.person) }
                #expect(need + ColumnFit.slack <= table || table < core, "window \(window), inspector \(inspector)")
                #expect(table >= core, "the core columns fit the minimum window (inspector \(inspector)): table \(table), core \(core)")
            }
        }
    }

    /// Rows of one List need ids of their own: Diagnostics' sections once shared 0, 1, 2 ..., and the List drew the Summary's
    /// first line as the first check of every area (the Queues error under Leases).
    @Test func diagnosticsRowsHaveUniqueIdentities() throws {
        let rows = Indexed.rows(["a", "b"], scope: "x") + Indexed.rows(["a", "b"], scope: "y")
        #expect(Set(rows.map(\.id)).count == rows.count)
        #expect(!(try source("DiagnosticsView.swift")).contains("id: \\.offset"), "Diagnostics rows are identified by their offset alone")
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
