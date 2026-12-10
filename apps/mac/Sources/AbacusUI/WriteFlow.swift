import AbacusKit
import Foundation
import Observation

public enum ChangeKind: String, CaseIterable, Identifiable, Sendable {
    case close, reopen, comment, priority, status, assign, label, edit, dependency
    // not in the per-task menu
    case create, bulk, boardPost, boardReply
    public var id: String { rawValue }
    /// The verbs offered for one task.
    public static let forTask: [ChangeKind] = [.edit, .status, .priority, .assign, .label, .dependency, .comment, .close, .reopen]
    public var title: String {
        switch self {
        case .close: "Close"
        case .reopen: "Reopen"
        case .comment: "Comment"
        case .priority: "Set Priority"
        case .status: "Set Status"
        case .assign: "Assign"
        case .label: "Label"
        case .edit: "Edit Title and Description"
        case .dependency: "Dependency"
        case .create: "New Task"
        case .bulk: "Change Marked Tasks"
        case .boardPost: "New Board Post"
        case .boardReply: "Reply on the Board"
        }
    }
}

/// The input of a change sheet, before it becomes a typed `TaskChange`.
public struct ChangeForm: Equatable, Sendable {
    public var kind: ChangeKind
    public var taskID: String
    public var text = ""
    public var title = ""
    public var type = ""
    public var priority = 2
    public var status = "open"
    public var clearAssignee = false
    public var labelAdd = true
    public var otherID = ""
    public var depBlockedBy = true
    public var depAdd = true
    public var channel = ""
    public var again = false
    public var ids: [String] = []
    public var bulkOp = BulkOp.close
    /// New Task in All workspaces: the readable projects it can go to (nil in a single-project workspace) and the pick.
    public var projectChoices: [String]?
    public var project = ""

    public init(kind: ChangeKind, taskID: String) {
        self.kind = kind
        self.taskID = taskID
    }

    /// nil change means the form is not ready; the problem says what is missing (plain words).
    public func build() -> (change: TaskChange?, problem: String?) {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let ttl = title.trimmingCharacters(in: .whitespacesAndNewlines)
        switch kind {
        case .close: return (.close(id: taskID, reason: t.isEmpty ? nil : t), nil)
        case .reopen: return (.reopen(id: taskID, reason: t.isEmpty ? nil : t), nil)
        case .comment: return t.isEmpty ? (nil, "Write a comment first.") : (.comment(id: taskID, text: text), nil)
        case .priority: return (.setPriority(id: taskID, priority: priority), nil)
        case .status: return (.update(id: taskID, title: nil, status: status, priority: nil), nil)
        case .assign:
            if clearAssignee { return (.assign(id: taskID, name: nil), nil) }
            return t.isEmpty ? (nil, "Enter a name, or choose Unassign.") : (.assign(id: taskID, name: t), nil)
        case .label:
            return t.isEmpty ? (nil, "Enter a label.") : (.label(id: taskID, label: t, add: labelAdd), nil)
        case .edit:
            if ttl.isEmpty && t.isEmpty { return (nil, "Change the title or the description.") }
            return (.update(id: taskID, title: ttl.isEmpty ? nil : ttl, status: nil, priority: nil, description: t.isEmpty ? nil : text), nil)
        case .dependency:
            let o = otherID.trimmingCharacters(in: .whitespaces)
            return o.isEmpty ? (nil, "Enter the other task's id.") : (.dependency(id: taskID, other: o, blockedBy: depBlockedBy, add: depAdd), nil)
        case .create:
            if ttl.isEmpty { return (nil, "A new task needs a title.") }
            if let c = projectChoices, !c.contains(project) { return (nil, c.isEmpty ? "No project can take a new task: none is set up to be read." : "Choose a project.") }
            return (.create(title: ttl, description: t.isEmpty ? nil : text, priority: priority, type: type.isEmpty ? nil : type,
                            project: projectChoices == nil ? nil : project), nil)
        case .bulk:
            if ids.isEmpty { return (nil, "Mark some tasks first.") }
            if ids.count > TaskChange.maxBulk { return (nil, "At most \(TaskChange.maxBulk) tasks at a time. Unmark some.") }
            switch bulkOp {
            case .close: return (.bulk(ids: ids, op: .close, value: nil, clear: false), nil)
            case .priority: return (.bulk(ids: ids, op: .priority, value: String(priority), clear: false), nil)
            case .status: return (.bulk(ids: ids, op: .status, value: status, clear: false), nil)
            case .labelAdd, .labelRemove:
                return t.isEmpty ? (nil, "Enter a label.") : (.bulk(ids: ids, op: bulkOp, value: t, clear: false), nil)
            case .assign:
                if clearAssignee { return (.bulk(ids: ids, op: .assign, value: nil, clear: true), nil) }
                return t.isEmpty ? (nil, "Enter a name, or choose Unassign.") : (.bulk(ids: ids, op: .assign, value: t, clear: false), nil)
            }
        case .boardPost:
            let c = channel.trimmingCharacters(in: .whitespaces)
            if c.isEmpty { return (nil, "Choose a channel.") }
            return t.isEmpty ? (nil, "Write a message first.") : (.boardPost(channel: c, text: text, again: again), nil)
        case .boardReply:
            return t.isEmpty ? (nil, "Write a message first.") : (.boardReply(id: taskID, text: text, again: again), nil)
        }
    }
}

/// What dropping a Kanban card on a column means as a gated change (or why it means nothing).
public enum KanbanMove {
    public enum Verdict: Equatable, Sendable {
        case change(TaskChange)
        case same
        case refused(String)
    }

    public static func verdict(id: String, from: String, to: String) -> Verdict {
        if from == to { return .same }
        if to == "closed" { return .change(.close(id: id, reason: nil)) }
        if from == "closed" {
            return to == "open" ? .change(.reopen(id: id, reason: nil)) : .refused("A closed task is reopened first. Drop it on Open.")
        }
        guard TaskChange.editableStatuses.contains(to) else { return .refused("Tasks cannot be moved to this column.") }
        return .change(.update(id: id, title: nil, status: to, priority: nil))
    }
}

/// preview -> confirm -> apply. One flow at a time; nothing runs before `confirm()`, `confirm()` is only
/// possible after the whole plan was shown, and an unknown outcome has no retry.
@MainActor @Observable
public final class WriteFlow {
    public enum Phase: Equatable {
        case idle
        case editing
        case planning
        case review(WritePlan)
        case applying(WritePlan)
        case finished(Result)
    }
    public enum Result: Equatable {
        case applied(planDigest: String, headline: String)
        case partial(headline: String, details: [String])
        case notApplied(message: String)
        case unknown(message: String)
        case mismatch(message: String)
        case planFailed(message: String)
        /// The plan can no longer be applied (it expired, or the engine was too busy) and nothing was written.
        /// One click prepares the same change again.
        case replan(message: String)
    }

    public private(set) var phase: Phase = .idle
    public var form = ChangeForm(kind: .comment, taskID: "")
    public private(set) var formProblem: String?
    public private(set) var reviewedAll = false
    private let api: any AbacusAPI
    /// The change behind the plan on screen, so `replan()` can ask for a fresh one.
    private var lastChange: TaskChange?
    private let onFinished: @MainActor () -> Void

    public init(api: any AbacusAPI, onFinished: @escaping @MainActor () -> Void = {}) {
        self.api = api
        self.onFinished = onFinished
    }

    public var isPresented: Bool { phase != .idle }
    /// Why the app must not restart right now (a self-update waits on this), or nil.
    public var updateWait: UpdateModel.Wait? {
        switch phase { case .idle: nil; case .applying: .applying; default: .reviewing }
    }
    public var canConfirm: Bool {
        if case .review = phase { return reviewedAll }
        return false
    }

    public func begin(_ kind: ChangeKind, taskID: String = "") {
        guard phase == .idle else { return }
        form = ChangeForm(kind: kind, taskID: taskID)
        formProblem = nil
        reviewedAll = false
        phase = .editing
    }

    /// New Task. In All workspaces `choices` are the readable projects and the task goes to one of them: `preferred` (the
    /// project of the selection) when it is among them, else the first.
    public func beginCreate(choices: [String]?, preferred: String?) {
        begin(.create)
        guard phase == .editing, let choices else { return }
        form.projectChoices = choices
        form.project = preferred.flatMap { choices.contains($0) ? $0 : nil } ?? choices.first ?? ""
    }

    public func beginBulk(ids: [String]) {
        begin(.bulk)
        form.ids = ids
    }

    /// A change that needs no form (a Kanban drop): straight to the plan.
    public func start(_ change: TaskChange) async {
        guard phase == .idle else { return }
        form = ChangeForm(kind: .close, taskID: change.targetID ?? "")
        formProblem = nil
        reviewedAll = false
        await plan(change)
    }

    /// Editing -> planning -> review (a plan only; nothing is written).
    public func preview() async {
        guard phase == .editing else { return }
        let built = form.build()
        guard let change = built.change else { formProblem = built.problem; return }
        formProblem = nil
        await plan(change)
    }

    private func plan(_ change: TaskChange) async {
        lastChange = change
        phase = .planning
        do {
            let p = try await api.plan(change)
            reviewedAll = false
            phase = .review(p)
        } catch let e as AbacusError {
            phase = .finished(.planFailed(message: e.userMessage))
        } catch {
            phase = .finished(.planFailed(message: "That change is not valid."))
        }
    }

    /// The view calls this every second while a plan is on screen: a plan past its time to live cannot be applied.
    public func tick(now: Date) {
        guard case .review(let p) = phase, PlanExpiry.remaining(p.expiresAt, now: now) == 0 else { return }
        reviewedAll = false
        phase = .finished(.replan(message: AbacusError.expired(expiresAt: p.expiresAt).userMessage))
    }

    /// "Re-plan": the same change, planned again from the engine's current state, shown from the top.
    public func replan() async {
        guard case .finished(.replan) = phase, let change = lastChange else { return }
        await plan(change)
    }

    /// The view calls this when the end of the plan scrolled into view.
    public func markReviewed() {
        if case .review = phase { reviewedAll = true }
    }

    public func confirm() async {
        guard canConfirm, case .review(let plan) = phase else { return }
        phase = .applying(plan)
        switch await api.apply(plan) {
        case .applied(let a): phase = .finished(.applied(planDigest: a.planDigest, headline: a.headline))
        case .partial(let a):
            let notes = (a.bulk?.items ?? []).filter { $0.outcome != "applied" }.map { "\(Sanitize.line($0.id)): \(Sanitize.line($0.outcome))\($0.detail.map { " (\(Sanitize.line($0)))" } ?? "")" }
            phase = .finished(.partial(headline: a.headline, details: notes))
        case .mismatch(let m): phase = .finished(.mismatch(message: m))
        case .notApplied(let e):
            switch e {
            case .expired, .busy: phase = .finished(.replan(message: e.userMessage))
            default: phase = .finished(.notApplied(message: e.userMessage))
            }
        case .unknown(let m): phase = .finished(.unknown(message: m))
        }
    }

    /// Cancel or Done. Refreshes what the screen shows whenever a write may have happened.
    public func dismiss() {
        if case .applying = phase { return } // a running write cannot be walked away from
        var changed = false
        switch phase {
        case .finished(.planFailed), .finished(.replan): break // nothing was written
        case .finished: changed = true
        case .review(let p):
            let api = api
            Task { await api.discard(p) } // let the engine forget the held plan
        default: break
        }
        phase = .idle
        reviewedAll = false
        if changed { onFinished() }
    }
}
