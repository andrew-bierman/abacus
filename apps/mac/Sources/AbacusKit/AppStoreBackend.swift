import Foundation

/// In-process, zero-subprocess backend used by Mac App Store sandboxed builds (`-DAPP_STORE`).
/// Never spawns `abacus serve` or invokes `ProcessTransport`/`CLIRunner`; serves clean schema-v1
/// reports so the sandboxed shell launches, renders, and guides users to connect HTTPS/bookmark
/// sources (or demo mode) without requiring any child binary.
public actor AppStoreBackend: AbacusAPI {
    public nonisolated let events: AsyncStream<ServeEvent> = AsyncStream { _ in }
    private let appVersion: String
    private let demo: Bool

    public init(appVersion: String = "0.0.0", demo: Bool = false) {
        self.appVersion = appVersion
        self.demo = demo
    }

    public var mode: EngineMode { .spawn }
    public func start() async {}
    public func shutdown() async {}

    private static let connectHint = "Connect a GitHub repository, remote HTTPS probe, or local task folder in Settings."

    private func decode<T: Decodable>(_ type: T.Type, json: String) throws -> T {
        try Contract.decoder.decode(T.self, from: Data(json.utf8))
    }

    private func escaped(_ s: String) -> String {
        guard let data = try? JSONEncoder().encode(s), let str = String(data: data, encoding: .utf8) else {
            return "\"\""
        }
        return str
    }

    public func version() async throws -> Report {
        try decode(Report.self, json: #"{"schema_version":1,"version":\#(escaped(appVersion)),"modules":[]}"#)
    }

    public func doctor() async throws -> Report {
        try decode(Report.self, json: #"{"schema_version":1,"version":\#(escaped(appVersion)),"demo":\#(demo ? "true" : "false"),"modules":[]}"#)
    }

    public func status() async throws -> Report {
        try decode(Report.self, json: #"{"schema_version":1,"version":\#(escaped(appVersion)),"demo":\#(demo ? "true" : "false"),"modules":[]}"#)
    }

    public func board() async throws -> BoardReport {
        try decode(BoardReport.self, json: #"{"domain":"board","title":"Board","state":"not-connected","how_to_connect":\#(escaped(Self.connectHint))}"#)
    }

    public func leases() async throws -> LeasesReport {
        try decode(LeasesReport.self, json: #"{"domain":"leases","title":"Leases","state":"not-connected","how_to_connect":\#(escaped(Self.connectHint)),"leases":[]}"#)
    }

    public func queues() async throws -> QueuesReport {
        try decode(QueuesReport.self, json: #"{"domain":"queues","title":"Queues","state":"not-connected","how_to_connect":\#(escaped(Self.connectHint))}"#)
    }

    public func agents() async throws -> AgentsReport {
        try decode(AgentsReport.self, json: #"{"domain":"agents","title":"Agents","state":"not-connected","how_to_connect":\#(escaped(Self.connectHint)),"agents":[]}"#)
    }

    public func tasksSummary() async throws -> TasksReport {
        try decode(
            TasksReport.self,
            json: #"{"domain":"tasks","title":"Tasks","state":"not-connected","how_to_connect":\#(escaped(Self.connectHint)),"counts":{"blocked":0,"closed":0,"deferred":0,"in_progress":0,"open":0,"ready":0,"total":0}}"#
        )
    }

    public func taskList(_ q: TaskQuery) async throws -> TaskListReport {
        try decode(
            TaskListReport.self,
            json: #"{"schema_version":1,"domain":"tasks","title":"Task list","state":"not-connected","how_to_connect":\#(escaped(Self.connectHint)),"demo":\#(demo ? "true" : "false"),"matched":0,"preset":\#(escaped(q.preset)),"ready":0,"rows":[],"sort":\#(escaped(q.sort ?? "priority")),"total":0}"#
        )
    }

    public func taskTree(_ q: TaskQuery) async throws -> TaskTreeReport {
        try decode(
            TaskTreeReport.self,
            json: #"{"schema_version":1,"domain":"tasks","title":"Task tree","state":"not-connected","how_to_connect":\#(escaped(Self.connectHint)),"demo":\#(demo ? "true" : "false"),"matched":0,"preset":\#(escaped(q.preset)),"ready":0,"rows":[],"shown":0,"sort":\#(escaped(q.sort ?? "priority")),"total":0}"#
        )
    }

    public func taskBoard(_ q: KanbanQuery) async throws -> KanbanReport {
        try decode(
            KanbanReport.self,
            json: #"{"schema_version":1,"domain":"tasks","title":"Task board","state":"not-connected","how_to_connect":\#(escaped(Self.connectHint)),"demo":\#(demo ? "true" : "false"),"group":\#(escaped(q.group)),"columns":[],"shown":0,"total":0}"#
        )
    }

    public func taskDetail(id: String) async throws -> TaskDetailReport {
        throw AbacusError.tool(code: .notFound, message: "Task \(Sanitize.line(id)) is not available in sandboxed mode until a source is connected.", retryable: false)
    }

    public func taskGraph(_ r: GraphRequest) async throws -> GraphReport {
        try decode(
            GraphReport.self,
            json: #"{"schema_version":1,"domain":"tasks","title":"Task graph","state":"not-connected","how_to_connect":\#(escaped(Self.connectHint)),"mode":\#(escaped(r.id == nil ? "whole" : "focus")),"total":0}"#
        )
    }

    public func taskHistory(id: String, limit: Int?) async throws -> HistoryReport {
        try decode(
            HistoryReport.self,
            json: #"{"schema_version":1,"id":\#(escaped(Sanitize.line(id))),"read_at":"","events":[]}"#
        )
    }

    public func search(_ input: SearchInput, limit: Int?) async throws -> SearchReport {
        try decode(
            SearchReport.self,
            json: #"{"schema_version":1,"query":\#(escaped(input.query)),"total":0,"hits":[]}"#
        )
    }

    public func setupState() async throws -> SetupReport {
        try decode(
            SetupReport.self,
            json: #"{"schema_version":1,"plan_digest":"","steps":[{"step":"workspace","domain":"tasks","state":"needed","message":"Choose a local folder, connect a host, or explore demo data."}]}"#
        )
    }

    public func configShow() async throws -> ConfigShow {
        try decode(ConfigShow.self, json: #"{"schema_version":1,"path":""}"#)
    }

    public func workspaces() async throws -> WorkspacesReport {
        try decode(
            WorkspacesReport.self,
            json: #"{"roots":[],"workspaces":[],"totals":{"blocked":0,"closed":0,"deferred":0,"in_progress":0,"open":0,"ready":0,"total":0}}"#
        )
    }

    public func suggestedWorkspaces() async throws -> WorkspacesReport {
        try await workspaces()
    }

    public func plan(_ change: TaskChange) async throws -> WritePlan {
        throw AbacusError.tool(code: .unsupported, message: "Local write commands are disabled in the sandboxed App Store build.", retryable: false)
    }

    public func apply(_ plan: WritePlan) async -> WriteOutcome {
        .notApplied(.tool(code: .unsupported, message: "Local write commands are disabled in the sandboxed App Store build.", retryable: false))
    }

    public func discard(_ plan: WritePlan) async {}
}
