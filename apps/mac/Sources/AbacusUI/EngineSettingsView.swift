import AbacusKit
import SwiftUI

/// The engine's own settings and first-run setup. Nothing is written from here: each button opens the same review
/// sheet as every other change, which shows exactly what the engine will do and asks first.
struct EngineSettingsView: View {
    let model: AppModel
    let syncStore: HostConfigSyncStore

    init(model: AppModel, syncStore: HostConfigSyncStore = .shared) {
        self.model = model
        self.syncStore = syncStore
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Space.lg) {
                SetupStateView(loader: model.setup) { id in Task { await model.write.start(.setup(step: id)) } }
                if let e = model.config.error { ErrorBanner(error: e) }
                if model.isDemo {
                    Label("Demo data has no settings of its own. You can open the review, but the engine refuses the change.", systemImage: "theatermasks")
                        .foregroundStyle(Tone.demo.color)
                }
                SyncedHostsSettingsSection(syncStore: syncStore, versions: model.versions)
                GroupBox("Your name") {
                    SettingRow(model: model, key: "actor", title: "Name leases are held under", prompt: "your-name",
                               help: "Shown to other agents and people when you claim a task.")
                }
                GroupBox("Board") {
                    SettingRow(model: model, key: "board_url", title: "Board address", prompt: "https://board.example",
                               help: "Where the team board lives.")
                }
                GroupBox("Projects") {
                    SettingRow(model: model, key: "roots", title: "Folder that holds your projects", prompt: "/Users/you/Code",
                               help: "Abacus reads the task lists of the projects under this folder (separate several with a colon) and shows them together in All workspaces. Nothing in them is changed.", chooseFolder: true)
                }
                GroupBox("Tracker") {
                    SettingRow(model: model, key: "tracker_dir", title: "Tracker folder", prompt: "Default", help: "The folder of the task tracker the engine reads.", chooseFolder: true)
                }
                GroupBox("Agent command") {
                    SettingRow(model: model, key: "agent_command", title: "Command that works on a task", prompt: #"["program", "Work on {task_id}: {title}"]"#,
                               help: "A JSON list: the program, then its arguments.", danger: true)
                }
                InterfaceSettings(model: model) // a long list that rarely changes: after the settings people come here for
            }
            .padding(Space.lg)
        }
        .refreshable { await model.config.refresh() }
        .task { await model.config.refresh() }
    }
}

/// One setting: its current value, an editable draft, and a button that opens the review.
private struct SettingRow: View {
    let model: AppModel
    let key: String
    let title: LocalizedStringKey
    let prompt: String
    let help: LocalizedStringKey
    var chooseFolder = false
    var danger = false
    @State private var draft = ""
    @State private var edited = false
    @State private var choosing = false

    private var current: String { ConfigEdit.current(key, in: model.config.value) }
    private var outcome: (change: TaskChange?, problem: String?) { ConfigEdit.change(key: key, draft: draft, current: model.config.value) }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.sm) {
            if danger { DangerNotice() }
            LabeledContent(title) {
                HStack(spacing: Space.sm) {
                    TextField(title, text: $draft, prompt: Text(verbatim: prompt), axis: .vertical).labelsHidden().lineLimit(1...4)
                        .font(danger ? .body.monospaced() : .body)
                        .onChange(of: draft) { edited = true }
                    if chooseFolder { Button("Choose...") { choosing = true } }
                }
            }
            Text(help).hint()
            if edited, let p = outcome.problem { Text(verbatim: p).font(.footer).foregroundStyle(Tone.danger.color) }
            HStack {
                Spacer()
                Button("Review change...") { if let c = outcome.change { Task { await model.write.start(c) } } }
                    .disabled(outcome.change == nil)
                    .accessibilityHint("Shows exactly what will happen. Nothing is written yet.")
            }
        }
        .padding(Space.xs)
        .onAppear { draft = current; edited = false }
        .onChange(of: current) { draft = current; edited = false } // the engine's value moved (a change landed, a refresh)
        .fileImporter(isPresented: $choosing, allowedContentTypes: [.folder]) { if case .success(let u) = $0 { draft = u.path } }
    }
}

/// What to leave out of the app's sidebar and of the terminal cockpit. A change is written to the global settings
/// through the same review as every other setting; a project file can still override it for one project.
private struct InterfaceSettings: View {
    let model: AppModel

    private var ui: UISettings? { model.config.value?.ui }

    private func change(_ c: TaskChange?) { if let c { Task { await model.write.start(c) } } }

    private func list(_ title: LocalizedStringKey, names: [String], key: String, hidden: [String]?, label: @escaping (String) -> String) -> some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            Text(title).font(.rowTitle)
            ForEach(names, id: \.self) { name in
                Toggle(LocalizedStringKey(label(name)), isOn: Binding(
                    get: { InterfaceEdit.isShown(name, hidden: hidden) },
                    set: { change(InterfaceEdit.setShown($0, name: name, key: key, hidden: hidden, all: names).change) }
                ))
            }
            if InterfaceEdit.overriddenByProject(key, in: model.config.value) {
                Text("This project's settings file overrides this list here.").hint()
            }
        }
    }

    var body: some View {
        GroupBox("Interface") {
            VStack(alignment: .leading, spacing: Space.md) {
                Text("Choose what to show. Hidden parts are not drawn and not read. Changes are reviewed first and saved for every project.").hint()
                list("Tabs", names: InterfaceEdit.tabs, key: InterfaceEdit.hiddenTabs, hidden: ui?.hiddenTabs) { $0.capitalized }
                list("Tasks views", names: InterfaceEdit.views, key: InterfaceEdit.hiddenViews, hidden: ui?.hiddenViews) { $0.capitalized }
                VStack(alignment: .leading, spacing: Space.xs) {
                    Text("Terminal cockpit").font(.rowTitle)
                    Toggle("Key hints on the bottom line", isOn: Binding(
                        get: { !(ui?.hideFooterHints ?? false) },
                        set: { change(InterfaceEdit.setHidden(!$0, key: InterfaceEdit.hideFooterHints)) }))
                    Toggle("Health indicator wording", isOn: Binding(
                        get: { !(ui?.hideDoctorDetails ?? false) },
                        set: { change(InterfaceEdit.setHidden(!$0, key: InterfaceEdit.hideDoctorDetails)) }))
                }
                list("Tasks list columns (terminal)", names: InterfaceEdit.columns, key: InterfaceEdit.tasksColumns, hidden: ui?.columns?["tasks"]) { $0 }
                HStack {
                    Spacer()
                    Button("Show everything") { change(InterfaceEdit.showEverything) }
                        .accessibilityHint("Shows every tab, view and column again. Opens a review first.")
                }
            }
            .padding(Space.xs)
        }
    }
}
