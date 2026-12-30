import Foundation

public enum BulkOp: String, CaseIterable, Sendable, Equatable {
    case close, status, priority
    case labelAdd = "label-add", labelRemove = "label-remove", assign
}

/// A typed change. The app never builds a `bd` argv: it names a verb and its fields, core plans it and
/// shows the real argv (`WritePlan.argv`). The same value becomes a serve `plan.*` call or, on the spawn
/// fallback, an abacus command line.
public enum TaskChange: Sendable, Equatable {
    case close(id: String, reason: String?)
    case reopen(id: String, reason: String?)
    case comment(id: String, text: String)
    case setPriority(id: String, priority: Int)
    /// `name == nil` clears the assignee.
    case assign(id: String, name: String?)
    case label(id: String, label: String, add: Bool)
    case update(id: String, title: String?, status: String?, priority: Int?, description: String? = nil)
    /// `project` (All workspaces): the project whose tracker gets the task; nil is the engine's own tracker.
    case create(title: String, description: String?, priority: Int?, type: String?, project: String? = nil)
    /// `blockedBy`: `id` waits for `other`; otherwise `id` holds `other` back.
    case dependency(id: String, other: String, blockedBy: Bool, add: Bool)
    case bulk(ids: [String], op: BulkOp, value: String?, clear: Bool)
    case boardPost(channel: String, text: String, again: Bool)
    case boardReply(id: String, text: String, again: Bool)
    /// One first-run step the engine offers (`setup.state`): `queues`, `actor` or `repair`. Never `workspace`: the app
    /// finds the trackers in your projects and does not create one (the folder of projects is the `roots` setting).
    case setup(step: String)
    /// A core setting. The engine owns the file; the app only asks for a plan.
    case configSet(key: String, value: String)

    public static let setupSteps = ["queues", "actor", "repair"]
    private static let setupStepSet: Set<String> = Set(setupSteps)
    /// The settings the app edits (every one is a key of the engine's `config list`: a contract test checks it).
    /// `agent_command` runs a program: its sheet carries a danger notice. `exclude` and `include` are the project
    /// lists of the all-workspaces view; the engine keeps them global-only and a change only touches the settings file.
    public static let configKeys = ["actor", "board_url", "tracker_dir", "roots", "exclude", "include", "agent_command"] + InterfaceEdit.keys
    private static let configKeySet: Set<String> = Set(configKeys)
    public static let dangerousConfigKeys: Set<String> = ["agent_command"]
    /// True for the changes that exist only on the serve connection.
    public var needsServe: Bool {
        switch self { case .setup, .configSet: true; default: false }
    }
    public var isDangerous: Bool {
        if case .configSet(let k, _) = self { return Self.dangerousConfigKeys.contains(k) }
        return false
    }

    public static let editableStatuses = ["open", "in_progress", "blocked", "deferred"]
    private static let editableStatusSet: Set<String> = Set(editableStatuses)
    public static let maxBulk = 25

    public enum Invalid: Error, Equatable, Sendable {
        case id(String), text(String), priority, status, nothingToChange, tooMany
    }

    /// The task (or board message) the change is about, when it has exactly one.
    public var targetID: String? {
        switch self {
        case .close(let id, _), .reopen(let id, _), .comment(let id, _), .setPriority(let id, _),
             .assign(let id, _), .label(let id, _, _), .update(let id, _, _, _, _),
             .dependency(let id, _, _, _), .boardReply(let id, _, _): id
        case .create, .bulk, .boardPost, .setup, .configSet: nil
        }
    }

    /// A task id as the engine takes it: a bare id, or `PROJECT:id` as the All workspaces list names a task. A task id
    /// never holds a colon, so the last colon ends the project name (which may hold one, and spaces).
    public static func validID(_ s: String) -> Bool { split(s) != nil }

    /// The project (nil for a bare id) and the bare id, or nil when `s` is neither. The project is a word that cannot
    /// pass for a flag in the spawn fallback's positional slot.
    public static func split(_ s: String) -> (project: String?, id: String)? {
        guard let i = s.lastIndex(of: ":") else {
            return isBareID(s) ? (nil, s) : nil
        }
        let projectSlice = s[..<i]
        let idSlice = s[s.index(after: i)...]
        guard projectSlice.utf8.count <= 200, isBareID(idSlice) else { return nil }
        let project = String(projectSlice)
        guard validWord(project) else { return nil }
        return (project, String(idSlice))
    }

    /// Zero-regex UTF-8 check matching `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}\z`.
    private static func isBareID<S: StringProtocol>(_ s: S) -> Bool {
        let bytes = s.utf8
        let count = bytes.count
        guard count >= 1, count <= 64, let first = bytes.first, isASCIIAlnum(first) else { return false }
        return bytes.dropFirst().allSatisfy { b in
            isASCIIAlnum(b) || b == 0x2E || b == 0x5F || b == 0x2D
        }
    }

    private static func isASCIIAlnum(_ b: UInt8) -> Bool {
        (b >= 0x30 && b <= 0x39) || (b >= 0x41 && b <= 0x5A) || (b >= 0x61 && b <= 0x7A)
    }

    /// A word that goes in a positional slot: abacus parses positionals before flags, so a leading `-` is out.
    public static func validWord(_ s: String) -> Bool {
        !s.isEmpty && !s.hasPrefix("-") && s == s.trimmingCharacters(in: .whitespacesAndNewlines)
            && Sanitize.line(s) == s
    }

    private static func nonEmpty(_ s: String, _ what: String) throws {
        guard !s.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw Invalid.text(what) }
    }

    /// Checks every field once, for both paths.
    public func validate() throws {
        if let id = targetID, !Self.validID(id) { throw Invalid.id(id) }
        switch self {
        case .close, .reopen: break
        case .comment(_, let t): try Self.nonEmpty(t, "comment")
        case .setPriority(_, let p): guard (0...4).contains(p) else { throw Invalid.priority }
        case .assign(_, let n): if let n, !Self.validWord(n) { throw Invalid.text("name") }
        case .label(_, let l, _): guard Self.validWord(l) else { throw Invalid.text("label") }
        case .update(_, let t, let s, let p, let d):
            if let t { try Self.nonEmpty(t, "title") }
            if let s { guard Self.editableStatusSet.contains(s) else { throw Invalid.status } }
            if let p { guard (0...4).contains(p) else { throw Invalid.priority } }
            guard t != nil || s != nil || p != nil || d != nil else { throw Invalid.nothingToChange }
        case .create(let t, _, let p, _, let proj):
            try Self.nonEmpty(t, "title")
            if let proj { guard Self.validWord(proj) else { throw Invalid.text("project") } }
            if let p { guard (0...4).contains(p) else { throw Invalid.priority } }
        case .dependency(let id, let other, _, _):
            guard Self.validID(other), other != id else { throw Invalid.id(other) }
        case .bulk(let ids, let op, let value, let clear):
            guard !ids.isEmpty else { throw Invalid.nothingToChange }
            guard ids.count <= Self.maxBulk else { throw Invalid.tooMany }
            for i in ids where !Self.validID(i) { throw Invalid.id(i) }
            switch op {
            case .close: break
            case .priority: guard let v = value, let p = Int(v), (0...4).contains(p) else { throw Invalid.priority }
            case .status: guard let v = value, Self.editableStatusSet.contains(v) else { throw Invalid.status }
            case .labelAdd, .labelRemove: guard let v = value, Self.validWord(v) else { throw Invalid.text("label") }
            case .assign: if !clear { guard let v = value, Self.validWord(v) else { throw Invalid.text("name") } }
            }
        case .boardPost(let c, let t, _): guard Self.validWord(c) else { throw Invalid.text("channel") }; try Self.nonEmpty(t, "message")
        case .boardReply(_, let t, _): try Self.nonEmpty(t, "message")
        case .setup(let step): guard Self.setupStepSet.contains(step) else { throw Invalid.text("step") }
        case .configSet(let key, let value):
            guard Self.configKeySet.contains(key) else { throw Invalid.text("setting") }
            guard value.utf8.count <= 4096, Sanitize.text(value) == value else { throw Invalid.text("value") }
        }
    }

    // MARK: serve

    /// The `plan.*` method and its params. Nothing here is an argv.
    public func serveCall() throws -> (method: String, params: Params) {
        try validate()
        var p = Params()
        switch self {
        case .close(let id, let r): p["id"] = .string(id); p.put("reason", r); return ("plan.task.close", p)
        case .reopen(let id, let r): p["id"] = .string(id); p.put("reason", r); return ("plan.task.reopen", p)
        case .comment(let id, let t): p["id"] = .string(id); p["text"] = .string(t); return ("plan.task.comment", p)
        case .setPriority(let id, let n): p["id"] = .string(id); p["priority"] = .int(n); return ("plan.task.priority", p)
        case .assign(let id, let n):
            p["id"] = .string(id)
            if let n { p["assignee"] = .string(n) } else { p["clear"] = .bool(true) }
            return ("plan.task.assign", p)
        case .label(let id, let l, let add): p["id"] = .string(id); p["label"] = .string(l); return (add ? "plan.task.label-add" : "plan.task.label-remove", p)
        case .update(let id, let t, let s, let pr, let d):
            p["id"] = .string(id); p.put("title", t); p.put("status", s); p.put("priority", pr); p.put("description", d)
            return ("plan.task.update", p)
        case .create(let t, let d, let pr, let ty, let proj):
            p["title"] = .string(t); p.put("description", d); p.put("priority", pr); p.put("type", ty); p.put("project", proj)
            return ("plan.task.create", p)
        case .dependency(let id, let other, let blockedBy, let add):
            p["id"] = .string(id); p[blockedBy ? "blocked_by" : "blocks"] = .string(other)
            return (add ? "plan.task.dep-add" : "plan.task.dep-remove", p)
        case .bulk(let ids, let op, let value, let clear):
            p["ids"] = .array(ids.map { .string($0) }); p["op"] = .string(op.rawValue); p.put("value", value)
            if clear { p["clear"] = .bool(true) }
            return ("plan.tasks.bulk", p)
        case .boardPost(let c, let t, let again):
            p["channel"] = .string(c); p["text"] = .string(t); if again { p["again"] = .bool(true) }
            return ("plan.board.post", p)
        case .boardReply(let id, let t, let again):
            p["id"] = .string(id); p["text"] = .string(t); if again { p["again"] = .bool(true) }
            return ("plan.board.reply", p)
        case .setup(let step): p["step"] = .string(step); return ("plan.setup", p)
        case .configSet(let key, let value): p["key"] = .string(key); p["value"] = .string(value); return ("plan.config.set", p)
        }
    }

    // MARK: spawn fallback

    /// The abacus command (after `abacus`), without `--json`, `--dry-run`, `--yes` or `--expect-digest`.
    public func arguments() throws -> [String] {
        try validate()
        switch self {
        case .close(let id, let r): return ["tasks", "close", id] + (r.flatMap { $0.isEmpty ? nil : ["--reason=\($0)"] } ?? [])
        case .reopen(let id, let r): return ["tasks", "reopen", id] + (r.flatMap { $0.isEmpty ? nil : ["--reason=\($0)"] } ?? [])
        case .comment(let id, let t): return ["tasks", "comment", id, "--text=\(t)"]
        case .setPriority(let id, let p): return ["tasks", "priority", id, String(p)]
        case .assign(let id, let n): return n.map { ["tasks", "assign", id, $0] } ?? ["tasks", "assign", id, "--clear"]
        case .label(let id, let l, let add): return ["tasks", "label", add ? "add" : "remove", id, l]
        case .update(let id, let t, let s, let p, let d):
            var a = ["tasks", "update", id]
            if let t { a.append("--title=\(t)") }
            if let d { a.append("--description=\(d)") }
            if let s { a.append("--status=\(s)") }
            if let p { a.append("--priority=\(p)") }
            return a
        case .create(let t, let d, let p, let ty, let proj):
            var a = ["tasks", "create", "--title=\(t)"]
            if let proj { a.append("--project=\(proj)") }
            if let d, !d.isEmpty { a.append("--description=\(d)") }
            if let ty, !ty.isEmpty { a.append("--type=\(ty)") }
            if let p { a.append("--priority=\(p)") }
            return a
        case .dependency(let id, let other, let blockedBy, let add):
            return ["tasks", "dep", add ? "add" : "remove", id, "\(blockedBy ? "--blocked-by" : "--blocks")=\(other)"]
        case .bulk(let ids, let op, let value, let clear):
            var a = ["tasks", "bulk", "--ids=" + ids.joined(separator: ","), "--op=\(op.rawValue)"]
            if clear { a.append("--clear") } else if let value { a.append("--value=\(value)") }
            return a
        case .boardPost(let c, let t, let again): return ["board", "post", c, "--text=\(t)"] + (again ? ["--again"] : [])
        case .boardReply(let id, let t, let again): return ["board", "reply", id, "--text=\(t)"] + (again ? ["--again"] : [])
        case .setup, .configSet: throw Invalid.nothingToChange // serve only: the spawn path never gets here (see AbacusClient.plan)
        }
    }
}

/// What the person confirms: core's plan lines and the exact command that will run.
public struct WritePlan: Sendable, Equatable, Identifiable {
    public let id = UUID()
    public let change: TaskChange
    /// Serve: the held plan's id. Spawn: nil.
    public let planID: String?
    /// Serve connection the plan was made on (a restart loses every held plan).
    public let generation: Int?
    public let digest: String
    public let lines: [String]
    public let context: [String]
    public let warnings: [String]
    /// Core's own argv, display only (a batch has it per item).
    public let argv: [String]
    public let items: [BulkDryRunItem]
    public let skipped: [BulkSkipped]
    public let expiresAt: String?
    /// The engine is serving invented data: apply will be refused.
    public let demo: Bool
    /// Spawn only: the exact arguments of the apply (after `abacus`).
    public let applyArguments: [String]?

    public init(change: TaskChange, planID: String? = nil, generation: Int? = nil, digest: String, lines: [String],
                context: [String] = [], warnings: [String] = [], argv: [String] = [], items: [BulkDryRunItem] = [],
                skipped: [BulkSkipped] = [], expiresAt: String? = nil, demo: Bool = false, applyArguments: [String]? = nil) {
        self.change = change; self.planID = planID; self.generation = generation; self.digest = digest
        self.lines = lines; self.context = context; self.warnings = warnings; self.argv = argv; self.items = items
        self.skipped = skipped; self.expiresAt = expiresAt; self.demo = demo; self.applyArguments = applyArguments
    }

    /// What core will run, one command per line (a batch lists each task's).
    public var commandLines: [String] {
        let each = items.isEmpty ? [argv] : items.map(\.argv)
        return each.filter { !$0.isEmpty }.map { $0.map(Self.shellQuote).joined(separator: " ") }
    }

    /// What the app sends when the person confirms, as text.
    public var requestLine: String {
        if let a = applyArguments { return (["abacus"] + a).map(Self.shellQuote).joined(separator: " ") }
        return "apply \(planID ?? "?") expected_digest \(digest)"
    }

    /// Everything the confirm sheet shows below the plan lines, for the scroll-to-end gate and for tests.
    public var displayCommand: String { requestLine }
    public var coreCommand: String { commandLines.joined(separator: "\n") }

    static func shellQuote(_ s: String) -> String {
        if !s.isEmpty, s.utf8.allSatisfy(Self.isShellSafeByte) { return s }
        return "'" + Sanitize.text(s).replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    private static func isShellSafeByte(_ b: UInt8) -> Bool {
        if (b >= 0x30 && b <= 0x39) || (b >= 0x41 && b <= 0x5A) || (b >= 0x61 && b <= 0x7A) { return true }
        switch b {
        case 0x40, 0x25, 0x2B, 0x3D, 0x3A, 0x2C, 0x2E, 0x2F, 0x2D, 0x5F: return true // @%+=:,./-_
        default: return false
        }
    }
}

/// What an apply came to (one task, a board message, or a batch).
public struct AppliedSummary: Sendable, Equatable {
    public var planDigest: String
    public var kind: String
    public var taskID: String?
    public var title: String?
    public var messageID: String?
    public var bulk: BulkResult?
    /// Setup and config: the engine's one-line result.
    public var message: String?
    public var headline: String {
        if let m = message { return Sanitize.line(m) }
        if let b = bulk { return "\(b.applied) applied, \(b.skipped) skipped, \(b.failed) failed" }
        return "Done"
    }
}

/// Honest outcomes of an apply. `unknown` has no retry: only a refresh.
public enum WriteOutcome: Sendable, Equatable {
    case applied(AppliedSummary)
    /// A batch where some tasks were skipped or failed: read `bulk.items`.
    case partial(AppliedSummary)
    /// It landed, but not as asked.
    case mismatch(message: String)
    case notApplied(AbacusError)
    case unknown(message: String)
}
