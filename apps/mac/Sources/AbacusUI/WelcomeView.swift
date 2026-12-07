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
                VStack(alignment: .leading, spacing: 20) {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(LocalizedStringKey(o.headline)).font(.largeTitle.bold()).accessibilityAddTraits(.isHeader)
                        Text("Abacus shows your tasks, your coding agents and your team board in one place.").font(.title3).foregroundStyle(.secondary)
                    }
                    if let p = o.problem {
                        Label { Text(verbatim: p) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange) }
                            .padding(10).frame(maxWidth: .infinity, alignment: .leading)
                            .background(.quaternary, in: RoundedRectangle(cornerRadius: 8))
                    }
                    GroupBox("Setup") {
                        VStack(alignment: .leading, spacing: 12) {
                            ForEach(o.rows) { r in
                                Label {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(LocalizedStringKey(r.title)).font(.headline)
                                        Text(verbatim: r.detail).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                                    }
                                } icon: { Image(systemName: Self.symbol(r.status)).foregroundStyle(Self.tint(r.status)) }
                                .accessibilityElement(children: .combine)
                                .accessibilityLabel("\(r.title): \(Self.spoken(r.status)). \(r.detail)")
                            }
                        }.frame(maxWidth: .infinity, alignment: .leading).padding(4)
                    }
                    actions(o)
                }
                .padding(32).frame(maxWidth: 640, alignment: .leading).frame(maxWidth: .infinity)
            }
            .fileImporter(isPresented: $choosingFolder, allowedContentTypes: [.folder]) {
                if case .success(let u) = $0 { Task { await model.write.start(.configSet(key: "tracker_dir", value: u.path)) } }
            }
        }
    }

    @ViewBuilder func actions(_ o: Onboarding) -> some View {
        HStack(spacing: 12) {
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
        HStack(spacing: 16) {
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
    static func tint(_ s: Onboarding.Status) -> Color {
        switch s { case .done: .green; case .todo: .accentColor; case .optional: .secondary; case .unavailable: .orange }
    }
    static func spoken(_ s: Onboarding.Status) -> String {
        switch s { case .done: "done"; case .todo: "to do"; case .optional: "optional"; case .unavailable: "not available" }
    }
}
