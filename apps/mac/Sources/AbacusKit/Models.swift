import Foundation

// Codable models of docs/schema/v1 (abacus schema_version 1). Hand-written: optional means `omitempty`
// in core, i.e. "unknown". Times stay raw strings (core mixes forms). Closed sets that may grow are
// OpenEnums or plain Strings. Keys are snake_case on the wire; `Contract.decoder` converts.
// Drift is caught by ContractDriftTests: a key in a golden that these types drop fails the build.

public struct SetupGuide: Codable, Sendable, Equatable {
    public var action: String
    public var detail: String?
    public var domain: String
    public var message: String
    public var step: String
}

public struct ErrorBody: Codable, Sendable, Equatable {
    public var code: ErrorCode
    public var message: String
    public var retryable: Bool?
    public var unknownOutcome: Bool?
}

/// `{schema_version, error}` printed on stdout under --json when a command fails.
public struct ErrorEnvelope: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var error: ErrorBody
}

// MARK: - Tasks

public struct TaskRow: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String
    public var status: TaskStatus
    public var priority: Int
    public var type: String?
    public var assignee: String?
    public var labels: [String]?
    public var createdAt: String?
    public var updatedAt: String?
    public var deferUntil: String?
    public var age: String?
    public var blocks: Int?
    public var blockedBy: Int?
    public var blocked: Bool?
    public var ready: Bool?
    public var parent: String?
    public var childDone: Int?
    public var childTotal: Int?
    public var comments: Int?
    public var heldBy: String?
    /// The workspace a task belongs to; set only in the all-workspaces view (where `id` is `workspace:id`).
    public var workspace: String?
}

public struct TaskListReport: Codable, Sendable, Equatable {
    public var domain: String
    public var title: String
    public var state: DomainState
    public var source: String?
    public var summary: String?
    public var reason: String?
    public var howToConnect: String?
    public var setup: SetupGuide?
    public var demo: Bool?
    public var schemaVersion: Int
    public var depsUnknown: Bool?
    public var descending: Bool?
    public var matched: Int
    public var offset: Int?
    public var limit: Int?
    public var preset: String
    public var query: String?
    public var readAt: String?
    public var ready: Int
    public var rows: [TaskRow]
    public var sort: String
    public var total: Int
    public var tracker: String?
    public var warnings: [String]?
    /// How far the read of every project has got, on a first-paint answer while that read still runs.
    public var progress: ReadingProgress?
}

/// The projects of an all-projects read that are done (read, reused or given up on) out of all found.
public struct ReadingProgress: Codable, Sendable, Equatable {
    public var done: Int
    public var total: Int
    public init(done: Int, total: Int) { self.done = done; self.total = total }
}

public struct TaskRef: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var status: TaskStatus
    public var title: String?
}

public struct TaskComment: Codable, Sendable, Equatable {
    public var author: String?
    public var text: String
    public var createdAt: String?
    public var age: String?
}

public struct TaskDetailReport: Codable, Sendable, Equatable {
    public var domain: String
    public var title: String
    public var state: DomainState
    public var source: String?
    public var summary: String?
    public var reason: String?
    public var howToConnect: String?
    public var setup: SetupGuide?
    public var demo: Bool?
    public var schemaVersion: Int
    public var row: TaskRow
    public var description: String?
    public var design: String?
    public var notes: String?
    public var acceptance: String?
    public var closeReason: String?
    public var closedAt: String?
    public var comments: [TaskComment]?
    public var parent: TaskRef?
    public var blockedBy: [TaskRef]?
    public var blocks: [TaskRef]?
    public var children: [TaskRef]?
}

public struct TasksCounts: Codable, Sendable, Equatable {
    public var blocked: Int
    public var closed: Int
    public var deferred: Int
    public var inProgress: Int
    public var open: Int
    public var ready: Int
    public var total: Int
}

public struct RecentTask: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String
    public var status: TaskStatus
    public var priority: Int
    public var type: String?
    public var assignee: String?
    public var labels: [String]?
    public var dependsOn: [String]?
    public var updatedAt: String?
}

public struct Pick: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var reasons: [String]?
    public var score: Double?
    public var title: String?
    public var unblocks: Int?
}

public struct Metric: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var value: Double
}

public struct Track: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var items: [String]?
}

public struct TaskInsights: Codable, Sendable, Equatable {
    public var domain: String
    public var title: String
    public var state: DomainState
    public var source: String?
    public var summary: String?
    public var reason: String?
    public var howToConnect: String?
    public var setup: SetupGuide?
    public var demo: Bool?
    public var blockers: [Pick]?
    public var bottlenecks: [Metric]?
    public var criticalPath: [Metric]?
    public var criticalPathNote: String?
    public var cycles: [[String]?]?
    public var empty: Bool?
    public var graphEdges: Int?
    public var graphNodes: Int?
    public var influencers: [Metric]?
    public var topPicks: [Pick]?
    public var totalActionable: Int?
    public var totalBlocked: Int?
    public var tracks: [Track]?
}

/// `abacus tasks --json` and `domains.tasks` of status.
public struct TasksReport: Codable, Sendable, Equatable {
    public var domain: String
    public var title: String
    public var state: DomainState
    public var source: String?
    public var summary: String?
    public var reason: String?
    public var howToConnect: String?
    public var setup: SetupGuide?
    public var demo: Bool?
    public var schemaVersion: Int?
    public var counts: TasksCounts
    public var insights: TaskInsights?
    public var recent: [RecentTask]?
}

// MARK: - Board

public struct BoardChannel: Codable, Sendable, Equatable, Identifiable {
    public var path: String
    public var messages: Int?
    public var threads: Int?
    public var id: String { path }
}

public struct BoardMessage: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var at: String?
    public var author: String?
    public var channel: String?
    public var cut: Bool?
    public var text: String?
}

public struct BoardThread: Codable, Sendable, Equatable, Identifiable {
    public var root: BoardMessage
    public var replies: Int
    public var last: BoardMessage?
    public var id: String { root.id }
}

public struct BoardTask: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var state: String
    public var channel: String?
    public var claimant: String?
    public var cut: Bool?
    public var text: String?
    public var until: String?
}

public struct BoardReport: Codable, Sendable, Equatable {
    public var domain: String
    public var title: String
    public var state: DomainState
    public var source: String?
    public var summary: String?
    public var reason: String?
    public var howToConnect: String?
    public var setup: SetupGuide?
    public var demo: Bool?
    public var schemaVersion: Int?
    public var channels: [BoardChannel]?
    public var tasks: [BoardTask]?
    public var threads: [BoardThread]?
    public var truncated: String?
}

// MARK: - Leases, Queues

public struct Lease: Codable, Sendable, Equatable, Identifiable {
    public var resource: String
    public var state: LeaseState
    public var holder: String?
    public var expiresAt: String?
    public var id: String { resource }
}

public struct LeasesReport: Codable, Sendable, Equatable {
    public var domain: String
    public var title: String
    public var state: DomainState
    public var source: String?
    public var summary: String?
    public var reason: String?
    public var howToConnect: String?
    public var setup: SetupGuide?
    public var demo: Bool?
    public var schemaVersion: Int?
    public var leases: [Lease]
}

public struct QueueRun: Codable, Sendable, Equatable, Identifiable {
    public var issue: String
    public var state: String?
    public var phase: String?
    public var machine: String?
    public var workflow: String?
    public var stalled: Bool?
    public var title: String?
    public var repo: String?
    public var id: String { issue }
}

public struct QueueItem: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String?
    public var blocked: Bool?
}

public struct QueueAttention: Codable, Sendable, Equatable, Identifiable {
    public var issue: String
    public var reason: String?
    public var detail: String?
    public var title: String?
    public var repo: String?
    /// The smaller tasks the factory proposes when this one is too big.
    public var parts: [String]?
    public var id: String { issue }
}

public struct QueueHistory: Codable, Sendable, Equatable, Identifiable {
    public var issue: String
    public var title: String?
    public var outcome: String?
    public var updatedAt: String?
    public var id: String { issue }
}

public struct QueuesReport: Codable, Sendable, Equatable {
    public var domain: String
    public var title: String
    public var state: DomainState
    public var source: String?
    public var summary: String?
    public var reason: String?
    public var howToConnect: String?
    public var setup: SetupGuide?
    public var demo: Bool?
    public var schemaVersion: Int?
    public var attention: [QueueAttention]?
    public var history: [QueueHistory]?
    public var queue: [QueueItem]?
    public var runs: [QueueRun]?
}

// MARK: - Agents

public struct AgentPort: Codable, Sendable, Equatable {
    public var port: Int
    public var pid: Int?
    public var command: String?
}

public struct AgentChild: Codable, Sendable, Equatable {
    public var pid: Int
    public var command: String
    public var memKb: Int?
    public var port: Int?
}

public struct AgentSubagent: Codable, Sendable, Equatable {
    public var name: String
    public var state: String?
    public var tokens: Int?
    public var started: String?
    public var lastActivity: String?
}

public struct AgentTerm: Codable, Sendable, Equatable {
    public var kind: String
    public var ref: String
    public var command: String?
}

public struct AgentGit: Codable, Sendable, Equatable {
    public var added: Int
    public var modified: Int
}

public struct Agent: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var harness: String
    public var state: AgentState
    public var source: String
    public var sources: [String]?
    public var pid: Int?
    public var sessionId: String?
    public var repo: String?
    public var branch: String?
    public var worktree: String?
    public var cwd: String?
    public var model: String?
    public var task: String?
    public var lastActivity: String?
    public var tokens: Int?
    public var contextPct: Double?
    public var contextTokens: Int?
    public var contextWindow: Int?
    public var turnTokens: [Int]?
    public var git: AgentGit?
    public var costUsd: Double?
    public var term: AgentTerm?
    public var ports: [AgentPort]?
    public var children: [AgentChild]?
    public var subagents: [AgentSubagent]?
    /// The session's title, when the harness gives it one.
    public var name: String?
    /// The background agents running now; `subagents` also holds finished ones.
    public var background: [AgentSubagent]?
    /// What the agent itself says it waits for; absent when it does not say.
    public var waitingFor: String?
}

public struct RateLimit: Codable, Sendable, Equatable {
    public var harness: String
    public var fiveHourPct: Double?
    public var fiveHourResetsAt: String?
    public var sevenDayPct: Double?
    public var sevenDayResetsAt: String?
    public var updatedAt: String?
    public var longWindowMinutes: Int?
    public var shortWindowMinutes: Int?
    public var stale: Bool?
}

/// The machine the agents run on. Every part is absent when it could not be read (never zero).
public struct HostVitals: Codable, Sendable, Equatable {
    public var cpuPercent: Double?
    public var memUsed: Int64?
    public var memTotal: Int64?
    /// The 1, 5 and 15 minute load averages.
    public var load: [Double]?
}

public struct AgentsReport: Codable, Sendable, Equatable {
    public var domain: String
    public var title: String
    public var state: DomainState
    public var source: String?
    public var summary: String?
    public var reason: String?
    public var howToConnect: String?
    public var setup: SetupGuide?
    public var demo: Bool?
    public var schemaVersion: Int?
    public var agents: [Agent]
    public var notes: [String]?
    public var orphanPorts: [AgentPort]?
    public var rateLimits: [RateLimit]?
    public var tokenRate: Double?
    public var host: HostVitals?
}

// MARK: - Version, doctor, status (core.Report)

public struct Bundled: Codable, Sendable, Equatable {
    public var embedded: Bool
    public var line: String
    public var total: Int
    public var verified: Int
    public var elsewhere: [String]?
    public var unusable: [String]?
}

public struct Detection: Codable, Sendable, Equatable {
    public var state: String
    public var version: String?
    public var apiVersion: Int?
    public var detail: String?
    public var ignored: String?
    public var path: String?
    public var source: String?
}

public struct Check: Codable, Sendable, Equatable, Identifiable {
    public var name: String
    public var status: CheckStatus
    public var detail: String
    public var fix: String?
    public var id: String { name }
}

public struct ModuleStatusRow: Codable, Sendable, Equatable {
    public var resource: String
    public var state: String
    public var tone: String
    public var detail: String?
}

public struct ModuleWorkspace: Codable, Sendable, Equatable {
    public var compatible: Bool
    public var connection: String
    public var inSession: Bool
    public var live: Bool
    public var supportedMax: Int
    public var supportedMin: Int
    public var apiRevision: Int?
    public var server: String?
}

public struct ModuleStatus: Codable, Sendable, Equatable {
    public var howToConnect: String?
    public var lines: [String]?
    public var rows: [ModuleStatusRow]?
    public var source: String?
    public var summary: String?
    public var unavailable: String?
    public var workspace: ModuleWorkspace?
}

public struct Module: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    public var detection: Detection
    public var checks: [Check]?
    public var status: ModuleStatus?
}

public struct DomainLine: Codable, Sendable, Equatable {
    public var domain: String
    public var title: String
    public var state: DomainState
    public var line: String
    public var guide: SetupGuide?
}

public struct ToolInfo: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    public var state: String
    public var `where`: String
    public var bundledTool: Bool?
    public var addonTool: Bool?
    public var detail: String?
    public var note: String?
    public var optional: Bool?
    public var path: String?
    public var version: String?
}

public struct Overview: Codable, Sendable, Equatable {
    public var headline: String
    public var ready: Bool
    /// True before first-run setup is finished and nothing is broken: Doctor shows "Finish setup", not a failure.
    public var onboarding: Bool?
    public var attention: [String]?
    /// Legacy: Go no longer emits `bundled` (tools are opt-in add-ons); kept optional for old reports.
    public var bundled: Bundled?
    public var addons: AddonSummary?
    public var domainLines: [DomainLine]
    public var tools: [ToolInfo]
}

public struct AddonSummary: Codable, Sendable, Equatable {
    public var total: Int
    public var verified: Int
    public var elsewhere: [String]?
    public var unusable: [String]?
    public var preparing: [String]?
    public var line: String
}

public struct WorkspaceItem: Codable, Sendable, Equatable {
    public var id: String
    public var kind: String
    public var host: String?
}

public struct OpenRung: Codable, Sendable, Equatable {
    public var argv: [String]
    public var interactive: Bool
    public var name: String
}

public struct OpenPlan: Codable, Sendable, Equatable {
    public var rungs: [OpenRung]
    public var copy: String?
    public var note: String?
}

public struct Placement: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var item: WorkspaceItem
    public var block: String?
    public var host: String?
    public var label: String?
    public var match: String?
    public var open: OpenPlan?
    public var session: String?
    public var tab: String?
}

public struct Ambiguity: Codable, Sendable, Equatable {
    public var item: WorkspaceItem
    public var candidates: [Placement]
    public var truncated: Bool?
}

/// One workspace (a tracker found under the roots) in the all-workspaces view.
public struct WorkspaceRow: Codable, Sendable, Equatable, Identifiable {
    public var name: String
    public var dir: String
    public var source: String
    public var state: String
    public var error: String?
    /// Why it cannot be read in a word (`no_database`, `worktree`, `server_down`) and the one command that helps; absent
    /// when the folder explains nothing.
    public var problem: String?
    public var suggest: String?
    public var tasks: Int
    public var open: Int
    public var ready: Int
    public var blocked: Int
    public var id: String { dir }
}

/// `workspaces`: every workspace under the roots, with counts.
public struct WorkspacesReport: Codable, Sendable, Equatable {
    public var schemaVersion: Int?
    public var demo: Bool?
    public var roots: [String]
    public var truncated: Bool?
    public var notes: [String]?
    public var workspaces: [WorkspaceRow]
    public var totals: TasksCounts
}

public struct WorkspaceReport: Codable, Sendable, Equatable {
    public var schemaVersion: Int?
    public var demo: Bool?
    public var ambiguous: [Ambiguity]?
    public var howToConnect: String?
    public var placements: [Placement]?
    public var reason: String?
    public var stale: Bool?
    public var state: String?
    public var truncated: Bool?
}

public struct StatusDomains: Codable, Sendable, Equatable {
    public var agents: AgentsReport
    public var board: BoardReport
    public var leases: LeasesReport
    public var queues: QueuesReport
    public var tasks: TasksReport
    public var workspace: WorkspaceReport?
}

/// `version`, `doctor` and `status` all print core.Report; which fields are present depends on the command.
public struct Report: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var version: String
    public var modules: [Module]
    public var bundled: Bundled?
    public var addons: AddonSummary?
    public var overview: Overview?
    public var domains: StatusDomains?
    public var contract: ContractInfo?
    public var demo: Bool?
}

/// `version --json` `contract`: what the engine promises. `serve` false (or absent) means: spawn per call.
public struct ContractInfo: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var errorCodes: Int?
    public var planDigest: Bool?
    public var serve: Bool?
    public var capabilities: [String]?
}

public struct ConfigShow: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var demo: Bool?
    public var path: String
    public var actor: String?
    public var agentCommand: [String]?
    public var boardUrl: String?
    public var lambeConfig: String?
    public var searchHistory: String?
    public var trackerDir: String?
    /// The folders that hold the user's projects (the all-workspaces view reads the trackers under them).
    public var roots: [String]?
    /// Trackers the all-workspaces view leaves out (absolute paths or folder names).
    public var exclude: [String]?
    /// What the user chose to leave out of the front ends; absent when nothing is hidden. This is the setting in
    /// force: the project file (at the engine's working folder) over the global one.
    public var ui: UISettings?
    /// Which level each set value came from (`global` or `project`), keyed by setting name (`ui.hidden_tabs`).
    public var sources: [String: String]?
    public var projectPath: String?
}

// MARK: - Write envelopes

/// `--dry-run --json` of a single-task or board write.
public struct DryRun: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var dryRun: Bool
    public var argv: [String]
    public var change: [String]
    public var context: [String]?
    public var planDigest: String
    public var steps: [[String]]?
}

public struct BulkDryRunItem: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var change: String
    public var argv: [String]
    public var title: String?
}

public struct BulkSkipped: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var reason: String
}

public struct BulkDryRun: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var dryRun: Bool
    public var op: String
    public var items: [BulkDryRunItem]
    public var planDigest: String
    public var skipped: [BulkSkipped]?
}

public struct WriteResult: Codable, Sendable, Equatable {
    public var id: String
    public var title: String?
    public var status: String?
    public var channel: String?
    public var text: String?
}

public struct Applied: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var applied: Bool
    public var planDigest: String
    public var result: WriteResult
}

public struct BulkItemResult: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var outcome: String
    public var argv: [String]?
    public var detail: String?
}

public struct BulkResult: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var error: ErrorBody?
    public var applied: Int
    public var batchId: String
    public var failed: Int
    public var items: [BulkItemResult]
    public var notRun: Int
    public var op: String
    public var planDigest: String?
    public var skipped: Int
    public var unknown: Int
}

public struct SetupStep: Codable, Sendable, Equatable {
    public var domain: String
    public var message: String
    public var state: String
    public var step: String
    public var command: String?
    public var plan: [String]?
}

public struct SetupStepResult: Codable, Sendable, Equatable {
    public var applied: Bool
    public var step: String
    public var error: String?
    public var message: String?
}

public struct SetupReport: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var demo: Bool?
    public var planDigest: String
    public var steps: [SetupStep]?
    public var results: [SetupStepResult]?
    public var error: ErrorBody?
}

// MARK: - Decoding

public enum Contract {
    /// The highest `schema_version` this client understands.
    public static let supportedSchemaVersion = 1

    public static var decoder: JSONDecoder {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return d
    }

    public static var encoder: JSONEncoder {
        let e = JSONEncoder()
        e.keyEncodingStrategy = .convertToSnakeCase
        return e
    }
}
