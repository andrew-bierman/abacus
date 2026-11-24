import AbacusKit
import SwiftUI

struct TasksView: View {
    @Bindable var model: AppModel

    var body: some View {
        DomainScreen(loader: model.tasks, notice: { notice($0) }) { r in
            Table(r.rows, selection: $model.selectedTaskID) {
                TableColumn("ID") { t in Safe(t.id).monospaced() }.width(min: 70, ideal: 90)
                TableColumn("Title") { t in Safe(t.title) }
                TableColumn("Status") { t in StatusLabel(status: t.status) }.width(min: 90, ideal: 110)
                TableColumn("Priority") { t in Text("P\(t.priority)") }.width(60)
                TableColumn("Assignee") { t in Safe(t.assignee) }
                TableColumn("Age") { t in Safe(t.age) }.width(50)
            }
            .overlay { if r.rows.isEmpty { ContentUnavailableView.search(text: model.searchText) } }
            .safeAreaInset(edge: .bottom) {
                Text(verbatim: "\(r.matched) of \(r.total) tasks, \(r.ready) ready").font(.footnote).foregroundStyle(.secondary).padding(6)
            }
        }
        .searchable(text: $model.searchText, prompt: "Filter tasks, for example status:open label:ui")
        .onSubmit(of: .search) { Task { await model.refreshTasks() } }
        .inspector(isPresented: .constant(model.selectedTaskID != nil)) {
            TaskInspector(model: model).inspectorColumnWidth(min: 300, ideal: 380, max: 600)
        }
        .toolbar {
            ToolbarItem {
                Picker("Show", selection: $model.preset) {
                    ForEach(["open", "ready", "blocked", "closed", "all"], id: \.self) { Text($0.capitalized).tag($0) }
                }
                .pickerStyle(.menu)
                .help("Which tasks to show")
            }
            ToolbarItem {
                Menu {
                    Picker("Sort by", selection: $model.sort) {
                        Text("Default").tag("")
                        ForEach(["priority", "created", "updated", "title", "status", "type"], id: \.self) { Text($0.capitalized).tag($0) }
                    }
                    Toggle("Reverse order", isOn: $model.reverse)
                } label: { Label("Sort", systemImage: "arrow.up.arrow.down") }
                    .help("Order is decided by the tracker")
            }
        }
        .onChange(of: model.preset) { Task { await model.refreshTasks() } }
        .onChange(of: model.sort) { Task { await model.refreshTasks() } }
        .onChange(of: model.reverse) { Task { await model.refreshTasks() } }
        .onChange(of: model.selectedTaskID) {
            model.detail.reset()
            Task { await model.refreshDetail() }
        }
    }
}

struct TaskInspector: View {
    let model: AppModel
    var body: some View {
        let d = model.detail.value.flatMap { $0.row.id == model.selectedTaskID ? $0 : nil }
        Group {
            if let d {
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
            } else if model.detail.error != nil, let e = model.detail.error {
                ErrorBanner(error: e).padding()
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .toolbar {
            ToolbarItem {
                Menu {
                    ForEach(ChangeKind.allCases) { k in
                        Button(k.title + "...") { if let id = model.selectedTaskID { model.write.begin(k, taskID: id) } }
                    }
                } label: { Label("Change", systemImage: "square.and.pencil") }
                    .disabled(model.selectedTaskID == nil)
                    .help("Change this task. You review the exact command first.")
            }
        }
    }

    @ViewBuilder func textSection(_ title: String, _ s: String?) -> some View {
        if let s, !s.isEmpty { Section(title) { Safe(s, multiline: true) } }
    }

    @ViewBuilder func refs(_ title: String, _ r: [TaskRef]?) -> some View {
        if let r, !r.isEmpty {
            Section(title) {
                ForEach(r) { x in
                    LabeledContent { StatusLabel(status: x.status).foregroundStyle(.secondary) } label: { VStack(alignment: .leading) { Safe(x.title ?? x.id); Safe(x.id).font(.caption).monospaced().foregroundStyle(.secondary) } }
                }
            }
        }
    }
}
