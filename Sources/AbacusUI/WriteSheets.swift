import AbacusKit
import SwiftUI

/// One sheet for the whole change: form -> exact plan and command -> result.
struct WriteSheet: View {
    @Bindable var flow: WriteFlow

    var body: some View {
        VStack(spacing: 0) {
            switch flow.phase {
            case .idle: EmptyView()
            case .editing: editor
            case .planning: busy("Preparing the change. Nothing is written yet.")
            case .review(let p): review(p)
            case .applying: busy("Applying. Do not close the app.")
            case .finished(let r): finished(r)
            }
        }
        .frame(minWidth: 520, idealWidth: 560, minHeight: 320)
        .interactiveDismissDisabled(isApplying)
    }

    var isApplying: Bool { if case .applying = flow.phase { true } else { false } }

    func busy(_ s: String) -> some View {
        VStack(spacing: 12) { ProgressView(); Text(verbatim: s).foregroundStyle(.secondary) }.frame(maxWidth: .infinity, maxHeight: .infinity).padding()
    }

    var editor: some View {
        VStack(spacing: 0) {
            Form {
                Section { Text(verbatim: "\(flow.form.kind.title) \(Sanitize.line(flow.form.taskID))").font(.headline) }
                switch flow.form.kind {
                case .close, .reopen: TextField("Reason (optional)", text: $flow.form.text)
                case .comment: TextField("Comment", text: $flow.form.text, axis: .vertical).lineLimit(3...8)
                case .priority:
                    Picker("Priority", selection: $flow.form.priority) { ForEach(0...4, id: \.self) { Text("P\($0)").tag($0) } }
                case .status:
                    Picker("Status", selection: $flow.form.status) { ForEach(TaskChange.editableStatuses, id: \.self) { Text($0.replacingOccurrences(of: "_", with: " ").capitalized).tag($0) } }
                case .assign:
                    Toggle("Unassign", isOn: $flow.form.clearAssignee)
                    TextField("Name", text: $flow.form.text).disabled(flow.form.clearAssignee)
                case .label:
                    Picker("", selection: $flow.form.labelAdd) { Text("Add").tag(true); Text("Remove").tag(false) }.pickerStyle(.segmented).labelsHidden()
                    TextField("Label", text: $flow.form.text)
                }
                if let p = flow.formProblem { Text(verbatim: p).foregroundStyle(.red) }
            }
            .formStyle(.grouped)
            Divider()
            HStack {
                Spacer()
                Button("Cancel", role: .cancel) { flow.dismiss() }.keyboardShortcut(.cancelAction)
                Button("Review...") { Task { await flow.preview() } }.keyboardShortcut(.defaultAction)
            }.padding()
        }
    }

    func review(_ p: WritePlan) -> some View {
        VStack(spacing: 0) {
            ScrollView {
                // Lazy on purpose: the end marker only appears once the whole plan has been scrolled to.
                LazyVStack(alignment: .leading, spacing: 12) {
                    Text("This is exactly what will happen").font(.headline)
                    ForEach(Array(p.lines.enumerated()), id: \.offset) { _, l in Safe(l, multiline: true) }
                    if !p.context.isEmpty {
                        Text("Context").font(.subheadline).foregroundStyle(.secondary)
                        ForEach(Array(p.context.enumerated()), id: \.offset) { _, l in Safe(l).foregroundStyle(.secondary) }
                    }
                    Text("Command").font(.subheadline).foregroundStyle(.secondary)
                    Text(verbatim: p.displayCommand).font(.body.monospaced()).textSelection(.enabled)
                        .padding(8).frame(maxWidth: .infinity, alignment: .leading).background(.quaternary, in: RoundedRectangle(cornerRadius: 6))
                    Text("The command carries the plan's fingerprint. If the task changed since this was prepared, nothing is written.")
                        .font(.footnote).foregroundStyle(.secondary)
                    Color.clear.frame(height: 1).onAppear { flow.markReviewed() }
                }
                .padding()
            }
            Divider()
            HStack {
                if !flow.reviewedAll { Text("Scroll to the end to enable Apply.").font(.footnote).foregroundStyle(.secondary) }
                Spacer()
                Button("Cancel", role: .cancel) { flow.dismiss() }.keyboardShortcut(.cancelAction)
                Button("Apply") { Task { await flow.confirm() } }.keyboardShortcut(.defaultAction).disabled(!flow.canConfirm)
            }.padding()
        }
    }

    func finished(_ r: WriteFlow.Result) -> some View {
        VStack(spacing: 12) {
            switch r {
            case .applied(let d):
                Image(systemName: "checkmark.circle.fill").font(.largeTitle).foregroundStyle(.green)
                Text("Done").font(.headline)
                Text(verbatim: "Plan \(d.prefix(12))").font(.footnote.monospaced()).foregroundStyle(.secondary)
            case .notApplied(let m), .planFailed(let m):
                Image(systemName: "xmark.circle.fill").font(.largeTitle).foregroundStyle(.red)
                Text("Nothing was changed").font(.headline)
                Safe(m).multilineTextAlignment(.center)
            case .unknown(let m):
                Image(systemName: "questionmark.circle.fill").font(.largeTitle).foregroundStyle(.orange)
                Text("Result unknown").font(.headline)
                Safe(m).multilineTextAlignment(.center)
                Text("Refresh to see the current state before doing anything else. There is no retry here on purpose.").font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
            }
            Spacer()
            HStack {
                Spacer()
                // An unknown outcome offers a refresh only; dismiss() refreshes after any write attempt.
                Button(isUnknown(r) ? "Refresh" : "Done") { flow.dismiss() }.keyboardShortcut(.defaultAction)
            }
        }
        .padding()
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    func isUnknown(_ r: WriteFlow.Result) -> Bool { if case .unknown = r { true } else { false } }
}
