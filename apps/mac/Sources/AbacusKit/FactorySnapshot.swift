import Foundation

/// Semantic tone for Factory status indicators, matching `internal/core/factory.go`.
public enum FactoryTone: String, Codable, Sendable, Equatable {
    case ok, info, warn, fail, muted
}

/// Urgent human-gated, failed, stalled, blocked, or near-exhausted-quota entry pinned in the Needs You / Blocked rail.
public struct FactoryAttentionItem: Codable, Sendable, Equatable, Identifiable {
    public let kind: String
    public let id: String
    public let host: String?
    public let reason: String
    public let detail: String?
    public let since: String?
    public let tone: FactoryTone

    public var stableID: String { "\(kind):\(id.lowercased())" }

    public init(
        kind: String,
        id: String,
        host: String? = nil,
        reason: String,
        detail: String? = nil,
        since: String? = nil,
        tone: FactoryTone
    ) {
        self.kind = kind
        self.id = id
        self.host = host
        self.reason = reason
        self.detail = detail
        self.since = since
        self.tone = tone
    }
}

/// Active supervised run or coding agent inside a host lane.
public struct FactoryLaneItem: Codable, Sendable, Equatable {
    public let key: String
    public let kind: String
    public let id: String
    public let title: String?
    public let host: String
    public let step: String?
    public let state: String
    public let workflow: String?
    public let actor: String?
    public let duration: String?
    public let stalled: Bool
    public let tone: FactoryTone
    public let detail: String?

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decode(String.self, forKey: .key)
        kind = try c.decode(String.self, forKey: .kind)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decodeIfPresent(String.self, forKey: .title)
        host = try c.decode(String.self, forKey: .host)
        step = try c.decodeIfPresent(String.self, forKey: .step)
        state = try c.decode(String.self, forKey: .state)
        workflow = try c.decodeIfPresent(String.self, forKey: .workflow)
        actor = try c.decodeIfPresent(String.self, forKey: .actor)
        duration = try c.decodeIfPresent(String.self, forKey: .duration)
        stalled = try c.decodeIfPresent(Bool.self, forKey: .stalled) ?? false
        tone = try c.decode(FactoryTone.self, forKey: .tone)
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
    }

    public init(
        key: String,
        kind: String,
        id: String,
        title: String? = nil,
        host: String,
        step: String? = nil,
        state: String,
        workflow: String? = nil,
        actor: String? = nil,
        duration: String? = nil,
        stalled: Bool = false,
        tone: FactoryTone,
        detail: String? = nil
    ) {
        self.key = key
        self.kind = kind
        self.id = id
        self.title = title
        self.host = host
        self.step = step
        self.state = state
        self.workflow = workflow
        self.actor = actor
        self.duration = duration
        self.stalled = stalled
        self.tone = tone
        self.detail = detail
    }
}

/// Active work grouped by host (e.g. `nucbox`, `macmini`, `local`).
public struct FactoryHostLane: Codable, Sendable, Equatable, Identifiable {
    public var id: String { host }
    public let host: String
    public let quotaSummary: String?
    public let spendSummary: String?
    public var offline: Bool
    public var activeCount: Int
    public var blockedCount: Int
    public var stalledCount: Int
    public var items: [FactoryLaneItem]

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        host = try c.decode(String.self, forKey: .host)
        quotaSummary = try c.decodeIfPresent(String.self, forKey: .quotaSummary)
        spendSummary = try c.decodeIfPresent(String.self, forKey: .spendSummary)
        offline = try c.decodeIfPresent(Bool.self, forKey: .offline) ?? false
        activeCount = try c.decode(Int.self, forKey: .activeCount)
        blockedCount = try c.decode(Int.self, forKey: .blockedCount)
        stalledCount = try c.decode(Int.self, forKey: .stalledCount)
        items = try c.decode([FactoryLaneItem].self, forKey: .items)
    }

    public init(
        host: String,
        quotaSummary: String? = nil,
        spendSummary: String? = nil,
        offline: Bool = false,
        activeCount: Int = 0,
        blockedCount: Int = 0,
        stalledCount: Int = 0,
        items: [FactoryLaneItem] = []
    ) {
        self.host = host
        self.quotaSummary = quotaSummary
        self.spendSummary = spendSummary
        self.offline = offline
        self.activeCount = activeCount
        self.blockedCount = blockedCount
        self.stalledCount = stalledCount
        self.items = items
    }
}

/// One card transition in the Moving Cards / Event Stream.
public struct FactoryEvent: Codable, Sendable, Equatable {
    public let id: String
    public let title: String?
    public let fromStage: String
    public let toStage: String
    public let host: String?
    public let detail: String?
    public let at: String?
    public let tone: FactoryTone

    public init(
        id: String,
        title: String? = nil,
        fromStage: String,
        toStage: String,
        host: String? = nil,
        detail: String? = nil,
        at: String? = nil,
        tone: FactoryTone
    ) {
        self.id = id
        self.title = title
        self.fromStage = fromStage
        self.toStage = toStage
        self.host = host
        self.detail = detail
        self.at = at
        self.tone = tone
    }
}

/// Normalized, sanitized view model rendered by the Factory tab, matching `core.BuildFactorySnapshot`.
public struct FactorySnapshot: Codable, Sendable, Equatable {
    public static let quotaWarnPct: Double = 95.0

    public var schemaVersion: Int?
    public let collectedAt: String?
    public let attention: [FactoryAttentionItem]
    public let lanes: [FactoryHostLane]
    public let events: [FactoryEvent]
    public let offlineHosts: [String]?
    public let totalRuns: Int
    public let totalAgents: Int
    public let needsYouCount: Int
    public let hostCount: Int

    public init(
        schemaVersion: Int? = nil,
        collectedAt: String? = nil,
        attention: [FactoryAttentionItem] = [],
        lanes: [FactoryHostLane] = [],
        events: [FactoryEvent] = [],
        offlineHosts: [String]? = nil,
        totalRuns: Int = 0,
        totalAgents: Int = 0,
        needsYouCount: Int = 0,
        hostCount: Int = 0
    ) {
        self.schemaVersion = schemaVersion
        self.collectedAt = collectedAt
        self.attention = attention
        self.lanes = lanes
        self.events = events
        self.offlineHosts = offlineHosts
        self.totalRuns = totalRuns
        self.totalAgents = totalAgents
        self.needsYouCount = needsYouCount
        self.hostCount = hostCount
    }

    public static func build(
        queues: QueuesReport?,
        agents: AgentsReport?,
        now: Date = Date()
    ) -> FactorySnapshot {
        var attention: [FactoryAttentionItem] = []
        var seenAttention = Set<String>()
        func addAttention(_ item: FactoryAttentionItem) {
            let key = "\(item.kind)\u{0}\(item.id.lowercased())"
            guard seenAttention.insert(key).inserted else { return }
            attention.append(item)
        }

        let rateLimits = agents?.rateLimits ?? []
        var localQuotaSummary: String?
        for rl in rateLimits {
            let summary = formatQuotaSummary(rl)
            if let summary, !summary.isEmpty {
                if localQuotaSummary == nil || summary.count > (localQuotaSummary?.count ?? 0) {
                    localQuotaSummary = summary
                }
            }
            if rl.stale == true { continue }
            if isOverThreshold(rl.fiveHourPct) || isOverThreshold(rl.sevenDayPct) {
                let id = clean(rl.harness)
                addAttention(FactoryAttentionItem(
                    kind: "quota",
                    id: id,
                    host: "local",
                    reason: "quota 95%+",
                    detail: summary,
                    since: nonEmpty(rl.updatedAt),
                    tone: .warn
                ))
            }
        }

        let runs = queues?.runs ?? []
        let runHostByIssue = Dictionary(
            runs.compactMap { run -> (String, String)? in
                let id = clean(run.issue)
                let host = clean(run.machine)
                guard !id.isEmpty, !host.isEmpty else { return nil }
                return (id, host)
            },
            uniquingKeysWith: { first, _ in first }
        )

        for nh in queues?.attention ?? [] {
            let id = clean(nh.issue)
            let reason = nonEmpty(nh.reason) ?? "needs input"
            addAttention(FactoryAttentionItem(
                kind: "needs-input",
                id: id,
                host: runHostByIssue[id],
                reason: reason,
                detail: nonEmpty(nh.detail),
                tone: .fail
            ))
        }

        for r in runs {
            let id = clean(r.issue)
            let host = nonEmpty(r.machine)
            let stateLower = clean(r.state).lowercased()
            if r.stalled == true {
                addAttention(FactoryAttentionItem(
                    kind: "stalled",
                    id: id,
                    host: host,
                    reason: "stalled",
                    detail: nonEmpty(r.phase),
                    tone: .fail
                ))
            } else if stateLower == "failed" {
                addAttention(FactoryAttentionItem(
                    kind: "failed",
                    id: id,
                    host: host,
                    reason: "failed",
                    detail: nonEmpty(r.phase),
                    tone: .fail
                ))
            }
        }

        for q in queues?.queue ?? [] where q.blocked == true {
            addAttention(FactoryAttentionItem(
                kind: "blocked",
                id: clean(q.id),
                reason: "blocked",
                detail: nonEmpty(q.title),
                tone: .warn
            ))
        }

        for a in agents?.agents ?? [] where a.state == .waiting || a.state == .error {
            let id = nonEmpty(a.repo) ?? clean(a.id)
            let isError = a.state == .error
            addAttention(FactoryAttentionItem(
                kind: isError ? "failed" : "needs-input",
                id: id,
                host: "local",
                reason: isError ? "agent error" : "waiting for input",
                detail: nonEmpty(a.task),
                tone: isError ? .fail : .warn
            ))
        }

        attention.sort { lhs, rhs in
            let lp = attentionPriority(lhs.kind)
            let rp = attentionPriority(rhs.kind)
            if lp != rp { return lp < rp }
            return lhs.id < rhs.id
        }

        // Group active runs and non-stopped coding agents into host lanes.
        var laneMap: [String: FactoryHostLane] = [:]
        func ensureLane(for rawHost: String?) -> String {
            let cleaned = clean(rawHost)
            let host = cleaned.isEmpty ? "local" : cleaned
            if laneMap[host] == nil {
                laneMap[host] = FactoryHostLane(
                    host: host,
                    quotaSummary: host == "local" ? localQuotaSummary : nil
                )
            }
            return host
        }

        var totalRuns = 0
        for r in runs {
            let id = clean(r.issue)
            let host = ensureLane(for: r.machine)
            let step = nonEmpty(r.phase) ?? nonEmpty(r.workflow)
            let stateLabel = nonEmpty(r.state) ?? "unknown"
            let stateLower = stateLabel.lowercased()
            let stalled = r.stalled == true
            let tone: FactoryTone = stalled ? .fail : runTone(stateLower)
            if stalled {
                laneMap[host]?.stalledCount += 1
            } else if stateLower == "failed" || stateLower == "deferred" {
                laneMap[host]?.blockedCount += 1
            } else {
                laneMap[host]?.activeCount += 1
            }
            laneMap[host]?.items.append(FactoryLaneItem(
                key: "run:\(host):\(id)",
                kind: "run",
                id: id,
                host: host,
                step: step,
                state: stateLabel,
                workflow: nonEmpty(r.workflow),
                stalled: stalled,
                tone: tone
            ))
            totalRuns += 1
        }

        var totalAgents = 0
        for a in agents?.agents ?? [] where a.state != .stopped {
            let host = ensureLane(for: "local")
            let id = nonEmpty(a.repo) ?? clean(a.id)
            let step = nonEmpty(a.branch) ?? nonEmpty(a.model)
            let tone: FactoryTone = switch a.state {
            case .running: .ok
            case .waiting: .warn
            case .error: .fail
            default: .muted
            }
            if a.state == .waiting || a.state == .error {
                laneMap[host]?.blockedCount += 1
            } else {
                laneMap[host]?.activeCount += 1
            }
            laneMap[host]?.items.append(FactoryLaneItem(
                key: "agent:\(host):\(clean(a.id))",
                kind: "agent",
                id: id,
                title: nonEmpty(a.task),
                host: host,
                step: step,
                state: a.state.raw,
                actor: nonEmpty(a.harness),
                duration: formatAgentAge(a.lastActivity, now: now),
                tone: tone,
                detail: nonEmpty(a.cwd)
            ))
            totalAgents += 1
        }

        let lanes = laneMap.values
            .map { lane -> FactoryHostLane in
                var sorted = lane
                sorted.items.sort { lhs, rhs in
                    if lhs.stalled != rhs.stalled { return lhs.stalled }
                    if lhs.kind != rhs.kind { return lhs.kind == "run" }
                    return lhs.id < rhs.id
                }
                return sorted
            }
            .sorted { lhs, rhs in
                if lhs.stalledCount != rhs.stalledCount { return lhs.stalledCount > rhs.stalledCount }
                if lhs.blockedCount != rhs.blockedCount { return lhs.blockedCount > rhs.blockedCount }
                if lhs.activeCount != rhs.activeCount { return lhs.activeCount > rhs.activeCount }
                return lhs.host < rhs.host
            }

        var events: [FactoryEvent] = []
        events.reserveCapacity(
            (queues?.attention?.count ?? 0) + runs.count + (queues?.history?.count ?? 0) + (queues?.queue?.count ?? 0)
        )
        for nh in queues?.attention ?? [] {
            let id = clean(nh.issue)
            events.append(FactoryEvent(
                id: id,
                fromStage: "In progress",
                toStage: "Needs input",
                host: runHostByIssue[id],
                detail: nonEmpty(nh.reason),
                tone: .fail
            ))
        }
        for r in runs {
            let id = clean(r.issue)
            let (fromStage, toStage) = runTransition(r)
            let tone: FactoryTone = r.stalled == true ? .fail : runTone(clean(r.state).lowercased())
            events.append(FactoryEvent(
                id: id,
                fromStage: fromStage,
                toStage: toStage,
                host: nonEmpty(r.machine),
                detail: nonEmpty(r.phase),
                tone: tone
            ))
        }
        for h in queues?.history ?? [] {
            let (toStage, tone) = historyOutcomeStage(h.outcome)
            events.append(FactoryEvent(
                id: clean(h.issue),
                title: nonEmpty(h.title),
                fromStage: "PR",
                toStage: toStage,
                detail: nonEmpty(h.outcome),
                at: nonEmpty(h.updatedAt),
                tone: tone
            ))
        }
        for q in queues?.queue ?? [] {
            let blocked = q.blocked == true
            events.append(FactoryEvent(
                id: clean(q.id),
                title: nonEmpty(q.title),
                fromStage: "Backlog",
                toStage: blocked ? "Blocked" : "Queued",
                tone: blocked ? .warn : .info
            ))
        }

        return FactorySnapshot(
            attention: attention,
            lanes: lanes,
            events: events,
            totalRuns: totalRuns,
            totalAgents: totalAgents,
            needsYouCount: attention.count,
            hostCount: lanes.count
        )
    }

    /// Merges remote `HostServer` probe telemetry (`RemoteFleetSnapshot`) into a local `FactorySnapshot`,
    /// attaching per-host `quotaSummary`, `spendSummary`, remote task items, and `offline` / `unreachable`
    /// attention entries matching `internal/core/factory.go`.
    public static func mergeRemote(
        local: FactorySnapshot,
        fleet: RemoteFleetSnapshot
    ) -> FactorySnapshot {
        guard !fleet.hosts.isEmpty else { return local }

        var attention = local.attention
        var seenAttention = Set(attention.map { "\($0.kind)\u{0}\($0.id.lowercased())" })
        func addAttention(_ item: FactoryAttentionItem) {
            let key = "\(item.kind)\u{0}\(item.id.lowercased())"
            guard seenAttention.insert(key).inserted else { return }
            attention.append(item)
        }

        var laneByKey: [String: FactoryHostLane] = Dictionary(minimumCapacity: local.lanes.count + fleet.hosts.count)
        for lane in local.lanes {
            laneByKey[lane.host.lowercased()] = lane
        }

        var offlineSet = Set((local.offlineHosts ?? []).map { clean($0) }.filter { !$0.isEmpty })

        for result in fleet.hosts {
            let hostName = nonEmpty(result.host.name) ?? clean(result.host.id)
            guard !hostName.isEmpty else { continue }
            let hostKey = hostName.lowercased()

            let existing = laneByKey[hostKey]
            var quotaSummary = existing?.quotaSummary
            var spendSummary = existing?.spendSummary
            var offline = existing?.offline ?? false
            var activeCount = existing?.activeCount ?? 0
            var blockedCount = existing?.blockedCount ?? 0
            let stalledCount = existing?.stalledCount ?? 0
            var items = existing?.items ?? []

            if result.reachable {
                offline = false
                offlineSet.remove(hostName)

                if let remoteQuota = result.quota {
                    let remoteQuotaSummary = remoteQuota.compactSummary()
                    if let remoteQuotaSummary {
                        quotaSummary = remoteQuotaSummary
                    }
                    if remoteQuota.stale != true {
                        for entry in remoteQuota.entries {
                            let over = entry.windows.contains { ($0.effectiveUsedPct ?? 0) >= quotaWarnPct }
                            if over {
                                let provider = clean(entry.provider)
                                addAttention(FactoryAttentionItem(
                                    kind: "quota",
                                    id: provider.isEmpty ? hostName : "\(hostName):\(provider)",
                                    host: hostName,
                                    reason: "quota 95%+",
                                    detail: remoteQuotaSummary,
                                    since: nonEmpty(entry.updatedAt),
                                    tone: .warn
                                ))
                            }
                        }
                    }
                }

                if let remoteSpend = result.spend, let summary = remoteSpend.compactSummary() {
                    spendSummary = summary
                }

                if let remoteTasks = result.tasks, !remoteTasks.entries.isEmpty {
                    var seenItemKeys = Set(items.map(\.key))
                    for task in remoteTasks.entries {
                        let taskID = clean(task.id)
                        guard !taskID.isEmpty else { continue }
                        let stateRaw = nonEmpty(task.status) ?? "open"
                        let stateLower = stateRaw.lowercased()
                        if stateLower == "closed" || stateLower == "done" {
                            continue
                        }
                        let itemKey = "remote-task:\(hostKey):\(taskID)"
                        guard seenItemKeys.insert(itemKey).inserted else { continue }
                        let isBlocked = stateLower == "blocked" || stateLower == "deferred"
                        if isBlocked {
                            blockedCount += 1
                            addAttention(FactoryAttentionItem(
                                kind: "blocked",
                                id: taskID,
                                host: hostName,
                                reason: "blocked",
                                detail: nonEmpty(task.title),
                                tone: .warn
                            ))
                        } else {
                            activeCount += 1
                        }
                        items.append(FactoryLaneItem(
                            key: itemKey,
                            kind: "run",
                            id: taskID,
                            title: nonEmpty(task.title),
                            host: hostName,
                            step: nonEmpty(task.type),
                            state: stateRaw,
                            actor: nonEmpty(task.assignee),
                            tone: isBlocked ? .warn : (stateLower == "in_progress" ? .ok : .info)
                        ))
                    }
                }
            } else {
                offline = true
                offlineSet.insert(hostName)
                addAttention(FactoryAttentionItem(
                    kind: "unreachable",
                    id: hostName,
                    host: hostName,
                    reason: "host unreachable",
                    detail: nonEmpty(result.error?.userMessage) ?? "probe poll failed",
                    tone: .fail
                ))
            }

            laneByKey[hostKey] = FactoryHostLane(
                host: existing?.host ?? hostName,
                quotaSummary: quotaSummary,
                spendSummary: spendSummary,
                offline: offline,
                activeCount: activeCount,
                blockedCount: blockedCount,
                stalledCount: stalledCount,
                items: items
            )
        }

        attention.sort { lhs, rhs in
            let lp = attentionPriority(lhs.kind)
            let rp = attentionPriority(rhs.kind)
            if lp != rp { return lp < rp }
            return lhs.id < rhs.id
        }

        let lanes = laneByKey.values
            .map { lane -> FactoryHostLane in
                var sorted = lane
                sorted.items.sort { lhs, rhs in
                    if lhs.stalled != rhs.stalled { return lhs.stalled }
                    if lhs.kind != rhs.kind { return lhs.kind == "run" }
                    return lhs.id < rhs.id
                }
                return sorted
            }
            .sorted { lhs, rhs in
                if lhs.offline != rhs.offline { return lhs.offline }
                if lhs.stalledCount != rhs.stalledCount { return lhs.stalledCount > rhs.stalledCount }
                if lhs.blockedCount != rhs.blockedCount { return lhs.blockedCount > rhs.blockedCount }
                if lhs.activeCount != rhs.activeCount { return lhs.activeCount > rhs.activeCount }
                return lhs.host < rhs.host
            }

        var totalRuns = 0
        var totalAgents = 0
        for lane in lanes {
            for item in lane.items {
                if item.kind == "run" {
                    totalRuns += 1
                } else if item.kind == "agent" {
                    totalAgents += 1
                }
            }
        }
        let sortedOffline = offlineSet.sorted()

        return FactorySnapshot(
            schemaVersion: local.schemaVersion,
            collectedAt: local.collectedAt ?? ProbeRFC3339.format(fleet.collectedAt),
            attention: attention,
            lanes: lanes,
            events: local.events,
            offlineHosts: sortedOffline.isEmpty ? nil : sortedOffline,
            totalRuns: totalRuns,
            totalAgents: totalAgents,
            needsYouCount: attention.count,
            hostCount: lanes.count
        )
    }

    // MARK: - Helpers

    private static func clean(_ raw: String?) -> String {
        guard let raw, !raw.isEmpty else { return "" }
        let sanitized = Sanitize.line(raw)
        let utf8 = sanitized.utf8
        guard let first = utf8.first, let last = utf8.last else { return "" }
        @inline(__always)
        func isASCIIWS(_ b: UInt8) -> Bool {
            b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C
        }
        if first < 0x80 && last < 0x80 {
            if !isASCIIWS(first) && !isASCIIWS(last) {
                return sanitized
            }
            var start = utf8.startIndex
            var end = utf8.endIndex
            while start < end, isASCIIWS(utf8[start]) {
                utf8.formIndex(after: &start)
            }
            while end > start {
                let prev = utf8.index(before: end)
                if isASCIIWS(utf8[prev]) {
                    end = prev
                } else {
                    break
                }
            }
            if start == end {
                return ""
            }
            if utf8[start] < 0x80, utf8[utf8.index(before: end)] < 0x80 {
                return String(sanitized[start..<end])
            }
        }
        return sanitized.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func nonEmpty(_ raw: String?) -> String? {
        let trimmed = clean(raw)
        return trimmed.isEmpty ? nil : trimmed
    }

    private static func attentionPriority(_ kind: String) -> Int {
        switch kind {
        case "needs-input": 0
        case "stalled": 1
        case "failed": 2
        case "unreachable": 3
        case "blocked": 4
        case "quota": 5
        default: 6
        }
    }

    private static func runTone(_ stateLower: String) -> FactoryTone {
        switch stateLower {
        case "running", "active": .ok
        case "failed", "error": .fail
        case "deferred", "blocked": .warn
        case "pending", "queued": .info
        default: .muted
        }
    }

    private static func runTransition(_ run: QueueRun) -> (String, String) {
        let phase = clean(run.phase).lowercased()
        let state = clean(run.state).lowercased()
        if run.stalled == true { return ("In progress", "Stalled") }
        if state == "failed" { return ("In progress", "Failed") }
        if phase.contains("pr") || phase.contains("review") || phase.contains("merge") {
            return ("In progress", "PR")
        }
        if state == "pending" { return ("Backlog", "Queued") }
        return ("Backlog", "In progress")
    }

    private static func historyOutcomeStage(_ outcome: String?) -> (String, FactoryTone) {
        switch clean(outcome).lowercased() {
        case "completed", "merged", "settled", "done", "ok": ("Merged/Done", .ok)
        case "failed", "error": ("Failed", .fail)
        case "canceled", "cancelled": ("Canceled", .muted)
        default: ("Done", .muted)
        }
    }

    private static func isOverThreshold(_ pct: Double?) -> Bool {
        guard let pct, pct.isFinite else { return false }
        return pct >= quotaWarnPct
    }

    private static func formatQuotaSummary(_ rl: RateLimit) -> String? {
        var parts: [String] = []
        if let five = rl.fiveHourPct, five.isFinite {
            let label = rl.shortWindowMinutes.map { "\($0)m" } ?? "5h"
            parts.append("\(label) \(Int(five.rounded()))%")
        }
        if let seven = rl.sevenDayPct, seven.isFinite {
            let label = rl.longWindowMinutes.map { $0 >= 1440 ? "\($0 / 1440)d" : "\($0)m" } ?? "7d"
            parts.append("\(label) \(Int(seven.rounded()))%")
        }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }

    private static func formatAgentAge(_ raw: String?, now: Date) -> String? {
        guard let raw = nonEmpty(raw) else { return nil }
        guard let date = ProbeRFC3339.parse(raw) else { return nil }
        let seconds = max(0, Int(now.timeIntervalSince(date)))
        if seconds < 60 { return "\(seconds)s" }
        if seconds < 3600 { return "\(seconds / 60)m" }
        if seconds < 86400 { return "\(seconds / 3600)h" }
        return "\(seconds / 86400)d"
    }
}
