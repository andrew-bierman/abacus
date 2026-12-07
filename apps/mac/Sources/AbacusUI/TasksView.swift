import AbacusKit
import SwiftUI

struct TasksView: View {
    @Bindable var model: AppModel

    var body: some View {
        Group {
            if model.tasksMode == .tree { treeContent } else { listContent }
        }
        .toolbar { TasksToolbar(model: model) }
        .inspector(isPresented: $model.inspectorShown) {
            TaskInspector(model: model).inspectorColumnWidth(min: 280, ideal: 340, max: 600)
        }
        .onChange(of: model.preset) { Task { await model.refreshTasks() } }
        .onChange(of: model.sort) { Task { await model.refreshTasks() } }
        .onChange(of: model.reverse) { Task { await model.refreshTasks() } }
        .onChange(of: model.tasksMode) { Task { await model.refreshTasks() } }
        .onChange(of: model.allWorkspaces) {
            model.selectedTaskIDs = []
            model.clearMarks()
            Task { await model.refreshTasks() }
        }
        .onChange(of: model.selectedTaskIDs) {
            model.detail.reset()
            Task { await model.refreshDetail() }
        }
    }

    @ViewBuilder var listContent: some View {
        DomainScreen(loader: model.tasks, notice: { notice($0) }) { r in
            Table(r.rows, selection: $model.selectedTaskIDs) {
                TableColumn("") { t in
                    Image(systemName: model.marks.contains(t.id) ? "checkmark.circle.fill" : "circle")
                        .foregroundStyle(model.marks.contains(t.id) ? Color.accentColor : .secondary.opacity(0.5))
                        .accessibilityLabel(model.marks.contains(t.id) ? "Marked" : "Not marked")
                }.width(24)
                TableColumn("ID") { t in Safe(t.id).monospaced() }.width(min: 60, ideal: 70)
                TableColumn("Title") { t in Safe(t.title).accessibilityLabel(A11y.task(t, marked: model.marks.contains(t.id))) }.width(min: 140, ideal: 320)
                TableColumn("Status") { t in StatusLabel(status: t.status) }.width(min: 90, ideal: 110)
                TableColumn("Priority") { t in Text("P\(t.priority)") }.width(min: 44, ideal: 56)
                TableColumn("Assignee") { t in Safe(t.assignee) }.width(min: 50, ideal: 80)
                TableColumn("Age") { t in Safe(t.age) }.width(min: 40, ideal: 50)
            }
            .alternatingRowBackgrounds(.disabled)
            .contextMenu(forSelectionType: String.self) { ids in
                TaskContextMenu(model: model, ids: ids)
            }
            .overlay { if r.rows.isEmpty { ContentUnavailableView.search(text: model.searchText) } }
            .safeAreaInset(edge: .bottom) {
                Group {
                    if model.marks.isEmpty { Text("\(r.matched) of \(r.total) tasks, \(r.ready) ready") }
                    else { Text("\(r.matched) of \(r.total) tasks, \(r.ready) ready, \(model.marks.count) marked") }
                }
                .font(.footnote).foregroundStyle(.secondary).padding(6)
            }
        }
    }

    @ViewBuilder var treeContent: some View {
        DomainScreen(loader: model.tree, notice: { notice($0) }) { r in
            List(r.rows ?? [], selection: $model.selectedTaskIDs) { t in
                HStack(spacing: 8) {
                    Image(systemName: model.marks.contains(t.id) ? "checkmark.circle.fill" : t.status.symbol)
                        .foregroundStyle(model.marks.contains(t.id) ? Color.accentColor : t.status.tint)
                    Safe(t.title).foregroundStyle(t.context == true ? .secondary : .primary)
                    Spacer()
                    Safe(t.id).font(.caption.monospaced()).foregroundStyle(.secondary)
                    Text("P\(t.priority)").foregroundStyle(.secondary)
                }
                .padding(.leading, CGFloat(min(t.depth, 8)) * 16)
                .accessibilityElement(children: .combine)
                .accessibilityLabel(A11y.treeRow(t, marked: model.marks.contains(t.id)))
                .tag(t.id)
            }
            .contextMenu(forSelectionType: String.self) { ids in TaskContextMenu(model: model, ids: ids) }
            .safeAreaInset(edge: .bottom) {
                Text("\(r.shown) rows of \(r.total) tasks").font(.footnote).foregroundStyle(.secondary).padding(6)
            }
        }
    }
}

struct TasksToolbar: ToolbarContent {
    @Bindable var model: AppModel
    var body: some ToolbarContent {
        ToolbarItem {
            TextField("Filter tasks", text: $model.searchText, prompt: Text("status:open label:ui"))
                .textFieldStyle(.roundedBorder).frame(width: 180)
                .onSubmit { Task { await model.refreshTasks() } }
                .accessibilityLabel("Filter tasks")
                .help("A filter sent to the tracker, for example status:open label:ui")
        }
        ToolbarItem {
            Picker("Workspaces", selection: $model.allWorkspaces) {
                Text("This workspace").tag(false)
                Text("All workspaces").tag(true)
            }
            .pickerStyle(.menu)
            .help("All workspaces shows the tasks of every workspace under your project folders. Read only.")
        }
        ToolbarItem {
            Picker("Show", selection: $model.preset) {
                ForEach(UIStrings.presets, id: \.self) { Text(UIStrings.key($0)).tag($0) }
            }
            .pickerStyle(.menu)
            .help("Which tasks to show")
        }
        ToolbarItem {
            Picker("View", selection: $model.tasksMode) {
                Label("List", systemImage: "list.bullet").tag(TasksMode.list)
                Label("Tree", systemImage: "list.bullet.indent").tag(TasksMode.tree)
            }
            .pickerStyle(.segmented)
            .help("List or parent and child tree")
        }
        ToolbarItem {
            Menu {
                Picker("Sort by", selection: $model.sort) {
                    Text("Default").tag("")
                    ForEach(UIStrings.sorts, id: \.self) { Text(UIStrings.key($0)).tag($0) }
                }
                Toggle("Reverse order", isOn: $model.reverse)
            } label: { Label("Sort", systemImage: "arrow.up.arrow.down") }
                .help("Order is decided by the tracker")
        }
        ToolbarItem {
            Button { model.write.begin(.create) } label: { Label("New Task", systemImage: "plus") }
                .disabled(model.allWorkspaces)
                .help("Create a task. You review the exact change first.")
        }
        ToolbarItem { MarksMenu(model: model) }
    }
}

/// Marked tasks feed the bulk change.
struct MarksMenu: View {
    let model: AppModel
    var body: some View {
        Menu {
            Button("Mark Selected") { model.toggleMarks(model.selectedTaskIDs.sorted()) }.disabled(model.selectedTaskIDs.isEmpty)
            Button("Change Marked Tasks...") { model.write.beginBulk(ids: model.marks) }.disabled(model.marks.isEmpty || model.allWorkspaces)
            Button("Clear Marks") { model.clearMarks() }.disabled(model.marks.isEmpty)
        } label: {
            Label {
                if model.marks.isEmpty { Text("Marks") } else { Text("\(model.marks.count) Marked") }
            } icon: { Image(systemName: "checkmark.circle") }
        }
        .help("Mark tasks, then change them all with one reviewed plan")
        .accessibilityLabel(model.marks.isEmpty ? "Marks" : "\(model.marks.count) tasks marked")
    }
}

struct TaskContextMenu: View {
    let model: AppModel
    let ids: Set<String>
    var body: some View {
        if ids.allSatisfy(model.marks.contains) { Button("Unmark") { model.toggleMarks(ids.sorted()) } }
        else { Button("Mark") { model.toggleMarks(ids.sorted()) } }
        if ids.count == 1, let id = ids.first, !model.allWorkspaces {
            Divider()
            ForEach(ChangeKind.forTask) { k in
                Button(LocalizedStringKey(k.title + "...")) { model.write.begin(k, taskID: id) }
            }
            Divider()
            Button("Show History") { model.showHistory(of: id) }
        }
    }
}

struct TaskInspector: View {
    let model: AppModel
    var body: some View {
        let d = model.detail.value.flatMap { $0.row.id == model.selectedTaskID ? $0 : nil }
        Group {
            if model.selectedTaskIDs.count > 1 {
                ContentUnavailableView("\(model.selectedTaskIDs.count) tasks selected", systemImage: "checklist",
                                       description: Text("Mark them to change them all at once."))
            } else if let d {
                Form {
                    Section {
                        Safe(d.row.title).font(.title3.weight(.semibold))
                        LabeledContent("ID") { Safe(d.row.id).monospaced() }
                        LabeledContent("Status") { StatusLabel(status: d.row.status) }
                        LabeledContent("Priority") { Text("P\(d.row.priority)") }
                        if let a = d.row.assignee { LabeledContent("Assignee") { Safe(a) } }
                        if let t = d.row.type { LabeledContent("Type") { Safe(t) } }
                        if let l = d.row.labels, !l.isEmpty { LabeledContent("Labels") { Safe(l.joined(separator: ", ")) } }
                        if let r = d.closeReason { LabeledContent("Closed because") { Safe(r) } }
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
                                VStack(alignment: .leading, spacing: 2) {
                                    HStack { Safe(x.author).font(.headline); Spacer(); Safe(x.age).foregroundStyle(.secondary) }
                                    Safe(x.text, multiline: true)
                                }
                            }
                        }
                    }
                }
                .formStyle(.grouped)
            } else if let e = model.detail.error, model.selectedTaskID != nil {
                ErrorBanner(error: e).padding()
            } else if model.selectedTaskID == nil {
                ContentUnavailableView("No task selected", systemImage: "checklist")
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .toolbar {
            ToolbarItem {
                Menu {
                    ForEach(ChangeKind.forTask) { k in
                        Button(LocalizedStringKey(k.title + "...")) { if let id = model.selectedTaskID { model.write.begin(k, taskID: id) } }
                    }
                    Divider()
                    Button("Show History") { if let id = model.selectedTaskID { model.showHistory(of: id) } }
                } label: { Label("Change", systemImage: "square.and.pencil") }
                    .disabled(model.selectedTaskID == nil)
                    .help("Change this task. You review the exact change first.")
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
                            VStack(alignment: .leading) { Safe(x.title ?? x.id); Safe(x.id).font(.caption).monospaced().foregroundStyle(.secondary) }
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
