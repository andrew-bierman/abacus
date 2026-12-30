import Foundation

/// How local tasks were discovered inside a user-selected folder or file.
public enum LocalTasksKind: String, Codable, Sendable, Equatable {
    case ticketsDir = "tickets-dir"
    case tasksDir = "tasks-dir"
    case jsonFile = "json-file"
    case jsonlFile = "jsonl-file"
    case markdownFile = "markdown-file"
}

/// One normalized task parsed from a local `.tickets/` file, `tasks.json`, `tasks.jsonl`,
/// Markdown checklist (`TASKS.md` / `TODO.md`), plain HTTP `abacus.tasks.v1` probe, or GitHub Issue.
public struct LocalTaskItem: Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String
    public var description: String?
    public var design: String?
    public var notes: String?
    public var acceptance: String?
    public var status: TaskStatus
    public var priority: Int
    public var type: String
    public var assignee: String?
    public var labels: [String]
    public var dependsOn: [String]
    public var parent: String?
    public var createdAt: Date
    public var updatedAt: Date
    public var closedAt: Date?
    public var deferUntil: Date?
    public var closeReason: String?
    public var workspace: String
    public var sourcePath: String

    public init(
        id: String,
        title: String,
        description: String? = nil,
        design: String? = nil,
        notes: String? = nil,
        acceptance: String? = nil,
        status: TaskStatus = .open,
        priority: Int = 2,
        type: String = "task",
        assignee: String? = nil,
        labels: [String] = [],
        dependsOn: [String] = [],
        parent: String? = nil,
        createdAt: Date = Date(),
        updatedAt: Date = Date(),
        closedAt: Date? = nil,
        deferUntil: Date? = nil,
        closeReason: String? = nil,
        workspace: String = "",
        sourcePath: String = ""
    ) {
        self.id = id
        self.title = title
        self.description = description
        self.design = design
        self.notes = notes
        self.acceptance = acceptance
        self.status = status
        self.priority = LocalTasksReader.clampPriority(priority)
        self.type = type
        self.assignee = assignee
        self.labels = labels
        self.dependsOn = dependsOn
        self.parent = parent
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.closedAt = closedAt
        self.deferUntil = deferUntil
        self.closeReason = closeReason
        self.workspace = workspace
        self.sourcePath = sourcePath
    }
}

/// Discovery metadata returned by `LocalTasksReader.discover(at:)`.
public struct LocalTaskDiscovery: Sendable, Equatable {
    public var root: URL
    public var name: String
    public var kind: LocalTasksKind
    public var files: [URL]

    public init(root: URL, name: String, kind: LocalTasksKind, files: [URL]) {
        self.root = root
        self.name = name
        self.kind = kind
        self.files = files
    }
}

/// Result of reading one local task folder or security-scoped bookmark.
public struct LocalTaskFolderSnapshot: Sendable, Equatable {
    public var name: String
    public var path: String
    public var kind: LocalTasksKind?
    public var items: [LocalTaskItem]
    public var warnings: [String]
    public var error: String?
    public var readAt: Date

    public init(
        name: String,
        path: String,
        kind: LocalTasksKind? = nil,
        items: [LocalTaskItem] = [],
        warnings: [String] = [],
        error: String? = nil,
        readAt: Date = Date()
    ) {
        self.name = name
        self.path = path
        self.kind = kind
        self.items = items
        self.warnings = warnings
        self.error = error
        self.readAt = readAt
    }
}

/// Pure-Swift, zero-subprocess, App Sandbox–safe reader for local `.tickets/`, `tasks.json`,
/// `tasks.jsonl`, and Markdown checklist task folders (`TASKS.md` / `TODO.md`), matching Gos
