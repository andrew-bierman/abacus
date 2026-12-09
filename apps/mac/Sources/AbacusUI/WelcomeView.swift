import AbacusKit
import SwiftUI

public extension EnvironmentValues {
    /// Brings the first-run screen back (from a tab that has nothing to show yet).
    @Entry var openSetup: () -> Void = {}
    /// Switches the app to invented demo data, and back. Nil where the host cannot (previews, tests).
    @Entry var tryDemo: (() -> Void)?
    @Entry var leaveDemo: (() -> Void)?
}

/// Shown instead of the tabs until Abacus has a workspace: what it does, what is set up, and one next step.
struct WelcomeView: View {
    let model: AppModel
    @Environment(\.tryDemo) private var tryDemo
    @Environment(\.openURL) private var openURL
    private enum Picking { case none, projectsFolder, oneProject }
    @State private var picking = false
    @State private var pickingKind = Picking.none

    static let docs = URL(string: "https://github.com/andrew-bierman/abacus#readme")!

    var body: some View {
        if let o = model.onboarding {
            ScrollView {
                VStack(alignment: .leading, spacing: Space.xl) {
                    VStack(alignment: .leading, spacing: Space.xs) {
                        Text(LocalizedStringKey(o.headline)).font(.hero).accessibilityAddTraits(.isHeader)
                        Text("Abacus shows your tasks, your coding agents and your team board in one place.").font(.title3).foregroundStyle(.secondary)
                    }
                    if let p = o.problem {
                        CopyableMessage(report: ErrorReport.text(message: p, app: model.versions.app, engine: model.versions.engine)) {
                            Label { Text(verbatim: p) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
                        }
                        .panel()
                    }
                    if o.needsProjects { projects } // the one decision comes first, so it stays on screen at the smallest window
                    actions(o)
                    GroupBox("Setup") {
                        VStack(alignment: .leading, spacing: Space.md) {
                            ForEach(o.rows) { r in
                                Label {
                                    RowContainer {
                                        Text(LocalizedStringKey(r.title)).font(.sectionTitle)
                                        Text(verbatim: r.detail).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                                    }
                                } icon: { Image(systemName: Self.symbol(r.status)).foregroundStyle(r.status.tone.color) }
                                .accessibilityElement(children: .combine)
                                .accessibilityLabel("\(r.title): \(Self.spoken(r.status)). \(r.detail)")
                            }
                        }.frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .padding(Space.xxl).frame(maxWidth: Layout.readableWidth, alignment: .leading).frame(maxWidth: .infinity)
            }
            .fileImporter(isPresented: $picking, allowedContentTypes: [.folder]) {
                guard case .success(let u) = $0 else { return }
                // Both go through the same review sheet; nothing is written before it is confirmed.
                let key = pickingKind == .oneProject ? "tracker_dir" : "roots"
                Task { await model.write.start(.configSet(key: key, value: u.path)) }
            }
        }
    }

    private func choose(_ kind: Picking) { pickingKind = kind; picking = true }

    /// What was found in the usual project folders, or a plain ask for the folder. Nothing here writes: a button opens
    /// the review sheet.
    @ViewBuilder var projects: some View {
        let found = model.suggestions.value?.workspaces ?? []
        VStack(alignment: .leading, spacing: Space.md) {
            if model.suggestions.isLoading && model.suggestions.value == nil {
                Label { Text("Looking for your projects") } icon: { ProgressView().controlSize(.small) }
            } else if !found.isEmpty {
                Text("Projects found: \(found.count)").font(.sectionTitle)
                VStack(alignment: .leading, spacing: Space.sm) {
                    ForEach(found.prefix(Self.listed)) { w in
                        HStack(alignment: .firstTextBaseline, spacing: Space.md) {
                            RowContainer {
                                Text(verbatim: Sanitize.line(w.name)).font(.rowTitle)
                                Text(verbatim: Sanitize.line((w.dir as NSString).abbreviatingWithTildeInPath)).font(.rowDetail).foregroundStyle(.secondary)
                            }
                            Spacer()
                            if w.state == "ready" { Text("\(w.open) open").font(.counter).foregroundStyle(.secondary) }
                        }
                        .accessibilityElement(children: .combine)
                    }
                    if found.count > Self.listed { Text("and \(found.count - Self.listed) more").foregroundStyle(.secondary) }
                }
                if let roots = model.suggestions.value?.roots, !roots.isEmpty {
                    Button("Show all of them") { Task { await model.write.start(.configSet(key: "roots", value: roots.joined(separator: ":"))) } }
                        .buttonStyle(.borderedProminent).controlSize(.large).keyboardShortcut(.defaultAction)
                        .accessibilityHint("Shows what Abacus will remember. Nothing is written until you confirm it.")
                }
            } else {
                Text("No projects found yet").font(.sectionTitle)
                Text("Choose the folder that holds your projects. Abacus reads the task lists they already have and changes nothing in them.")
                    .foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                Button("Choose the folder that holds your projects...") { choose(.projectsFolder) }
                    .buttonStyle(.borderedProminent).controlSize(.large).keyboardShortcut(.defaultAction)
                    .accessibilityHint("Shows what Abacus will remember. Nothing is written until you confirm it.")
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading).panel()
    }
    static let listed = 6

    @ViewBuilder func actions(_ o: Onboarding) -> some View {
        HStack(spacing: Space.md) {
            if !o.needsProjects {
                Button {
                    switch o.next {
                    case .retry: Task { await model.reconnect(); await model.refreshSetup() }
                    case .setup(let s): Task { await model.write.start(.setup(step: s)) }
                    case .open, .projects: model.welcomeDismissed = true
                    }
                } label: { Text(LocalizedStringKey(o.nextTitle)) }
                    .buttonStyle(.borderedProminent).controlSize(.large).keyboardShortcut(.defaultAction)
                    .accessibilityHint("Nothing is written until you review and confirm it.")
            }
            if let tryDemo { Button("Try demo data") { tryDemo() }.controlSize(.large).help("Look around with invented data. Nothing real is read.") }
        }
        HStack(spacing: Space.lg) {
            if o.problem == nil {
                if o.needsProjects, !(model.suggestions.value?.workspaces ?? []).isEmpty {
                    Button("Choose another folder...") { choose(.projectsFolder) }.buttonStyle(.link)
                }
                Button("Open just one project...") { choose(.oneProject) }.buttonStyle(.link)
                    .help("Use a single project's tasks instead of all of them")
            }
            if o.problem != nil { Button("Check the details") { model.showDiagnostics() }.buttonStyle(.link).help("Open Settings > Diagnostics") }
            Button("Read the guide") { openURL(Self.docs) }.buttonStyle(.link)
            Button("Skip for now") { model.welcomeDismissed = true }.buttonStyle(.link)
        }
    }

    static func symbol(_ s: Onboarding.Status) -> String {
        switch s { case .done: "checkmark.circle.fill"; case .todo: "circle.dashed"; case .optional: "circle"; case .unavailable: "exclamationmark.triangle.fill" }
    }
    static func spoken(_ s: Onboarding.Status) -> String {
        switch s { case .done: "done"; case .todo: "to do"; case .optional: "optional"; case .unavailable: "not available" }
    }
}
