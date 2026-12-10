import Foundation

// MARK: - JSON-RPC 2.0

/// A JSON-RPC 2.0 request/response identifier.
public enum JSONRPCID: Codable, Sendable, Hashable {
    case int(Int)
    case string(String)

    public init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        if let intValue = try? container.decode(Int.self) {
            self = .int(intValue)
            return
        }
        if let stringValue = try? container.decode(String.self) {
            self = .string(stringValue)
            return
        }
        throw DecodingError.typeMismatch(
            JSONRPCID.self,
            DecodingError.Context(
                codingPath: decoder.codingPath,
                debugDescription: "Expected JSON-RPC ID to be an Int or String."
            )
        )
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .int(let value):
            try container.encode(value)
        case .string(let value):
            try container.encode(value)
        }
    }
}

/// Arbitrary JSON value used for generic JSON-RPC payloads and extension fields.
public enum JSONValue: Codable, Sendable, Equatable {
    case null
    case bool(Bool)
    case int(Int)
    case double(Double)
    case string(String)
    case array([JSONValue])
    case object([String: JSONValue])

    public init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        if container.decodeNil() {
            self = .null
        } else if let boolValue = try? container.decode(Bool.self) {
            self = .bool(boolValue)
        } else if let intValue = try? container.decode(Int.self) {
            self = .int(intValue)
        } else if let doubleValue = try? container.decode(Double.self) {
            self = .double(doubleValue)
        } else if let stringValue = try? container.decode(String.self) {
            self = .string(stringValue)
        } else if let arrayValue = try? container.decode([JSONValue].self) {
            self = .array(arrayValue)
        } else if let objectValue = try? container.decode([String: JSONValue].self) {
            self = .object(objectValue)
        } else {
            throw DecodingError.typeMismatch(
                JSONValue.self,
                DecodingError.Context(
                    codingPath: decoder.codingPath,
                    debugDescription: "Unsupported JSON value."
                )
            )
        }
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .null:
            try container.encodeNil()
        case .bool(let value):
            try container.encode(value)
        case .int(let value):
            try container.encode(value)
        case .double(let value):
            try container.encode(value)
        case .string(let value):
            try container.encode(value)
        case .array(let value):
            try container.encode(value)
        case .object(let value):
            try container.encode(value)
        }
    }
}

/// A JSON-RPC 2.0 request envelope.
public struct JSONRPCRequest<Params: Encodable & Sendable>: Encodable, Sendable {
    public let jsonrpc: String
    public let id: JSONRPCID
    public let method: String
    public let params: Params?

    public init(
        id: JSONRPCID,
        method: String,
        params: Params? = nil,
        jsonrpc: String = "2.0"
    ) {
        self.jsonrpc = jsonrpc
        self.id = id
        self.method = method
        self.params = params
    }
}

/// A JSON-RPC 2.0 error object.
public struct JSONRPCError: Codable, Sendable, Equatable, Error {
    public let code: Int
    public let message: String
    public let data: JSONValue?

    public init(code: Int, message: String, data: JSONValue? = nil) {
        self.code = code
        self.message = message
        self.data = data
    }

    /// Decodes `data` as `ServeErrorData` when present and matching the schema.
    public func decodeServeErrorData(using decoder: JSONDecoder = JSONDecoder()) -> ServeErrorData? {
        guard let data else { return nil }
        guard let encoded = try? JSONEncoder().encode(data) else { return nil }
        return try? decoder.decode(ServeErrorData.self, from: encoded)
    }
}

/// A JSON-RPC 2.0 response envelope.
public struct JSONRPCResponse<Result: Decodable & Sendable>: Decodable, Sendable {
    public let jsonrpc: String
    public let id: JSONRPCID?
    public let result: Result?
    public let error: JSONRPCError?

    public init(
        jsonrpc: String = "2.0",
        id: JSONRPCID? = nil,
        result: Result? = nil,
        error: JSONRPCError? = nil
    ) {
        self.jsonrpc = jsonrpc
        self.id = id
        self.result = result
        self.error = error
    }
}

// MARK: - Schema v1: serve-error.json

/// Structured error payload matching `docs/schema/v1/serve-error.json`.
public struct ServeErrorData: Codable, Sendable, Equatable {
    public let code: String
    public let demo: Bool?
    public let expiresAt: String?
    public let message: String
    public let outcome: String?
    public let planDigest: String?
    public let planId: String?
    public let retryAfterMs: Int?
    public let retryable: Bool?
    public let schemaVersion: Int
    public let unknownOutcome: Bool?

    enum CodingKeys: String, CodingKey {
        case code
        case demo
        case expiresAt = "expires_at"
        case message
        case outcome
        case planDigest = "plan_digest"
        case planId = "plan_id"
        case retryAfterMs = "retry_after_ms"
        case retryable
        case schemaVersion = "schema_version"
        case unknownOutcome = "unknown_outcome"
    }
}

// MARK: - Schema v1: serve-initialize.json

/// Response payload matching `docs/schema/v1/serve-initialize.json`.
public struct ServeInitializeResponse: Codable, Sendable, Equatable {
    public let abacusVersion: String
    public let capabilities: ServeCapabilities
    public let contract: ServeContract?
    public let demo: Bool?
    public let protocolVersion: Int
    public let schemaVersion: Int

    enum CodingKeys: String, CodingKey {
        case abacusVersion = "abacus_version"
        case capabilities
        case contract
        case demo
        case protocolVersion = "protocol_version"
        case schemaVersion = "schema_version"
    }
}

/// Capabilities section of `serve-initialize.json`.
public struct ServeCapabilities: Codable, Sendable, Equatable {
    public let limits: ServeLimits
    public let methods: [String]?
    public let notifications: [String]?
    public let topics: [String]?
}

/// Limits section of `serve-initialize.json`.
public struct ServeLimits: Codable, Sendable, Equatable {
    public let defaultDeadlineMs: Int
    public let maxDeadlineMs: Int
    public let maxDepth: Int
    public let maxInFlight: Int
    public let maxPlans: Int
    public let maxQueued: Int
    public let maxRequestBytes: Int
    public let maxResponseBytes: Int
    public let planTtlSeconds: Int

    enum CodingKeys: String, CodingKey {
        case defaultDeadlineMs = "default_deadline_ms"
        case maxDeadlineMs = "max_deadline_ms"
        case maxDepth = "max_depth"
        case maxInFlight = "max_in_flight"
        case maxPlans = "max_plans"
        case maxQueued = "max_queued"
        case maxRequestBytes = "max_request_bytes"
        case maxResponseBytes = "max_response_bytes"
        case planTtlSeconds = "plan_ttl_seconds"
    }
}

/// Contract section of `serve-initialize.json`.
public struct ServeContract: Codable, Sendable, Equatable {
    public let capabilities: [String]?
    public let errorCodes: Int
    public let planDigest: Bool
    public let schemaVersion: Int
    public let serve: Bool

    enum CodingKeys: String, CodingKey {
        case capabilities
        case errorCodes = "error_codes"
        case planDigest = "plan_digest"
        case schemaVersion = "schema_version"
        case serve
    }
}

// MARK: - Schema v1: serve-tasks-since.json

/// Snapshot kind for `serve-tasks-since.json`.
public enum ServeTasksSinceKind: String, Codable, Sendable, Equatable {
    case delta
    case full
}

/// Response payload matching `docs/schema/v1/serve-tasks-since.json`.
public struct ServeTasksSinceResponse: Codable, Sendable, Equatable {
    public let demo: Bool?
    public let fingerprint: String
    public let kind: ServeTasksSinceKind
    public let readAt: String?
    public let removed: [String]?
    public let rows: [TaskRow]?
    public let schemaVersion: Int
    public let total: Int
    public let tracker: String?

    enum CodingKeys: String, CodingKey {
        case demo
        case fingerprint
        case kind
        case readAt = "read_at"
        case removed
        case rows
        case schemaVersion = "schema_version"
        case total
        case tracker
    }
}

/// Task row matching `TaskRow` in `docs/schema/v1/serve-tasks-since.json`.
public struct TaskRow: Codable, Sendable, Identifiable, Equatable {
    public let age: String?
    public let assignee: String?
    public let blocked: Bool?
    public let blockedBy: Int?
    public let blocks: Int?
    public let childDone: Int?
    public let childTotal: Int?
    public let comments: Int?
    public let createdAt: String?
    public let deferUntil: String?
    public let heldBy: String?
    public let id: String
    public let labels: [String]?
    public let parent: String?
    public let priority: Int
    public let ready: Bool?
    public let status: String
    public let title: String
    public let type: String?
    public let updatedAt: String?
    public let workspace: String?

    enum CodingKeys: String, CodingKey {
        case age
        case assignee
        case blocked
        case blockedBy = "blocked_by"
        case blocks
        case childDone = "child_done"
        case childTotal = "child_total"
        case comments
        case createdAt = "created_at"
        case deferUntil = "defer_until"
        case heldBy = "held_by"
        case id
        case labels
        case parent
        case priority
        case ready
        case status
        case title
        case type
        case updatedAt = "updated_at"
        case workspace
    }
}

// MARK: - Schema v1: agents.json

/// Response payload matching `docs/schema/v1/agents.json`.
public struct AgentsResponse: Codable, Sendable, Equatable {
    public let agents: [Agent]?
    public let demo: Bool?
    public let domain: String
    public let host: HostVitals?
    public let howToConnect: String?
    public let notes: [String]?
    public let orphanPorts: [AgentPort]?
    public let rateLimits: [RateLimit]?
    public let reason: String?
    public let schemaVersion: Int
    public let setup: Guide?
    public let source: String?
    public let state: String
    public let summary: String?
    public let title: String
    public let tokenRate: Double?

    enum CodingKeys: String, CodingKey {
        case agents
        case demo
        case domain
        case host
        case howToConnect = "how_to_connect"
        case notes
        case orphanPorts = "orphan_ports"
        case rateLimits = "rate_limits"
        case reason
        case schemaVersion = "schema_version"
        case setup
        case source
        case state
        case summary
        case title
        case tokenRate = "token_rate"
    }
}

/// Agent entry matching `Agent` in `docs/schema/v1/agents.json`.
public struct Agent: Codable, Sendable, Identifiable, Equatable {
    public let branch: String?
    public let children: [AgentChild]?
    public let contextPct: Double?
    public let contextTokens: Int?
    public let contextWindow: Int?
    public let costUsd: Double?
    public let cwd: String?
    public let git: AgentGit?
    public let harness: String
    public let id: String
    public let lastActivity: String?
    public let model: String?
    public let pid: Int?
    public let ports: [AgentPort]?
    public let repo: String?
    public let sessionId: String?
    public let source: String
    public let sources: [String]?
    public let state: String
    public let subagents: [Subagent]?
    public let task: String?
    public let term: TermRef?
    public let tokens: Int?
    public let turnTokens: [Int]?
    public let worktree: String?

    enum CodingKeys: String, CodingKey {
        case branch
        case children
        case contextPct = "context_pct"
        case contextTokens = "context_tokens"
        case contextWindow = "context_window"
        case costUsd = "cost_usd"
        case cwd
        case git
        case harness
        case id
        case lastActivity = "last_activity"
        case model
        case pid
        case ports
        case repo
        case sessionId = "session_id"
        case source
        case sources
        case state
        case subagents
        case task
        case term
        case tokens
        case turnTokens = "turn_tokens"
        case worktree
    }
}

/// Child process entry matching `AgentChild` in `docs/schema/v1/agents.json`.
public struct AgentChild: Codable, Sendable, Identifiable, Equatable {
    public var id: Int { pid }

    public let command: String
    public let memKb: Int?
    public let pid: Int
    public let port: Int?

    enum CodingKeys: String, CodingKey {
        case command
        case memKb = "mem_kb"
        case pid
        case port
    }
}

/// Git summary matching `AgentGit` in `docs/schema/v1/agents.json`.
public struct AgentGit: Codable, Sendable, Equatable {
    public let added: Int
    public let modified: Int
}

/// Listening port entry matching `AgentPort` in `docs/schema/v1/agents.json`.
public struct AgentPort: Codable, Sendable, Identifiable, Equatable {
    public var id: Int { port }

    public let command: String?
    public let pid: Int?
    public let port: Int
}

/// Setup guide entry matching `Guide` in `docs/schema/v1/agents.json`.
public struct Guide: Codable, Sendable, Equatable {
    public let action: String
    public let detail: String?
    public let domain: String
    public let message: String
    public let step: String
}

/// Host vitals matching `HostVitals` in `docs/schema/v1/agents.json`.
public struct HostVitals: Codable, Sendable, Equatable {
    public let cpuPercent: Double?
    public let load: [Double]?
    public let memTotal: Int?
    public let memUsed: Int?

    enum CodingKeys: String, CodingKey {
        case cpuPercent = "cpu_percent"
        case load
        case memTotal = "mem_total"
        case memUsed = "mem_used"
    }
}

/// Rate limit entry matching `RateLimit` in `docs/schema/v1/agents.json`.
public struct RateLimit: Codable, Sendable, Identifiable, Equatable {
    public var id: String { harness }

    public let fiveHourPct: Double?
    public let fiveHourResetsAt: String?
    public let harness: String
    public let longWindowMinutes: Int?
    public let sevenDayPct: Double?
    public let sevenDayResetsAt: String?
    public let shortWindowMinutes: Int?
    public let stale: Bool?
    public let updatedAt: String?

    enum CodingKeys: String, CodingKey {
        case fiveHourPct = "five_hour_pct"
        case fiveHourResetsAt = "five_hour_resets_at"
        case harness
        case longWindowMinutes = "long_window_minutes"
        case sevenDayPct = "seven_day_pct"
        case sevenDayResetsAt = "seven_day_resets_at"
        case shortWindowMinutes = "short_window_minutes"
        case stale
        case updatedAt = "updated_at"
    }
}

/// Subagent summary matching `Subagent` in `docs/schema/v1/agents.json`.
public struct Subagent: Codable, Sendable, Identifiable, Equatable {
    public var id: String { name }

    public let name: String
    public let state: String?
    public let tokens: Int?
}

/// Terminal reference matching `TermRef` in `docs/schema/v1/agents.json`.
public struct TermRef: Codable, Sendable, Equatable {
    public let command: String?
    public let kind: String
    public let ref: String
}
