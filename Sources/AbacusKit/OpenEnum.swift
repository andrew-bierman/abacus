import Foundation

/// A closed-today set that core may grow. Unknown values decode to `.unknown(raw)` and never fail.
public protocol OpenEnum: Codable, Hashable, Sendable {
    init(raw: String)
    var raw: String { get }
}

extension OpenEnum {
    public init(from decoder: Decoder) throws {
        self.init(raw: try decoder.singleValueContainer().decode(String.self))
    }
    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(raw)
    }
}

public enum DomainState: OpenEnum {
    case connected, notConnected, degraded, needsSetup, unknown(String)
    public init(raw: String) {
        switch raw {
        case "connected": self = .connected
        case "not-connected": self = .notConnected
        case "degraded": self = .degraded
        case "needs-setup", "needs setup": self = .needsSetup
        default: self = .unknown(raw)
        }
    }
    public var raw: String {
        switch self {
        case .connected: "connected"
        case .notConnected: "not-connected"
        case .degraded: "degraded"
        case .needsSetup: "needs-setup"
        case .unknown(let s): s
        }
    }
}

public enum TaskStatus: OpenEnum {
    case open, inProgress, blocked, deferred, closed, unknown(String)
    public init(raw: String) {
        switch raw {
        case "open": self = .open
        case "in_progress": self = .inProgress
        case "blocked": self = .blocked
        case "deferred": self = .deferred
        case "closed": self = .closed
        default: self = .unknown(raw)
        }
    }
    public var raw: String {
        switch self {
        case .open: "open"
        case .inProgress: "in_progress"
        case .blocked: "blocked"
        case .deferred: "deferred"
        case .closed: "closed"
        case .unknown(let s): s
        }
    }
}

public enum CheckStatus: OpenEnum {
    case ok, warn, fail, skip, unknown(String)
    public init(raw: String) {
        switch raw {
        case "ok": self = .ok
        case "warn": self = .warn
        case "fail": self = .fail
        case "skip": self = .skip
        default: self = .unknown(raw)
        }
    }
    public var raw: String {
        switch self {
        case .ok: "ok"
        case .warn: "warn"
        case .fail: "fail"
        case .skip: "skip"
        case .unknown(let s): s
        }
    }
}

public enum LeaseState: OpenEnum {
    case held, stale, free, unknown(String)
    public init(raw: String) {
        switch raw {
        case "held": self = .held
        case "stale": self = .stale
        case "free": self = .free
        default: self = .unknown(raw)
        }
    }
    public var raw: String {
        switch self {
        case .held: "held"
        case .stale: "stale"
        case .free: "free"
        case .unknown(let s): s
        }
    }
}

public enum AgentState: OpenEnum {
    case running, idle, waiting, error, stopped, unknown(String)
    public init(raw: String) {
        switch raw {
        case "running": self = .running
        case "idle": self = .idle
        case "waiting": self = .waiting
        case "error": self = .error
        case "stopped": self = .stopped
        default: self = .unknown(raw)
        }
    }
    public var raw: String {
        switch self {
        case .running: "running"
        case .idle: "idle"
        case .waiting: "waiting"
        case .error: "error"
        case .stopped: "stopped"
        case .unknown(let s): s
        }
    }
}

/// Stable error codes from `docs/tool-contract.md`. A code this client does not know is `.failed`.
public enum ErrorCode: String, Codable, Sendable, CaseIterable {
    case usage, notConnected = "not_connected", needsSetup = "needs_setup", notFound = "not_found"
    case refused, changed, alreadyApplied = "already_applied", unknownOutcome = "unknown_outcome"
    case appliedMismatch = "applied_mismatch", auditFailed = "audit_failed", timeout, unsupported, expired, busy, failed

    public init(from decoder: Decoder) throws {
        let s = try decoder.singleValueContainer().decode(String.self)
        self = ErrorCode(rawValue: s) ?? .failed
    }
}
