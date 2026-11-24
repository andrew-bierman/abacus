import AbacusKit
import Foundation
import Observation

public enum ChangeKind: String, CaseIterable, Identifiable, Sendable {
    case close, reopen, comment, priority, status, assign, label
    public var id: String { rawValue }
    public var title: String {
        switch self {
        case .close: "Close"
        case .reopen: "Reopen"
        case .comment: "Comment"
        case .priority: "Set Priority"
        case .status: "Set Status"
        case .assign: "Assign"
        case .label: "Label"
        }
    }
}

/// The input of a change sheet, before it becomes a typed `TaskChange`.
public struct ChangeForm: Equatable, Sendable {
    public var kind: ChangeKind
    public var taskID: String
    public var text = ""
    public var priority = 2
    public var status = "open"
    public var clearAssignee = false
    public var labelAdd = true

    public init(kind: ChangeKind, taskID: String) {
        self.kind = kind
        self.taskID = taskID
    }

    /// nil text means the form is not ready; the message says what is missing (plain words).
    public func build() -> (change: TaskChange?, problem: String?) {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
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
        }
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
        case applied(planDigest: String)
        case notApplied(message: String)
        case unknown(message: String)
        case planFailed(message: String)
    }

    public private(set) var phase: Phase = .idle
    public var form = ChangeForm(kind: .comment, taskID: "")
    public private(set) var formProblem: String?
    public private(set) var reviewedAll = false
    private let client: AbacusClient
    private let onFinished: @MainActor () -> Void

    public init(client: AbacusClient, onFinished: @escaping @MainActor () -> Void = {}) {
        self.client = client
        self.onFinished = onFinished
    }

    public var isPresented: Bool { phase != .idle }
    public var canConfirm: Bool {
        if case .review = phase { return reviewedAll }
        return false
    }

    public func begin(_ kind: ChangeKind, taskID: String) {
        guard phase == .idle else { return }
        form = ChangeForm(kind: kind, taskID: taskID)
        formProblem = nil
        reviewedAll = false
        phase = .editing
    }

    /// Editing -> planning -> review (dry run only; nothing is written).
    public func preview() async {
        guard phase == .editing else { return }
        let built = form.build()
        guard let change = built.change else { formProblem = built.problem; return }
        formProblem = nil
        phase = .planning
        do {
            let plan = try await client.plan(change)
            reviewedAll = false
            phase = .review(plan)
        } catch let e as AbacusError {
            phase = .finished(.planFailed(message: e.userMessage))
        } catch {
            phase = .finished(.planFailed(message: "That change is not valid."))
        }
    }

    /// The view calls this when the end of the plan scrolled into view.
    public func markReviewed() {
        if case .review = phase { reviewedAll = true }
    }

    public func confirm() async {
        guard canConfirm, case .review(let plan) = phase else { return }
        phase = .applying(plan)
        switch await client.apply(plan) {
        case .applied(let a): phase = .finished(.applied(planDigest: a.planDigest))
        case .notApplied(let e): phase = .finished(.notApplied(message: e.userMessage))
        case .unknown(let m): phase = .finished(.unknown(message: m))
        }
    }

    /// Cancel or Done. Refreshes what the screen shows whenever a write may have happened.
    public func dismiss() {
        if case .applying = phase { return } // a running write cannot be walked away from
        let changed: Bool
        switch phase {
        case .finished(.applied), .finished(.unknown), .finished(.notApplied): changed = true
        default: changed = false
        }
        phase = .idle
        reviewedAll = false
        if changed { onFinished() }
    }
}
