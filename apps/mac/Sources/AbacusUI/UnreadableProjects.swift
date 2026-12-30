import AbacusKit
import SwiftUI

/// The projects of the all-workspaces list that cannot be read, sorted into what is only not set up on this machine (a
/// clone or a linked git worktree whose database was never created: nothing is wrong) and what really failed.
struct ProjectAttention: Equatable {
    var notSetUp: [WorkspaceRow] = []
    var failed: [WorkspaceRow] = []

    init(_ rows: [WorkspaceRow]) {
        for r in rows where r.state == "error" {
            if r.problem == "no_database" || r.problem == "worktree" { notSetUp.append(r) } else { failed.append(r) }
        }
    }
    var isEmpty: Bool { notSetUp.isEmpty && failed.isEmpty }

    /// The `exclude` setting with `dir` added (the setting is replaced as a whole; a path already in it stays once).
    static func exclude(adding dir: String, to existing: [String]) -> String {
        (existing.contains(dir) ? existing : existing + [dir]).joined(separator: ":")
    }
}

extension ProjectAttention {
    /// What one project's "Copy details" puts on the pasteboard: the project, where it is, why it failed and the versions.
    static func report(_ r: WorkspaceRow, app: String, engine: String?) -> String {
        ErrorReport.text(message: "\(Sanitize.line(r.name)) could not be read: \(Sanitize.line(r.error ?? "no reason given"))", detail: Sanitize.line(r.dir), app: app, engine: engine)
    }
}

/// One calm line above the list: how many projects cannot be read, with a way to look. Never shown for projects that are
/// only not set up, and never red.
struct ProjectAttentionStrip: View {
    let model: AppModel
    @State private var showing = false

    var body: some View {
        let a = ProjectAttention(model.projects.value?.workspaces ?? [])
        if model.allWorkspaces, !a.failed.isEmpty, !model.attentionDismissed {
            HStack(spacing: Space.md) {
                Label { Text("\(a.failed.count) projects can't be read") } icon: { Image(systemName: "info.circle").foregroundStyle(.secondary) }
                Spacer()
                Button("Manage...") { showing = true }.linkButtonStyle()
                Button { model.attentionDismissed = true } label: { Image(systemName: "xmark") }
                    .buttonStyle(.borderless).accessibilityLabel("Dismiss").help("Hide this until the next launch")
            }
            .hint()
            .padding(.horizontal, Space.lg).padding(.vertical, Space.sm)
            .sheet(isPresented: $showing) { UnreadableProjectsSheet(model: model) }
        }
    }
}

/// Every project that cannot be read, why in plain words, the one command that would help (to copy: Abacus never runs
/// it) and, to leave it out of the list, an Exclude that goes through the usual review of a settings change.
struct UnreadableProjectsSheet: View {
    let model: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.appVersions) private var versions

    var body: some View {
        let a = ProjectAttention(model.projects.value?.workspaces ?? [])
        VStack(alignment: .leading, spacing: Space.md) {
            Text("Projects that cannot be read").font(.title2).accessibilityAddTraits(.isHeader)
            if a.isEmpty { Text("Every project can be read.").foregroundStyle(.secondary) }
            List {
                if !a.failed.isEmpty { Section("Cannot be read") { ForEach(a.failed) { row($0) } } }
                if !a.notSetUp.isEmpty {
                    Section {
                        ForEach(a.notSetUp) { row($0) }
                    } header: { Text("Not set up on this Mac") } footer: { Text("Clones and git worktrees keep their tracker files in git but not the database. Nothing is wrong; leave them out of the list or set one up.") }
                }
            }
            HStack { Spacer(); Button("Done") { dismiss() }.keyboardShortcut(.defaultAction) }
        }
        .padding(Space.xl)
        #if os(macOS)
        .frame(minWidth: Layout.sheetMinWidth, minHeight: Layout.sheetMinHeight)
        #else
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        #endif
    }

    private func row(_ r: WorkspaceRow) -> some View {
        RowContainer {
            HStack { Safe(r.name).font(.sectionTitle); Spacer()
                Button("Exclude...") { dismiss(); Task { await model.write.start(.configSet(key: "exclude", value: ProjectAttention.exclude(adding: r.dir, to: model.config.value?.exclude ?? []))) } }
                    .help("Leave this project out of the list. You review the change first.")
            }
            Safe(r.error).foregroundStyle(.secondary)
            if let c = r.suggest, r.problem != "worktree" {
                HStack(spacing: Space.sm) {
                    Safe(c).font(.codeCaption).foregroundStyle(.secondary)
                    CopyButton(text: c, label: "Copy command")
                }
            } else if r.problem == nil, r.state == "error" {
                // The engine could not say more than the reason above: one next step, and the whole detail to copy.
                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    Text("Check that the project's tracker folder is intact, or leave the project out of the list.").foregroundStyle(.secondary)
                    CopyButton(text: ProjectAttention.report(r, app: versions.app, engine: versions.engine), label: "Copy details")
                }
            }
        }
    }
}

/// A small copy control: the text goes to the pasteboard and nowhere else.
struct CopyButton: View {
    let text: String
    var label: LocalizedStringKey = "Copy"
    var body: some View {
        Button {
            Pasteboard.copy(text)
            PlatformHaptics.impact()
        } label: { Image(systemName: "doc.on.doc") }
            .buttonStyle(.borderless).accessibilityLabel(label).help(label)
    }
}

/// Settings > Diagnostics: how many projects are not readable and a way to look at each one.
struct ProjectsDiagnostics: View {
    let model: AppModel
    @State private var showing = false
    var body: some View {
        let a = ProjectAttention(model.projects.value?.workspaces ?? [])
        if !a.isEmpty {
            HStack {
                Label {
                    VStack(alignment: .leading, spacing: Space.xs) {
                        if !a.failed.isEmpty { Text("\(a.failed.count) projects can't be read") }
                        if !a.notSetUp.isEmpty { Text("\(a.notSetUp.count) not set up on this Mac") }
                    }
                } icon: { Image(systemName: "info.circle").foregroundStyle(.secondary) }
                Spacer()
                Button("Manage...") { showing = true }
            }
            .sheet(isPresented: $showing) { UnreadableProjectsSheet(model: model) }
        }
    }
}
