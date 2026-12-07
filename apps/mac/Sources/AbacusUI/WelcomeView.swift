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
    @State private var choosingFolder = false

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
                        Label { Text(verbatim: p) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
                            .panel()
                    }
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
                        }.frame(maxWidth: .infinity, alignment: .leading).padding(Space.xs)
                    }
                    actions(o)
                }
                .padding(Space.xxl).frame(maxWidth: Layout.readableWidth, alignment: .leading).frame(maxWidth: .infinity)
            }
            .fileImporter(isPresented: $choosingFolder, allowedContentTypes: [.folder]) {
                if case .success(let u) = $0 { Task { await model.write.start(.configSet(key: "tracker_dir", value: u.path)) } }
            }
        }
    }

    @ViewBuilder func actions(_ o: Onboarding) -> some View {
        HStack(spacing: Space.md) {
            Button {
                switch o.next {
                case .retry: Task { await model.reconnect(); await model.refreshSetup() }
                case .setup(let s): Task { await model.write.start(.setup(step: s)) }
                case .open: model.welcomeDismissed = true
                }
            } label: { Text(LocalizedStringKey(o.nextTitle)) }
                .buttonStyle(.borderedProminent).controlSize(.large).keyboardShortcut(.defaultAction)
                .accessibilityHint("Nothing is written until you review and confirm it.")
            if let tryDemo { Button("Try demo data") { tryDemo() }.controlSize(.large).help("Look around with invented data. Nothing real is read.") }
        }
        HStack(spacing: Space.lg) {
            if o.problem == nil {
                // Advanced: Abacus finds your project trackers on its own; this pins one project instead.
                Button("Choose a folder...") { choosingFolder = true }.buttonStyle(.link)
                    .help("Advanced: use a single project's tracker instead of finding them all")
            }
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
