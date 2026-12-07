import Foundation

// Models of the typed reports behind the Kanban, tree, graph, history and search screens
// (docs/schema/v1: tasks-board, tasks-tree, tasks-graph, tasks-history, search). Same rules as Models.swift.

// MARK: - Kanban (tasks.board)

public struct KanbanCard: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String
    public var status: TaskStatus
    public var priority: Int
    public var type: String?
    public var assignee: String?
    public var age: String?
    public var blocked: Bool?
    public var blockedBy: Int?
    public var blocks: Int?
    public var ready: Bool?
    public var workspace: String?
}

public struct KanbanColumn: Codable, Sendable, Equatable, Identifiable {
    public var key: String
    public var title: String
    public var count: Int
    public var cards: [KanbanCard]?
    public var blocked: Int?
    public var p0p1: Int?
    public var folded: Bool?
    public var id: String { key }
}

public struct KanbanReport: Codable, Sendable, Equatable {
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
    public var columns: [KanbanColumn]?
    public var group: String
    public var shown: Int
    public var total: Int
    public var closedHidden: Int?
    public var depsUnknown: Bool?
    public var query: String?
    public var readAt: String?
    public var tracker: String?
    public var warnings: [String]?
}

// MARK: - Tree (tasks.tree)

public struct TaskTreeRow: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String
    public var status: TaskStatus
    public var priority: Int
    public var depth: Int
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
    public var context: Bool?
    public var workspace: String?
    public var folded: Bool?
    public var hasChildren: Bool?
    public var hidden: Int?
}

public struct TaskTreeReport: Codable, Sendable, Equatable {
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
    public var rows: [TaskTreeRow]?
    public var matched: Int
    public var preset: String
    public var ready: Int
    public var shown: Int
    public var sort: String
    public var total: Int
    public var descending: Bool?
    public var folded: Int?
    public var foldsPaused: Bool?
    public var orphans: Int?
    public var parentCycles: [String]?
    public var query: String?
    public var readAt: String?
    public var tracker: String?
    public var warnings: [String]?
}

// MARK: - Graph (tasks.graph)

public struct GraphNode: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String
    public var status: TaskStatus
    public var priority: Int
    public var layer: Int
    public var order: Int
    public var blocked: Bool?
    public var blockedBy: Int?
    public var blocks: Int?
    public var bottleneck: Bool?
    public var focus: Bool?
    public var inCycle: Bool?
    public var missing: [String]?
    public var onChain: Bool?
    public var ready: Bool?
    public var selfDependency: Bool?
}

public struct GraphEdge: Codable, Sendable, Equatable, Hashable {
    public var from: String
    public var to: String
    public var drawn: Bool
}

public struct GraphLayerInfo: Codable, Sendable, Equatable {
    public var layer: Int
    public var nodes: [String]?
    public var more: Int?
}

public struct GraphOutlineRow: Codable, Sendable, Equatable {
    public var depth: Int
    public var side: String
    public var id: String?
    public var more: Int?
    public var node: GraphNode?
    public var `repeat`: Bool?
}

public struct GraphReport: Codable, Sendable, Equatable {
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
    public var mode: String
    public var nodes: [GraphNode]?
    public var total: Int
    public var edges: [GraphEdge]?
    public var layers: [GraphLayerInfo]?
    public var outline: [GraphOutlineRow]?
    public var chain: [String]?
    public var components: Int?
    public var crossLinks: Int?
    public var cycles: [[String]?]?
    public var depth: Int?
    public var focus: String?
    public var hidden: Int?
    public var isolated: Int?
    public var marksSource: String?
    public var openBlockers: Int?
    public var selfDependencies: [String]?
    public var unblocks: Int?
}

// MARK: - History (tasks.history)

public struct HistoryEvent: Codable, Sendable, Equatable {
    public var at: String
    public var kind: String
    public var actor: String?
    public var detail: String?
}

public struct HistoryReport: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var demo: Bool?
    public var id: String
    public var readAt: String
    public var events: [HistoryEvent]?
    public var truncated: Bool?
}

// MARK: - Search

public struct SearchDomainInfo: Codable, Sendable, Equatable, Identifiable {
    public var domain: String
    public var title: String
    public var state: String
    public var docs: Int
    public var age: String?
    public var readAt: String?
    public var reason: String?
    public var stale: Bool?
    public var id: String { domain }
}

public struct SearchResult: Codable, Sendable, Equatable, Identifiable {
    public var domain: String
    public var id: String
    public var kind: String
    public var label: String
    public var rank: Int
    public var title: String
    public var age: String?
    public var matched: [String]?
    public var meta: String?
    public var snippet: String?
    public var stale: Bool?
    public var status: String?
    public var target: String?
    /// Results of different domains can share an id; this is unique within a report.
    public var key: String { "\(domain):\(kind):\(id)" }
}

public struct SearchGroup: Codable, Sendable, Equatable, Identifiable {
    public var domain: String
    public var title: String
    public var total: Int
    public var results: [SearchResult]?
    public var truncated: Int?
    public var id: String { domain }
}

public struct SearchReport: Codable, Sendable, Equatable {
    public var schemaVersion: Int
    public var demo: Bool?
    public var query: String
    public var total: Int
    public var domains: [SearchDomainInfo]?
    public var groups: [SearchGroup]?
}

/// What the toolbar field sends: `in:tasks in:board text` becomes domains + query. Only the five known
/// domains are lifted out; any other `in:x` stays in the text for core to judge.
public struct SearchInput: Sendable, Equatable {
    public static let domains = ["tasks", "board", "leases", "queues", "agents"]
    public var query: String
    public var domains: [String]

    public init(parsing text: String) {
        var words: [String] = [], ds: [String] = []
        for w in text.split(whereSeparator: { $0.isWhitespace }).map(String.init) {
            if w.lowercased().hasPrefix("in:"), Self.domains.contains(String(w.dropFirst(3)).lowercased()) {
                let d = String(w.dropFirst(3)).lowercased()
                if !ds.contains(d) { ds.append(d) }
            } else { words.append(w) }
        }
        query = words.joined(separator: " ")
        domains = ds
    }
}
