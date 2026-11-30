import AbacusKit
import SwiftUI

/// One sheet for the whole change: form -> exact plan and command -> result.
struct WriteSheet: View {
    @Bindable var flow: WriteFlow
    let channels: [String]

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
        .frame(minWidth: 540, idealWidth: 600, minHeight: 340)
        .interactiveDismissDisabled(isApplying)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Change")
    }

    var isApplying: Bool { if case .applying = flow.phase { true } else { false } }

    func busy(_ s: LocalizedStringKey) -> some View {
        VStack(spacing: 12) { ProgressView(); Text(s).foregroundStyle(.secondary) }
            .frame(maxWidth: .infinity, maxHeight: .infinity).padding()
            .accessibilityElement(children: .combine)
    }

    // MARK: editor

    var editor: some View {
        VStack(spacing: 0) {
            Form {
                Section { Text(verbatim: heading).font(.headline) }
                fields
                if let p = flow.formProblem { Text(verbatim: p).foregroundStyle(.red).accessibilityLabel("Problem: \(p)") }
            }
            .formStyle(.grouped)
            Divider()
            HStack {
                Spacer()
                Button("Cancel", role: .cancel) { flow.dismiss() }.keyboardShortcut(.cancelAction)
                Button("Review...") { Task { await flow.preview() } }.keyboardShortcut(.defaultAction)
                    .accessibilityHint("Shows exactly what will happen. Nothing is written yet.")
            }.padding()
        }
    }

    var heading: String {
        let f = flow.form
        switch f.kind {
        case .create, .bulk, .boardPost: return f.kind == .bulk ? "\(f.kind.title) (\(f.ids.count))" : f.kind.title
        default: return "\(f.kind.title) \(Sanitize.line(f.taskID))"
        }
    }

    @ViewBuilder var fields: some View {
        switch flow.form.kind {
        case .close, .reopen: TextField("Reason (optional)", text: $flow.form.text)
        case .comment: TextField("Comment", text: $flow.form.text, axis: .vertical).lineLimit(3...8)
        case .priority: priorityPicker
        case .status: statusPicker
        case .assign:
            Toggle("Unassign", isOn: $flow.form.clearAssignee)
            TextField("Name", text: $flow.form.text).disabled(flow.form.clearAssignee)
        case .label:
            Picker("Add or remove", selection: $flow.form.labelAdd) { Text("Add").tag(true); Text("Remove").tag(false) }.pickerStyle(.segmented).labelsHidden()
            TextField("Label", text: $flow.form.text)
        case .edit:
            TextField("New title (leave empty to keep)", text: $flow.form.title)
            TextField("New description (leave empty to keep)", text: $flow.form.text, axis: .vertical).lineLimit(3...8)
        case .dependency:
            Picker("Add or remove", selection: $flow.form.depAdd) { Text("Add").tag(true); Text("Remove").tag(false) }.pickerStyle(.segmented).labelsHidden()
            Picker("This task", selection: $flow.form.depBlockedBy) { Text("waits for").tag(true); Text("holds back").tag(false) }
            TextField("Other task id", text: $flow.form.otherID)
        case .create:
            TextField("Title", text: $flow.form.title)
            TextField("Description (optional)", text: $flow.form.text, axis: .vertical).lineLimit(3...8)
            priorityPicker
            Picker("Type", selection: $flow.form.type) {
                Text("Default").tag("")
                ForEach(UIStrings.taskTypes, id: \.self) { Text(UIStrings.key($0)).tag($0) }
            }
        case .bulk:
            Text(verbatim: flow.form.ids.joined(separator: ", ")).font(.callout.monospaced()).foregroundStyle(.secondary).lineLimit(4)
            Picker("Change", selection: $flow.form.bulkOp) {
                ForEach(BulkOp.allCases, id: \.self) { Text(LocalizedStringKey($0.title)).tag($0) }
            }
            switch flow.form.bulkOp {
            case .close: EmptyView()
            case .priority: priorityPicker
            case .status: statusPicker
            case .labelAdd, .labelRemove: TextField("Label", text: $flow.form.text)
            case .assign:
                Toggle("Unassign", isOn: $flow.form.clearAssignee)
                TextField("Name", text: $flow.form.text).disabled(flow.form.clearAssignee)
            }
        case .boardPost:
            Picker("Channel", selection: $flow.form.channel) {
                Text("Choose...").tag("")
                ForEach(channels, id: \.self) { Text(verbatim: Sanitize.line($0)).tag($0) }
            }
            TextField("Message", text: $flow.form.text, axis: .vertical).lineLimit(3...8)
            Toggle("Post again even if the same message was just posted", isOn: $flow.form.again)
        case .boardReply:
            TextField("Message", text: $flow.form.text, axis: .vertical).lineLimit(3...8)
            Toggle("Send again even if the same message was just sent", isOn: $flow.form.again)
        }
    }

    var priorityPicker: some View {
        Picker("Priority", selection: $flow.form.priority) { ForEach(0...4, id: \.self) { Text("P\($0)").tag($0) } }
    }
    var statusPicker: some View {
        Picker("Status", selection: $flow.form.status) {
            ForEach(TaskChange.editableStatuses, id: \.self) { Text(UIStrings.key($0)).tag($0) }
        }
    }

    // MARK: review

    func review(_ p: WritePlan) -> some View {
        VStack(spacing: 0) {
            ScrollView {
                // Lazy on purpose: the end marker only appears once the whole plan has been scrolled to.
                LazyVStack(alignment: .leading, spacing: 12) {
                    if p.demo {
                        Label("Demo data. You can review this change, but applying it is refused and nothing is written.", systemImage: "theatermasks")
                            .foregroundStyle(.purple).accessibilityAddTraits(.isStaticText)
                    }
                    if p.change.isDangerous { DangerNotice() }
                    Text("This is exactly what will happen").font(.headline)
                    ForEach(Array(p.lines.enumerated()), id: \.offset) { _, l in Safe(l, multiline: true) }
                    ForEach(Array(p.warnings.enumerated()), id: \.offset) { _, w in
                        Label { Safe(w) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange) }
                    }
                    if !p.items.isEmpty {
                        Text("Tasks").font(.subheadline).foregroundStyle(.secondary)
                        ForEach(p.items) { i in Safe(i.change) }
                    }
                    if !p.skipped.isEmpty {
                        Text("Skipped").font(.subheadline).foregroundStyle(.secondary)
                        ForEach(p.skipped) { s in Safe("\(s.id): \(s.reason)").foregroundStyle(.secondary) }
                    }
                    if !p.context.isEmpty {
                        Text("Context").font(.subheadline).foregroundStyle(.secondary)
                        ForEach(Array(p.context.enumerated()), id: \.offset) { _, l in Safe(l).foregroundStyle(.secondary) }
                    }
                    if !p.commandLines.isEmpty {
                        (p.commandLines.count == 1 ? Text("The engine runs") : Text("The engine runs, one per task")).font(.subheadline).foregroundStyle(.secondary)
                        codeBlock(p.commandLines)
                    }
                    Text("What the app sends").font(.subheadline).foregroundStyle(.secondary)
                    codeBlock([p.requestLine])
                    Text("The request carries the plan's fingerprint and can be used once. If the task changed since this was prepared, nothing is written.")
                        .font(.footnote).foregroundStyle(.secondary)
                    Color.clear.frame(height: 1).onAppear { flow.markReviewed() }.accessibilityHidden(true)
                }
                .padding()
            }
            Divider()
            HStack {
                if !flow.reviewedAll { Text("Scroll to the end to enable Apply.").font(.footnote).foregroundStyle(.secondary) }
                ExpiryCountdown(expiresAt: p.expiresAt) { flow.tick(now: $0) }
                Spacer()
                Button("Cancel", role: .cancel) { flow.dismiss() }.keyboardShortcut(.cancelAction)
                Button("Apply") { Task { await flow.confirm() } }.keyboardShortcut(.defaultAction).disabled(!flow.canConfirm)
                    .accessibilityHint(flow.canConfirm ? "Writes the change once." : "Scroll to the end of the plan first.")
            }.padding()
        }
    }

    func codeBlock(_ lines: [String]) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                Text(verbatim: Sanitize.text(l)).font(.body.monospaced()).textSelection(.enabled)
            }
        }
        .padding(8).frame(maxWidth: .infinity, alignment: .leading).background(.quaternary, in: RoundedRectangle(cornerRadius: 6))
    }

    // MARK: result

    func finished(_ r: WriteFlow.Result) -> some View {
        VStack(spacing: 12) {
            switch r {
            case .applied(let d, let headline):
                Image(systemName: "checkmark.circle.fill").font(.largeTitle).foregroundStyle(.green).accessibilityHidden(true)
                Text("Done").font(.headline)
                if headline != "Done" { Safe(headline) }
                Text("Plan \(String(d.prefix(12)))").font(.footnote.monospaced()).foregroundStyle(.secondary)
            case .partial(let headline, let details):
                Image(systemName: "exclamationmark.circle.fill").font(.largeTitle).foregroundStyle(.orange).accessibilityHidden(true)
                Text("Partly done").font(.headline)
                Safe(headline)
                ForEach(Array(details.enumerated()), id: \.offset) { _, d in Safe(d).foregroundStyle(.secondary) }
            case .notApplied(let m), .planFailed(let m):
                Image(systemName: "xmark.circle.fill").font(.largeTitle).foregroundStyle(.red).accessibilityHidden(true)
                Text("Nothing was changed").font(.headline)
                Safe(m).multilineTextAlignment(.center)
            case .replan(let m):
                Image(systemName: "clock.badge.exclamationmark").font(.largeTitle).foregroundStyle(.orange).accessibilityHidden(true)
                Text("Nothing was changed").font(.headline)
                Safe(m).multilineTextAlignment(.center)
            case .mismatch(let m):
                Image(systemName: "exclamationmark.triangle.fill").font(.largeTitle).foregroundStyle(.orange).accessibilityHidden(true)
                Text("Changed, but not as asked").font(.headline)
                Safe(m).multilineTextAlignment(.center)
            case .unknown(let m):
                Image(systemName: "questionmark.circle.fill").font(.largeTitle).foregroundStyle(.orange).accessibilityHidden(true)
                Text("Result unknown").font(.headline)
                Safe(m).multilineTextAlignment(.center)
                Text("Refresh to see the current state before doing anything else. There is no retry here on purpose.").font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
            }
            Spacer()
            HStack {
                Spacer()
                // An unknown outcome offers a refresh only; dismiss() refreshes after any write attempt.
                if case .replan = r {
                    Button("Close", role: .cancel) { flow.dismiss() }.keyboardShortcut(.cancelAction)
                    Button("Re-plan") { Task { await flow.replan() } }.keyboardShortcut(.defaultAction)
                        .accessibilityHint("Prepares the same change again so you can review it.")
                } else {
                    if needsRefresh(r) { Button("Refresh") { flow.dismiss() }.keyboardShortcut(.defaultAction) }
                    else { Button("Done") { flow.dismiss() }.keyboardShortcut(.defaultAction) }
                }
            }
        }
        .padding()
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .contain)
    }

    func needsRefresh(_ r: WriteFlow.Result) -> Bool {
        switch r { case .unknown, .mismatch: true; default: false }
    }
}

extension BulkOp {
    var title: String {
        switch self {
        case .close: "Close"
        case .status: "Set status"
        case .priority: "Set priority"
        case .labelAdd: "Add label"
        case .labelRemove: "Remove label"
        case .assign: "Assign"
        }
    }
}

/// Live "expires in 9:41" for the plan on screen. It also tells the flow what time it is, so a plan that ran out
/// of time cannot be applied. The spoken label changes once a minute, not every second.
struct ExpiryCountdown: View {
    let expiresAt: String?
    let onTick: (Date) -> Void

    var body: some View {
        if PlanExpiry.date(expiresAt) != nil {
            TimelineView(.periodic(from: .now, by: 1)) { ctx in
                let left = PlanExpiry.remaining(expiresAt, now: ctx.date) ?? 0
                Label { Text("Expires in \(PlanExpiry.clock(left))") } icon: { Image(systemName: "timer") }
                    .font(.footnote.monospacedDigit())
                    .foregroundStyle(left < 60 ? Color.orange : Color.secondary)
                    .accessibilityLabel("Expires in \(Int((left / 60).rounded(.up))) minutes")
                    .onChange(of: ctx.date) { _, d in onTick(d) }
            }
        }
    }
}

/// Shown wherever a program the engine will run is being set.
struct DangerNotice: View {
    var body: some View {
        Label {
            Text("Danger: this setting is a program. The engine runs it as you, with your files and accounts, every time you ask it to work on a task. Only use a command you wrote or fully trust.")
        } icon: { Image(systemName: "exclamationmark.octagon.fill").foregroundStyle(.red) }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.red.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
        .accessibilityElement(children: .combine)
    }
}
