import Foundation

// The JSON-RPC layer of `abacus serve --stdio` (docs/serve-protocol.md, schemas serve-*.json).

public struct ServeLimits: Codable, Sendable, Equatable {
    public var maxRequestBytes: Int
    public var maxResponseBytes: Int
    public var maxDepth: Int
    public var maxInFlight: Int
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
    public var demo: Bool?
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
}

public struct ServeErrorObject: Codable, Sendable, Equatable {
    public var code: Int
    public var message: String
    public var data: ServeErrorData?
}

public struct ServeNotification: Codable, Sendable, Equatable {
    public var method: String
    public var topic: String?
    public var seq: Int?
    public var reason: String?
}
