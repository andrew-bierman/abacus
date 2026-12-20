import AppKit
import Testing
@testable import AbacusKit
@testable import AbacusUI

/// Pictures of the tasks table at the widths a window gives it, in both appearances, drawn off screen (no window is shown, so
/// nothing takes focus). Written only when `TASKS_TABLE_PICTURES=DIR` is set; otherwise it checks that the table draws at all.
@MainActor @Suite struct TasksTablePicturesTests {
    @Test func theTableDrawsAtEveryWidthInBothAppearances() throws {
        let dir = ProcessInfo.processInfo.environment["TASKS_TABLE_PICTURES"]
        var rows: [TaskRow] = []
        let titles = ["Short", "Write the release notes for the whole spring train and send them to the review channel before the freeze", "Fix a crash", "Ünïcode ✓ 日本語 title"]
        for n in 0..<14 {
            var r = TaskRow(id: "proj-\(n % 3):ac-\(n)", title: titles[n % titles.count], status: [.open, .inProgress, .blocked, .closed, .deferred][n % 5], priority: n % 5)
            r.workspace = "proj-\(n % 3)"; r.assignee = n % 2 == 0 ? "andrew" : nil; r.age = "\(n + 1)d"
            rows.append(r)
        }
        for (window, inspector) in [(1240.0, true), (1240.0, false), (1500.0, true), (1920.0, true)] {
            for dark in [false, true] {
                let table = TaskColumns.tableWidth(window: window, inspectorOpen: inspector)
                let host = TasksTableHost()
                host.coordinator.update(rows: rows, marks: ["proj-1:ac-1", "proj-0:ac-3"], selection: .constant(["proj-2:ac-2"]),
                                        sort: [ColumnSort(column: .priority, order: .forward)], onSort: { _ in },
                                        columns: TaskColumns(width: table, allWorkspaces: true), width: table,
                                        actions: TaskTableActions(toggleMarks: { _ in }, begin: { _, _ in }, showHistory: { _ in }, openInNewWindow: { _ in }))
                let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: table, height: 14 * 25 + 40), styleMask: [.titled], backing: .buffered, defer: false)
                w.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
                w.contentView = host.scroll
                host.scroll.frame = NSRect(x: 0, y: 0, width: table, height: 14 * 25 + 40)
                host.scroll.layoutSubtreeIfNeeded()
                let widths = host.coordinator.table!.tableColumns.map(\.width).reduce(0, +)
                let t = host.coordinator.table!
                #expect(t.frame.width <= host.scroll.contentView.bounds.width + 0.001, "the table (\(t.frame.width)) is wider than its window (\(host.scroll.contentView.bounds.width)) at window \(window)")
                #expect(widths <= table + 0.001, "the columns (\(widths)) fit the table (\(table))")
                let v = w.contentView!
                let rep = try #require(v.bitmapImageRepForCachingDisplay(in: v.bounds))
                v.cacheDisplay(in: v.bounds, to: rep)
                if let dir {
                    try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
                    try rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(dir)/table-\(Int(window))\(inspector ? "-inspector" : "")-\(dark ? "dark" : "light").png"))
                }
            }
        }
    }
}

@MainActor @Suite struct TasksTableFitTests {
    /// At every window width and in both scopes, the table is no wider than the space it is given (it never scrolls sideways and
    /// never cuts the last column), the first time it is laid out and after the window is made wider or narrower.
    @Test func noWindowWidthMakesTheTableScrollSideways() {
        let host = TasksTableHost()
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 800, height: 300), styleMask: [.titled], backing: .buffered, defer: false)
        w.contentView = host.scroll
        var row = TaskRow(id: "p:ac-1", title: "A title", status: .open, priority: 1)
        row.workspace = "p"; row.assignee = "ann"; row.age = "1d"
        for window in stride(from: Layout.windowMinWidth, through: 2400, by: 40).reversed() + [Layout.windowMinWidth] {
            for inspector in [false, true] {
                for all in [false, true] {
                    let table = TaskColumns.tableWidth(window: window, inspectorOpen: inspector)
                    host.scroll.frame = NSRect(x: 0, y: 0, width: table, height: 300)
                    host.coordinator.update(rows: [row], marks: [], selection: .constant([]), sort: [ColumnSort(column: .priority, order: .forward)], onSort: { _ in },
                                            columns: TaskColumns(width: table, allWorkspaces: all), width: table,
                                            actions: TaskTableActions(toggleMarks: { _ in }, begin: { _, _ in }, showHistory: { _ in }, openInNewWindow: { _ in }))
                    host.scroll.layoutSubtreeIfNeeded()
                    let t = host.coordinator.table!
                    #expect(t.frame.width <= table + 0.001, "window \(window) inspector \(inspector) all \(all): table \(t.frame.width) of \(table)")
                }
            }
        }
    }
}
