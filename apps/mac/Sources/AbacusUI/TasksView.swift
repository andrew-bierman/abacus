import AbacusKit
import SwiftUI

/// Which columns the tasks table can afford at its current width. Title and Status always stay (Title shrinks to its minimum
/// and then ends in an ellipsis); the rest join in a fixed order as the table widens, each only when everything before it
/// already fits, so a narrow table never scrolls sideways: Priority (the default sort), ID, Project (All workspaces), Age, Assignee.
struct TaskColumns: Equatable {
    let id: Bool
    let project: Bool
    let priority: Bool
    let age: Bool
    let assignee: Bool

    /// What the always-present columns need: the mark, Title at its minimum, and Status.
    static var core: CGFloat { IconSize.tableMark + ColumnFit.cellPadding + ColumnFit.need(Column.title) + ColumnFit.need(Column.state) }
    static var slack: CGFloat { ColumnFit.slack }

    init(width: CGFloat, allWorkspaces: Bool) {
        let optional = [Column.sortable, Column.id] + (allWorkspaces ? [Column.name] : []) + [Column.age, Column.person]
        var p = ColumnFit.plan(width: width, core: [Self.core], optional: optional)[...]
        priority = p.removeFirst()
        id = p.removeFirst()
        project = allWorkspaces ? p.removeFirst() : false
        age = p.removeFirst()
        assignee = p.removeFirst()
    }

    /// The table's width in a window: what is left of it after the sidebar and, when open, the inspector.
    static func tableWidth(window: CGFloat, inspectorOpen: Bool) -> CGFloat {
        window - Layout.sidebar.ideal - (inspectorOpen ? Layout.inspector.ideal : 0)
    }

    /// `fleet:ac-12` in a table that has a Project column reads `ac-12`.
    static func displayID(_ id: String, project: String?) -> String {
        guard let project, !project.isEmpty, id.hasPrefix(project + ":") else { return id }
        return String(id.dropFirst(project.count + 1))
    }
}

struct TasksView: View {
    @Bindable var model: AppModel
    @State private var tableWidth: CGFloat = .infinity

    var body: some View {
        VStack(spacing: Space.none) {
            ProjectAttentionStrip(model: model)
            if model.tasksMode == .tree { treeContent } else { listContent }
        }
        .toolbar { TasksToolbar(model: model) }
        .onChange(of: model.preset) { Task { await model.viewChanged() } }
        .onChange(of: model.sort) { Task { await model.viewChanged() } }
        .onChange(of: model.reverse) { Task { await model.viewChanged() } }
        .onChange(of: model.tasksMode) { Task { await model.viewChanged() } }
        .onChange(of: model.projectFilter) { Task { await model.viewChanged(); await model.refreshKanban() } }
        .onChange(of: model.allWorkspaces) {
            model.scopeChanged()
            Task { await model.viewChanged() }
        }
        .onChange(of: model.selectedTaskIDs) {
            model.detail.reset()
            Task { await model.refreshDetail() }
        }
    }

    var waitingFor: LocalizedStringKey {
        model.allWorkspaces ? "Reading the tasks of every project. The first read of many projects can take a while, and later ones are quick." : "Reading the tasks of this project."
    }

    @ViewBuilder var listContent: some View {
        DomainScreen(loader: model.tasks, waitingFor: waitingFor, notice: { notice($0) }, progress: { $0.progress }) { r in
            let cols = TaskColumns(width: tableWidth, allWorkspaces: model.allWorkspaces)
            VStack(spacing: Space.none) {
                Table(r.rows, selection: $model.selectedTaskIDs, sortOrder: Binding(get: { model.headerSort }, set: { model.sortFromHeader($0.first) })) {
                    TableColumn("") { t in
                        Image(systemName: model.marks.contains(t.id) ? "checkmark.circle.fill" : "circle")
                            .foregroundStyle(model.marks.contains(t.id) ? Tone.accent.color : Color.secondary.opacity(Fade.quiet))
                            .accessibilityLabel(model.marks.contains(t.id) ? "Marked" : "Not marked")
                    }.width(IconSize.tableMark)
                    if cols.id { TableColumn("ID") { t in Safe(cols.project ? TaskColumns.displayID(t.id, project: t.workspace) : t.id, selectable: false).monospaced().lineLimit(1).help(Sanitize.line(t.id)) }.width(Column.id) }
                    if cols.project {
                        TableColumn("Project") { t in Safe(t.workspace, selectable: false).lineLimit(1).truncationMode(.tail).accessibilityLabel("Project \(Sanitize.line(t.workspace ?? ""))") }.width(Column.name)
                    }
                    TableColumn("Title", sortUsing: ColumnSort(column: .title)) { t in Safe(t.title, selectable: false).lineLimit(1).truncationMode(.tail).help(Sanitize.line(t.title)).accessibilityLabel(A11y.task(t, marked: model.marks.contains(t.id))) }.width(Column.title)
                    TableColumn("Status", sortUsing: ColumnSort(column: .status)) { t in StatusLabel(status: t.status) }.width(Column.state)
                    if cols.priority { TableColumn("Priority", sortUsing: ColumnSort(column: .priority)) { t in Text("P\(t.priority)") }.width(Column.sortable) }
                    if cols.assignee { TableColumn("Assignee") { t in Safe(t.assignee, selectable: false).lineLimit(1).truncationMode(.tail) }.width(Column.person) }
                    if cols.age { TableColumn("Age", sortUsing: ColumnSort(column: .age)) { t in Safe(t.age, selectable: false).lineLimit(1) }.width(Column.sortable) }
            }
            .alternatingRowBackgrounds(.disabled)
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { tableWidth = $0 }
            .contextMenu(forSelectionType: String.self) { ids in
                TaskContextMenu(model: model, ids: ids)
            }
            .overlay { if r.rows.isEmpty { ContentUnavailableView.search(text: model.searchText) } }
            HStack {
                Group {
                    if model.marks.isEmpty { Text("Tasks: \(r.matched) of \(r.total), \(r.ready) ready") }
                    else { Text("Tasks: \(r.matched) of \(r.total), \(r.ready) ready, \(model.marks.count) marked") }
                }
                if r.rows.count < r.matched {
                    Text("showing \(r.rows.count)")
                    Button("Show more") { Task { await model.showMoreTasks() } }.buttonStyle(.link)
                }
            }
            .hint().footerBar()
            }
        }
    }

    @ViewBuilder var treeContent: some View {
        DomainScreen(loader: model.tree, waitingFor: waitingFor, notice: { notice($0) }) { r in
            VStack(spacing: Space.none) {
                List(r.rows ?? [], selection: $model.selectedTaskIDs) { t in
                    HStack(spacing: Space.sm) {
                        Image(systemName: model.marks.contains(t.id) ? "checkmark.circle.fill" : t.status.symbol)
                            .foregroundStyle(model.marks.contains(t.id) ? Tone.accent.color : t.status.tone.color)
                        Safe(t.title).foregroundStyle(t.context == true ? .secondary : .primary)
                        Spacer()
                        Safe(t.id).font(.codeCaption).foregroundStyle(.secondary)
                        Text("P\(t.priority)").foregroundStyle(.secondary)
                    }
                    .padding(.leading, CGFloat(min(t.depth, Layout.treeDepthMax)) * Space.lg)
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel(A11y.treeRow(t, marked: model.marks.contains(t.id)))
                    .tag(t.id)
            }
            .contextMenu(forSelectionType: String.self) { ids in TaskContextMenu(model: model, ids: ids) }
            Text("Showing \(r.shown) of \(r.total)").hint().footerBar()
            }
        }
    }
}

struct TasksToolbar: ToolbarContent {
    @Bindable var model: AppModel
    @Environment(\.openWindow) private var openWindow
    var body: some ToolbarContent {
        ToolbarItem {
            TextField("Filter tasks", text: $model.searchText, prompt: Text("status:open label:ui"))
                .filterField()
                .onSubmit { Task { await model.viewChanged() } }
                .accessibilityLabel("Filter tasks")
                .help("A filter sent to the tracker, for example status:open label:ui")
        }
        ToolbarItemGroup {
            Menu {
                Picker("Show", selection: $model.preset) {
                    ForEach(UIStrings.presets, id: \.self) { Text(UIStrings.key($0)).tag($0) }
                }
                .pickerStyle(.inline)
            } label: { Label("Show \(UIStrings.display(model.preset))", systemImage: "line.3.horizontal.decrease") }
                .labelStyle(.iconOnly) // icon only: a titled menu pushed Change and Refresh behind the overflow at the minimum width
                .help("Which tasks to show: \(UIStrings.display(model.preset))")
            Picker("View", selection: $model.tasksMode) {
                Label("List", systemImage: "list.bullet").tag(TasksMode.list)
                Label("Tree", systemImage: "list.bullet.indent").tag(TasksMode.tree)
            }
            .pickerStyle(.segmented)
            .labelStyle(.iconOnly)
            .help("List or parent and child tree")
        }
        // Where the tasks come from and their order.
        ToolbarItemGroup {
            Menu {
                Picker("Workspaces", selection: $model.allWorkspaces) {
                    Text("This workspace").tag(false)
                    Text("All workspaces").tag(true)
                }
                .pickerStyle(.inline)
                if model.allWorkspaces {
                    Picker("Project", selection: $model.projectFilter) {
                        Text("All projects").tag("")
                        ForEach(model.projectChoices, id: \.self) { Text(verbatim: $0).tag($0) }
                    }
                    .pickerStyle(.menu)
                    if AppModel.filterable(model.projectFilter) {
                        Button("Open Project in New Window") { openWindow(value: WindowSeed(project: model.projectFilter)) }
                    }
                }
            } label: { Label("Workspaces", systemImage: "square.stack.3d.up") }
                .help("All workspaces shows the tasks of every workspace under your project folders. Read only.")
            Menu {
                Picker("Sort by", selection: $model.sort) {
                    Text("Default").tag("")
                    ForEach(UIStrings.sorts, id: \.self) { Text(UIStrings.key($0)).tag($0) }
                }
                Toggle("Reverse order", isOn: $model.reverse)
            } label: {
                if model.sort.isEmpty { Label("Sort", systemImage: "arrow.up.arrow.down") }
                else { Label("Sort by \(UIStrings.display(model.sort))", systemImage: "arrow.up.arrow.down") }
            }
                .help("Order is decided by the tracker")
        }
        ToolbarGap()
        ToolbarItemGroup {
            Button { model.beginNewTask() } label: { Label("New Task", systemImage: "plus") }
                .help("Create a task. You review the exact change first.")
            ChangeMenu(model: model)
        }
        RefreshToolbarItem(model: model)
    }
}

/// Everything that changes tasks, in one toolbar menu: the selected task, and the marked tasks (a mark count shows on the
/// sidebar's Tasks row).
struct ChangeMenu: View {
    let model: AppModel
    var body: some View {
        Menu {
            Section("Selected task") {
                ForEach(ChangeKind.forTask) { k in
                    Button(LocalizedStringKey(k.title + "...")) { if let id = model.selectedTaskID { model.write.begin(k, taskID: id) } }
                }
                Button("Show History") { if let id = model.selectedTaskID { model.showHistory(of: id) } }
            }
            .disabled(model.selectedTaskID == nil)
            Section("Marked tasks") {
                Button("Mark Selected") { model.toggleMarks(model.selectedTaskIDs.sorted()) }.disabled(model.selectedTaskIDs.isEmpty)
                Button("Change Marked Tasks...") { model.write.beginBulk(ids: model.marks) }.disabled(model.marks.isEmpty)
                Button("Clear Marks") { model.clearMarks() }.disabled(model.marks.isEmpty)
            }
        } label: { Label("Change", systemImage: "square.and.pencil") }
            .help("Change the selected task, or mark tasks and change them all with one reviewed plan")
            .accessibilityLabel(model.marks.isEmpty ? "Change" : "Change, \(A11y.plural(model.marks.count, "task")) marked")
    }
}

struct TaskContextMenu: View {
    let model: AppModel
    let ids: Set<String>
    @Environment(\.openWindow) private var openWindow
    var body: some View {
        if ids.allSatisfy(model.marks.contains) { Button("Unmark") { model.toggleMarks(ids.sorted()) } }
        else { Button("Mark") { model.toggleMarks(ids.sorted()) } }
        if ids.count == 1, let id = ids.first {
            Divider()
            ForEach(ChangeKind.forTask) { k in
                Button(LocalizedStringKey(k.title + "...")) { model.write.begin(k, taskID: id) }
            }
            Divider()
            Button("Show History") { model.showHistory(of: id) }
            Button("Open in New Window") { openWindow(value: WindowSeed(taskID: id)) }
        }
    }
}

struct TaskInspector: View {
    let model: AppModel
    var body: some View {
        let d = model.detail.value.flatMap { $0.row.id == model.selectedTaskID ? $0 : nil }
        Group {
            if model.selectedTaskIDs.count > 1 {
                EmptyState("\(model.selectedTaskIDs.count) tasks selected", symbol: "checklist", detail: "Mark them to change them all at once.")
            } else if let d {
                Form {
                    Section {
                        Safe(d.row.title).font(.cardTitle)
                        KeyValueRow("ID", d.row.id, mono: true)
                        LabeledContent("Status") { StatusLabel(status: d.row.status) }
                        LabeledContent("Priority") { Text("P\(d.row.priority)") }
                        if let a = d.row.assignee { KeyValueRow("Assignee", a) }
                        if let t = d.row.type { KeyValueRow("Type", t) }
                        if let l = d.row.labels, !l.isEmpty { KeyValueRow("Labels", l.joined(separator: ", ")) }
                        if let r = d.closeReason { KeyValueRow("Closed because", r) }
                    }
                    textSection("Description", d.description)
                    textSection("Design", d.design)
                    textSection("Notes", d.notes)
                    textSection("Acceptance", d.acceptance)
                    refs("Waiting for", d.blockedBy)
                    refs("Holding back", d.blocks)
                    refs("Children", d.children)
                    if let c = d.comments, !c.isEmpty {
                        Section("Comments") {
                            ForEach(Array(c.enumerated()), id: \.offset) { _, x in
                                RowContainer {
                                    HStack { Safe(x.author).font(.sectionTitle); Spacer(); Safe(x.age).foregroundStyle(.secondary) }
                                    Safe(x.text, multiline: true)
                                }
                            }
                        }
                    }
                }
                .formStyle(.grouped)
            } else if let e = model.detail.error, model.selectedTaskID != nil {
                ErrorBanner(error: e).padding(Space.lg)
            } else if model.selectedTaskID == nil {
                EmptyState("No task selected", symbol: "checklist")
            } else {
                LoadingState("Loading")
            }
        }
    }

    @ViewBuilder func textSection(_ title: LocalizedStringKey, _ s: String?) -> some View {
        if let s, !s.isEmpty { Section(title) { Safe(s, multiline: true) } }
    }

    @ViewBuilder func refs(_ title: LocalizedStringKey, _ r: [TaskRef]?) -> some View {
        if let r, !r.isEmpty {
            Section(title) {
                ForEach(r) { x in
                    Button { model.reveal(task: x.id) } label: {
                        LabeledContent { StatusLabel(status: x.status).foregroundStyle(.secondary) } label: {
                            RowContainer { Safe(x.title ?? x.id); Safe(x.id).font(.codeCaption).foregroundStyle(.secondary) }
                        }
                    }.buttonStyle(.plain)
                }
            }
        }
    }
}

extension A11y {
    static func treeRow(_ t: TaskTreeRow, marked: Bool) -> String {
        var parts = [Sanitize.line(t.title), Sanitize.line(t.id), t.status.label, priority(t.priority), "level \(t.depth + 1)"]
        if marked { parts.append("marked") }
        return parts.joined(separator: ", ")
    }
}
