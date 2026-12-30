import AbacusKit
import SwiftUI

/// One sheet for the whole change: form -> exact plan and command -> result.
struct WriteSheet: View {
    @Environment(\.appVersions) private var versions
    @Bindable var flow: WriteFlow
    let channels: [String]

    var body: some View {
        VStack(spacing: Space.none) {
            switch flow.phase {
            case .idle: EmptyView()
            case .editing: editor
            case .planning: busy("Preparing the change. Nothing is written yet.")
            case .review(let p): review(p)
            case .applying: busy("Applying. Do not close the app.")
            case .finished(let r): finished(r)
            }
        }
        .modifier(PlatformSheetSizing())
        .interactiveDismissDisabled(isApplying)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Change")
    }

    var isApplying: Bool { if case .applying = flow.phase { true } else { false } }

    func busy(_ s: LocalizedStringKey) -> some View {
        VStack(spacing: Space.md) { ProgressView(); Text(s).foregroundStyle(.secondary) }
            .frame(maxWidth: .infinity, maxHeight: .infinity).padding(Space.lg)
            .accessibilityElement(children: .combine)
    }

    // MARK: editor

    var editor: some View {
        VStack(spacing: Space.none) {
            Text(verbatim: heading).font(.sectionTitle).frame(maxWidth: .infinity, alignment: .leading)
                .padding([.horizontal, .top], Space.lg).accessibilityAddTraits(.isHeader)
            Form {
                fields
                if let p = flow.formProblem { Text(verbatim: p).foregroundStyle(Tone.danger.color).accessibilityLabel("Problem: \(p)") }
            }
            .formStyle(.grouped)
            Divider()
            HStack(spacing: Space.sm) {
                Spacer()
                Button("Cancel", role: .cancel) { flow.dismiss() }.keyboardShortcut(.cancelAction)
                Button("Review...") { Task { await flow.preview() } }.keyboardShortcut(.defaultAction)
                    .accessibilityHint("Shows exactly what will happen. Nothing is written yet.")
            }.padding(Space.lg)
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
            if let choices = flow.form.projectChoices {
                Picker("Project", selection: $flow.form.project) {
                    ForEach(choices, id: \.self) { Text(verbatim: Sanitize.line($0)).tag($0) }
                }
            }
            TextField("Title", text: $flow.form.title)
            TextField("Description (optional)", text: $flow.form.text, axis: .vertical).lineLimit(3...8)
            priorityPicker
            Picker("Type", selection: $flow.form.type) {
                Text("Default").tag("")
                ForEach(UIStrings.taskTypes, id: \.self) { Text(UIStrings.key($0)).tag($0) }
            }
        case .bulk:
            Text(verbatim: flow.form.ids.joined(separator: ", ")).font(.code).foregroundStyle(.secondary).lineLimit(4)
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
        VStack(spacing: Space.none) {
            ScrollView {
                // Lazy on purpose: the end marker only appears once the whole plan has been scrolled to.
                LazyVStack(alignment: .leading, spacing: Space.md) {
                    if p.demo {
                        Label("Demo data. You can review this change, but applying it is refused and nothing is written.", systemImage: "theatermasks")
                            .foregroundStyle(Tone.demo.color).accessibilityAddTraits(.isStaticText)
                    }
                    if p.change.isDangerous { DangerNotice() }
                    let lead = Self.lead(p)
                    Text("What will change").font(.sectionTitle)
                    if let lead { lead.fixedSize(horizontal: false, vertical: true) }
                    else { ForEach(Array(p.lines.enumerated()), id: \.offset) { _, l in Safe(l, multiline: true) } }
                    ForEach(Array(p.warnings.enumerated()), id: \.offset) { _, w in
                        Label { Safe(w) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
                    }
                    if !p.items.isEmpty {
                        Text("Tasks").font(.rowTitle).foregroundStyle(.secondary)
                        ForEach(p.items) { i in Safe(i.change) }
                    }
                    if !p.skipped.isEmpty {
                        Text("Skipped").font(.rowTitle).foregroundStyle(.secondary)
                        ForEach(p.skipped) { s in Safe("\(s.id): \(s.reason)").foregroundStyle(.secondary) }
                    }
                    DisclosureGroup("Details") {
                        VStack(alignment: .leading, spacing: Space.md) {
                            if lead != nil { ForEach(Array(p.lines.enumerated()), id: \.offset) { _, l in Safe(l, multiline: true) } }
                            if !p.context.isEmpty {
                                Text("Context").font(.rowTitle).foregroundStyle(.secondary)
                                ForEach(Array(p.context.enumerated()), id: \.offset) { _, l in Safe(l).foregroundStyle(.secondary) }
                            }
                            if !p.commandLines.isEmpty {
                                (p.commandLines.count == 1 ? Text("The engine runs") : Text("The engine runs, one per task")).font(.rowTitle).foregroundStyle(.secondary)
                                codeBlock(p.commandLines)
                            }
                            Text("What the app sends").font(.rowTitle).foregroundStyle(.secondary)
                            codeBlock([p.requestLine])
                            Text("The request carries the plan's fingerprint and can be used once. If the task changed since this was prepared, nothing is written.")
                                .hint()
                        }
                        .padding(.top, Space.sm).frame(maxWidth: .infinity, alignment: .leading)
                    }
                    Color.clear.frame(height: Stroke.hairline).onAppear { flow.markReviewed() }.accessibilityHidden(true)
                }
                .padding(Space.lg)
            }
            Divider()
            HStack(spacing: Space.sm) {
                if !flow.reviewedAll { Text("Scroll to the end to enable Apply.").hint() }
                ExpiryCountdown(expiresAt: p.expiresAt) { flow.tick(now: $0) }
                Spacer()
                Button("Cancel", role: .cancel) { flow.dismiss() }.keyboardShortcut(.cancelAction)
                Button("Apply") { Task { await flow.confirm() } }.keyboardShortcut(.defaultAction).disabled(!flow.canConfirm)
                    .accessibilityHint(flow.canConfirm ? "Writes the change once." : "Scroll to the end of the plan first.")
            }.padding(Space.lg)
        }
    }

    /// One plain sentence of what a settings or setup change does, for the sheet to lead with. Nil for a task change,
    /// whose plan lines already read as plain words.
    static func lead(_ p: WritePlan) -> Text? {
        func shown(_ path: String) -> String { Sanitize.line((path as NSString).abbreviatingWithTildeInPath) }
        switch p.change {
        case .create(_, _, _, _, let project?): return Text("Abacus will create a task in \(Sanitize.line(project)).")
        case .configSet(let key, let value):
            switch key {
            case "roots":
                let paths = value.split(separator: ":").map { shown(String($0)) }
                if paths.isEmpty { return Text("Abacus will forget the folder that holds your projects. No project files are changed.") }
                let list = paths.joined(separator: ", ")
                return Text("Abacus will remember \(list) as the folder that holds your projects. No project files are changed.")
            case "tracker_dir":
                if value.isEmpty { return Text("Abacus will stop using one fixed project. No project files are changed.") }
                return Text("Abacus will use the tasks in \(shown(value)). No project files are changed.")
            case "actor": return Text("Abacus will use the name \(Sanitize.line(value)) when you claim a task.")
            case "board_url": return Text("Abacus will connect to the team board at \(Sanitize.line(value)).")
            case "agent_command": return Text("Abacus will run this command when you ask it to work on a task.")
            default: return Text("Abacus will change one of its own settings. Your projects are not touched.")
            }
        case .setup(let step):
            switch step {
            case "repair": return Text("Abacus will set aside an unfinished workspace and create it again. Nothing is deleted.")
            case "queues": return Text("Abacus will write an initial config for Queues. Nothing is started.")
            default: return Text("Abacus will remember the name you claim tasks under.")
            }
        default: return nil
        }
    }

    func codeBlock(_ lines: [String]) -> some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                Text(verbatim: Sanitize.text(l)).font(.codeBlock).textSelection(.enabled)
            }
        }
        .panel(.code)
    }

    // MARK: result

    /// The message of a result that went wrong, selectable and copyable with the versions.
    func failure(_ m: String) -> some View {
        CopyableMessage(report: ErrorReport.text(message: m, app: versions.app, engine: versions.engine)) { Safe(m).multilineTextAlignment(.center) }
    }

    func finished(_ r: WriteFlow.Result) -> some View {
        VStack(spacing: Space.md) {
            switch r {
            case .applied(let d, let headline):
                Image(systemName: "checkmark.circle.fill").font(.largeTitle).foregroundStyle(Tone.success.color).accessibilityHidden(true)
                Text("Done").font(.sectionTitle)
                if headline != "Done" { Safe(headline) }
                Text("Plan \(String(d.prefix(12)))").font(.codeFooter).foregroundStyle(.secondary)
            case .partial(let headline, let details):
                Image(systemName: "exclamationmark.circle.fill").font(.largeTitle).foregroundStyle(Tone.warning.color).accessibilityHidden(true)
                Text("Partly done").font(.sectionTitle)
                Safe(headline)
                ForEach(Array(details.enumerated()), id: \.offset) { _, d in Safe(d).foregroundStyle(.secondary) }
            case .notApplied(let m), .planFailed(let m):
                Image(systemName: "xmark.circle.fill").font(.largeTitle).foregroundStyle(Tone.danger.color).accessibilityHidden(true)
                Text("Nothing was changed").font(.sectionTitle)
                failure(m)
            case .replan(let m):
                Image(systemName: "clock.badge.exclamationmark").font(.largeTitle).foregroundStyle(Tone.warning.color).accessibilityHidden(true)
                Text("Nothing was changed").font(.sectionTitle)
                failure(m)
            case .mismatch(let m):
                Image(systemName: "exclamationmark.triangle.fill").font(.largeTitle).foregroundStyle(Tone.warning.color).accessibilityHidden(true)
                Text("Changed, but not as asked").font(.sectionTitle)
                failure(m)
            case .unknown(let m):
                Image(systemName: "questionmark.circle.fill").font(.largeTitle).foregroundStyle(Tone.warning.color).accessibilityHidden(true)
                Text("Result unknown").font(.sectionTitle)
                failure(m)
                Text("Refresh to see the current state before doing anything else. There is no retry here on purpose.").hint().multilineTextAlignment(.center)
            }
            Spacer()
            HStack(spacing: Space.sm) {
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
        .padding(Space.lg)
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
                    .font(.counter)
                    .foregroundStyle(left < 60 ? Tone.warning.color : Color.secondary)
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
        } icon: { Image(systemName: "exclamationmark.octagon.fill").foregroundStyle(Tone.danger.color) }
        .panel(.danger)
        .accessibilityElement(children: .combine)
    }
}

/// Applies macOS minimum/ideal sheet bounds while letting iOS/iPadOS sheets adapt to compact screen widths.
private struct PlatformSheetSizing: ViewModifier {
    func body(content: Content) -> some View {
        #if os(macOS)
        content
            .frame(minWidth: Layout.sheetMinWidth, idealWidth: Layout.sheetIdealWidth, minHeight: Layout.sheetMinHeight)
        #else
        content
            .presentationDetents([.medium, .large])
            .presentationDragIndicator(.visible)
        #endif
    }
}
