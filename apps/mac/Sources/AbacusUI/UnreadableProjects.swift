import AbacusKit
import AppKit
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

/// One calm line above the list: how many projects really failed, with a way to look. Never shown for projects that are
/// only not set up, and never red.
struct ProjectAttentionStrip: View {
    let model: AppModel
    @State private var showing = false

    var body: some View {
        let a = ProjectAttention(model.projects.value?.workspaces ?? [])
        if model.allWorkspaces, !a.failed.isEmpty, !model.attentionDismissed {
            HStack(spacing: Space.md) {
                Label { Text("\(a.failed.count) projects need attention") } icon: { Image(systemName: "info.circle").foregroundStyle(.secondary) }
                Spacer()
                Button("Manage...") { showing = true }.buttonStyle(.link)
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

    var body: some View {
        let a = ProjectAttention(model.projects.value?.workspaces ?? [])
        VStack(alignment: .leading, spacing: Space.md) {
            Text("Projects that cannot be read").font(.title2).accessibilityAddTraits(.isHeader)
            if a.isEmpty { Text("Every project can be read.").foregroundStyle(.secondary) }
            List {
                if !a.failed.isEmpty { Section("Need attention") { ForEach(a.failed) { row($0) } } }
                if !a.notSetUp.isEmpty {
                    Section {
                        ForEach(a.notSetUp) { row($0) }
                    } header: { Text("Not set up on this Mac") } footer: { Text("Clones and git worktrees keep their tracker files in git but not the database. Nothing is wrong; leave them out of the list or set one up.") }
                }
            }
            HStack { Spacer(); Button("Done") { dismiss() }.keyboardShortcut(.defaultAction) }
        }
        .padding(Space.xl).frame(minWidth: Layout.sheetMinWidth, minHeight: Layout.sheetMinHeight)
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
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(text, forType: .string)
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
                Label { Text("\(a.failed.count) projects need attention, \(a.notSetUp.count) are not set up on this Mac") } icon: { Image(systemName: "info.circle").foregroundStyle(.secondary) }
                Spacer()
                Button("Manage...") { showing = true }
            }
            .sheet(isPresented: $showing) { UnreadableProjectsSheet(model: model) }
        }
    }
}
