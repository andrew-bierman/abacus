import Foundation

/// Normalized lifecycle or off-track stage of a Moving Cards transition.
/// Mirrors `FactoryCardStage` in `internal/tui/factory_stream.go`.
public enum FactoryCardStage: String, Codable, Sendable, Equatable, Hashable, CaseIterable {
    /// Canonical lifecycle: Backlog -> In progress -> PR -> Merged/Done.
    case backlog = "backlog"
    case inProgress = "in_progress"
    case pr = "pr"
    case mergedDone = "merged_done"

    /// Off-track stages.
    case needsInput = "needs_input"
    case blocked = "blocked"
    case stalled = "stalled"
    case failed = "failed"
    case canceled = "canceled"

    /// The four canonical lifecycle stages in progression order.
    public static let canonicalLifecycle: [FactoryCardStage] = [
        .backlog,
        .inProgress,
        .pr,
        .mergedDone,
    ]

    /// The five off-track stages.
    public static let offTrackStages: [FactoryCardStage] = [
        .needsInput,
        .blocked,
        .stalled,
        .failed,
        .canceled,
    ]

    /// Human-readable canonical label for the stage.
    public var label: String {
        switch self {
        case .backlog: "Backlog"
        case .inProgress: "In progress"
        case .pr: "PR"
        case .mergedDone: "Merged/Done"
        case .needsInput: "Needs input"
        case .blocked: "Blocked"
        case .stalled: "Stalled"
        case .failed: "Failed"
        case .canceled: "Canceled"
        }
    }

    /// True for stages outside the canonical lifecycle.
    public var isOffTrack: Bool {
        switch self {
        case .needsInput, .blocked, .stalled, .failed, .canceled: true
        case .backlog, .inProgress, .pr, .mergedDone: false
        }
    }

    /// True for human-gated stages pinned and emphasized at the top of the event stream.
    public var isNeedsYou: Bool {
        switch self {
        case .needsInput, .blocked, .stalled, .failed: true
        case .backlog, .inProgress, .pr, .mergedDone, .canceled: false
        }
    }

    /// Urgency order for human-gated stages (matches `core.attentionPriority`).
    public var needsYouPriority: Int {
        switch self {
        case .needsInput: 0
        case .stalled: 1
        case .failed: 2
        case .blocked: 3
        case .backlog, .inProgress, .pr, .mergedDone, .canceled: 4
        }
    }

    /// Progression index `0...3` for canonical lifecycle stages, or `nil` for off-track stages.
    public var canonicalIndex: Int? {
        switch self {
        case .backlog: 0
        case .inProgress: 1
        case .pr: 2
        case .mergedDone: 3
        case .needsInput, .blocked, .stalled, .failed, .canceled: nil
        }
    }

    /// Semantic tone used when an event carries no stronger tone.
    public var defaultTone: FactoryTone {
        switch self {
        case .mergedDone: .ok
        case .needsInput, .stalled, .failed: .fail
        case .blocked: .warn
        case .canceled: .muted
        case .backlog, .inProgress, .pr: .info
        }
    }

    /// Maps an arbitrary stage label onto the canonical lifecycle (`Backlog -> In progress -> PR -> Merged/Done`)
    /// or an off-track stage. Matches `NormalizeFactoryStage` in `internal/tui/factory_stream.go`.
    public static func normalize(_ raw: String?) -> FactoryCardStage {
        let (tokens, tokenSet, phrase) = stageTokens(raw)
        guard !tokens.isEmpty else { return .backlog }

        if phrase.contains("needs input")
            || phrase.contains("need input")
            || phrase.contains("needs human")
            || phrase.contains("needs you")
            || phrase.contains("waiting for input")
            || phrase.contains("human gate")
            || phrase.contains("user input")
            || hasAnyToken(tokenSet, ["approval", "approvals", "waiting", "attention", "escalated"])
        {
            return .needsInput
        }

        if hasAnyToken(tokenSet, ["stalled", "stall", "stuck", "hung", "stale", "timeout"])
            || phrase.contains("timed out")
        {
            return .stalled
        }

        if hasAnyToken(tokenSet, ["failed", "fail", "failure", "error", "errored", "crashed", "rejected", "broken"]) {
            return .failed
        }

        if hasAnyToken(tokenSet, ["blocked", "block", "deferred", "paused"])
            || phrase.contains("on hold")
        {
            return .blocked
        }

        if hasAnyToken(tokenSet, ["canceled", "cancelled", "cancel", "aborted", "abort", "dropped", "skipped", "stopped", "interrupted", "wontfix"]) {
            return .canceled
        }

        if hasAnyToken(tokenSet, ["merged", "done", "completed", "complete", "closed", "settled", "shipped", "resolved", "finished", "ok"]) {
            return .mergedDone
        }

        if hasAnyToken(tokenSet, ["pr", "review", "reviewing", "merge", "merging", "gating", "gate", "ci"])
            || phrase.contains("pull request")
        {
            return .pr
        }

        if phrase.contains("in progress")
            || hasAnyToken(tokenSet, ["progress", "running", "active", "working", "doing", "started", "implementing", "implement", "building", "build", "coding", "executing"])
        {
            return .inProgress
        }

        if hasAnyToken(tokenSet, ["backlog", "queued", "queue", "open", "todo", "ready", "pending", "triage", "new", "unstarted"])
            || phrase.contains("to do")
        {
            return .backlog
        }

        return .backlog
    }

    private static func stageTokens(_ raw: String?) -> (tokens: [String], tokenSet: Set<String>, phrase: String) {
        guard let raw else { return ([], [], "") }
        let cleaned = Sanitize.line(raw).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !cleaned.isEmpty else { return ([], [], "") }

        var tokens: [String] = []
        var tokenSet: Set<String> = []
        var current = ""

        func flush() {
            guard !current.isEmpty else { return }
            tokens.append(current)
            tokenSet.insert(current)
            current.removeAll(keepingCapacity: true)
        }

        for scalar in cleaned.unicodeScalars {
            let v = scalar.value
            if (v >= 0x61 && v <= 0x7A) || (v >= 0x30 && v <= 0x39) {
                current.unicodeScalars.append(scalar)
            } else {
                flush()
            }
        }
        flush()
        return (tokens, tokenSet, tokens.joined(separator: " "))
    }

    private static func hasAnyToken(_ set: Set<String>, _ candidates: [String]) -> Bool {
        candidates.contains { set.contains($0) }
    }
}

/// Filter controls for the Moving Cards / Event Stream: host/lane, free-text, and Needs You only.
public struct FactoryEventStreamFilter: Sendable, Equatable, Hashable {
    public var host: String?
    public var query: String
    public var needsYouOnly: Bool

    public init(host: String? = nil, query: String = "", needsYouOnly: Bool = false) {
        self.host = host
        self.query = query
        self.needsYouOnly = needsYouOnly
    }

    /// True when any filter constraint is active.
    public var isActive: Bool {
        let cleanedHost = host.map { Sanitize.line($0).trimmingCharacters(in: .whitespacesAndNewlines) } ?? ""
        let cleanedQuery = Sanitize.line(query).trimmingCharacters(in: .whitespacesAndNewlines)
        return !cleanedHost.isEmpty || !cleanedQuery.isEmpty || needsYouOnly
    }

    /// Clears host, free-text query, and Needs You toggle.
    public mutating func reset() {
        host = nil
        query = ""
        needsYouOnly = false
    }
}

/// One normalized, sanitized transition item in the Moving Cards / Event Stream.
public struct FactoryEventStreamItem: Identifiable, Sendable, Equatable {
    public let id: String
    public let cardID: String
    public let title: String?
    public let fromStage: FactoryCardStage
    public let toStage: FactoryCardStage
    public let rawFromStage: String
    public let rawToStage: String
    public let host: String?
    public let detail: String?
    public let rawAt: String?
    public let relativeAt: String?
    public let timestamp: Date?
    public let tone: FactoryTone
    public let needsYou: Bool
    public let isOffTrack: Bool
    public let sourceIndex: Int

    /// Normalized stage transition string (e.g. `"In progress → PR"`, or `"Backlog"` when unchanged).
    public var transitionLabel: String {
        fromStage == toStage ? toStage.label : "\(fromStage.label) → \(toStage.label)"
    }

    /// Card title when present, falling back to `cardID`.
    public var displayTitle: String {
        title ?? cardID
    }
}

/// Pure, filtered, ordered Moving Cards / Event Stream model.
/// Classifies, filters, orders, and highlights identically to `BuildFactoryEventStream` in Go.
public struct FactoryEventStream: Sendable, Equatable {
    public let items: [FactoryEventStreamItem]
    public let hosts: [String]
    public let totalCount: Int
    public let needsYouCount: Int
    public let totalNeedsYouCount: Int
    public let stageCounts: [FactoryCardStage: Int]

    /// Pinned human-gated prefix of `items`.
    public var needsYouItems: [FactoryEventStreamItem] {
        guard needsYouCount > 0 else { return [] }
        return Array(items.prefix(min(needsYouCount, items.count)))
    }

    /// Non-Needs-You lifecycle suffix of `items`.
    public var lifecycleItems: [FactoryEventStreamItem] {
        guard needsYouCount < items.count else { return [] }
        return Array(items.dropFirst(needsYouCount))
    }

    /// Count of filtered stream items whose normalized `toStage` equals `stage`.
    public func count(for stage: FactoryCardStage) -> Int {
        stageCounts[stage] ?? 0
    }

    /// Builds a `FactoryEventStream` from a `FactorySnapshot`.
    public static func build(
        snapshot: FactorySnapshot,
        filter: FactoryEventStreamFilter = FactoryEventStreamFilter(),
        now: Date = Date()
    ) -> FactoryEventStream {
        let extraHosts = snapshot.lanes.map(\.host) + (snapshot.offlineHosts ?? [])
        return build(events: snapshot.events, extraHosts: extraHosts, filter: filter, now: now)
    }

    /// Builds a `FactoryEventStream` directly from raw events and optional lane hosts.
    public static func build(
        events: [FactoryEvent],
        extraHosts: [String] = [],
        filter: FactoryEventStreamFilter = FactoryEventStreamFilter(),
        now: Date = Date()
    ) -> FactoryEventStream {
        let hosts = collectHosts(events: events, extraHosts: extraHosts)
        let hostNeedle = nonEmpty(filter.host)?.lowercased() ?? ""
        let queryTerms = Sanitize.line(filter.query)
            .lowercased()
            .split(whereSeparator: \.isWhitespace)
            .map(String.init)

        var stageCounts: [FactoryCardStage: Int] = [:]
        var items: [FactoryEventStreamItem] = []
        items.reserveCapacity(events.count)
        var totalNeedsYou = 0
        var needsYouCount = 0

        for (idx, ev) in events.enumerated() {
            let cardID = clean(ev.id)
            let title = nonEmpty(ev.title)
            let rawFrom = clean(ev.fromStage)
            let rawTo = clean(ev.toStage)
            let host = nonEmpty(ev.host)
            let detail = nonEmpty(ev.detail)
            let rawAt = nonEmpty(ev.at)

            let fromStage = FactoryCardStage.normalize(rawFrom)
            let toStage = FactoryCardStage.normalize(rawTo)
            let needsYou = toStage.isNeedsYou
            if needsYou {
                totalNeedsYou += 1
            }

            let timestamp = parseISO8601(rawAt)
            let relativeAt = formatRelativeTime(rawAt, now: now)
            let tone = resolveTone(ev.tone, toStage: toStage)

            let item = FactoryEventStreamItem(
                id: "\(idx):\(cardID):\(fromStage.rawValue)->\(toStage.rawValue)",
                cardID: cardID,
                title: title,
                fromStage: fromStage,
                toStage: toStage,
                rawFromStage: rawFrom,
                rawToStage: rawTo,
                host: host,
                detail: detail,
                rawAt: rawAt,
                relativeAt: relativeAt,
                timestamp: timestamp,
                tone: tone,
                needsYou: needsYou,
                isOffTrack: toStage.isOffTrack,
                sourceIndex: idx
            )

            if filter.needsYouOnly && !item.needsYou {
                continue
            }
            if !hostNeedle.isEmpty && (item.host?.lowercased() ?? "") != hostNeedle {
                continue
            }
            if !queryTerms.isEmpty && !matches(item, terms: queryTerms) {
                continue
            }

            items.append(item)
            stageCounts[item.toStage, default: 0] += 1
            if item.needsYou {
                needsYouCount += 1
            }
        }

        items.sort(by: itemLess)

        return FactoryEventStream(
            items: items,
            hosts: hosts,
            totalCount: events.count,
            needsYouCount: needsYouCount,
            totalNeedsYouCount: totalNeedsYou,
            stageCounts: stageCounts
        )
    }

    /// Parses an ISO-8601 / RFC3339 internet date-time string (with or without fractional seconds).
    public static func parseISO8601(_ raw: String?) -> Date? {
        guard let cleaned = nonEmpty(raw) else { return nil }
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let date = fractional.date(from: cleaned) {
            return date
        }
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        return plain.date(from: cleaned)
    }

    /// Formats an ISO-8601 `at` string relative to `now` (`"5m ago"`, `"just now"`, `"1h 12m ago"`, `"in 5m"`).
    /// Non-date values pass through sanitized and trimmed.
    public static func formatRelativeTime(_ raw: String?, now: Date = Date()) -> String? {
        guard let cleaned = nonEmpty(raw) else { return nil }
        guard let date = parseISO8601(cleaned) else { return cleaned }
        let gap = date.timeIntervalSince(now)
        if abs(gap) < 10 {
            return "just now"
        }
        let span = formatSpan(seconds: Int64(abs(gap)))
        return gap < 0 ? "\(span) ago" : "in \(span)"
    }

    // MARK: - Helpers

    private static func clean(_ raw: String?) -> String {
        guard let raw else { return "" }
        return Sanitize.line(raw).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func nonEmpty(_ raw: String?) -> String? {
        let trimmed = clean(raw)
        return trimmed.isEmpty ? nil : trimmed
    }

    private static func formatSpan(seconds: Int64) -> String {
        if seconds < 60 { return "\(seconds)s" }
        let m = seconds / 60
        if m < 60 { return "\(m)m" }
        let h = m / 60
        if h < 48 {
            return m % 60 == 0 ? "\(h)h" : "\(h)h \(m % 60)m"
        }
        return "\(h / 24)d"
    }

    private static func resolveTone(_ raw: FactoryTone, toStage: FactoryCardStage) -> FactoryTone {
        if toStage.isNeedsYou {
            return (raw == .fail || raw == .warn) ? raw : toStage.defaultTone
        }
        return raw
    }

    private static func collectHosts(events: [FactoryEvent], extraHosts: [String]) -> [String] {
        var seen = Set<String>()
        var hosts: [String] = []
        func add(_ raw: String?) {
            guard let h = nonEmpty(raw) else { return }
            let low = h.lowercased()
            guard seen.insert(low).inserted else { return }
            hosts.append(h)
        }
        for h in extraHosts { add(h) }
        for ev in events { add(ev.host) }
        hosts.sort { lhs, rhs in
            let l = lhs.lowercased()
            let r = rhs.lowercased()
            return l != r ? l < r : lhs < rhs
        }
        return hosts
    }

    private static func matches(_ item: FactoryEventStreamItem, terms: [String]) -> Bool {
        var parts: [String] = [
            item.cardID,
            item.title ?? "",
            item.host ?? "",
            item.fromStage.label,
            item.toStage.label,
            item.rawFromStage,
            item.rawToStage,
            item.detail ?? "",
            item.relativeAt ?? "",
            item.rawAt ?? "",
        ]
        if item.needsYou {
            parts.append("needs you")
        }
        let haystack = parts.joined(separator: " ").lowercased()
        return terms.allSatisfy { haystack.contains($0) }
    }

    private static func itemLess(_ lhs: FactoryEventStreamItem, _ rhs: FactoryEventStreamItem) -> Bool {
        if lhs.needsYou != rhs.needsYou {
            return lhs.needsYou
        }
        if lhs.needsYou {
            let lp = lhs.toStage.needsYouPriority
            let rp = rhs.toStage.needsYouPriority
            if lp != rp { return lp < rp }
        }
        switch (lhs.timestamp, rhs.timestamp) {
        case let (lt?, rt?):
            let lm = Int64((lt.timeIntervalSince1970 * 1000.0).rounded())
            let rm = Int64((rt.timeIntervalSince1970 * 1000.0).rounded())
            if lm != rm { return lm > rm }
        case (.some, .none):
            return true
        case (.none, .some):
            return false
        case (.none, .none):
            break
        }
        return lhs.sourceIndex < rhs.sourceIndex
    }
}
