import Foundation

/// Canonical stage along the Factory card lifecycle (`Backlog → In progress → PR → Merged/Done`)
/// or an off-track human-gated / terminal state, matching `internal/tui/factory_stream.go`.
public enum FactoryEventStage: Equatable, Hashable, Sendable, Identifiable {
    case backlog
    case inProgress
    case pr
    case mergedDone
    case needsInput
    case blocked
    case stalled
    case failed
    case canceled
    case other(String)

    /// The four primary lifecycle stages in progression order.
    public static let pipelineStages: [FactoryEventStage] = [
        .backlog,
        .inProgress,
        .pr,
        .mergedDone,
    ]

    /// Off-track stages that require human attention or intervention.
    public static let attentionStages: [FactoryEventStage] = [
        .needsInput,
        .stalled,
        .failed,
        .blocked,
    ]

    /// Normalizes a raw stage name from queues, runs, tasks, or history into a canonical stage.
    public static func normalize(_ raw: String) -> FactoryEventStage {
        let sanitized = Sanitize.line(raw).trimmingCharacters(in: .whitespacesAndNewlines)
        let lower = sanitized.lowercased()
        switch lower {
        case "backlog", "queued", "queue", "open", "pending", "ready", "todo":
            return .backlog
        case "in progress", "in_progress", "in-progress", "active", "running", "working", "building", "build":
            return .inProgress
        case "pr", "pr/review", "pr-review", "review", "in review", "in_review", "merge", "merging":
            return .pr
        case "merged/done", "merged", "done", "completed", "complete", "closed", "settled", "ok":
            return .mergedDone
        case "needs input", "needs-input", "needs_input", "needs you", "needs-you", "needs_you", "waiting", "approval", "human":
            return .needsInput
        case "blocked", "deferred", "paused", "quota":
            return .blocked
        case "stalled", "stuck", "hung", "timeout":
            return .stalled
        case "failed", "fail", "error", "errored", "crashed":
            return .failed
        case "canceled", "cancelled", "aborted", "skipped":
            return .canceled
        default:
            if lower.contains("needs input") || lower.contains("needs-input") || lower.contains("needs you") {
                return .needsInput
            }
            if lower.contains("stall") {
                return .stalled
            }
            if lower.contains("block") {
                return .blocked
            }
            if lower.contains("fail") || lower.contains("error") {
                return .failed
            }
            if lower.contains("pr") || lower.contains("review") || lower.contains("merge") {
                return lower.contains("merged") ? .mergedDone : .pr
            }
            return .other(sanitized.isEmpty ? "Unknown" : sanitized)
        }
    }

    public var id: String {
        switch self {
        case .backlog: "backlog"
        case .inProgress: "in_progress"
        case .pr: "pr"
        case .mergedDone: "done"
        case .needsInput: "needs_input"
        case .blocked: "blocked"
        case .stalled: "stalled"
        case .failed: "failed"
        case .canceled: "canceled"
        case .other(let raw): "other:\(raw.lowercased())"
        }
    }

    /// Display label matching the Factory lifecycle wording.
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
        case .other(let raw): raw
        }
    }

    /// 0..3 for the primary pipeline (`Backlog`..`Merged/Done`), or `nil` for off-track states.
    public var pipelineIndex: Int? {
        switch self {
        case .backlog: 0
        case .inProgress: 1
        case .pr: 2
        case .mergedDone: 3
        default: nil
        }
    }

    public var isPipeline: Bool { pipelineIndex != nil }

    /// Whether transitioning to this stage indicates a human-gated or urgent attention state.
    public var isNeedsYou: Bool {
        switch self {
        case .needsInput, .blocked, .stalled, .failed: true
        default: false
        }
    }

    public var defaultTone: FactoryTone {
        switch self {
        case .backlog, .canceled, .other: .muted
        case .inProgress, .pr: .info
        case .mergedDone: .ok
        case .blocked: .warn
        case .needsInput, .stalled, .failed: .fail
        }
    }

    /// SF Symbol name representing this stage in UI renderers.
    public var symbolName: String {
        switch self {
        case .backlog: "tray"
        case .inProgress: "play.circle.fill"
        case .pr: "arrow.triangle.pull"
        case .mergedDone: "checkmark.circle.fill"
        case .needsInput: "person.fill.questionmark"
        case .blocked: "pause.circle.fill"
        case .stalled: "exclamationmark.triangle.fill"
        case .failed: "xmark.octagon.fill"
        case .canceled: "slash.circle"
        case .other: "arrow.right.circle.fill"
        }
    }
}

/// Filter and ordering options for the Factory Moving Cards / Event Stream.
public struct FactoryEventStreamFilter: Equatable, Sendable {
    public var host: String?
    public var stage: FactoryEventStage?
    public var needsYouOnly: Bool
    public var query: String
    public var pinNeedsYou: Bool

    public init(
        host: String? = nil,
        stage: FactoryEventStage? = nil,
        needsYouOnly: Bool = false,
        query: String = "",
        pinNeedsYou: Bool = true
    ) {
        self.host = host
        self.stage = stage
        self.needsYouOnly = needsYouOnly
        self.query = query
        self.pinNeedsYou = pinNeedsYou
    }

    public var isActive: Bool {
        let hasHost = !(host?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasQuery = !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return hasHost || stage != nil || needsYouOnly || hasQuery
    }
}

/// One normalized, sanitized card transition row in the Factory Event Stream.
public struct FactoryEventStreamEntry: Equatable, Sendable, Identifiable {
    public let id: String
    public let event: FactoryEvent
    public let cardID: String
    public let title: String?
    public let fromStage: FactoryEventStage
    public let toStage: FactoryEventStage
    public let host: String?
    public let detail: String?
    public let attentionReason: String?
    public let needsYou: Bool
    public let urgency: Int
    public let rawAt: String?
    public let relativeTime: String?
    public let ageSeconds: TimeInterval?
    public let tone: FactoryTone
    public let sourceIndex: Int

    public var transitionSummary: String {
        "\(fromStage.label) → \(toStage.label)"
    }

    public var displayTitle: String {
        if let title, !title.isEmpty { return title }
        return cardID
    }

    public var displayDetail: String? {
        switch (attentionReason, detail) {
        case (let r?, let d?) where !r.isEmpty && !d.isEmpty && r.caseInsensitiveCompare(d) != .orderedSame:
            return "\(r) · \(d)"
        case (let r?, _) where !r.isEmpty:
            return r
        case (_, let d?) where !d.isEmpty:
            return d
        default:
            return nil
        }
    }
}

/// Aggregate stage and attention counts across the event stream.
public struct FactoryEventStreamCounts: Equatable, Sendable {
    public let total: Int
    public let filtered: Int
    public let needsYou: Int
    public let backlog: Int
    public let inProgress: Int
    public let pr: Int
    public let mergedDone: Int
    public let offTrack: Int

    public func count(for stage: FactoryEventStage) -> Int {
        switch stage {
        case .backlog: backlog
        case .inProgress: inProgress
        case .pr: pr
        case .mergedDone: mergedDone
        default: offTrack
        }
    }
}

/// Normalized, filterable, priority-ordered Moving Cards / Event Stream model
/// matching `internal/tui/factory_stream.go`.
public struct FactoryEventStream: Equatable, Sendable {
    public let entries: [FactoryEventStreamEntry]
    public let allEntries: [FactoryEventStreamEntry]
    public let hosts: [String]
    public let filter: FactoryEventStreamFilter
    public let counts: FactoryEventStreamCounts

    /// Human-gated or urgent transitions currently visible.
    public var needsYouEntries: [FactoryEventStreamEntry] {
        entries.filter(\.needsYou)
    }

    /// Routine pipeline transitions currently visible.
    public var routineEntries: [FactoryEventStreamEntry] {
        entries.filter { !$0.needsYou }
    }

    public static func build(
        snapshot: FactorySnapshot,
        filter: FactoryEventStreamFilter = .init(),
        now: Date = Date()
    ) -> FactoryEventStream {
        build(
            events: snapshot.events,
            attention: snapshot.attention,
            lanes: snapshot.lanes,
            filter: filter,
            now: now
        )
    }

    public static func build(
        events: [FactoryEvent],
        attention: [FactoryAttentionItem] = [],
        lanes: [FactoryHostLane] = [],
        filter: FactoryEventStreamFilter = .init(),
        now: Date = Date()
    ) -> FactoryEventStream {
        var attentionByID: [String: FactoryAttentionItem] = [:]
        for item in attention {
            let key = clean(item.id).lowercased()
            guard !key.isEmpty else { continue }
            if let existing = attentionByID[key],
               attentionRank(existing.kind) <= attentionRank(item.kind) {
                continue
            }
            attentionByID[key] = item
        }

        var hostMap: [String: String] = [:]
        func registerHost(_ raw: String?) -> String? {
            guard let normalized = nonEmpty(raw) else { return nil }
            let key = normalized.lowercased()
            if let existing = hostMap[key] {
                return existing
            }
            hostMap[key] = normalized
            return normalized
        }

        for lane in lanes {
            _ = registerHost(lane.host)
        }

        var allEntries: [FactoryEventStreamEntry] = []
        allEntries.reserveCapacity(events.count)

        var needsYouCount = 0
        var backlogCount = 0
        var inProgressCount = 0
        var prCount = 0
        var mergedDoneCount = 0
        var offTrackCount = 0

        for (index, event) in events.enumerated() {
            let cardID = clean(event.id)
            let title = nonEmpty(event.title)
            let fromStage = FactoryEventStage.normalize(event.fromStage)
            let toStage = FactoryEventStage.normalize(event.toStage)
            var host = registerHost(event.host)
            let detail = nonEmpty(event.detail)
            var rawAt = nonEmpty(event.at)

            var attentionReason: String?
            var linkedAttention = false
            if !cardID.isEmpty, let matched = attentionByID[cardID.lowercased()] {
                linkedAttention = true
                attentionReason = nonEmpty(matched.reason)
                if host == nil {
                    host = registerHost(matched.host)
                }
                if rawAt == nil {
                    rawAt = nonEmpty(matched.since)
                }
            }

            let parsedTime = formatRelativeTimestamp(rawAt, now: now)
            let needsYou = toStage.isNeedsYou || event.tone == .fail || event.tone == .warn || linkedAttention
            let urgency = entryUrgency(toStage: toStage, tone: event.tone, linkedAttention: linkedAttention)

            if needsYou { needsYouCount += 1 }
            switch toStage {
            case .backlog: backlogCount += 1
            case .inProgress: inProgressCount += 1
            case .pr: prCount += 1
            case .mergedDone: mergedDoneCount += 1
            default: offTrackCount += 1
            }

            allEntries.append(FactoryEventStreamEntry(
                id: "\(index):\(cardID):\(fromStage.id)->\(toStage.id)",
                event: event,
                cardID: cardID,
                title: title,
                fromStage: fromStage,
                toStage: toStage,
                host: host,
                detail: detail,
                attentionReason: attentionReason,
                needsYou: needsYou,
                urgency: urgency,
                rawAt: rawAt,
                relativeTime: parsedTime?.display,
                ageSeconds: parsedTime?.ageSeconds,
                tone: event.tone,
                sourceIndex: index
            ))
        }

        let hostNeedle = clean(filter.host).lowercased()
        let queryNeedle = clean(filter.query).lowercased()

        let filtered = allEntries
            .filter { entry in
                if !hostNeedle.isEmpty {
                    let entryHost = entry.host?.lowercased() ?? ""
                    if entryHost != hostNeedle { return false }
                }
                if let wantStage = filter.stage, entry.toStage != wantStage {
                    return false
                }
                if filter.needsYouOnly && !entry.needsYou {
                    return false
                }
                if !queryNeedle.isEmpty && !matchesQuery(entry, needle: queryNeedle) {
                    return false
                }
                return true
            }
            .sorted { lhs, rhs in
                if filter.pinNeedsYou {
                    if lhs.needsYou != rhs.needsYou { return lhs.needsYou }
                    if lhs.urgency != rhs.urgency { return lhs.urgency < rhs.urgency }
                }
                switch (lhs.ageSeconds, rhs.ageSeconds) {
                case (let la?, let ra?) where la != ra:
                    return la < ra
                case (.some, .none):
                    return true
                case (.none, .some):
                    return false
                default:
                    return lhs.sourceIndex < rhs.sourceIndex
                }
            }

        let hosts = hostMap.values.sorted {
            let cmp = $0.localizedCaseInsensitiveCompare($1)
            return cmp == .orderedSame ? $0 < $1 : cmp == .orderedAscending
        }

        let counts = FactoryEventStreamCounts(
            total: allEntries.count,
            filtered: filtered.count,
            needsYou: needsYouCount,
            backlog: backlogCount,
            inProgress: inProgressCount,
            pr: prCount,
            mergedDone: mergedDoneCount,
            offTrack: offTrackCount
        )

        return FactoryEventStream(
            entries: filtered,
            allEntries: allEntries,
            hosts: hosts,
            filter: filter,
            counts: counts
        )
    }

    // MARK: - Relative Timestamp Formatting

    /// Formats an ISO-8601 timestamp or compact age (`"4m"`, `"1h 12m"`, `"2d"`) relative to `now`.
    /// Non-date text is returned sanitized unchanged with `ageSeconds == nil`.
    public static func formatRelativeTimestamp(
        _ raw: String?,
        now: Date = Date()
    ) -> (display: String, ageSeconds: TimeInterval?)? {
        guard let clean = nonEmpty(raw) else { return nil }

        if let date = parseISO8601(clean) {
            let gap = date.timeIntervalSince(now)
            let age = now.timeIntervalSince(date)
            if abs(gap) < 10 {
                return ("just now", age)
            }
            let span = formatSpan(abs(gap))
            return (gap < 0 ? "\(span) ago" : "in \(span)", age)
        }

        if let duration = parseCompactAge(clean) {
            if duration == 0 {
                return ("just now", 0)
            }
            return ("\(formatSpan(duration)) ago", duration)
        }

        return (clean, nil)
    }

    /// Formats a duration span (`"45s"`, `"5m"`, `"1h"`, `"1h 12m"`, `"3d"`).
    public static func formatSpan(_ seconds: TimeInterval) -> String {
        let s = Int(abs(seconds))
        if s < 60 { return "\(s)s" }
        let m = s / 60
        if m < 60 { return "\(m)m" }
        let h = m / 60
        if h < 48 { return m % 60 == 0 ? "\(h)h" : "\(h)h \(m % 60)m" }
        return "\(h / 24)d"
    }

    /// Parses compact duration tokens such as `"4m"`, `"18m ago"`, `"1h 12m"`, `"1h12m"`, `"3d"`.
    public static func parseCompactAge(_ raw: String) -> TimeInterval? {
        var s = Sanitize.line(raw).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !s.isEmpty else { return nil }
        if s == "just now" || s == "now" { return 0 }
        if s.hasSuffix("ago") {
            s = String(s.dropLast(3)).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        guard !s.isEmpty else { return nil }

        var total: TimeInterval = 0
        var parsedAny = false
        for token in s.split(whereSeparator: \.isWhitespace) {
            let chars = Array(token)
            var idx = 0
            while idx < chars.count {
                let numStart = idx
                while idx < chars.count, chars[idx].isASCII, chars[idx].isNumber {
                    idx += 1
                }
                guard idx > numStart, idx < chars.count,
                      let value = Double(String(chars[numStart..<idx])),
                      value >= 0 else {
                    return nil
                }
                let unitStart = idx
                while idx < chars.count, chars[idx].isASCII, chars[idx].isLetter {
                    idx += 1
                }
                let unit = String(chars[unitStart..<idx])
                switch unit {
                case "s", "sec", "secs": total += value
                case "m", "min", "mins": total += value * 60
                case "h", "hr", "hrs": total += value * 3600
                case "d", "day", "days": total += value * 86_400
                case "w", "wk", "wks": total += value * 7 * 86_400
                default: return nil
                }
                parsedAny = true
            }
        }
        return parsedAny ? total : nil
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

    private static func parseISO8601(_ s: String) -> Date? {
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = fractional.date(from: s) { return d }
        let plain = ISO8601DateFormatter()
        return plain.date(from: s)
    }

    private static func attentionRank(_ kind: String) -> Int {
        switch kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "needs-input", "needs_input": 0
        case "stalled": 1
        case "failed": 2
        case "blocked": 3
        case "quota": 4
        default: 5
        }
    }

    private static func entryUrgency(
        toStage: FactoryEventStage,
        tone: FactoryTone,
        linkedAttention: Bool
    ) -> Int {
        switch toStage {
        case .needsInput: 0
        case .stalled: 1
        case .failed: 2
        case .blocked: 3
        default:
            if tone == .fail { 2 }
            else if tone == .warn || linkedAttention { 3 }
            else { 4 }
        }
    }

    private static func matchesQuery(_ entry: FactoryEventStreamEntry, needle: String) -> Bool {
        let fields = [
            entry.cardID,
            entry.title ?? "",
            entry.event.fromStage,
            entry.event.toStage,
            entry.fromStage.label,
            entry.toStage.label,
            entry.host ?? "",
            entry.detail ?? "",
            entry.attentionReason ?? "",
            entry.relativeTime ?? "",
        ]
        return fields.contains { $0.lowercased().contains(needle) }
    }
}
