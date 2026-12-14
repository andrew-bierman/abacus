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
    /// (mark, ID, Title, Status, Age, and Priority) must fit there without a horizontal scroll bar.
    @Test func coreTaskColumnsFitTheMinimumWindowWithTheInspector() {
        let pad = ColumnFit.cellPadding
        let core = [IconSize.tableMark, Column.id.min, Column.title.min, Column.state.min, Column.sortable.min, Column.sortable.min].reduce(0) { $0 + $1 + pad }
        let table = Layout.windowMinWidth - Layout.sidebar.ideal - Layout.inspector.ideal
        #expect(core <= table, "core columns need \(core) but the table gets \(table)")
    }

    @Test func tasksTableDropsOptionalColumnsInOrder() {
        #expect(TaskColumns(width: 1000, allWorkspaces: false) == TaskColumns(width: .infinity, allWorkspaces: false))
        let narrow = TaskColumns(width: 540, allWorkspaces: false)
        #expect(!narrow.assignee && narrow.priority)
        let narrowAll = TaskColumns(width: 540, allWorkspaces: true)
        #expect(!narrowAll.assignee && !narrowAll.priority)
        let wide = TaskColumns(width: 900, allWorkspaces: true)
        #expect(wide.assignee && wide.priority)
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
