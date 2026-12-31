import AbacusKit
#if canImport(AppKit)
import AppKit
#endif
import SwiftUI

/// The Tasks list as a native `NSTableView` with one fixed row height and reused cells. SwiftUI's `Table` asks AppKit to
/// re-measure the height of every row whenever its rows change (`noteHeightOfRowsWithIndexesChanged`), which cost 100 to
/// 400 ms for 500 rows on every filter, sort or screen change (docs/scale.md). A fixed-height table measures nothing.
///
/// The pure parts (which columns, how wide, what the context menu offers) are in `TaskTableLayout` and `TaskMenu` so they
/// are tested without a window.
enum TaskTableLayout {
    enum Col: String, CaseIterable {
        case mark, id, project, title, status, priority, assignee, age

        /// The width the column needs at least and wants, content only (the cell padding is added by `width`).
        var bounds: Column.Bounds {
            switch self {
            case .mark: Column.Bounds(min: IconSize.tableMark, ideal: IconSize.tableMark)
            case .id: Column.id
            case .project: Column.name
            case .title: Column.title
            case .status: Column.state
            case .priority: Column.sortable
            case .assignee: Column.person
            case .age: Column.sortable
            }
        }
        /// What a sortable header needs besides its word: AppKit hides the sort arrow when the column has no room for it, and the
        /// two narrow sortable columns would otherwise lose it (the sum of these stays within `ColumnFit.slack`).
        var arrowRoom: CGFloat { (self == .priority || self == .age) ? 10 : 0 }
        /// AppKit puts this much between columns by itself (what `ColumnFit.cellPadding` counts as the table's padding).
        static let columnGap: CGFloat = 2
        var minWidth: CGFloat { bounds.min + ColumnFit.cellPadding - Self.columnGap + arrowRoom }
        var idealWidth: CGFloat { bounds.ideal + ColumnFit.cellPadding - Self.columnGap + arrowRoom }
        /// The columns whose header sorts the list (the ones that are one of the engine's keys).
        var sortColumn: ColumnSort.Column? { ColumnSort.Column(rawValue: rawValue) }
        var header: String {
            switch self {
            case .mark: ""
            case .id: String(localized: "ID")
            case .project: String(localized: "Project")
            case .title: String(localized: "Title")
            case .status: String(localized: "Status")
            case .priority: String(localized: "Priority")
            case .assignee: String(localized: "Assignee")
            case .age: String(localized: "Age")
            }
        }
    }

    /// The columns in the order the table shows them.
    static func columns(_ c: TaskColumns) -> [Col] {
        var r: [Col] = [.mark]
        if c.id { r.append(.id) }
        if c.project { r.append(.project) }
        r.append(contentsOf: [.title, .status])
        if c.priority { r.append(.priority) }
        if c.assignee { r.append(.assignee) }
        if c.age { r.append(.age) }
        return r
    }

    /// Each column's width in a table `available` wide. Every column starts at its ideal; a table that is too narrow takes the
    /// difference from Title first (down to its minimum), then from the others in proportion (down to theirs); a wider one gives
    /// the rest to Title. So a table that `ColumnFit` said the columns fit in never scrolls sideways and never cuts one off.
    static func widths(_ cols: [Col], available: CGFloat) -> [CGFloat] {
        var w = cols.map(\.idealWidth)
        let mins = cols.map(\.minWidth)
        var excess = w.reduce(0, +) - (available - Col.columnGap * CGFloat(cols.count)) // AppKit adds its own gap after each column
        guard let t = cols.firstIndex(of: .title) else { return w }
        if excess <= 0 { w[t] -= excess; return w }
        let fromTitle = min(excess, w[t] - mins[t])
        w[t] -= fromTitle
        excess -= fromTitle
        if excess > 0 {
            let room = zip(w, mins).map { $0 - $1 }
            let total = room.reduce(0, +)
            if total > 0 { for i in w.indices { w[i] -= excess * room[i] / total } }
        }
        return w
    }
}

/// What the row context menu offers for a set of rows, as data (the menu itself is built from it).
enum TaskMenu {
    enum Action: Equatable { case mark, unmark, change(ChangeKind), history, newWindow }
    enum Entry: Equatable { case item(Action), separator }

    static func entries(ids: Set<String>, marks: Set<String>) -> [Entry] {
        guard !ids.isEmpty else { return [] }
        var r: [Entry] = [.item(ids.allSatisfy(marks.contains) ? .unmark : .mark)]
        if ids.count == 1 {
            r.append(.separator)
            r.append(contentsOf: ChangeKind.forTask.map { .item(.change($0)) })
            r.append(.separator)
            r.append(contentsOf: [.item(.history), .item(.newWindow)])
        }
        return r
    }

    static func title(_ a: Action) -> String {
        switch a {
        case .mark: String(localized: "Mark")
        case .unmark: String(localized: "Unmark")
        case .change(let k): String(localized: String.LocalizationValue(k.title + "..."))
        case .history: String(localized: "Show History")
        case .newWindow: String(localized: "Open in New Window")
        }
    }
}

/// What the table does for the model: the row menu's verbs.
struct TaskTableActions {
    var toggleMarks: ([String]) -> Void
    var begin: (ChangeKind, String) -> Void
    var showHistory: (String) -> Void
    var openInNewWindow: (String) -> Void
}

#if canImport(AppKit)
extension Tone {
    var nsColor: NSColor {
        switch self {
        case .neutral: .secondaryLabelColor
        case .accent: .controlAccentColor
        case .success: .systemGreen
        case .warning: .systemOrange
        case .danger: .systemRed
        case .demo: .systemPurple
        }
    }
}

/// The table and its coordinator, kept by the model for as long as the window lives. A screen change throws the SwiftUI view
/// away, and making a table again (its columns, its row and cell views) was most of what switching back to Tasks cost.
@MainActor
final class TasksTableHost {
    let coordinator = TaskTableCoordinator()
    let scroll = NSScrollView()

    init() {
        let c = coordinator
        let table = TaskNSTableView()
        table.style = .fullWidth
        table.rowHeight = TaskTableCoordinator.rowHeight
        table.usesAutomaticRowHeights = false
        table.allowsMultipleSelection = true
        table.allowsColumnReordering = false
        table.allowsColumnResizing = true
        table.columnAutoresizingStyle = .noColumnAutoresizing // `applyWidths` sets every width itself; AppKit's resizing grew Title back to an old, wider table
        table.usesAlternatingRowBackgroundColors = false
        table.intercellSpacing = NSSize(width: 0, height: 1)
        table.gridStyleMask = .solidHorizontalGridLineMask
        table.gridColor = .separatorColor
        table.dataSource = c
        table.delegate = c
        table.menuProvider = { [weak c] row in c?.menu(forRow: row) }
        table.setAccessibilityLabel(String(localized: "Tasks"))
        c.table = table
        scroll.documentView = table
        scroll.hasVerticalScroller = true
        scroll.drawsBackground = false
        scroll.borderType = .noBorder
        scroll.contentView.postsFrameChangedNotifications = true
        NotificationCenter.default.addObserver(c, selector: #selector(TaskTableCoordinator.clipResized(_:)),
                                               name: NSView.frameDidChangeNotification, object: scroll.contentView)
    }
}

struct TasksTable: NSViewRepresentable {
    let host: TasksTableHost
    let rows: [TaskRow]
    let marks: Set<String>
    @Binding var selection: Set<String>
    let sort: [ColumnSort]
    let onSort: (ColumnSort?) -> Void
    let columns: TaskColumns
    let width: CGFloat
    let actions: TaskTableActions
    var onRefresh: (@MainActor () async -> Void)? = nil

    func makeCoordinator() -> TaskTableCoordinator { host.coordinator }

    func makeNSView(context: Context) -> NSScrollView {
        host.scroll.removeFromSuperview()
        return host.scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        context.coordinator.update(rows: rows, marks: marks, selection: $selection, sort: sort, onSort: onSort,
                                   columns: columns, width: width, actions: actions)
    }
}

@MainActor
final class TaskTableCoordinator: NSObject, NSTableViewDataSource, NSTableViewDelegate {
    static let rowHeight: CGFloat = 24
    weak var table: TaskNSTableView?
    private(set) var rows: [TaskRow] = []
    private var index: [String: Int] = [:]
    private var marks: Set<String> = []
    private var selection: Binding<Set<String>> = .constant([])
    private var onSort: (ColumnSort?) -> Void = { _ in }
    private var actions = TaskTableActions(toggleMarks: { _ in }, begin: { _, _ in }, showHistory: { _ in }, openInNewWindow: { _ in })
    private var cols: [TaskTableLayout.Col] = []
    private var width: CGFloat = 0
    /// True while the table is being set from the model, so the delegate does not report it back as the user's change.
    private var applying = false

    func update(rows newRows: [TaskRow], marks newMarks: Set<String>, selection binding: Binding<Set<String>>, sort: [ColumnSort],
                onSort: @escaping (ColumnSort?) -> Void, columns: TaskColumns, width newWidth: CGFloat, actions: TaskTableActions) {
        guard let table else { return }
        selection = binding
        self.onSort = onSort
        self.actions = actions
        applying = true
        defer { applying = false }

        let wanted = TaskTableLayout.columns(columns)
        let shapeChanged = wanted != cols
        if shapeChanged { cols = wanted; rebuildColumns(table) }
        // A table that has not been laid out yet (width infinity) keeps the ideal widths.
        // `newWidth` is the whole scroll view; a scroller that is always shown (a Mac with a mouse) takes its own width of it.
        let scroller = table.enclosingScrollView?.scrollerStyle == .legacy ? NSScroller.scrollerWidth(for: .regular, scrollerStyle: .legacy) : 0
        let w = newWidth.isFinite ? newWidth - scroller : wanted.reduce(0) { $0 + $1.idealWidth }
        if shapeChanged || w != width { width = w; applyWidths(table) }

        if newRows != rows || newMarks != marks || shapeChanged {
            let sameCount = newRows.count == rows.count && !shapeChanged
            rows = newRows
            marks = newMarks
            index = Dictionary(newRows.enumerated().map { ($1.id, $0) }, uniquingKeysWith: { a, _ in a })
            // The same number of rows (a sort, a mark, a refresh): fill the row views the table already has, no new views.
            if sameCount { refreshVisibleCells(table) } else { table.reloadData() }
        }
        let wantedRows = IndexSet(selection.wrappedValue.compactMap { index[$0] })
        if table.selectedRowIndexes != wantedRows { table.selectRowIndexes(wantedRows, byExtendingSelection: false) }

        let descriptors = sort.map { NSSortDescriptor(key: $0.column.rawValue, ascending: $0.order == .forward) }
        // new columns have no arrow yet, so a rebuilt table sets the descriptors again
        if shapeChanged || table.sortDescriptors.map({ [$0.key ?? "", String($0.ascending)] }) != descriptors.map({ [$0.key ?? "", String($0.ascending)] }) {
            table.sortDescriptors = descriptors
        }
    }

    private func refreshVisibleCells(_ table: NSTableView) {
        let visible = table.rows(in: table.visibleRect)
        guard visible.length > 0 else { return }
        for row in visible.location..<(visible.location + visible.length) {
            for (i, col) in cols.enumerated() {
                if let cell = table.view(atColumn: i, row: row, makeIfNecessary: false) as? TaskCell { configure(cell, col, rows[row]) }
            }
        }
        // rows outside the window of views are made from the data when they scroll in
    }

    private func rebuildColumns(_ table: NSTableView) {
        // cleared so that setting the same descriptors again, once the new columns are in, redraws their arrows
        table.sortDescriptors = []
        for c in table.tableColumns { table.removeTableColumn(c) }
        for col in cols {
            let c = NSTableColumn(identifier: NSUserInterfaceItemIdentifier(col.rawValue))
            c.title = col.header
            c.minWidth = col.minWidth
            c.resizingMask = col == .mark ? [] : .userResizingMask
            if let s = col.sortColumn { c.sortDescriptorPrototype = NSSortDescriptor(key: s.rawValue, ascending: true) }
            table.addTableColumn(c)
        }
    }

    /// The clip view changes after the columns were sized when the window is laid out or a scroller starts to take room.
    @objc func clipResized(_ note: Notification) {
        if let table, width > 0 { applyWidths(table) }
    }

    private func applyWidths(_ table: NSTableView) {
        let clip = table.enclosingScrollView?.contentView.bounds.width ?? 0
        let width = clip > 0 ? min(self.width, clip) : self.width
        for (c, w) in zip(table.tableColumns, TaskTableLayout.widths(cols, available: width)) { c.width = w }
        // What AppKit puts around and between columns differs between macOS versions, so measure where the last one ends and
        // take what is over off the columns with room to give.
        guard table.numberOfColumns > 0 else { return }
        table.tile()
        var over = table.rect(ofColumn: table.numberOfColumns - 1).maxX + table.rect(ofColumn: 0).minX - width
        for c in table.tableColumns.sorted(by: { $0.width - $0.minWidth > $1.width - $1.minWidth }) where over > 0 {
            let cut = min(over, max(0, c.width - c.minWidth))
            c.width -= cut
            over -= cut
        }
    }

    // MARK: data

    func numberOfRows(in tableView: NSTableView) -> Int { rows.count }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        guard let tableColumn, let col = TaskTableLayout.Col(rawValue: tableColumn.identifier.rawValue), rows.indices.contains(row) else { return nil }
        let cell = (tableView.makeView(withIdentifier: tableColumn.identifier, owner: nil) as? TaskCell) ?? TaskCell(identifier: tableColumn.identifier)
        configure(cell, col, rows[row])
        return cell
    }


    private func configure(_ cell: TaskCell, _ col: TaskTableLayout.Col, _ t: TaskRow) {
        let none = Tone.neutral.nsColor
        switch col {
        case .mark:
            let on = marks.contains(t.id)
            cell.set(symbol: on ? "checkmark.circle.fill" : "circle", tint: on ? Tone.accent.nsColor : none.withAlphaComponent(Fade.quiet), center: true)
            cell.setAccessibilityLabel(on ? String(localized: "Marked") : String(localized: "Not marked"))
        case .id:
            let id = cols.contains(.project) ? TaskColumns.displayID(t.id, project: t.workspace) : t.id
            cell.set(text: Sanitize.text(id), mono: true)
            cell.toolTip = Sanitize.line(t.id)
        case .project:
            cell.set(text: Sanitize.text(t.workspace ?? ""))
            cell.setAccessibilityLabel(String(localized: "Project \(Sanitize.line(t.workspace ?? ""))"))
        case .title:
            cell.set(text: Sanitize.text(t.title))
            cell.toolTip = Sanitize.line(t.title)
            cell.setAccessibilityLabel(A11y.task(t, marked: marks.contains(t.id)))
        case .status:
            cell.set(text: String(localized: String.LocalizationValue(t.status.label)), symbol: t.status.symbol, tint: t.status.tone.nsColor)
        case .priority:
            cell.set(text: "P\(t.priority)")
        case .assignee:
            cell.set(text: Sanitize.text(t.assignee ?? ""))
        case .age:
            cell.set(text: Sanitize.text(t.age ?? ""))
        }
    }

    func tableViewSelectionDidChange(_ notification: Notification) {
        guard !applying, let table else { return }
        let ids = Set(table.selectedRowIndexes.compactMap { rows.indices.contains($0) ? rows[$0].id : nil })
        if ids != selection.wrappedValue { selection.wrappedValue = ids }
    }

    func tableView(_ tableView: NSTableView, sortDescriptorsDidChange oldDescriptors: [NSSortDescriptor]) {
        guard !applying, let d = tableView.sortDescriptors.first, let key = d.key, let c = ColumnSort.Column(rawValue: key) else { return }
        onSort(ColumnSort(column: c, order: d.ascending ? .forward : .reverse))
    }

    /// Typing in the table jumps to the task whose title starts with it.
    func tableView(_ tableView: NSTableView, typeSelectStringFor tableColumn: NSTableColumn?, row: Int) -> String? {
        rows.indices.contains(row) ? Sanitize.line(rows[row].title) : nil
    }

    // MARK: context menu

    /// The menu for a right click on `row`: a row outside the selection is selected first, as in Finder.
    func menu(forRow row: Int) -> NSMenu? {
        guard let table, rows.indices.contains(row) else { return nil }
        if !table.isRowSelected(row) { table.selectRowIndexes([row], byExtendingSelection: false) }
        let ids = Set(table.selectedRowIndexes.compactMap { rows.indices.contains($0) ? rows[$0].id : nil })
        let menu = NSMenu()
        menu.autoenablesItems = false
        for e in TaskMenu.entries(ids: ids, marks: marks) {
            switch e {
            case .separator: menu.addItem(.separator())
            case .item(let a):
                let item = ClosureMenuItem(title: TaskMenu.title(a)) { [actions] in
                    let sorted = ids.sorted()
                    switch a {
                    case .mark, .unmark: actions.toggleMarks(sorted)
                    case .change(let k): if let id = sorted.first { actions.begin(k, id) }
                    case .history: if let id = sorted.first { actions.showHistory(id) }
                    case .newWindow: if let id = sorted.first { actions.openInNewWindow(id) }
                    }
                }
                menu.addItem(item)
            }
        }
        return menu
    }
}

final class TaskNSTableView: NSTableView {
    var menuProvider: ((Int) -> NSMenu?)?
    override func menu(for event: NSEvent) -> NSMenu? {
        let row = self.row(at: convert(event.locationInWindow, from: nil))
        return row >= 0 ? menuProvider?(row) : nil
    }
}

final class ClosureMenuItem: NSMenuItem {
    private let handler: () -> Void
    init(title: String, handler: @escaping () -> Void) {
        self.handler = handler
        super.init(title: title, action: #selector(fire), keyEquivalent: "")
        target = self
    }
    required init(coder: NSCoder) { fatalError("not used") }
    @objc private func fire() { handler() }
}

/// One cell: an optional symbol and a line of text, laid out by hand (no Auto Layout), so a reused cell costs a few assignments.
final class TaskCell: NSTableCellView {
    private let icon = NSImageView()
    private let label: NSTextField = {
        // not `labelWithString:`, which measures the text (sizeToFit) when it is made
        let f = NSTextField(frame: .zero)
        f.isEditable = false; f.isBordered = false; f.drawsBackground = false; f.isSelectable = false
        return f
    }()
    private static var symbols: [String: NSImage] = [:]
    private static func image(_ name: String) -> NSImage? {
        if let i = symbols[name] { return i }
        let i = NSImage(systemSymbolName: name, accessibilityDescription: nil)
        symbols[name] = i
        return i
    }
    private var symbol: String?
    private var centered = false
    private var hasSymbol = false
    private static let inset: CGFloat = 8
    private static let lineHeight: CGFloat = ceil(NSFont.systemFont(ofSize: NSFont.systemFontSize).boundingRectForFont.height)
    private static let plainFont = NSFont.systemFont(ofSize: NSFont.systemFontSize)
    private static let monoFont = NSFont.monospacedSystemFont(ofSize: NSFont.systemFontSize, weight: .regular)

    init(identifier: NSUserInterfaceItemIdentifier) {
        super.init(frame: .zero)
        self.identifier = identifier
        icon.imageScaling = .scaleProportionallyDown
        label.lineBreakMode = .byTruncatingTail
        label.maximumNumberOfLines = 1
        label.cell?.truncatesLastVisibleLine = true
        addSubview(icon)
        addSubview(label)
        textField = label
    }
    required init?(coder: NSCoder) { fatalError("not used") }

    func set(text: String, symbol: String? = nil, tint: NSColor? = nil, mono: Bool = false) {
        if label.stringValue != text { label.stringValue = text }
        let font = mono ? Self.monoFont : Self.plainFont
        if label.font !== font { label.font = font }
        label.isHidden = false
        apply(symbol: symbol, tint: tint, center: false)
        setAccessibilityLabel(nil)
        toolTip = nil
    }

    func set(symbol: String, tint: NSColor, center: Bool) {
        if !label.stringValue.isEmpty { label.stringValue = "" }
        label.isHidden = true
        apply(symbol: symbol, tint: tint, center: center)
        toolTip = nil
    }

    private func apply(symbol: String?, tint: NSColor?, center: Bool) {
        centered = center
        hasSymbol = symbol != nil
        icon.isHidden = symbol == nil
        if let symbol {
            if self.symbol != symbol { icon.image = Self.image(symbol); self.symbol = symbol }
            if icon.contentTintColor != tint { icon.contentTintColor = tint }
        }
        needsLayout = true
    }

    override func layout() {
        super.layout()
        let h = bounds.height, side: CGFloat = 16, inset = Self.inset
        if centered {
            icon.frame = NSRect(x: (bounds.width - side) / 2, y: (h - side) / 2, width: side, height: side)
            return
        }
        var x = inset
        if hasSymbol {
            icon.frame = NSRect(x: x, y: (h - side) / 2, width: side, height: side)
            x += side + 4
        }
        let lh = Self.lineHeight
        label.frame = NSRect(x: x, y: (h - lh) / 2, width: max(0, bounds.width - x - inset), height: lh)
    }
}
#else
/// Lightweight host placeholder on non-AppKit platforms (iOS / iPadOS).
@MainActor
final class TasksTableHost {
    init() {}
}

/// Cross-platform SwiftUI fallback for the Tasks table on iOS / iPadOS.
struct TasksTable: View {
    let host: TasksTableHost
    let rows: [TaskRow]
    let marks: Set<String>
    @Binding var selection: Set<String>
    let sort: [ColumnSort]
    let onSort: (ColumnSort?) -> Void
    let columns: TaskColumns
    let width: CGFloat
    let actions: TaskTableActions
    var onRefresh: (@MainActor () async -> Void)? = nil

    var body: some View {
        List(rows, selection: $selection) { row in
            let isMarked = marks.contains(row.id)
            HStack(spacing: Space.sm) {
                if isMarked {
                    Image(systemName: "checkmark.circle.fill")
                        .foregroundStyle(Tone.accent.color)
                }
                RowContainer {
                    Safe(row.title, selectable: false)
                        .font(.rowTitle)
                        .lineLimit(2)
                    HStack(spacing: Space.sm) {
                        Safe(TaskColumns.displayID(row.id, project: row.workspace), selectable: false)
                            .font(.codeCaption)
                            .foregroundStyle(.secondary)
                        StatusBadge(verbatim: row.status.label, symbol: row.status.symbol, tone: row.status.tone)
                            .font(.rowDetail)
                        Text("P\(row.priority)")
                            .rowDetail()
                            .foregroundStyle(.secondary)
                        if let assignee = row.assignee, !assignee.isEmpty {
                            Safe(assignee, selectable: false)
                                .rowDetail()
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                        Spacer(minLength: Space.xs)
                        if let age = row.age, !age.isEmpty {
                            Safe(age, selectable: false)
                                .rowDetail()
                                .foregroundStyle(.secondary)
                                .monospacedDigit()
                        }
                    }
                }
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                Button {
                    actions.toggleMarks([row.id])
                } label: {
                    if isMarked {
                        Label("Unmark", systemImage: "checkmark.circle.badge.xmark")
                    } else {
                        Label("Mark", systemImage: "checkmark.circle")
                    }
                }
                .tint(Tone.accent.color)
            }
            .contextMenu {
                let ids: Set<String> = selection.contains(row.id) ? selection : [row.id]
                let entries = TaskMenu.entries(ids: ids, marks: marks)
                ForEach(Array(entries.enumerated()), id: \.offset) { _, entry in
                    switch entry {
                    case .separator:
                        Divider()
                    case .item(let action):
                        Button {
                            perform(action, ids: ids)
                        } label: {
                            Text(verbatim: TaskMenu.title(action))
                        }
                    }
                }
            }
        }
        .refreshable {
            if let onRefresh {
                await onRefresh()
            }
        }
    }

    private func perform(_ action: TaskMenu.Action, ids: Set<String>) {
        let sorted = ids.sorted()
        switch action {
        case .mark, .unmark: actions.toggleMarks(sorted)
        case .change(let kind): if let id = sorted.first { actions.begin(kind, id) }
        case .history: if let id = sorted.first { actions.showHistory(id) }
        case .newWindow: if let id = sorted.first { actions.openInNewWindow(id) }
        }
    }
}
#endif
