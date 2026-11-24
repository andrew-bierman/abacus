import Foundation

/// A typed task change. The app never builds a `bd` argv: it builds abacus's own command line from these
/// cases, and core plans and shows the real argv (`DryRun.argv`).
public enum TaskChange: Sendable, Equatable {
    case close(id: String, reason: String?)
    case reopen(id: String, reason: String?)
    case comment(id: String, text: String)
    case setPriority(id: String, priority: Int)
    /// `name == nil` clears the assignee.
    case assign(id: String, name: String?)
    case label(id: String, label: String, add: Bool)
    case update(id: String, title: String?, status: String?, priority: Int?)

    public static let editableStatuses = ["open", "in_progress", "blocked", "deferred"]

    public enum Invalid: Error, Equatable, Sendable {
        case id(String), text(String), priority, status, nothingToChange
    }

    public var id: String {
        switch self {
        case .close(let id, _), .reopen(let id, _), .comment(let id, _), .setPriority(let id, _),
             .assign(let id, _), .label(let id, _, _), .update(let id, _, _, _): id
        }
    }

    static func validID(_ s: String) -> Bool {
        s.range(of: #"^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$"#, options: .regularExpression) != nil
    }

    /// A word that goes in a positional slot: abacus parses positionals before flags, so a leading `-` is out.
    static func validWord(_ s: String) -> Bool {
        !s.isEmpty && !s.hasPrefix("-") && s == s.trimmingCharacters(in: .whitespacesAndNewlines)
            && Sanitize.line(s) == s
    }

    /// The arguments of the command, without `--json`, `--dry-run`, `--yes` or `--expect-digest`.
    public func arguments() throws -> [String] {
        guard Self.validID(id) else { throw Invalid.id(id) }
        switch self {
        case .close(let id, let reason):
            return ["tasks", "close", id] + (reason.flatMap { $0.isEmpty ? nil : ["--reason=\($0)"] } ?? [])
        case .reopen(let id, let reason):
            return ["tasks", "reopen", id] + (reason.flatMap { $0.isEmpty ? nil : ["--reason=\($0)"] } ?? [])
        case .comment(let id, let text):
            guard !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw Invalid.text("comment") }
            return ["tasks", "comment", id, "--text=\(text)"]
        case .setPriority(let id, let p):
            guard (0...4).contains(p) else { throw Invalid.priority }
            return ["tasks", "priority", id, String(p)]
        case .assign(let id, let name):
            guard let name else { return ["tasks", "assign", id, "--clear"] }
            guard Self.validWord(name) else { throw Invalid.text("name") }
            return ["tasks", "assign", id, name]
        case .label(let id, let label, let add):
            guard Self.validWord(label) else { throw Invalid.text("label") }
            return ["tasks", "label", add ? "add" : "remove", id, label]
        case .update(let id, let title, let status, let priority):
            var a = ["tasks", "update", id]
            if let t = title { guard !t.trimmingCharacters(in: .whitespaces).isEmpty else { throw Invalid.text("title") }; a.append("--title=\(t)") }
            if let s = status { guard Self.editableStatuses.contains(s) else { throw Invalid.status }; a.append("--status=\(s)") }
            if let p = priority { guard (0...4).contains(p) else { throw Invalid.priority }; a.append("--priority=\(p)") }
            guard a.count > 3 else { throw Invalid.nothingToChange }
            return a
        }
    }
}

/// What the person confirms: core's plan lines and the exact command that will run.
public struct WritePlan: Sendable, Equatable, Identifiable {
    public let id = UUID()
    public let change: TaskChange
    public let dryRun: DryRun
    /// The exact arguments of the apply (after `abacus`).
    public let applyArguments: [String]

    public var digest: String { dryRun.planDigest }
    public var lines: [String] { dryRun.change }
    public var context: [String] { dryRun.context ?? [] }
    /// The command as a person would paste it: shown verbatim in the confirm sheet.
    public var displayCommand: String { (["abacus"] + applyArguments).map(Self.shellQuote).joined(separator: " ") }
    /// Core's own argv (what core will run). Display only; the app never executes it.
    public var coreCommand: String { dryRun.argv.map(Self.shellQuote).joined(separator: " ") }

    static func shellQuote(_ s: String) -> String {
        let safe = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789@%+=:,./-_")
        if !s.isEmpty, s.unicodeScalars.allSatisfy({ safe.contains($0) }) { return s }
        return "'" + Sanitize.text(s).replacingOccurrences(of: "'", with: "'\\''") + "'"
    }
}

/// Honest outcomes of an apply. `unknown` has no retry: only a refresh.
public enum WriteOutcome: Sendable, Equatable {
    case applied(Applied)
    case notApplied(AbacusError)
    case unknown(message: String)
}
