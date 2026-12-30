import Foundation

/// Filter for GitHub REST repository issue state.
public enum GitHubIssueState: String, Codable, Sendable, Equatable, CaseIterable {
    case open
    case closed
    case all
}

/// Validated `owner/repo` reference for GitHub REST Issues.
public struct GitHubRepoRef: Sendable, Equatable, Hashable {
    public let owner: String
    public let repo: String

    public var slug: String { "\(owner)/\(repo)" }

    public init(owner: String, repo: String) throws {
        let cleanOwner = owner.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanRepo = repo.trimmingCharacters(in: .whitespacesAndNewlines)
        guard Self.isValidSegment(cleanOwner), Self.isValidSegment(cleanRepo) else {
            throw GitHubClientError.invalidRepository("\(owner)/\(repo)")
        }
        self.owner = cleanOwner
        self.repo = cleanRepo
    }

    /// Parses `"owner/repo"`, `"https://github.com/owner/repo[.git]"`, or `"git@github.com:owner/repo[.git]"`.
    public static func parse(_ raw: String) throws -> GitHubRepoRef {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else {
            throw GitHubClientError.invalidRepository(raw)
        }
        if s.hasPrefix("git@github.com:") {
            s = String(s.dropFirst("git@github.com:".count))
        } else if s.hasPrefix("https://") || s.hasPrefix("http://") {
            guard let components = URLComponents(string: s),
                  let host = components.host,
                  host.caseInsensitiveCompare("github.com") == .orderedSame,
                  components.query == nil,
                  components.fragment == nil else {
                throw GitHubClientError.invalidRepository(raw)
            }
            s = components.path
            while s.hasPrefix("/") { s.removeFirst() }
        }
        while s.hasPrefix("/") { s.removeFirst() }
        while s.hasSuffix("/") { s.removeLast() }
        if s.hasSuffix(".git") {
            s = String(s.dropLast(4))
        }
        let parts = s.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 2 else {
            throw GitHubClientError.invalidRepository(raw)
        }
        return try GitHubRepoRef(owner: parts[0], repo: parts[1])
    }

    static func isValidSegment(_ value: String) -> Bool {
        guard !value.isEmpty, value != ".", value != "..", !value.contains("..") else {
            return false
        }
        return value.range(of: #"^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$"#, options: .regularExpression) != nil
    }
}

/// Errors raised by `GitHubRESTClient`, sanitized and safe to display without leaking tokens.
public enum GitHubClientError: Error, Equatable, Sendable {
    case invalidRepository(String)
    case invalidProjectNumber(Int)
    case invalidURL(String)
    case unsafeURL(String)
    case authenticationRequired(String)
    case unauthorized(message: String?)
    case forbidden(message: String?)
    case rateLimited(statusCode: Int, resetAt: Date?, retryAfterSeconds: Int?, isSecondary: Bool, message: String?)
    case notFound(target: String, hasToken: Bool)
    case httpStatus(statusCode: Int, message: String?)
    case graphQLError(type: String?, message: String)
    case responseTooLarge(bytes: Int, limit: Int)
    case malformedResponse(String)
    case transportError(String)

    public var userMessage: String {
        switch self {
        case .invalidRepository(let raw):
            "Invalid GitHub repository \"\(Sanitize.line(raw))\" (expected owner/repo)."
        case .invalidProjectNumber(let n):
            "Invalid GitHub project number \(n)."
        case .invalidURL(let raw):
            "Invalid GitHub API URL \"\(Sanitize.line(raw))\"."
        case .unsafeURL(let raw):
            "GitHub API URL \"\(Sanitize.line(raw))\" must use HTTPS without embedded credentials."
        case .authenticationRequired(let detail):
            Sanitize.line(detail)
        case .unauthorized(let message):
            if let message, !message.isEmpty {
                "GitHub authentication failed (HTTP 401): \(Sanitize.line(message))"
            } else {
                "GitHub authentication failed (HTTP 401): check your personal access token."
            }
        case .forbidden(let message):
            if let message, !message.isEmpty {
                "GitHub access denied (HTTP 403): \(Sanitize.line(message))"
            } else {
                "GitHub access denied (HTTP 403)."
            }
        case .rateLimited(let statusCode, let resetAt, let retryAfterSeconds, let isSecondary, _):
            Self.formatRateLimitMessage(
                statusCode: statusCode,
                resetAt: resetAt,
                retryAfterSeconds: retryAfterSeconds,
                isSecondary: isSecondary
            )
        case .notFound(let target, let hasToken):
            if hasToken {
                "GitHub \(Sanitize.line(target)) not found (HTTP 404)."
            } else {
                "GitHub \(Sanitize.line(target)) not found (HTTP 404; if private, configure a token)."
            }
        case .httpStatus(let statusCode, let message):
            if let message, !message.isEmpty {
                "GitHub API error (HTTP \(statusCode)): \(Sanitize.line(message))"
            } else {
                "GitHub API error (HTTP \(statusCode))."
            }
        case .graphQLError(_, let message):
            "GitHub GraphQL error: \(Sanitize.line(message))"
        case .responseTooLarge(let bytes, let limit):
            "GitHub response exceeded \(limit) bytes (\(bytes) bytes)."
        case .malformedResponse(let detail):
            "GitHub response could not be read: \(Sanitize.line(detail))"
        case .transportError(let detail):
            "Could not reach GitHub: \(Sanitize.line(detail))"
        }
    }

    /// Maps into `AbacusError` so callers wired to `AbacusAPI` surfaces can reuse standard error UI.
    public var asAbacusError: AbacusError {
        switch self {
        case .invalidRepository, .invalidProjectNumber, .invalidURL, .unsafeURL:
            .tool(code: .usage, message: userMessage, retryable: false)
        case .authenticationRequired, .unauthorized, .forbidden:
            .tool(code: .refused, message: userMessage, retryable: false)
        case .rateLimited(_, _, let retryAfterSeconds, _, _):
            .busy(retryAfterMs: retryAfterSeconds.map { max(0, $0) * 1000 })
        case .notFound:
            .tool(code: .notFound, message: userMessage, retryable: false)
        case .httpStatus(let statusCode, _):
            .tool(code: .failed, message: userMessage, retryable: statusCode >= 500)
        case .graphQLError(let type, _):
            if type == "NOT_FOUND" {
                .tool(code: .notFound, message: userMessage, retryable: false)
            } else {
                .tool(code: .failed, message: userMessage, retryable: false)
            }
        case .responseTooLarge(_, let limit):
            .outputTooLarge(limit: limit)
        case .malformedResponse(let detail):
            .malformedOutput(detail)
        case .transportError:
            .tool(code: .notConnected, message: userMessage, retryable: true)
        }
    }

    private static func formatRateLimitMessage(
        statusCode: Int,
        resetAt: Date?,
        retryAfterSeconds: Int?,
        isSecondary: Bool
    ) -> String {
        let kind = isSecondary ? "secondary rate limit exceeded" : "rate limit exceeded"
        var hints: [String] = []
        if let resetAt {
            hints.append("resets at \(GitHubRESTClient.isoTimestamp(resetAt))")
        }
        if let retryAfterSeconds {
            hints.append("retry after \(max(0, retryAfterSeconds))s")
        }
        let suffix = hints.isEmpty ? "" : ", \(hints.joined(separator: ", "))"
        return "GitHub API \(kind) (HTTP \(statusCode)\(suffix))."
    }
}

/// Diagnostics for `GitHubRESTClient`'s per-URL `ETag` / `If-None-Match` cache.
public struct GitHubCacheStats: Sendable, Equatable {
    public let hits: Int
    public let misses: Int
    public let entryCount: Int

    public init(hits: Int, misses: Int, entryCount: Int) {
        self.hits = hits
        self.misses = misses
        self.entryCount = entryCount
    }
}

/// Normalized GitHub Issue or Projects v2 item before projecting into schema-v1 reports.
public struct GitHubIssueItem: Sendable, Equatable, Identifiable {
    public let id: String
    public let title: String
    public let body: String
    public let status: TaskStatus
    public let projectStatus: String?
    public let priority: Int
    public let type: String
    public let assignee: String?
    public let labels: [String]
    public let createdAt: String?
    public let updatedAt: String?
    public let closedAt: String?
    public let closeReason: String?
    public let dependsOn: [String]
    public let workspace: String?
    public let comments: Int

    public init(
        id: String,
        title: String,
        body: String = "",
        status: TaskStatus,
        projectStatus: String? = nil,
        priority: Int = 2,
        type: String = "task",
        assignee: String? = nil,
        labels: [String] = [],
        createdAt: String? = nil,
        updatedAt: String? = nil,
        closedAt: String? = nil,
        closeReason: String? = nil,
        dependsOn: [String] = [],
        workspace: String? = nil,
        comments: Int = 0
    ) {
        self.id = id
        self.title = title
        self.body = body
        self.status = status
        self.projectStatus = projectStatus
        self.priority = priority
        self.type = type
        self.assignee = assignee
        self.labels = labels
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.closedAt = closedAt
        self.closeReason = closeReason
        self.dependsOn = dependsOn
        self.workspace = workspace
        self.comments = comments
    }
}

/// Normalized snapshot fetched from GitHub REST Issues or Projects v2 GraphQL.
public struct GitHubSourceSnapshot: Sendable, Equatable {
    public let tracker: String
    public let root: String
    public let readAt: Date
    public let items: [GitHubIssueItem]
    public let projectStatusOptions: [String]
    public let warnings: [String]

    public init(
        tracker: String,
        root: String,
        readAt: Date,
        items: [GitHubIssueItem],
        projectStatusOptions: [String] = [],
        warnings: [String] = []
    ) {
        self.tracker = tracker
        self.root = root
        self.readAt = readAt
        self.items = items
        self.projectStatusOptions = projectStatusOptions
        self.warnings = warnings
    }

    /// Maps the snapshot into an Abacus schema-v1 `TaskListReport`.
    public func toTaskListReport(query: TaskQuery = TaskQuery()) -> TaskListReport {
        let derived = Self.deriveRows(items: items, now: readAt)
        let totalReady = derived.filter { $0.row.ready == true }.count

        let preset = query.preset.isEmpty ? "open" : query.preset
        var filtered = derived.filter { entry in
            Self.matchesPreset(preset, row: entry.row) && Self.matchesQuery(query.query, row: entry.row)
        }

        let sortKey = (query.sort?.isEmpty == false) ? query.sort! : "priority"
        filtered.sort { lhs, rhs in
            Self.compareRows(lhs, rhs, sortKey: sortKey, reverse: query.reverse)
        }

        let matched = filtered.count
        let sliced: [TaskRow]
        let offset: Int?
        let limit: Int?
        if query.limit > 0 {
            sliced = Array(filtered.prefix(query.limit)).map(\.row)
            offset = 0
            limit = query.limit
        } else {
            sliced = filtered.map(\.row)
            offset = nil
            limit = nil
        }

        return TaskListReport(
            domain: "tasks",
            title: "Task list",
            state: .connected,
            source: "live",
            summary: "\(matched) of \(items.count) tasks",
            reason: warnings.isEmpty ? nil : warnings.joined(separator: "; "),
            howToConnect: nil,
            setup: nil,
            demo: nil,
            schemaVersion: Contract.supportedSchemaVersion,
            depsUnknown: false,
            descending: query.reverse ? true : nil,
            matched: matched,
            offset: offset,
            limit: limit,
            preset: preset,
            query: query.query.isEmpty ? nil : query.query,
            readAt: GitHubRESTClient.isoTimestamp(readAt),
            ready: totalReady,
            rows: sliced,
            sort: sortKey,
            total: items.count,
            tracker: tracker,
            warnings: warnings.isEmpty ? nil : warnings,
            progress: nil
        )
    }

    /// Maps the snapshot into an Abacus schema-v1 `KanbanReport`.
    ///
    /// - `group == "status"` (default): canonical Abacus columns (`open`, `in_progress`, `blocked`,
    ///   `deferred`, `closed` folded unless `query.closed`). For Projects v2 items, each item's
    ///   `Status` field drives its `TaskStatus` and therefore its Kanban column.
    /// - `group == "project_status"`: preserves GitHub Projects v2 `Status` field options/columns
    ///   verbatim (falling back to canonical status titles when an item has no `Status` field).
    /// - `group == "priority"`: groups by `p0`..`p4`.
    /// - `group == "type"`: groups by task type (`bug`, `feature`, `epic`, `chore`, `task`, `none`).
    public func toKanbanReport(query: KanbanQuery = KanbanQuery()) -> KanbanReport {
        let derived = Self.deriveRows(items: items, now: readAt)
        let kept = derived
            .filter { Self.matchesQuery(query.query, row: $0.row) }
            .sorted { Self.compareRows($0, $1, sortKey: "priority", reverse: false) }

        let rawGroup = query.group.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let group: String
        switch rawGroup {
        case "priority", "type", "project_status":
            group = rawGroup
        default:
            group = "status"
        }

        var closedHidden = 0
        var columns: [KanbanColumn] = []

        switch group {
        case "project_status":
            columns = Self.buildProjectStatusColumns(
                kept: kept,
                options: projectStatusOptions,
                showClosed: query.closed,
                closedHidden: &closedHidden
            )
        case "priority":
            var held: [String: [DerivedRow]] = [:]
            for entry in kept {
                if entry.row.status == .closed, !query.closed {
                    closedHidden += 1
                    continue
                }
                let k = "p\(entry.row.priority)"
                held[k, default: []].append(entry)
            }
            for k in held.keys.sorted() {
                columns.append(Self.makeColumn(key: k, title: k.uppercased(), entries: held[k] ?? [], folded: false))
            }
        case "type":
            var held: [String: [DerivedRow]] = [:]
            for entry in kept {
                if entry.row.status == .closed, !query.closed {
                    closedHidden += 1
                    continue
                }
                let k = (entry.row.type?.isEmpty == false) ? entry.row.type! : "none"
                held[k, default: []].append(entry)
            }
            let typeOrder = ["bug", "feature", "task", "epic", "chore"]
            let sortedKeys = held.keys.sorted { a, b in
                Self.typeRank(a, order: typeOrder) < Self.typeRank(b, order: typeOrder)
            }
            for k in sortedKeys {
                columns.append(Self.makeColumn(key: k, title: Sanitize.line(k), entries: held[k] ?? [], folded: false))
            }
        default:
            let baseKeys = ["open", "in_progress", "blocked", "deferred"]
            var held: [String: [DerivedRow]] = [:]
            for entry in kept {
                held[entry.row.status.raw, default: []].append(entry)
            }
            let customKeys = held.keys.filter { !baseKeys.contains($0) && $0 != "closed" }.sorted()
            let allKeys = baseKeys + customKeys + ["closed"]
            for k in allKeys {
                let entries = held[k] ?? []
                let isFoldedClosed = (k == "closed" && !query.closed)
                if isFoldedClosed {
                    closedHidden += entries.count
                }
                columns.append(Self.makeColumn(
                    key: k,
                    title: Self.canonicalStatusTitle(k),
                    entries: entries,
                    folded: isFoldedClosed
                ))
            }
        }

        let shown = columns.reduce(0) { $0 + ($1.cards?.count ?? 0) }
        return KanbanReport(
            domain: "tasks",
            title: "Kanban",
            state: .connected,
            source: "live",
            summary: "\(shown) of \(items.count) tasks",
            reason: warnings.isEmpty ? nil : warnings.joined(separator: "; "),
            howToConnect: nil,
            setup: nil,
            demo: nil,
            schemaVersion: Contract.supportedSchemaVersion,
            columns: columns,
            group: group,
            shown: shown,
            total: items.count,
            closedHidden: closedHidden > 0 ? closedHidden : nil,
            depsUnknown: false,
            query: query.query.isEmpty ? nil : query.query,
            readAt: GitHubRESTClient.isoTimestamp(readAt),
            tracker: tracker,
            warnings: warnings.isEmpty ? nil : warnings
        )
    }

    // MARK: - Derivation & Filtering Helpers

    private struct DerivedRow {
        let item: GitHubIssueItem
        let row: TaskRow
        let createdDate: Date?
        let updatedDate: Date?
    }

    private static func deriveRows(items: [GitHubIssueItem], now: Date) -> [DerivedRow] {
        let statusByID = Dictionary(items.map { ($0.id, $0.status) }, uniquingKeysWith: { first, _ in first })
        var blocksCount: [String: Int] = [:]
        for it in items {
            for dep in it.dependsOn {
                blocksCount[dep, default: 0] += 1
            }
        }

        return items.map { it in
            let activeBlockers = it.dependsOn.filter { depID in
                guard let st = statusByID[depID] else { return false }
                return st != .closed
            }.count
            let isClosed = it.status == .closed
            let isBlocked = !isClosed && activeBlockers > 0
            let isReady = it.status == .open && activeBlockers == 0
            let blocks = blocksCount[it.id] ?? 0

            let createdDate = it.createdAt.flatMap(GitHubRESTClient.parseRFC3339)
            let updatedDate = it.updatedAt.flatMap(GitHubRESTClient.parseRFC3339)
            let age = (updatedDate ?? createdDate).map { Self.formatAge(from: $0, to: now) }

            let row = TaskRow(
                id: it.id,
                title: it.title,
                status: it.status,
                priority: it.priority,
                type: it.type.isEmpty ? nil : it.type,
                assignee: it.assignee,
                labels: it.labels.isEmpty ? nil : it.labels,
                createdAt: it.createdAt,
                updatedAt: it.updatedAt,
                deferUntil: nil,
                age: age,
                blocks: blocks > 0 ? blocks : nil,
                blockedBy: activeBlockers > 0 ? activeBlockers : nil,
                blocked: isBlocked ? true : nil,
                ready: isReady ? true : nil,
                parent: nil,
                childDone: nil,
                childTotal: nil,
                comments: it.comments > 0 ? it.comments : nil,
                heldBy: nil,
                workspace: it.workspace
            )
            return DerivedRow(item: it, row: row, createdDate: createdDate, updatedDate: updatedDate)
        }
    }

    private static func matchesPreset(_ preset: String, row: TaskRow) -> Bool {
        switch preset.lowercased() {
        case "open":
            row.status != .closed
        case "ready":
            row.ready == true
        case "blocked":
            row.blocked == true || row.status == .blocked
        case "closed":
            row.status == .closed
        case "all":
            true
        default:
            row.status != .closed
        }
    }

    private static func matchesQuery(_ query: String, row: TaskRow) -> Bool {
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return true }
        let tokens = trimmed.split(whereSeparator: { $0.isWhitespace }).map { String($0).lowercased() }
        for token in tokens {
            if token.hasPrefix("status:") {
                let want = String(token.dropFirst("status:".count))
                if row.status.raw.lowercased() != want { return false }
                continue
            }
            if token.hasPrefix("label:") {
                let want = String(token.dropFirst("label:".count))
                let hasLabel = (row.labels ?? []).contains { $0.lowercased() == want }
                if !hasLabel { return false }
                continue
            }
            if token.hasPrefix("assignee:") {
                let want = String(token.dropFirst("assignee:".count))
                if (row.assignee ?? "").lowercased() != want { return false }
                continue
            }
            if token.hasPrefix("type:") {
                let want = String(token.dropFirst("type:".count))
                if (row.type ?? "").lowercased() != want { return false }
                continue
            }
            let haystack = [
                row.id,
                row.title,
                row.status.raw,
                "p\(row.priority)",
                row.type ?? "",
                row.assignee ?? "",
                row.workspace ?? "",
                (row.labels ?? []).joined(separator: " "),
            ].joined(separator: " ").lowercased()
            if !haystack.contains(token) {
                return false
            }
        }
        return true
    }

    private static func compareRows(_ a: DerivedRow, _ b: DerivedRow, sortKey: String, reverse: Bool) -> Bool {
        let cmp: Int
        switch sortKey.lowercased() {
        case "updated":
            cmp = compareDates(a.updatedDate, b.updatedDate, descendingByDefault: true)
        case "created":
            cmp = compareDates(a.createdDate, b.createdDate, descendingByDefault: true)
        case "title":
            cmp = compareStrings(a.row.title.lowercased(), b.row.title.lowercased())
        case "status":
            cmp = compareInts(statusRank(a.row.status.raw), statusRank(b.row.status.raw))
        case "type":
            cmp = compareStrings((a.row.type ?? "").lowercased(), (b.row.type ?? "").lowercased())
        case "deps":
            let da = (a.row.blocks ?? 0) + (a.row.blockedBy ?? 0)
            let db = (b.row.blocks ?? 0) + (b.row.blockedBy ?? 0)
            cmp = compareInts(db, da)
        default: // "priority"
            cmp = compareInts(a.row.priority, b.row.priority)
        }
        if cmp != 0 {
            return reverse ? (cmp > 0) : (cmp < 0)
        }
        return a.row.id < b.row.id
    }

    private static func compareInts(_ a: Int, _ b: Int) -> Int {
        a < b ? -1 : (a > b ? 1 : 0)
    }

    private static func compareStrings(_ a: String, _ b: String) -> Int {
        a < b ? -1 : (a > b ? 1 : 0)
    }

    private static func compareDates(_ a: Date?, _ b: Date?, descendingByDefault: Bool) -> Int {
        switch (a, b) {
        case (nil, nil): return 0
        case (nil, _): return 1
        case (_, nil): return -1
        case (let da?, let db?):
            if da == db { return 0 }
            if descendingByDefault {
                return da > db ? -1 : 1
            }
            return da < db ? -1 : 1
        }
    }

    private static func statusRank(_ raw: String) -> Int {
        switch raw {
        case "open": 0
        case "in_progress": 1
        case "blocked": 2
        case "deferred": 3
        case "closed": 4
        default: 5
        }
    }

    private static func typeRank(_ k: String, order: [String]) -> String {
        if let idx = order.firstIndex(of: k) {
            return String(format: "0%02d", idx)
        }
        if k == "none" {
            return "2"
        }
        return "1\(k)"
    }

    private static func canonicalStatusTitle(_ key: String) -> String {
        switch key {
        case "open": "Open"
        case "in_progress": "In progress"
        case "blocked": "Blocked"
        case "deferred": "Deferred"
        case "closed": "Closed"
        default: Sanitize.line(key)
        }
    }

    private static func buildProjectStatusColumns(
        kept: [DerivedRow],
        options: [String],
        showClosed: Bool,
        closedHidden: inout Int
    ) -> [KanbanColumn] {
        var orderedTitles: [String] = []
        var seenLower: Set<String> = []

        func register(_ title: String) {
            let clean = Sanitize.line(title).trimmingCharacters(in: .whitespacesAndNewlines)
            guard !clean.isEmpty else { return }
            let lower = clean.lowercased()
            if seenLower.insert(lower).inserted {
                orderedTitles.append(clean)
            }
        }

        for opt in options {
            register(opt)
        }

        var buckets: [String: [DerivedRow]] = [:]
        for entry in kept {
            let label: String
            if let ps = entry.item.projectStatus?.trimmingCharacters(in: .whitespacesAndNewlines), !ps.isEmpty {
                label = Sanitize.line(ps)
            } else {
                label = canonicalStatusTitle(entry.row.status.raw)
            }
            register(label)
            buckets[label.lowercased(), default: []].append(entry)
        }

        return orderedTitles.map { title in
            let entries = buckets[title.lowercased()] ?? []
            let isClosedColumn = Self.isClosedStatusLabel(title)
                || (!entries.isEmpty && entries.allSatisfy { $0.row.status == .closed })
            let folded = isClosedColumn && !showClosed
            if folded {
                closedHidden += entries.count
            }
            return Self.makeColumn(
                key: Self.columnKey(for: title),
                title: title,
                entries: entries,
                folded: folded
            )
        }
    }

    private static func isClosedStatusLabel(_ title: String) -> Bool {
        switch GitHubRESTClient.normalizeToken(title) {
        case "done", "closed", "completed", "shipped", "merged":
            true
        default:
            false
        }
    }

    private static func columnKey(for title: String) -> String {
        let norm = GitHubRESTClient.normalizeToken(title).replacingOccurrences(of: "-", with: "_")
        let filtered = norm.map { ch -> Character in
            (ch.isASCII && (ch.isLetter || ch.isNumber || ch == "_")) ? ch : "_"
        }
        let collapsed = String(filtered).replacingOccurrences(of: #"_+"#, with: "_", options: .regularExpression)
        let trimmed = collapsed.trimmingCharacters(in: CharacterSet(charactersIn: "_"))
        return trimmed.isEmpty ? "status" : trimmed
    }

    private static func makeColumn(
        key: String,
        title: String,
        entries: [DerivedRow],
        folded: Bool
    ) -> KanbanColumn {
        let p0p1 = entries.filter { $0.row.priority <= 1 }.count
        let blocked = entries.filter { $0.row.blocked == true }.count
        let cards: [KanbanCard] = folded ? [] : entries.map { entry in
            KanbanCard(
                id: entry.row.id,
                title: entry.row.title,
                status: entry.row.status,
                priority: entry.row.priority,
                type: entry.row.type,
                assignee: entry.row.assignee,
                age: entry.row.age,
                blocked: entry.row.blocked,
                blockedBy: entry.row.blockedBy,
                blocks: entry.row.blocks,
                ready: entry.row.ready,
                workspace: entry.row.workspace
            )
        }
        return KanbanColumn(
            key: key,
            title: title,
            count: entries.count,
            cards: cards,
            blocked: blocked > 0 ? blocked : nil,
            p0p1: p0p1 > 0 ? p0p1 : nil,
            folded: folded ? true : nil
        )
    }

    private static func formatAge(from start: Date, to end: Date) -> String {
        let secs = max(0, Int(end.timeIntervalSince(start)))
        if secs < 60 { return "<1m" }
        let mins = secs / 60
        if mins < 60 { return "\(mins)m" }
        let hours = mins / 60
        if hours < 24 { return "\(hours)h" }
        return "\(hours / 24)d"
    }
}

/// Strips `Authorization` on cross-origin redirects and refuses HTTPS->HTTP downgrades.
private final class GitHubRedirectGuardDelegate: NSObject, URLSessionTaskDelegate, Sendable {
    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        guard let nextURL = request.url else {
            completionHandler(nil)
            return
        }
        guard let originalURL = task.originalRequest?.url else {
            var stripped = request
            stripped.setValue(nil, forHTTPHeaderField: "Authorization")
            completionHandler(stripped)
            return
        }
        if GitHubRESTClient.sameOrigin(originalURL, nextURL) {
            completionHandler(request)
            return
        }
        if originalURL.scheme?.lowercased() == "https",
           nextURL.scheme?.lowercased() != "https" {
            completionHandler(nil)
            return
        }
        var sanitized = request
        sanitized.setValue(nil, forHTTPHeaderField: "Authorization")
        completionHandler(sanitized)
    }
}

/// Pure `URLSession` HTTPS client for GitHub Issues (REST) and GitHub Projects v2 (GraphQL).
///
/// Designed for App Store sandboxed macOS, iOS, and iPadOS builds:
/// - Zero subprocesses, zero `gh` binary, zero AppKit/UIKit imports — requires only
///   `com.apple.security.network.client`.
/// - Public repositories work out of the box with zero auth; supplying a token enables
///   private repos, higher rate limits, and Projects v2 GraphQL boards.
/// - Per-URL bounded LRU `ETag` / `If-None-Match` cache serves HTTP `304 Not Modified`
///   directly from memory without burning GitHub API rate-limit quota.
public actor GitHubRESTClient {
    public static let defaultBaseURL = URL(string: "https://api.github.com")!
    public static let defaultMaxPages = 5
    public static let maxAllowedPages = 20
    public static let defaultPerPage = 100
    public static let maxResponseBytes = 16 << 20 // 16 MiB
    public static let apiVersion = "2022-11-28"
    public static let userAgent = "abacus-github-client"

    private struct CachedGET {
        var etag: String
        var body: Data
        var linkHeader: String?
        var lastUsedSeq: UInt64
    }

    private let session: URLSession
    private let ownsSession: Bool
    private let baseURL: URL
    private let allowInsecureHTTP: Bool
    private let maxPages: Int
    private let maxCacheEntries: Int
    private let now: @Sendable () -> Date

    private var cache: [String: CachedGET] = [:]
    private var cacheSeq: UInt64 = 0
    private var cacheHits = 0
    private var cacheMisses = 0

    /// Creates an ephemeral `URLSession` that never persists cookies or responses to disk
    /// and guards cross-origin redirects against leaking `Authorization` headers.
    public static func makeEphemeralSession(
        requestTimeout: TimeInterval = 15,
        resourceTimeout: TimeInterval = 30
    ) -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = requestTimeout
        config.timeoutIntervalForResource = resourceTimeout
        config.waitsForConnectivity = false
        config.httpCookieAcceptPolicy = .never
        config.httpShouldSetCookies = false
        config.urlCache = nil
        return URLSession(configuration: config, delegate: GitHubRedirectGuardDelegate(), delegateQueue: nil)
    }

    public init(
        session: URLSession? = nil,
        baseURL: URL = GitHubRESTClient.defaultBaseURL,
        allowInsecureHTTP: Bool = false,
        maxPages: Int = GitHubRESTClient.defaultMaxPages,
        maxCacheEntries: Int = 256,
        now: @escaping @Sendable () -> Date = Date.init
    ) {
        if let session {
            self.session = session
            self.ownsSession = false
        } else {
            self.session = Self.makeEphemeralSession()
            self.ownsSession = true
        }
        self.baseURL = baseURL
        self.allowInsecureHTTP = allowInsecureHTTP
        self.maxPages = min(Self.maxAllowedPages, max(1, maxPages))
        self.maxCacheEntries = max(1, maxCacheEntries)
        self.now = now
    }

    deinit {
        if ownsSession {
            session.finishTasksAndInvalidate()
        }
    }

    // MARK: - Cache Diagnostics

    public func cacheStats() -> GitHubCacheStats {
        GitHubCacheStats(hits: cacheHits, misses: cacheMisses, entryCount: cache.count)
    }

    public func invalidateCache() {
        cache.removeAll()
    }

    // MARK: - REST Repository Issues

    /// Lists repository issues via `GET /repos/{owner}/{repo}/issues` with `Link` pagination,
    /// PR filtering, ETag reuse, pagination loop guard, and cross-page deduplication.
    public func fetchIssueSnapshot(
        owner: String,
        repo: String,
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> GitHubSourceSnapshot {
        let ref = try GitHubRepoRef(owner: owner, repo: repo)
        return try await fetchIssueSnapshot(ref: ref, state: state, token: token)
    }

    public func fetchIssueSnapshot(
        repoSlug: String,
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> GitHubSourceSnapshot {
        let ref = try GitHubRepoRef.parse(repoSlug)
        return try await fetchIssueSnapshot(ref: ref, state: state, token: token)
    }

    /// Fetches repository issues and maps them into a schema-v1 `TaskListReport`.
    public func fetchTaskList(
        owner: String,
        repo: String,
        query: TaskQuery = TaskQuery(),
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> TaskListReport {
        let snap = try await fetchIssueSnapshot(owner: owner, repo: repo, state: state, token: token)
        return snap.toTaskListReport(query: query)
    }

    public func fetchTaskList(
        repoSlug: String,
        query: TaskQuery = TaskQuery(),
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> TaskListReport {
        let snap = try await fetchIssueSnapshot(repoSlug: repoSlug, state: state, token: token)
        return snap.toTaskListReport(query: query)
    }

    /// Fetches repository issues and maps them into a schema-v1 `KanbanReport`.
    public func fetchKanbanBoard(
        owner: String,
        repo: String,
        query: KanbanQuery = KanbanQuery(),
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> KanbanReport {
        let snap = try await fetchIssueSnapshot(owner: owner, repo: repo, state: state, token: token)
        return snap.toKanbanReport(query: query)
    }

    public func fetchKanbanBoard(
        repoSlug: String,
        query: KanbanQuery = KanbanQuery(),
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> KanbanReport {
        let snap = try await fetchIssueSnapshot(repoSlug: repoSlug, state: state, token: token)
        return snap.toKanbanReport(query: query)
    }

    private func fetchIssueSnapshot(
        ref: GitHubRepoRef,
        state: GitHubIssueState,
        token: String?
    ) async throws -> GitHubSourceSnapshot {
        let validatedBase = try Self.validateBaseURL(baseURL, allowInsecureHTTP: allowInsecureHTTP)
        let cleanToken = token?.trimmingCharacters(in: .whitespacesAndNewlines)
        let activeToken = (cleanToken?.isEmpty == false) ? cleanToken : nil

        var nextURL: URL? = try Self.buildIssuesURL(baseURL: validatedBase, ref: ref, state: state)
        var items: [GitHubIssueItem] = []
        var idxByID: [String: Int] = [:]
        var warnings: [String] = []
        var visited: Set<String> = []
        let decoder = JSONDecoder()

        for page in 1...maxPages {
            guard let currentURL = nextURL else { break }
            visited.insert(currentURL.absoluteString)

            let (data, linkHeader) = try await performCachedGET(
                url: currentURL,
                token: activeToken,
                targetDescription: ref.slug
            )

            let rawIssues: [RESTIssue]
            do {
                rawIssues = try decoder.decode([RESTIssue].self, from: data)
            } catch {
                throw GitHubClientError.malformedResponse("decode issues page \(page): \(error.localizedDescription)")
            }

            for raw in rawIssues {
                if raw.pullRequest != nil {
                    continue // GitHub's /issues endpoint includes pull requests.
                }
                Self.appendOrUpdate(&items, idxByID: &idxByID, item: Self.mapRESTIssue(raw, qualifyRepo: nil))
            }

            if let nextHref = Self.parseNextLink(linkHeader) {
                guard let resolved = URL(string: nextHref, relativeTo: validatedBase)?.absoluteURL,
                      Self.sameOrigin(resolved, validatedBase) else {
                    warnings.append("stopped pagination: Link header pointed outside GitHub API origin")
                    break
                }
                if visited.contains(resolved.absoluteString) {
                    warnings.append(#"stopped pagination: repeated Link rel="next" URL"#)
                    break
                }
                if page == maxPages {
                    warnings.append("truncated after \(maxPages) pages (\(items.count) issues loaded)")
                    break
                }
                nextURL = resolved
            } else {
                nextURL = nil
            }
        }

        return GitHubSourceSnapshot(
            tracker: ref.slug,
            root: "github:\(ref.slug)",
            readAt: now(),
            items: items,
            warnings: warnings
        )
    }

    // MARK: - GitHub Projects v2 (GraphQL)

    /// Lists GitHub Projects v2 items via GraphQL with cursor pagination, automatic
    /// `user` -> `organization` owner fallback, repeated-cursor loop guard, and deduplication.
    public func fetchProjectSnapshot(
        owner: String,
        projectNumber: Int,
        repo: String? = nil,
        token: String
    ) async throws -> GitHubSourceSnapshot {
        let cleanOwner = owner.trimmingCharacters(in: .whitespacesAndNewlines)
        guard GitHubRepoRef.isValidSegment(cleanOwner) else {
            throw GitHubClientError.invalidRepository(owner)
        }
        let cleanRepo = repo?.trimmingCharacters(in: .whitespacesAndNewlines)
        let repoFilter: String?
        if let cleanRepo, !cleanRepo.isEmpty {
            guard GitHubRepoRef.isValidSegment(cleanRepo) else {
                throw GitHubClientError.invalidRepository("\(cleanOwner)/\(cleanRepo)")
            }
            repoFilter = cleanRepo
        } else {
            repoFilter = nil
        }
        guard projectNumber > 0 else {
            throw GitHubClientError.invalidProjectNumber(projectNumber)
        }
        let cleanToken = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanToken.isEmpty else {
            throw GitHubClientError.authenticationRequired(
                "GitHub Projects v2 requires a personal access token (GraphQL API does not allow unauthenticated requests)."
            )
        }

        let validatedBase = try Self.validateBaseURL(baseURL, allowInsecureHTTP: allowInsecureHTTP)
        let targetBase = repoFilter.map { "\(cleanOwner)/\($0) (project #\(projectNumber))" } ?? "\(cleanOwner)/#\(projectNumber)"
        let root = repoFilter.map { "github:\(cleanOwner)/\($0)/project/\(projectNumber)" } ?? "github:\(cleanOwner)/project/\(projectNumber)"

        var ownerKind = "user"
        var projectTitle = ""
        var statusOptions: [String] = []
        var items: [GitHubIssueItem] = []
        var idxByID: [String: Int] = [:]
        var warnings: [String] = []
        var seenCursors: Set<String> = [""]
        var cursor: String? = nil

        for page in 1...maxPages {
            let (project, resolvedKind) = try await fetchProjectPage(
                baseURL: validatedBase,
                owner: cleanOwner,
                projectNumber: projectNumber,
                ownerKind: ownerKind,
                cursor: cursor,
                token: cleanToken,
                targetDescription: targetBase
            )
            ownerKind = resolvedKind

            if projectTitle.isEmpty, let title = project.title, !title.isEmpty {
                projectTitle = Sanitize.line(title)
            }
            if statusOptions.isEmpty, let opts = project.field?.options, !opts.isEmpty {
                statusOptions = opts.compactMap { opt in
                    let clean = Sanitize.line(opt.name).trimmingCharacters(in: .whitespacesAndNewlines)
                    return clean.isEmpty ? nil : clean
                }
            }

            for node in project.items.nodes {
                if node.isArchived == true { continue }
                if let mapped = Self.mapProjectItem(node, owner: cleanOwner, repoFilter: repoFilter) {
                    Self.appendOrUpdate(&items, idxByID: &idxByID, item: mapped)
                }
            }

            let hasNext = project.items.pageInfo.hasNextPage
            let endCursor = project.items.pageInfo.endCursor ?? ""
            if !hasNext || endCursor.isEmpty {
                break
            }
            if seenCursors.contains(endCursor) {
                warnings.append("stopped pagination: repeated GraphQL cursor")
                break
            }
            if page == maxPages {
                warnings.append("truncated after \(maxPages) pages (\(items.count) project items loaded)")
                break
            }
            seenCursors.insert(endCursor)
            cursor = endCursor
        }

        let tracker = projectTitle.isEmpty ? targetBase : "\(targetBase) (\(projectTitle))"
        return GitHubSourceSnapshot(
            tracker: tracker,
            root: root,
            readAt: now(),
            items: items,
            projectStatusOptions: statusOptions,
            warnings: warnings
        )
    }

    /// Fetches Projects v2 items and maps them into a schema-v1 `TaskListReport`.
    public func fetchProjectTaskList(
        owner: String,
        projectNumber: Int,
        repo: String? = nil,
        query: TaskQuery = TaskQuery(),
        token: String
    ) async throws -> TaskListReport {
        let snap = try await fetchProjectSnapshot(owner: owner, projectNumber: projectNumber, repo: repo, token: token)
        return snap.toTaskListReport(query: query)
    }

    /// Fetches Projects v2 items and maps them into a schema-v1 `KanbanReport`.
    public func fetchProjectKanbanBoard(
        owner: String,
        projectNumber: Int,
        repo: String? = nil,
        query: KanbanQuery = KanbanQuery(),
        token: String
    ) async throws -> KanbanReport {
        let snap = try await fetchProjectSnapshot(owner: owner, projectNumber: projectNumber, repo: repo, token: token)
        return snap.toKanbanReport(query: query)
    }

    // MARK: - HTTP Execution & ETag Cache

    private func performCachedGET(
        url: URL,
        token: String?,
        targetDescription: String
    ) async throws -> (Data, String?) {
        let cacheKey = url.absoluteString
        let cached = cache[cacheKey]

        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        applyHeaders(&request, token: token)
        if let cached {
            request.setValue(cached.etag, forHTTPHeaderField: "If-None-Match")
        }

        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            throw GitHubClientError.transportError(error.localizedDescription)
        }

        guard let http = response as? HTTPURLResponse else {
            throw GitHubClientError.malformedResponse("non-HTTP response")
        }

        if http.statusCode == 304 {
            guard var entry = cached else {
                throw GitHubClientError.malformedResponse("HTTP 304 Not Modified without cached entry")
            }
            cacheHits += 1
            cacheSeq &+= 1
            if let freshETag = http.value(forHTTPHeaderField: "ETag")?.trimmingCharacters(in: .whitespacesAndNewlines),
               !freshETag.isEmpty {
                entry.etag = freshETag
            }
            if let freshLink = http.value(forHTTPHeaderField: "Link"), !freshLink.isEmpty {
                entry.linkHeader = freshLink
            }
            entry.lastUsedSeq = cacheSeq
            cache[cacheKey] = entry
            return (entry.body, entry.linkHeader)
        }

        if data.count > Self.maxResponseBytes {
            throw GitHubClientError.responseTooLarge(bytes: data.count, limit: Self.maxResponseBytes)
        }

        guard (200..<300).contains(http.statusCode) else {
            throw mapHTTPError(
                statusCode: http.statusCode,
                response: http,
                body: data,
                targetDescription: targetDescription,
                hasToken: token != nil
            )
        }

        cacheMisses += 1
        let linkHeader = http.value(forHTTPHeaderField: "Link")
        if let etag = http.value(forHTTPHeaderField: "ETag")?.trimmingCharacters(in: .whitespacesAndNewlines),
           !etag.isEmpty {
            storeCacheEntry(key: cacheKey, etag: etag, body: data, linkHeader: linkHeader)
        } else {
            cache.removeValue(forKey: cacheKey)
        }

        return (data, linkHeader)
    }

    private func storeCacheEntry(key: String, etag: String, body: Data, linkHeader: String?) {
        cacheSeq &+= 1
        cache[key] = CachedGET(etag: etag, body: body, linkHeader: linkHeader, lastUsedSeq: cacheSeq)
        while cache.count > maxCacheEntries {
            if let oldestKey = cache.min(by: { $0.value.lastUsedSeq < $1.value.lastUsedSeq })?.key {
                cache.removeValue(forKey: oldestKey)
            } else {
                break
            }
        }
    }

    private func fetchProjectPage(
        baseURL: URL,
        owner: String,
        projectNumber: Int,
        ownerKind: String,
        cursor: String?,
        token: String,
        targetDescription: String
    ) async throws -> (GQLProjectV2, String) {
        let first = try await queryProjectOwner(
            baseURL: baseURL,
            owner: owner,
            projectNumber: projectNumber,
            ownerKind: ownerKind,
            cursor: cursor,
            token: token,
            targetDescription: targetDescription
        )
        if let proj = first.project {
            return (proj, ownerKind)
        }

        if ownerKind == "user", cursor == nil, first.notFoundOwner {
            let orgAttempt = try await queryProjectOwner(
                baseURL: baseURL,
                owner: owner,
                projectNumber: projectNumber,
                ownerKind: "organization",
                cursor: cursor,
                token: token,
                targetDescription: targetDescription
            )
            if let orgProj = orgAttempt.project {
                return (orgProj, "organization")
            }
            if let orgErr = orgAttempt.error {
                throw orgErr
            }
        }

        if let firstErr = first.error {
            throw firstErr
        }
        throw GitHubClientError.notFound(target: targetDescription, hasToken: true)
    }

    private struct GQLQueryOutcome {
        let project: GQLProjectV2?
        let notFoundOwner: Bool
        let error: GitHubClientError?
    }

    private func queryProjectOwner(
        baseURL: URL,
        owner: String,
        projectNumber: Int,
        ownerKind: String,
        cursor: String?,
        token: String,
        targetDescription: String
    ) async throws -> GQLQueryOutcome {
        let endpoint = baseURL.appendingPathComponent("graphql")
        let payload = GQLProjectRequest(
            query: Self.projectV2Query(ownerKind: ownerKind),
            variables: GQLProjectVariables(owner: owner, number: projectNumber, cursor: cursor)
        )
        let encoded: Data
        do {
            encoded = try JSONEncoder().encode(payload)
        } catch {
            throw GitHubClientError.malformedResponse("encode GraphQL request: \(error.localizedDescription)")
        }

        var request = URLRequest(url: endpoint)
        request.httpMethod = "POST"
        request.httpBody = encoded
        applyHeaders(&request, token: token)
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")

        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            throw GitHubClientError.transportError(error.localizedDescription)
        }

        guard let http = response as? HTTPURLResponse else {
            throw GitHubClientError.malformedResponse("non-HTTP GraphQL response")
        }
        if data.count > Self.maxResponseBytes {
            throw GitHubClientError.responseTooLarge(bytes: data.count, limit: Self.maxResponseBytes)
        }
        guard (200..<300).contains(http.statusCode) else {
            throw mapHTTPError(
                statusCode: http.statusCode,
                response: http,
                body: data,
                targetDescription: targetDescription,
                hasToken: true
            )
        }

        let decoded: GQLProjectResponse
        do {
            decoded = try JSONDecoder().decode(GQLProjectResponse.self, from: data)
        } catch {
            throw GitHubClientError.malformedResponse("decode GraphQL response: \(error.localizedDescription)")
        }

        let ownerObj = ownerKind == "organization" ? decoded.data?.organization : decoded.data?.user
        if let project = ownerObj?.projectV2 {
            return GQLQueryOutcome(project: project, notFoundOwner: false, error: nil)
        }

        if let errors = decoded.errors, !errors.isEmpty {
            let allNotFound = errors.allSatisfy { $0.type == "NOT_FOUND" }
            let joined = errors.compactMap { e -> String? in
                let msg = Sanitize.line(e.message ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                return msg.isEmpty ? nil : msg
            }.joined(separator: "; ")
            let err = GitHubClientError.graphQLError(
                type: errors.first?.type,
                message: joined.isEmpty ? "unknown GraphQL error" : joined
            )
            return GQLQueryOutcome(project: nil, notFoundOwner: allNotFound, error: err)
        }

        return GQLQueryOutcome(project: nil, notFoundOwner: true, error: nil)
    }

    private func applyHeaders(_ request: inout URLRequest, token: String?) {
        request.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
        request.setValue(Self.apiVersion, forHTTPHeaderField: "X-GitHub-Api-Version")
        request.setValue(Self.userAgent, forHTTPHeaderField: "User-Agent")
        if let token, !token.isEmpty {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
    }

    private func mapHTTPError(
        statusCode: Int,
        response: HTTPURLResponse,
        body: Data,
        targetDescription: String,
        hasToken: Bool
    ) -> GitHubClientError {
        let rawMsg = (try? JSONDecoder().decode(APIErrorBody.self, from: body))?.message
        let cleanMsg = rawMsg.map { Sanitize.line($0).trimmingCharacters(in: .whitespacesAndNewlines) }
        let msg = (cleanMsg?.isEmpty == false) ? cleanMsg : nil

        switch statusCode {
        case 401:
            return .unauthorized(message: msg)
        case 403, 429:
            let remaining = response.value(forHTTPHeaderField: "X-RateLimit-Remaining")?.trimmingCharacters(in: .whitespacesAndNewlines)
            let isPrimary = remaining == "0"
            let resetAt = response.value(forHTTPHeaderField: "X-RateLimit-Reset")
                .flatMap { TimeInterval($0.trimmingCharacters(in: .whitespacesAndNewlines)) }
                .flatMap { $0 > 0 ? Date(timeIntervalSince1970: $0) : nil }
            let retryAfterSeconds = Self.parseRetryAfterSeconds(
                response.value(forHTTPHeaderField: "Retry-After"),
                now: now()
            )
            let lowerMsg = (msg ?? "").lowercased()
            let isSecondary = retryAfterSeconds != nil || lowerMsg.contains("secondary rate limit")
            if isPrimary || isSecondary || statusCode == 429 || lowerMsg.contains("rate limit") {
                return .rateLimited(
                    statusCode: statusCode,
                    resetAt: resetAt,
                    retryAfterSeconds: retryAfterSeconds,
                    isSecondary: isSecondary && !isPrimary,
                    message: msg
                )
            }
            return .forbidden(message: msg)
        case 404:
            return .notFound(target: targetDescription, hasToken: hasToken)
        default:
            return .httpStatus(statusCode: statusCode, message: msg)
        }
    }

    // MARK: - URL, Link, and Parsing Helpers

    static func validateBaseURL(_ url: URL, allowInsecureHTTP: Bool) throws -> URL {
        guard let components = URLComponents(url: url, resolvingAgainstBaseURL: true),
              let scheme = components.scheme?.lowercased(),
              let host = components.host, !host.isEmpty else {
            throw GitHubClientError.invalidURL(url.absoluteString)
        }
        guard components.user == nil && components.password == nil else {
            throw GitHubClientError.unsafeURL(url.absoluteString)
        }
        switch scheme {
        case "https":
            break
        case "http":
            if !allowInsecureHTTP && !isLoopbackHost(host) {
                throw GitHubClientError.unsafeURL(url.absoluteString)
            }
        default:
            throw GitHubClientError.unsafeURL(url.absoluteString)
        }

        var normalized = components
        normalized.scheme = scheme
        normalized.host = host.lowercased()
        normalized.query = nil
        normalized.fragment = nil
        while normalized.path.hasSuffix("/") {
            normalized.path.removeLast()
        }
        guard let cleanURL = normalized.url else {
            throw GitHubClientError.invalidURL(url.absoluteString)
        }
        return cleanURL
    }

    static func isLoopbackHost(_ host: String) -> Bool {
        let lower = host.lowercased()
        return lower == "localhost" || lower == "127.0.0.1" || lower == "::1" || lower == "[::1]"
    }

    static func sameOrigin(_ a: URL, _ b: URL) -> Bool {
        guard let ca = URLComponents(url: a, resolvingAgainstBaseURL: true),
              let cb = URLComponents(url: b, resolvingAgainstBaseURL: true),
              let sa = ca.scheme?.lowercased(),
              let sb = cb.scheme?.lowercased(),
              let ha = ca.host?.lowercased(),
              let hb = cb.host?.lowercased() else {
            return false
        }
        return sa == sb && ha == hb && effectivePort(scheme: sa, port: ca.port) == effectivePort(scheme: sb, port: cb.port)
    }

    private static func effectivePort(scheme: String, port: Int?) -> Int? {
        if let port { return port }
        switch scheme {
        case "https": return 443
        case "http": return 80
        default: return nil
        }
    }

    private static func buildIssuesURL(baseURL: URL, ref: GitHubRepoRef, state: GitHubIssueState) throws -> URL {
        guard var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: true) else {
            throw GitHubClientError.invalidURL(baseURL.absoluteString)
        }
        let basePath = components.path
        components.path = "\(basePath)/repos/\(ref.owner)/\(ref.repo)/issues"
        components.queryItems = [
            URLQueryItem(name: "direction", value: "desc"),
            URLQueryItem(name: "per_page", value: String(Self.defaultPerPage)),
            URLQueryItem(name: "sort", value: "updated"),
            URLQueryItem(name: "state", value: state.rawValue),
        ]
        guard let url = components.url else {
            throw GitHubClientError.invalidURL(baseURL.absoluteString)
        }
        return url
    }

    /// Parses RFC 8288 `Link` header and extracts the `rel="next"` target URL.
    static func parseNextLink(_ header: String?) -> String? {
        guard let header, !header.isEmpty else { return nil }
        var idx = header.startIndex
        while idx < header.endIndex {
            guard let open = header[idx...].firstIndex(of: "<") else { break }
            let afterOpen = header.index(after: open)
            guard let close = header[afterOpen...].firstIndex(of: ">") else { break }
            let href = String(header[afterOpen..<close])
            let afterClose = header.index(after: close)

            let nextComma = header[afterClose...].firstIndex(of: ",") ?? header.endIndex
            let paramsSlice = header[afterClose..<nextComma]
            for rawParam in paramsSlice.split(separator: ";") {
                let param = rawParam.trimmingCharacters(in: .whitespacesAndNewlines)
                if param == #"rel="next""# || param == "rel=next" {
                    return href.isEmpty ? nil : href
                }
            }
            idx = nextComma < header.endIndex ? header.index(after: nextComma) : header.endIndex
        }
        return nil
    }

    static func parseRetryAfterSeconds(_ raw: String?, now: Date) -> Int? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        if let secs = Int(trimmed) {
            return max(0, secs)
        }
        let formats = [
            "EEE, dd MMM yyyy HH:mm:ss zzz",
            "EEEE, dd-MMM-yy HH:mm:ss zzz",
            "EEE MMM d HH:mm:ss yyyy",
        ]
        for fmt in formats {
            let df = DateFormatter()
            df.locale = Locale(identifier: "en_US_POSIX")
            df.timeZone = TimeZone(secondsFromGMT: 0)
            df.dateFormat = fmt
            if let date = df.date(from: trimmed) {
                return max(0, Int(date.timeIntervalSince(now).rounded()))
            }
        }
        return nil
    }

    static func parseRFC3339(_ raw: String) -> Date? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = trimmed.contains(".")
            ? [.withInternetDateTime, .withFractionalSeconds]
            : [.withInternetDateTime]
        return formatter.date(from: trimmed)
    }

    static func isoTimestamp(_ date: Date) -> String {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime]
        formatter.timeZone = TimeZone(secondsFromGMT: 0)
        return formatter.string(from: date)
    }

    // MARK: - Mapping Helpers

    private static func appendOrUpdate(
        _ items: inout [GitHubIssueItem],
        idxByID: inout [String: Int],
        item: GitHubIssueItem
    ) {
        if let existingIdx = idxByID[item.id] {
            let existingDate = items[existingIdx].updatedAt.flatMap(parseRFC3339) ?? .distantPast
            let newDate = item.updatedAt.flatMap(parseRFC3339) ?? .distantPast
            if newDate > existingDate {
                items[existingIdx] = item
            }
            return
        }
        idxByID[item.id] = items.count
        items.append(item)
    }

    private static func mapRESTIssue(_ raw: RESTIssue, qualifyRepo: String?) -> GitHubIssueItem {
        let baseID = "#\(raw.number)"
        let id = (qualifyRepo?.isEmpty == false) ? "\(qualifyRepo!)\(baseID)" : baseID
        let labels = normalizeLabels(raw.labels ?? [])

        var assignee: String?
        if let login = raw.assignee?.login, !login.isEmpty {
            assignee = Sanitize.line(login)
        } else if let firstLogin = raw.assignees?.first?.login, !firstLogin.isEmpty {
            assignee = Sanitize.line(firstLogin)
        }

        let explicitType = raw.type?.name.flatMap(normalizeType)
        let issueType = explicitType ?? mapTypeFromLabels(labels)
        let status = mapStatusFromREST(state: raw.state, labels: labels)
        let closeReason = (status == .closed && raw.stateReason?.isEmpty == false)
            ? raw.stateReason.map { Sanitize.line($0) }
            : nil
        let body = Sanitize.text(raw.body ?? "", multiline: true)

        return GitHubIssueItem(
            id: id,
            title: Sanitize.line(raw.title),
            body: body,
            status: status,
            projectStatus: nil,
            priority: mapPriorityFromLabels(labels),
            type: issueType,
            assignee: assignee,
            labels: labels,
            createdAt: raw.createdAt,
            updatedAt: raw.updatedAt,
            closedAt: raw.closedAt,
            closeReason: closeReason,
            dependsOn: parseDepsFromBody(body, defaultRepo: qualifyRepo),
            workspace: nil,
            comments: raw.comments ?? 0
        )
    }

    private static func mapProjectItem(
        _ item: GQLProjectItem,
        owner: String,
        repoFilter: String?
    ) -> GitHubIssueItem? {
        guard let content = item.content else { return nil }

        var statusField: String?
        for fv in item.fieldValues?.nodes ?? [] {
            let fieldName = fv.field?.name?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if fieldName.caseInsensitiveCompare("Status") == .orderedSame,
               let val = fv.name?.trimmingCharacters(in: .whitespacesAndNewlines), !val.isEmpty {
                statusField = Sanitize.line(val)
                break
            }
        }

        switch content.typeName {
        case "Issue":
            guard let number = content.number else { return nil }
            let repoName = Sanitize.line(content.repository?.nameWithOwner ?? "")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            if let repoFilter {
                let wantRepo = "\(owner)/\(repoFilter)"
                guard repoName.caseInsensitiveCompare(wantRepo) == .orderedSame else {
                    return nil
                }
            }
            let qualifyRepo: String?
            if let repoFilter, repoName.caseInsensitiveCompare("\(owner)/\(repoFilter)") == .orderedSame {
                qualifyRepo = nil
            } else {
                qualifyRepo = repoName.isEmpty ? nil : repoName
            }

            let labels = normalizeLabels(content.labels?.nodes ?? [])
            let assignee = content.assignees?.nodes?.first?.login.flatMap { login -> String? in
                let clean = Sanitize.line(login)
                return clean.isEmpty ? nil : clean
            }
            let explicitType = content.issueType?.name.flatMap(normalizeType)
            let issueType = explicitType ?? mapTypeFromLabels(labels)
            let id = qualifyRepo.map { "\($0)#\(number)" } ?? "#\(number)"
            let status = mapProjectStatus(statusField: statusField, issueState: content.state ?? "OPEN", labels: labels)
            let closeReason = (status == .closed && content.stateReason?.isEmpty == false)
                ? content.stateReason.map { Sanitize.line($0) }
                : nil
            let updatedAt = latestTimestamp(content.updatedAt, item.updatedAt)
            let body = Sanitize.text(content.body ?? "", multiline: true)

            return GitHubIssueItem(
                id: id,
                title: Sanitize.line(content.title ?? ""),
                body: body,
                status: status,
                projectStatus: statusField,
                priority: mapPriorityFromLabels(labels),
                type: issueType,
                assignee: assignee,
                labels: labels,
                createdAt: content.createdAt,
                updatedAt: updatedAt,
                closedAt: content.closedAt,
                closeReason: closeReason,
                dependsOn: parseDepsFromBody(body, defaultRepo: qualifyRepo),
                workspace: repoName.isEmpty ? nil : repoName,
                comments: content.comments?.totalCount ?? 0
            )

        case "DraftIssue":
            if repoFilter != nil {
                return nil // Drafts are not bound to a specific repository filter.
            }
            let rawID = (content.id?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
                ?? (item.id?.trimmingCharacters(in: .whitespacesAndNewlines))
                ?? ""
            let draftID = Sanitize.line(rawID)
            guard !draftID.isEmpty else { return nil }
            let updatedAt = latestTimestamp(content.updatedAt, item.updatedAt)
            return GitHubIssueItem(
                id: "draft:\(draftID)",
                title: Sanitize.line(content.title ?? ""),
                body: Sanitize.text(content.body ?? "", multiline: true),
                status: mapProjectStatus(statusField: statusField, issueState: "open", labels: []),
                projectStatus: statusField,
                priority: 2,
                type: "task",
                assignee: nil,
                labels: [],
                createdAt: content.createdAt,
                updatedAt: updatedAt,
                closedAt: nil,
                closeReason: nil,
                dependsOn: [],
                workspace: nil,
                comments: 0
            )

        default:
            // Skip PullRequest and redacted items.
            return nil
        }
    }

    private static func latestTimestamp(_ a: String?, _ b: String?) -> String? {
        switch (a, b) {
        case (nil, nil): return nil
        case (let sa?, nil): return sa
        case (nil, let sb?): return sb
        case (let sa?, let sb?):
            guard let da = parseRFC3339(sa), let db = parseRFC3339(sb) else {
                return sa.isEmpty ? sb : sa
            }
            return db > da ? sb : sa
        }
    }

    static func normalizeToken(_ s: String) -> String {
        s.trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
            .replacingOccurrences(of: " ", with: "-")
    }

    static func normalizeLabels(_ raw: [RESTLabel]) -> [String] {
        var seen: Set<String> = []
        var out: [String] = []
        for l in raw {
            let name = Sanitize.line(l.name).trimmingCharacters(in: .whitespacesAndNewlines)
            guard !name.isEmpty, seen.insert(name).inserted else { continue }
            out.append(name)
        }
        return out.sorted()
    }

    static func mapStatusFromREST(state: String, labels: [String]) -> TaskStatus {
        if state.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "closed" {
            return .closed
        }
        for label in labels {
            switch normalizeToken(label) {
            case "blocked", "status:blocked", "needs-human", "needs_human", "needshuman", "waiting":
                return .blocked
            default:
                continue
            }
        }
        for label in labels {
            switch normalizeToken(label) {
            case "in-progress", "in_progress", "inprogress", "status:in-progress", "status:in_progress", "wip", "in-review", "in_review":
                return .inProgress
            default:
                continue
            }
        }
        for label in labels {
            switch normalizeToken(label) {
            case "deferred", "status:deferred", "backlog", "icebox", "someday", "on-hold", "on_hold":
                return .deferred
            default:
                continue
            }
        }
        return .open
    }

    static func mapProjectStatus(statusField: String?, issueState: String, labels: [String]) -> TaskStatus {
        if issueState.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "closed" {
            return .closed
        }
        if let statusField {
            switch normalizeToken(statusField) {
            case "done", "closed", "completed", "shipped", "merged":
                return .closed
            case "blocked", "needs-human", "needs_human", "needshuman", "stuck", "waiting":
                return .blocked
            case "in-progress", "in_progress", "inprogress", "in-review", "in_review", "active", "doing", "wip":
                return .inProgress
            case "deferred", "backlog", "icebox", "someday", "later", "on-hold", "on_hold":
                return .deferred
            case "todo", "to-do", "to_do", "ready", "open", "triage":
                return .open
            default:
                break
            }
        }
        return mapStatusFromREST(state: issueState, labels: labels)
    }

    static func mapPriorityFromLabels(_ labels: [String]) -> Int {
        var best = 2
        var found = false
        for label in labels {
            let p: Int?
            switch normalizeToken(label) {
            case "p0", "priority:0", "priority:p0", "priority/p0", "priority:critical", "critical", "urgent", "sev0":
                p = 0
            case "p1", "priority:1", "priority:p1", "priority/p1", "priority:high", "high", "sev1":
                p = 1
            case "p2", "priority:2", "priority:p2", "priority/p2", "priority:medium", "medium", "normal", "sev2":
                p = 2
            case "p3", "priority:3", "priority:p3", "priority/p3", "priority:low", "low", "sev3":
                p = 3
            case "p4", "priority:4", "priority:p4", "priority/p4", "trivial", "minor":
                p = 4
            default:
                p = nil
            }
            if let p, (!found || p < best) {
                best = p
                found = true
            }
        }
        return best
    }

    static func mapTypeFromLabels(_ labels: [String]) -> String {
        for label in labels {
            if let t = normalizeType(label) {
                return t
            }
        }
        return "task"
    }

    static func normalizeType(_ raw: String) -> String? {
        switch normalizeToken(raw) {
        case "bug", "defect", "regression", "type:bug":
            "bug"
        case "feature", "enhancement", "type:feature":
            "feature"
        case "epic", "initiative", "type:epic":
            "epic"
        case "chore", "maintenance", "tech-debt", "docs", "documentation", "ci", "type:chore":
            "chore"
        case "task", "type:task":
            "task"
        default:
            nil
        }
    }

    static func parseDepsFromBody(_ body: String, defaultRepo: String?) -> [String] {
        let pattern = #"\b(?:blocked\s+by|depends\s+on|requires)\s+(?:([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+))?#([1-9][0-9]*)\b"#
        guard let regex = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive, .anchorsMatchLines]) else {
            return []
        }
        let nsBody = body as NSString
        let matches = regex.matches(in: body, range: NSRange(location: 0, length: nsBody.length))
        var seen: Set<String> = []
        var deps: [String] = []
        for m in matches {
            guard m.numberOfRanges >= 3 else { continue }
            let repoRange = m.range(at: 1)
            let numRange = m.range(at: 2)
            guard numRange.location != NSNotFound else { continue }
            let num = nsBody.substring(with: numRange)
            let ref: String
            if repoRange.location != NSNotFound {
                ref = "\(nsBody.substring(with: repoRange))#\(num)"
            } else if let defaultRepo, !defaultRepo.isEmpty {
                ref = "\(defaultRepo)#\(num)"
            } else {
                ref = "#\(num)"
            }
            if seen.insert(ref).inserted {
                deps.append(ref)
            }
        }
        return deps
    }

    private static func projectV2Query(ownerKind: String) -> String {
        """
        query($owner: String!, $number: Int!, $cursor: String) {
          \(ownerKind)(login: $owner) {
            projectV2(number: $number) {
              title
              field(name: "Status") {
                ... on ProjectV2SingleSelectField {
                  options {
                    id
                    name
                  }
                }
              }
              items(first: 100, after: $cursor) {
                pageInfo {
                  hasNextPage
                  endCursor
                }
                nodes {
                  id
                  isArchived
                  updatedAt
                  fieldValues(first: 20) {
                    nodes {
                      ... on ProjectV2ItemFieldSingleSelectValue {
                        name
                        field {
                          ... on ProjectV2SingleSelectField {
                            name
                          }
                        }
                      }
                    }
                  }
                  content {
                    __typename
                    ... on Issue {
                      number
                      title
                      body
                      state
                      stateReason
                      createdAt
                      updatedAt
                      closedAt
                      comments { totalCount }
                      repository { nameWithOwner }
                      assignees(first: 1) { nodes { login } }
                      labels(first: 20) { nodes { name } }
                      issueType { name }
                    }
                    ... on DraftIssue {
                      id
                      title
                      body
                      createdAt
                      updatedAt
                    }
                  }
                }
              }
            }
          }
        }
        """
    }
}

// MARK: - Wire Models

private struct APIErrorBody: Decodable {
    let message: String?
}

struct RESTLabel: Decodable {
    let name: String
}

private struct RESTUser: Decodable {
    let login: String
}

private struct RESTIssueType: Decodable {
    let name: String?
}

private struct RESTPullRequestStub: Decodable {}

private struct RESTIssue: Decodable {
    let number: Int
    let title: String
    let body: String?
    let state: String
    let stateReason: String?
    let assignee: RESTUser?
    let assignees: [RESTUser]?
    let labels: [RESTLabel]?
    let type: RESTIssueType?
    let comments: Int?
    let createdAt: String?
    let updatedAt: String?
    let closedAt: String?
    let pullRequest: RESTPullRequestStub?

    enum CodingKeys: String, CodingKey {
        case number, title, body, state, assignee, assignees, labels, type, comments
        case stateReason = "state_reason"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case closedAt = "closed_at"
        case pullRequest = "pull_request"
    }
}

private struct GQLProjectRequest: Encodable {
    let query: String
    let variables: GQLProjectVariables
}

private struct GQLProjectVariables: Encodable {
    let owner: String
    let number: Int
    let cursor: String?

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(owner, forKey: .owner)
        try container.encode(number, forKey: .number)
        if let cursor {
            try container.encode(cursor, forKey: .cursor)
        } else {
            try container.encodeNil(forKey: .cursor)
        }
    }

    enum CodingKeys: String, CodingKey {
        case owner, number, cursor
    }
}

private struct GQLError: Decodable {
    let type: String?
    let message: String?
}

private struct GQLProjectResponse: Decodable {
    let data: GQLProjectData?
    let errors: [GQLError]?
}

private struct GQLProjectData: Decodable {
    let user: GQLProjectOwner?
    let organization: GQLProjectOwner?
}

private struct GQLProjectOwner: Decodable {
    let projectV2: GQLProjectV2?
}

private struct GQLProjectV2: Decodable {
    let title: String?
    let field: GQLStatusFieldConfig?
    let items: GQLProjectItems
}

private struct GQLStatusFieldConfig: Decodable {
    let options: [GQLStatusOption]?
}

private struct GQLStatusOption: Decodable {
    let id: String?
    let name: String
}

private struct GQLProjectItems: Decodable {
    let pageInfo: GQLPageInfo
    let nodes: [GQLProjectItem]
}

private struct GQLPageInfo: Decodable {
    let hasNextPage: Bool
    let endCursor: String?
}

private struct GQLProjectItem: Decodable {
    let id: String?
    let isArchived: Bool?
    let updatedAt: String?
    let fieldValues: GQLFieldValues?
    let content: GQLItemContent?
}

private struct GQLFieldValues: Decodable {
    let nodes: [GQLFieldValueNode]
}

private struct GQLFieldValueNode: Decodable {
    let name: String?
    let field: GQLFieldName?
}

private struct GQLFieldName: Decodable {
    let name: String?
}

private struct GQLItemContent: Decodable {
    let typeName: String?
    let id: String?
    let number: Int?
    let title: String?
    let body: String?
    let state: String?
    let stateReason: String?
    let createdAt: String?
    let updatedAt: String?
    let closedAt: String?
    let comments: GQLCount?
    let repository: GQLRepository?
    let assignees: GQLUsersConnection?
    let labels: GQLLabelsConnection?
    let issueType: RESTIssueType?

    enum CodingKeys: String, CodingKey {
        case typeName = "__typename"
        case id, number, title, body, state, stateReason, createdAt, updatedAt, closedAt
        case comments, repository, assignees, labels, issueType
    }
}

private struct GQLCount: Decodable {
    let totalCount: Int
}

private struct GQLRepository: Decodable {
    let nameWithOwner: String
}

private struct GQLUsersConnection: Decodable {
    let nodes: [RESTUser]?
}

private struct GQLLabelsConnection: Decodable {
    let nodes: [RESTLabel]?
}
