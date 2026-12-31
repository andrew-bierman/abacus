@testable import AbacusKit
import AppKit
import SwiftUI
import Testing
@testable import AbacusUI

/// The native tasks table: which columns it shows and how wide, what its context menu offers, and that the coordinator
/// keeps rows, selection, sort and accessibility labels in step with the model (no window needed).
@MainActor @Suite struct TasksTableTests {
    private func row(_ n: Int, status: TaskStatus = .open, assignee: String? = nil, workspace: String? = nil) -> TaskRow {
        var r = TaskRow(id: "\(workspace.map { $0 + ":" } ?? "")ac-\(n)", title: "Task \(n)", status: status, priority: n % 5)
        r.assignee = assignee; r.workspace = workspace; r.age = "\(n)d"
        return r
    }

    private func make(_ rows: [TaskRow], marks: Set<String> = [], selection: Binding<Set<String>> = .constant([]), sort: [ColumnSort] = [],
                      onSort: @escaping (ColumnSort?) -> Void = { _ in }, width: CGFloat = 900, all: Bool = true,
                      actions: TaskTableActions = TaskTableActions(toggleMarks: { _ in }, begin: { _, _ in }, showHistory: { _ in }, openInNewWindow: { _ in })) -> (TaskTableCoordinator, TaskNSTableView) {
        let c = TaskTableCoordinator(), t = TaskNSTableView()
        t.rowHeight = TaskTableCoordinator.rowHeight
        t.dataSource = c; t.delegate = c; c.table = t
        c.update(rows: rows, marks: marks, selection: selection, sort: sort, onSort: onSort,
                 columns: TaskColumns(width: width, allWorkspaces: all), width: width, actions: actions)
        return (c, t)
    }

    // MARK: columns and widths

    @Test func everyColumnFitsAtEveryWidthTheColumnPlanAllows() {
        for window in stride(from: Layout.windowMinWidth, through: 2400, by: 20) {
            for inspector in [false, true] {
                for all in [false, true] {
                    let table = TaskColumns.tableWidth(window: window, inspectorOpen: inspector)
                    let cols = TaskTableLayout.columns(TaskColumns(width: table, allWorkspaces: all))
                    let w = TaskTableLayout.widths(cols, available: table)
                    #expect(w.reduce(0, +) + TaskTableLayout.Col.columnGap * CGFloat(w.count) <= table + 0.001, "window \(window): \(w.reduce(0, +)) of \(table)")
                    for (c, x) in zip(cols, w) { #expect(x >= c.minWidth - 0.001, "\(c) is cut to \(x)") }
                    #expect(cols.contains(.title) && cols.contains(.status))
                }
            }
        }
    }

    @Test func aWideTableGivesTheRestToTitleAndANarrowOneTakesItFromTitleFirst() {
        let cols = TaskTableLayout.columns(TaskColumns(width: 5000, allWorkspaces: true))
        #expect(cols == [.mark, .id, .project, .title, .status, .priority, .assignee, .age])
        let wide = TaskTableLayout.widths(cols, available: 2000)
        #expect(abs(wide.reduce(0, +) + TaskTableLayout.Col.columnGap * CGFloat(cols.count) - 2000) < 0.001)
        let t = cols.firstIndex(of: .title)!
        let ideal = TaskTableLayout.widths(cols, available: cols.reduce(0) { $0 + $1.idealWidth + TaskTableLayout.Col.columnGap })
        let slightlyNarrow = TaskTableLayout.widths(cols, available: ideal.reduce(0, +) + TaskTableLayout.Col.columnGap * CGFloat(cols.count) - 50)
        #expect(slightlyNarrow[t] == ideal[t] - 50)
        for i in cols.indices where i != t { #expect(slightlyNarrow[i] == ideal[i]) }
    }

    @Test func theRoomForSortArrowsStaysWithinTheSlackTheColumnPlanLeaves() {
        #expect(TaskTableLayout.Col.allCases.reduce(0) { $0 + $1.arrowRoom } <= ColumnFit.slack)
    }

    @Test func priorityStaysWithBothPanesOpenInAWideWindow() {
        let table = TaskColumns.tableWidth(window: 1240, inspectorOpen: true)
        #expect(TaskTableLayout.columns(TaskColumns(width: table, allWorkspaces: true)).contains(.priority))
        #expect(TaskTableLayout.columns(TaskColumns(width: table, allWorkspaces: false)).contains(.priority))
    }

    @Test func theColumnsFollowTheClipViewWhenAScrollerStartsToTakeRoom() throws {
        let host = TasksTableHost()
        let scroll = host.scroll
        scroll.scrollerStyle = .overlay
        scroll.frame = NSRect(x: 0, y: 0, width: 479, height: 300)
        scroll.tile()
        host.coordinator.update(rows: (0..<40).map { row($0) }, marks: [], selection: .constant([]), sort: [], onSort: { _ in },
                                columns: TaskColumns(width: 479, allWorkspaces: false), width: 479,
                                actions: TaskTableActions(toggleMarks: { _ in }, begin: { _, _ in }, showHistory: { _ in }, openInNewWindow: { _ in }))
        scroll.scrollerStyle = .legacy
        scroll.tile()
        let table = try #require(scroll.documentView)
        #expect(scroll.contentView.bounds.width < 479)
        #expect(table.frame.width <= scroll.contentView.bounds.width + 0.5, "\(table.frame.width) in \(scroll.contentView.bounds.width)")
    }

    // MARK: menu

    @Test func theMenuOffersTheSameVerbsAsTheSwiftUIMenu() {
        let none = TaskMenu.entries(ids: [], marks: [])
        #expect(none.isEmpty)
        #expect(TaskMenu.entries(ids: ["a"], marks: []).first == .item(.mark))
        #expect(TaskMenu.entries(ids: ["a"], marks: ["a"]).first == .item(.unmark))
        #expect(TaskMenu.entries(ids: ["a", "b"], marks: ["a"]) == [.item(.mark)])
        #expect(TaskMenu.entries(ids: ["a", "b"], marks: ["a", "b"]) == [.item(.unmark)])
        let one = TaskMenu.entries(ids: ["a"], marks: [])
        #expect(one.contains(.item(.history)) && one.contains(.item(.newWindow)))
        #expect(ChangeKind.forTask.allSatisfy { one.contains(.item(.change($0))) })
    }

    @Test func aRowOutsideTheSelectionIsSelectedByARightClickAndTheMenuActsOnIt() throws {
        var toggled: [String] = [], began: [(ChangeKind, String)] = []
        let actions = TaskTableActions(toggleMarks: { toggled = $0 }, begin: { began.append(($0, $1)) }, showHistory: { _ in }, openInNewWindow: { _ in })
        let (c, t) = make((0..<5).map { row($0) }, actions: actions)
        t.selectRowIndexes([0], byExtendingSelection: false)
        let menu = try #require(c.menu(forRow: 3))
        #expect(t.selectedRowIndexes == [3])
        let titles = menu.items.map(\.title)
        #expect(titles.first == "Mark")
        let item = try #require(menu.items.first { $0.title == TaskMenu.title(.change(.close)) } as? ClosureMenuItem)
        _ = item.target?.perform(item.action, with: item)
        #expect(began.map(\.1) == ["ac-3"] && began.first?.0 == .close)
        let mark = try #require(menu.items.first as? ClosureMenuItem)
        _ = mark.target?.perform(mark.action, with: mark)
        #expect(toggled == ["ac-3"])
        // a click on a row inside a multiple selection keeps the selection
        t.selectRowIndexes([1, 2], byExtendingSelection: false)
        let many = try #require(c.menu(forRow: 2))
        #expect(t.selectedRowIndexes == [1, 2] && many.items.count == 1)
    }

    // MARK: coordinator

    @Test func rowsAreFixedHeightAndEachCellCarriesItsAccessibilityLabel() throws {
        let rows = [row(1, status: .blocked, assignee: "ann", workspace: "fleet"), row(2)]
        let (c, t) = make(rows, marks: ["fleet:ac-1"])
        #expect(c.numberOfRows(in: t) == 2 && t.rowHeight == 24 && !t.usesAutomaticRowHeights)
        func cell(_ col: TaskTableLayout.Col, _ r: Int) throws -> TaskCell {
            let column = try #require(t.tableColumns.first { $0.identifier.rawValue == col.rawValue })
            return try #require(c.tableView(t, viewFor: column, row: r) as? TaskCell)
        }
        #expect(try cell(.title, 0).accessibilityLabel() == A11y.task(rows[0], marked: true))
        #expect(try cell(.title, 1).accessibilityLabel() == A11y.task(rows[1], marked: false))
        #expect(try cell(.mark, 0).accessibilityLabel() == "Marked")
        #expect(try cell(.mark, 1).accessibilityLabel() == "Not marked")
        #expect(try cell(.project, 0).accessibilityLabel() == "Project fleet")
        #expect(try cell(.id, 0).textField?.stringValue == "ac-1") // the Project column shows the short id
        #expect(try cell(.priority, 0).textField?.stringValue == "P1")
        #expect(try cell(.assignee, 0).textField?.stringValue == "ann")
        #expect(try cell(.status, 0).textField?.stringValue == "Blocked")
        // a reused cell for another row carries nothing of the first one
        let again = try cell(.title, 1)
        #expect(again.textField?.stringValue == "Task 2")
    }

    @Test func selectionRoundTripsBetweenTheModelAndTheTable() {
        var picked: Set<String> = ["ac-2"]
        let binding = Binding(get: { picked }, set: { picked = $0 })
        let (c, t) = make((0..<4).map { row($0) }, selection: binding)
        #expect(t.selectedRowIndexes == [2])
        // the user selects two rows
        t.selectRowIndexes([0, 3], byExtendingSelection: false)
        c.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification))
        #expect(picked == ["ac-0", "ac-3"])
        // the model replaces the rows (a filter): the selection follows the ids that are still there
        c.update(rows: [row(3), row(9)], marks: [], selection: binding, sort: [], onSort: { _ in }, columns: TaskColumns(width: 900, allWorkspaces: true), width: 900,
                 actions: TaskTableActions(toggleMarks: { _ in }, begin: { _, _ in }, showHistory: { _ in }, openInNewWindow: { _ in }))
        #expect(t.selectedRowIndexes == [0])
        #expect(picked == ["ac-0", "ac-3"], "a model update is not reported back as the user's own change")
    }

    @Test func aHeaderClickReportsTheColumnAndTheModelSetsTheArrow() {
        var got: ColumnSort?
        let (c, t) = make((0..<3).map { row($0) }, sort: [ColumnSort(column: .priority, order: .forward)], onSort: { got = $0 })
        #expect(t.sortDescriptors.first?.key == "priority" && t.sortDescriptors.first?.ascending == true)
        #expect(t.tableColumns.filter { $0.sortDescriptorPrototype != nil }.map(\.identifier.rawValue).sorted() == ["age", "priority", "status", "title"])
        #expect(got == nil, "setting the arrow from the model is not a click")
        t.sortDescriptors = [NSSortDescriptor(key: "title", ascending: false)] // what AppKit does on a click
        c.tableView(t, sortDescriptorsDidChange: [])
        #expect(got == ColumnSort(column: .title, order: .reverse))
    }

    @Test func narrowingTheTableDropsColumnsAndKeepsTitleAndStatus() {
        let (_, t) = make([row(1)], width: 5000)
        #expect(t.tableColumns.count == 8)
        let narrow = TaskColumns.tableWidth(window: Layout.windowMinWidth, inspectorOpen: false)
        let (_, n) = make([row(1)], width: narrow)
        let ids = n.tableColumns.map(\.identifier.rawValue)
        #expect(ids.contains("title") && ids.contains("status") && ids.contains("priority"))
        #expect(n.tableColumns.map(\.width).reduce(0, +) + TaskTableLayout.Col.columnGap * CGFloat(n.tableColumns.count) <= narrow + 0.001)
    }
}
