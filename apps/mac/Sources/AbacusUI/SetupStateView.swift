import AbacusKit
import SwiftUI

/// First-run state: what is set up and what is not. A step the engine offers has a button that opens the same
/// review sheet as every other change; a step it cannot offer shows its message and the command to run.
/// The caller supplies the screen inset.
struct SetupStateView: View {
    let loader: Loader<SetupReport>
    /// Demo data has no real workspace to set up: the steps stay reviewable, but they are not a problem.
    var demo = false
    var onSetup: ((String) -> Void)?
    var body: some View {
        if let r = loader.value, let steps = r.steps, !steps.isEmpty {
            let pending = steps.filter { $0.state != "done" }
            GroupBox {
                VStack(alignment: .leading, spacing: Space.md) {
                    Label { (pending.isEmpty ? Text("Setup is complete") : demo ? Text("Setup (demo data: nothing is created)") : Text("Finish setting up")).font(.sectionTitle) } icon: {
                        Image(systemName: pending.isEmpty ? "checkmark.seal.fill" : "wrench.and.screwdriver.fill")
                            .foregroundStyle((pending.isEmpty ? Tone.success : (demo ? .neutral : Tone.warning)).color)
                    }
                    ForEach(Array(steps.enumerated()), id: \.offset) { _, s in
                        RowContainer {
                            Label { Safe(s.message).fixedSize(horizontal: false, vertical: true) } icon: { Image(systemName: Self.symbol(s.state)).foregroundStyle(Self.tone(s.state).color) }
                            if let c = s.command, s.state != "done" { Safe(c).font(.code).foregroundStyle(.secondary) }
                            if let onSetup, Self.offered(s) {
                                Button("Set up...") { onSetup(s.step) }.accessibilityHint("Shows exactly what will happen. Nothing is written yet.")
                            }
                            ForEach(Array((s.plan ?? []).enumerated()), id: \.offset) { _, l in Safe(l).rowDetail() }
                        }
                        .accessibilityElement(children: .combine)
                    }
                }.frame(maxWidth: .infinity, alignment: .leading)
            }
        } else if let e = loader.error {
            ErrorBanner(error: e)
        }
    }
    /// Done and unavailable steps have nothing to run; any other step the app can plan is offered (the engine refuses the rest).
    static func offered(_ s: SetupStep) -> Bool { s.state != "done" && s.state != "unavailable" && TaskChange.setupSteps.contains(s.step) }
    static func symbol(_ s: String) -> String {
        switch s { case "done": "checkmark.circle.fill"; case "unavailable": "exclamationmark.triangle.fill"; default: "circle.dashed" }
    }
    static func tone(_ s: String) -> Tone {
        switch s { case "done": .success; case "unavailable": .warning; default: .neutral }
    }
}
