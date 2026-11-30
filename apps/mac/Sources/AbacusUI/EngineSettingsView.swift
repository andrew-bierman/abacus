import AbacusKit
import SwiftUI

/// The engine's own settings and first-run setup. Nothing is written from here: each button opens the same review
/// sheet as every other change, which shows exactly what the engine will do and asks first.
struct EngineSettingsView: View {
    let model: AppModel

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                SetupStateView(loader: model.setup) { id in Task { await model.write.start(.setup(step: id)) } }
                    .padding(.horizontal, -16)
                if let e = model.config.error { ErrorBanner(error: e) }
                if model.isDemo {
                    Label("Demo data has no settings of its own. You can open the review, but the engine refuses the change.", systemImage: "theatermasks")
                        .foregroundStyle(.purple)
                }
                GroupBox("Your name") {
                    SettingRow(model: model, key: "actor", title: "Name leases are held under", prompt: "your-name",
                               help: "Shown to other agents and people when you claim a task.")
                }
                GroupBox("Board") {
                    SettingRow(model: model, key: "board_url", title: "Board address", prompt: "https://board.example",
                               help: "Where the team board lives.")
                }
                GroupBox("Tracker") {
                    SettingRow(model: model, key: "tracker_dir", title: "Tracker folder", prompt: "Default", help: "The folder of the task tracker the engine reads.", chooseFolder: true)
                }
                GroupBox("Agent command") {
                    SettingRow(model: model, key: "agent_command", title: "Command that works on a task", prompt: #"["program", "Work on {task_id}: {title}"]"#,
                               help: "A JSON list: the program, then its arguments.", danger: true)
                }
            }
            .padding()
        }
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
        VStack(alignment: .leading, spacing: 8) {
            if danger { DangerNotice() }
            LabeledContent(title) {
                HStack {
                    TextField(title, text: $draft, prompt: Text(verbatim: prompt), axis: .vertical).labelsHidden().lineLimit(1...4)
                        .font(danger ? .body.monospaced() : .body)
                        .onChange(of: draft) { edited = true }
                    if chooseFolder { Button("Choose...") { choosing = true } }
                }
            }
            Text(help).font(.footnote).foregroundStyle(.secondary)
            if edited, let p = outcome.problem { Text(verbatim: p).font(.footnote).foregroundStyle(.red) }
            HStack {
                Spacer()
                Button("Review change...") { if let c = outcome.change { Task { await model.write.start(c) } } }
                    .disabled(outcome.change == nil)
                    .accessibilityHint("Shows exactly what will happen. Nothing is written yet.")
            }
        }
        .padding(4)
        .onAppear { draft = current; edited = false }
        .onChange(of: current) { draft = current; edited = false } // the engine's value moved (a change landed, a refresh)
        .fileImporter(isPresented: $choosing, allowedContentTypes: [.folder]) { if case .success(let u) = $0 { draft = u.path } }
    }
}
