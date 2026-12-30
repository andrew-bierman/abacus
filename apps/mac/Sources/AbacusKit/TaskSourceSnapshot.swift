import Foundation

/// One task from an in-app source (GitHub Issues/Projects, local files) before projecting into schema-v1 reports.
public struct SourceTaskItem: Sendable, Equatable, Identifiable {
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
    public let deferUntil: String?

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
        comments: Int = 0,
        deferUntil: String? = nil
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
        self.deferUntil = deferUntil
    }
}

/// Normalized snapshot read from an in-app task source.
public struct TaskSourceSnapshot: Sendable, Equatable {
    public let tracker: String
    public let root: String
    public let readAt: Date
    public let items: [SourceTaskItem]
    public let projectStatusOptions: [String]
    public let warnings: [String]

    public init(
        tracker: String,
        root: String,
        readAt: Date,
        items: [SourceTaskItem],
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
        let parsedQuery = ParsedQuery(query.query)
        var filtered = derived.filter { entry in
            Self.matchesPreset(preset, row: entry.row) && parsedQuery.matches(entry.row)
        }

        let sortKey = (query.sort?.isEmpty == false) ? query.sort! : "priority"
        filtered = Self.sortedRows(filtered, sortKey: sortKey, reverse: query.reverse)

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
            readAt: TaskSourceSnapshot.isoTimestamp(readAt),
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
        let parsedQuery = ParsedQuery(query.query)
        let kept = Self.sortedRows(
            derived.filter { parsedQuery.matches($0.row) },
            sortKey: "priority",
            reverse: false
        )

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
            readAt: TaskSourceSnapshot.isoTimestamp(readAt),
            tracker: tracker,
            warnings: warnings.isEmpty ? nil : warnings
        )
    }

    // MARK: - Derivation & Filtering Helpers

    private struct DerivedRow {
        let item: SourceTaskItem
        let row: TaskRow
        let createdDate: Date?
        let updatedDate: Date?
    }

    private static func deriveRows(items: [SourceTaskItem], now: Date) -> [DerivedRow] {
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
            let isDeferred = it.deferUntil.flatMap(TaskSourceSnapshot.parseRFC3339).map { $0 > now } ?? false
            let isReady = it.status == .open && activeBlockers == 0 && !isDeferred
            let blocks = blocksCount[it.id] ?? 0

            let createdDate = it.createdAt.flatMap(TaskSourceSnapshot.parseRFC3339)
            let updatedDate = it.updatedAt.flatMap(TaskSourceSnapshot.parseRFC3339)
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
                deferUntil: it.deferUntil,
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

    private struct ParsedQuery {
        let statuses: [String]
        let labels: [String]
        let assignees: [String]
        let types: [String]
        let workspaces: [String]
        let textTokens: [String]
        let isEmpty: Bool

        init(_ raw: String) {
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else {
                statuses = []; labels = []; assignees = []; types = []; workspaces = []; textTokens = []
                isEmpty = true
                return
            }
            var statuses: [String] = []
            var labels: [String] = []
            var assignees: [String] = []
            var types: [String] = []
            var workspaces: [String] = []
            var textTokens: [String] = []
            for part in trimmed.split(whereSeparator: { $0.isWhitespace }) {
                let token = part.lowercased()
                if token.hasPrefix("status:") {
                    statuses.append(String(token.dropFirst("status:".count)))
                } else if token.hasPrefix("label:") {
                    labels.append(String(token.dropFirst("label:".count)))
                } else if token.hasPrefix("assignee:") {
                    assignees.append(String(token.dropFirst("assignee:".count)))
                } else if token.hasPrefix("type:") {
                    types.append(String(token.dropFirst("type:".count)))
                } else if token.hasPrefix("workspace:") {
                    workspaces.append(String(token.dropFirst("workspace:".count)))
                } else {
                    textTokens.append(token)
                }
            }
            self.statuses = statuses
            self.labels = labels
            self.assignees = assignees
            self.types = types
            self.workspaces = workspaces
            self.textTokens = textTokens
            self.isEmpty = statuses.isEmpty && labels.isEmpty && assignees.isEmpty
                && types.isEmpty && workspaces.isEmpty && textTokens.isEmpty
        }

        func matches(_ row: TaskRow) -> Bool {
            if isEmpty { return true }
            if !statuses.isEmpty {
                let raw = row.status.raw.lowercased()
                for want in statuses where raw != want { return false }
            }
            if !assignees.isEmpty {
                let assignee = (row.assignee ?? "").lowercased()
                for want in assignees where assignee != want { return false }
            }
            if !types.isEmpty {
                let type = (row.type ?? "").lowercased()
                for want in types where type != want { return false }
            }
            if !workspaces.isEmpty {
                let workspace = (row.workspace ?? "").lowercased()
                for want in workspaces where workspace != want { return false }
            }
            if !labels.isEmpty {
                let rowLabels = (row.labels ?? []).map { $0.lowercased() }
                for want in labels where !rowLabels.contains(want) { return false }
            }
            if !textTokens.isEmpty {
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
                for token in textTokens where !haystack.contains(token) { return false }
            }
            return true
        }
    }

    private static func sortedRows(_ rows: [DerivedRow], sortKey: String, reverse: Bool) -> [DerivedRow] {
        let key = sortKey.lowercased()
        if key == "title" || key == "type" {
            let keyed: [(entry: DerivedRow, text: String)] = rows.map { entry in
                let text = key == "title" ? entry.row.title.lowercased() : (entry.row.type ?? "").lowercased()
                return (entry, text)
            }
            return keyed.sorted { a, b in
                let cmp = compareStrings(a.text, b.text)
                if cmp != 0 { return reverse ? (cmp > 0) : (cmp < 0) }
                return a.entry.row.id < b.entry.row.id
            }.map(\.entry)
        }
        return rows.sorted { lhs, rhs in
            compareRows(lhs, rhs, sortKey: key, reverse: reverse)
        }
    }

    private static func compareRows(_ a: DerivedRow, _ b: DerivedRow, sortKey: String, reverse: Bool) -> Bool {
        let cmp: Int
        switch sortKey {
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
        switch normalizeToken(title) {
        case "done", "closed", "completed", "shipped", "merged":
            true
        default:
            false
        }
    }

    private static func columnKey(for title: String) -> String {
        let norm = normalizeToken(title)
        var bytes: [UInt8] = []
        bytes.reserveCapacity(norm.utf8.count)
        var lastWasUnderscore = true
        for b in norm.utf8 {
            let isAlnum = (b >= 0x30 && b <= 0x39) || (b >= 0x61 && b <= 0x7A)
            if isAlnum {
                bytes.append(b)
                lastWasUnderscore = false
            } else if !lastWasUnderscore {
                bytes.append(0x5F)
                lastWasUnderscore = true
            }
        }
        if bytes.last == 0x5F { bytes.removeLast() }
        return bytes.isEmpty ? "status" : String(decoding: bytes, as: UTF8.self)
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

    /// Pure-Swift zero-ObjC-formatter RFC 3339 parser (`YYYY-MM-DD[T|t]HH:MM:SS[.frac](Z|z|±HH:MM|±HHMM)`).
    static func parseRFC3339(_ raw: String) -> Date? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let bytes = trimmed.utf8
        var i = bytes.startIndex
        let end = bytes.endIndex

        func digit() -> Int? {
            guard i < end else { return nil }
            let b = bytes[i]
            guard b >= 0x30 && b <= 0x39 else { return nil }
            bytes.formIndex(after: &i)
            return Int(b - 0x30)
        }
        func digits(_ count: Int) -> Int? {
            var value = 0
            for _ in 0..<count {
                guard let d = digit() else { return nil }
                value = value * 10 + d
            }
            return value
        }
        func consume(_ expected: UInt8) -> Bool {
            guard i < end, bytes[i] == expected else { return false }
            bytes.formIndex(after: &i)
            return true
        }

        guard let year = digits(4), consume(0x2D),
              let month = digits(2), consume(0x2D),
              let day = digits(2),
              i < end, bytes[i] == 0x54 || bytes[i] == 0x74
        else { return nil }
        bytes.formIndex(after: &i)

        guard let hour = digits(2), consume(0x3A),
              let minute = digits(2), consume(0x3A),
              let second = digits(2)
        else { return nil }

        guard (1...12).contains(month),
              (1...daysInMonth(year: year, month: month)).contains(day),
              (0...23).contains(hour),
              (0...59).contains(minute),
              (0...59).contains(second)
        else { return nil }

        var fractional = 0.0
        if i < end, bytes[i] == 0x2E {
            bytes.formIndex(after: &i)
            var nanos = 0
            var scale = 100_000_000
            var fracDigits = 0
            while let d = digit() {
                fracDigits += 1
                if scale > 0 {
                    nanos += d * scale
                    scale /= 10
                }
            }
            guard fracDigits > 0 else { return nil }
            fractional = Double(nanos) / 1_000_000_000.0
        }

        guard i < end else { return nil }
        let tzByte = bytes[i]
        let offsetSeconds: Int
        if tzByte == 0x5A || tzByte == 0x7A {
            bytes.formIndex(after: &i)
            offsetSeconds = 0
        } else if tzByte == 0x2B || tzByte == 0x2D {
            bytes.formIndex(after: &i)
            let sign = tzByte == 0x2B ? 1 : -1
            guard let tzH = digits(2), (0...23).contains(tzH) else { return nil }
            let tzM: Int
            if i == end {
                tzM = 0
            } else {
                _ = consume(0x3A)
                guard let m = digits(2), (0...59).contains(m) else { return nil }
                tzM = m
            }
            offsetSeconds = sign * (tzH * 3600 + tzM * 60)
        } else {
            return nil
        }
        guard i == end else { return nil }

        let days = daysFromCivil(year: year, month: month, day: day)
        let wholeSeconds = days * 86_400 + hour * 3600 + minute * 60 + second - offsetSeconds
        return Date(timeIntervalSince1970: Double(wholeSeconds) + fractional)
    }

    /// Pure-Swift zero-ObjC-formatter UTC RFC 3339 serializer (`YYYY-MM-DDTHH:MM:SSZ`).
    static func isoTimestamp(_ date: Date) -> String {
        let interval = date.timeIntervalSince1970
        guard interval.isFinite else { return ProbeRFC3339.format(date) }
        let wholeSeconds = Int64(floor(interval))
        let days = wholeSeconds >= 0 ? wholeSeconds / 86_400 : (wholeSeconds - 86_399) / 86_400
        let rem = Int(wholeSeconds - days * 86_400)
        let hour = rem / 3600
        let minute = (rem % 3600) / 60
        let second = rem % 60

        let z = days + 719_468
        let era = (z >= 0 ? z : z - 146_096) / 146_097
        let doe = z - era * 146_097
        let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365
        let y = yoe + era * 400
        let doy = doe - (365 * yoe + yoe / 4 - yoe / 100)
        let mp = (5 * doy + 2) / 153
        let day = Int(doy - (153 * mp + 2) / 5 + 1)
        let month = Int(mp + (mp < 10 ? 3 : -9))
        let year = Int(y + (month <= 2 ? 1 : 0))

        guard (0...9999).contains(year) else {
            return ProbeRFC3339.format(date)
        }
        let buf: [UInt8] = [
            UInt8(0x30 + (year / 1000) % 10),
            UInt8(0x30 + (year / 100) % 10),
            UInt8(0x30 + (year / 10) % 10),
            UInt8(0x30 + year % 10),
            0x2D,
            UInt8(0x30 + (month / 10) % 10),
            UInt8(0x30 + month % 10),
            0x2D,
            UInt8(0x30 + (day / 10) % 10),
            UInt8(0x30 + day % 10),
            0x54,
            UInt8(0x30 + (hour / 10) % 10),
            UInt8(0x30 + hour % 10),
            0x3A,
            UInt8(0x30 + (minute / 10) % 10),
            UInt8(0x30 + minute % 10),
            0x3A,
            UInt8(0x30 + (second / 10) % 10),
            UInt8(0x30 + second % 10),
            0x5A,
        ]
        return String(decoding: buf, as: UTF8.self)
    }

    static func daysInMonth(year: Int, month: Int) -> Int {
        switch month {
        case 1, 3, 5, 7, 8, 10, 12: return 31
        case 4, 6, 9, 11: return 30
        case 2:
            let leap = (year % 4 == 0 && year % 100 != 0) || year % 400 == 0
            return leap ? 29 : 28
        default: return 0
        }
    }

    static func daysFromCivil(year: Int, month: Int, day: Int) -> Int {
        let y = month <= 2 ? year - 1 : year
        let era = (y >= 0 ? y : y - 399) / 400
        let yoe = y - era * 400
        let doy = (153 * (month + (month > 2 ? -3 : 9)) + 2) / 5 + day - 1
        let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy
        return era * 146_097 + doe - 719_468
    }

    static func normalizeToken(_ s: String) -> String {
        s.trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
            .replacingOccurrences(of: " ", with: "-")
    }
}
