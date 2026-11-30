import Foundation

// The JSON-RPC layer of `abacus serve --stdio` (docs/serve-protocol.md, schemas serve-*.json).

public struct ServeLimits: Codable, Sendable, Equatable {
    public var maxRequestBytes: Int
    public var maxResponseBytes: Int
    public var maxDepth: Int
    public var maxInFlight: Int
    /// Requests past `maxInFlight` wait in a first-in first-out queue this long; beyond it the server says `busy`.
    public var maxQueued: Int?
    public var maxPlans: Int
    public var planTtlSeconds: Int
    public var defaultDeadlineMs: Int
    public var maxDeadlineMs: Int
}

public struct ServeCapabilities: Codable, Sendable, Equatable {
    public var methods: [String]?
    public var notifications: [String]?
    public var topics: [String]?
    public var limits: ServeLimits
}

/// Result of `initialize`.
public struct ServeInitialize: Codable, Sendable, Equatable {
    public var abacusVersion: String
    public var protocolVersion: Int
    public var schemaVersion: Int
    public var capabilities: ServeCapabilities
    /// The `version --json` contract section, so features are detected from the handshake with no second process.
    public var contract: ContractInfo?
    public var demo: Bool?
}

public struct ServeSubscribed: Codable, Sendable, Equatable {
    public var active: [String]?
    public var unavailable: [String: String]?
    public var schemaVersion: Int?
    public var demo: Bool?
}

/// `serve-plan.json`: what a confirm screen shows. `argv` is display only.
public struct ServePlan: Codable, Sendable, Equatable {
    public var planId: String
    public var planDigest: String
    public var kind: String
    public var op: String
    public var lines: [String]?
    public var context: [String]?
    public var argv: [String]?
    public var items: [BulkDryRunItem]?
    public var skipped: [BulkSkipped]?
    public var warnings: [String]?
    public var expiresAt: String
    public var schemaVersion: Int
    public var demo: Bool?
}

public struct ServeTaskResult: Codable, Sendable, Equatable {
    public var id: String
    public var title: String?
    public var status: String?
}

public struct ServeBoardResult: Codable, Sendable, Equatable {
    public var id: String
    public var channel: String?
    public var text: String?
}

/// `serve-applied.json`. `outcome` is `applied`, or for a batch `partial` / `unknown`.
public struct ServeApplied: Codable, Sendable, Equatable {
    public var planId: String
    public var planDigest: String
    public var kind: String
    public var outcome: String
    public var schemaVersion: Int
    public var task: ServeTaskResult?
    public var board: ServeBoardResult?
    public var bulk: BulkResult?
    /// `plan.setup` and `plan.config.set` results: the step or key and its one-line outcome.
    public var setup: ServeStepResult?
    public var config: ServeStepResult?
    public var demo: Bool?
}

public struct ServeStepResult: Codable, Sendable, Equatable {
    public var step: String
    public var message: String
}

/// `error.data` of a failed request: the command error object plus, for a write, what became of the plan.
public struct ServeErrorData: Codable, Sendable, Equatable {
    public var code: ErrorCode
    public var message: String
    public var retryable: Bool?
    public var unknownOutcome: Bool?
    public var planId: String?
    public var planDigest: String?
    public var outcome: String?
    /// `expired`: when the plan stopped being valid.
    public var expiresAt: String?
    /// `busy`: how long to wait before asking again.
    public var retryAfterMs: Int?
}

public struct ServeErrorObject: Codable, Sendable, Equatable {
    public var code: Int
    public var message: String
    public var data: ServeErrorData?
}

/// A server notice. It says that something changed and at most which ids; it never carries data.
public struct ServeNotification: Codable, Sendable, Equatable {
    public var method: String
    public var topic: String?
    public var seq: Int?
    public var reason: String?
    /// `full` (the default, and the only kind for workspace and engine) or `ids`.
    public var kind: String?
    /// Opaque: compared, never parsed.
    public var fingerprint: String?
    public var changedIds: [String]?

    public init(method: String, topic: String? = nil, seq: Int? = nil, reason: String? = nil,
                kind: String? = nil, fingerprint: String? = nil, changedIds: [String]? = nil) {
        self.method = method; self.topic = topic; self.seq = seq; self.reason = reason
        self.kind = kind; self.fingerprint = fingerprint; self.changedIds = changedIds
    }

    /// Only an explicit `ids` notice with a list narrows the refetch; anything else is a full one.
    public var narrowedIDs: Set<String>? { kind == "ids" ? changedIds.map(Set.init) : nil }
}
