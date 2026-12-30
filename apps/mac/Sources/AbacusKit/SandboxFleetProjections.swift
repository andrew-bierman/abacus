import Foundation

/// Pure, concurrency-safe projection and graph-layout helpers used by `SandboxFleetBackend`
/// to turn remote probe telemetry, GitHub snapshots, and local task folders into schema-v1 reports.
enum SandboxFleetProjections {
    static func deduplicatedID(
        _ rawID: String,
        workspace: String,
        qualifyOnCollision: Bool,
        seen: inout Set<String>
    ) -> String {
        let cleanID = Sanitize.line(rawID).trimmingCharacters(in: .whitespacesAndNewlines)
        if seen.insert(cleanID).inserted {
            return cleanID
        }
        if qualifyOnCollision {
            let qualified = "\(Sanitize.line(workspace)):\(cleanID)"
            if seen.insert(qualified).inserted {
                return qualified
            }
        }
        var suffix = 2
        while !seen.insert("\(cleanID)-\(suffix)").inserted {
            suffix += 1
        }
        return "\(cleanID)-\(suffix)"
    }

    static func sourceItem(from entry: ProbeTaskEntry, hostName: String) -> SourceTaskItem {
        let rawStatus = (entry.status ?? "open").lowercased()
        let status: TaskStatus
        switch rawStatus {
        case "open": status = .open
        case "in_progress", "in-progress", "active": status = .inProgress
        case "blocked": status = .blocked
        case "deferred": status = .deferred
        case "closed", "done": status = .closed
        default: status = TaskStatus(raw: rawStatus)
        }
        return SourceTaskItem(
            id: entry.id,
            title: entry.title,
            body: entry.description ?? entry.notes ?? "",
            status: status,
            projectStatus: nil,
            priority: min(4, max(0, entry.priority ?? 2)),
            type: entry.type ?? "task",
            assignee: entry.assignee,
            labels: entry.labels ?? [],
            createdAt: entry.createdAt,
            updatedAt: entry.updatedAt,
            closedAt: entry.closedAt,
            closeReason: nil,
            dependsOn: entry.dependsOn ?? [],
            workspace: hostName,
            comments: 0,
            deferUntil: nil
        )
    }

    static func counts(for items: [SourceTaskItem]) -> TasksCounts {
        let statusByID = Dictionary(items.map { ($0.id, $0.status) }, uniquingKeysWith: { first, _ in first })
        var open = 0, inProgress = 0, blocked = 0, deferred = 0, closed = 0, ready = 0
        for item in items {
            let hasOpenBlocker = item.dependsOn.contains { depID in
                if let depStatus = statusByID[depID] {
                    return depStatus != .closed
                }
                return false
            }
            switch item.status {
            case .open:
                open += 1
                if hasOpenBlocker {
                    blocked += 1
                } else {
                    ready += 1
                }
            case .inProgress:
                inProgress += 1
                if hasOpenBlocker { blocked += 1 }
            case .blocked:
                blocked += 1
            case .deferred:
                deferred += 1
            case .closed:
                closed += 1
            case .unknown:
                open += 1
            }
        }
        return TasksCounts(
            blocked: blocked,
            closed: closed,
            deferred: deferred,
            inProgress: inProgress,
            open: open,
            ready: ready,
            total: items.count
        )
    }

    static func rateLimits(from fleet: RemoteFleetSnapshot) -> [RateLimit] {
        var out: [RateLimit] = []
        for hostResult in fleet.hosts where hostResult.reachable {
            guard let quota = hostResult.quota else { continue }
            for entry in quota.entries {
                let shortWindow = entry.windows.first { ($0.windowMinutes ?? 0) > 0 && ($0.windowMinutes ?? 0) <= 360 } ?? entry.windows.first
                let longWindow = entry.windows.first { ($0.windowMinutes ?? 0) > 360 } ?? (entry.windows.count > 1 ? entry.windows[1] : nil)
                let label = hostResult.host.name.isEmpty ? entry.provider : "\(entry.provider) (\(hostResult.host.name))"
                out.append(RateLimit(
                    harness: Sanitize.line(label),
                    fiveHourPct: shortWindow?.effectiveUsedPct,
                    fiveHourResetsAt: shortWindow?.resetsAt,
                    sevenDayPct: longWindow?.effectiveUsedPct,
                    sevenDayResetsAt: longWindow?.resetsAt,
                    updatedAt: entry.updatedAt ?? quota.collectedAt,
                    longWindowMinutes: longWindow?.windowMinutes,
                    shortWindowMinutes: shortWindow?.windowMinutes,
                    stale: quota.stale
                ))
            }
        }
        return out
    }

    static func buildHealthChecks(from state: SandboxFleetBackend.AggregatedState, connectHint: String) -> [Check] {
        guard state.hasConfiguredSources else {
            return [Check(name: "sources", status: .warn, detail: "No remote hosts, GitHub repos, or folders connected.", fix: connectHint)]
        }
        var checks: [Check] = []
        for row in state.workspaces {
            if row.state == "ready" {
                checks.append(Check(name: row.name, status: .ok, detail: "\(row.source): \(row.tasks) task(s) synced", fix: nil))
            } else {
                checks.append(Check(name: row.name, status: .fail, detail: row.error ?? "Unavailable", fix: "Check source credentials or connectivity in Settings."))
            }
        }
        return checks
    }

    static func trackerLabel(hosts: Int, repos: Int, folders: Int) -> String {
        var parts: [String] = []
        if hosts > 0 { parts.append("hosts(\(hosts))") }
        if repos > 0 { parts.append("github(\(repos))") }
        if folders > 0 { parts.append("local(\(folders))") }
        return parts.isEmpty ? "sandbox" : parts.joined(separator: "+")
    }

    static func search(state: SandboxFleetBackend.AggregatedState, input: SearchInput, limit: Int?) -> SearchReport {
        let trimmed = input.query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return SearchReport(
                schemaVersion: Contract.supportedSchemaVersion,
                demo: false,
                query: "",
                total: 0,
                domains: [],
                groups: []
            )
        }
        let tokens = trimmed.lowercased().split(whereSeparator: \.isWhitespace).map(String.init)
        let allowedDomains = Set(input.domains)
        let maxHits = max(1, limit ?? 50)
        var groups: [SearchGroup] = []
        var domainInfos: [SearchDomainInfo] = []
        var totalHits = 0

        if allowedDomains.isEmpty || allowedDomains.contains("tasks") {
            var taskHits: [SearchResult] = []
            for item in state.tasks.items {
                let haystack = [item.id, item.title, item.body, item.assignee ?? "", item.workspace ?? "", item.labels.joined(separator: " ")]
                    .joined(separator: " ")
                    .lowercased()
                guard tokens.allSatisfy(haystack.contains) else { continue }
                let rank = item.title.lowercased().contains(trimmed.lowercased()) ? 1 : 2
                taskHits.append(SearchResult(
                    domain: "tasks",
                    id: item.id,
                    kind: item.type,
                    label: item.workspace ?? "task",
                    rank: rank,
                    title: item.title,
                    age: nil,
                    matched: tokens,
                    meta: "P\(item.priority)",
                    snippet: item.body.isEmpty ? nil : String(item.body.prefix(120)),
                    stale: nil,
                    status: item.status.raw,
                    target: item.id
                ))
            }
            taskHits.sort { ($0.rank, $0.id) < ($1.rank, $1.id) }
            totalHits += taskHits.count
            let shown = Array(taskHits.prefix(maxHits))
            let truncated = max(0, taskHits.count - shown.count)
            domainInfos.append(SearchDomainInfo(
                domain: "tasks",
                title: "Tasks",
                state: state.hasConfiguredSources ? "connected" : "not-connected",
                docs: state.tasks.items.count,
                age: nil,
                readAt: ProbeRFC3339.format(state.collectedAt),
                reason: nil,
                stale: nil
            ))
            if !shown.isEmpty {
                groups.append(SearchGroup(
                    domain: "tasks",
                    title: "Tasks",
                    total: taskHits.count,
                    results: shown,
                    truncated: truncated > 0 ? truncated : nil
                ))
            }
        }

        if allowedDomains.isEmpty || allowedDomains.contains("agents") {
            var cardHits: [SearchResult] = []
            for card in state.fleet.cards {
                let haystack = [card.id, card.title, card.subtitle ?? "", card.host ?? "", card.probe ?? ""]
                    .joined(separator: " ")
                    .lowercased()
                guard tokens.allSatisfy(haystack.contains) else { continue }
                cardHits.append(SearchResult(
                    domain: "agents",
                    id: card.id,
                    kind: "card",
                    label: card.host ?? "remote",
                    rank: 1,
                    title: card.title,
                    age: nil,
                    matched: tokens,
                    meta: card.host,
                    snippet: card.subtitle,
                    stale: card.stale,
                    status: card.tone,
                    target: card.id
                ))
            }
            cardHits.sort { ($0.rank, $0.id) < ($1.rank, $1.id) }
            totalHits += cardHits.count
            let shown = Array(cardHits.prefix(maxHits))
            let truncated = max(0, cardHits.count - shown.count)
            domainInfos.append(SearchDomainInfo(
                domain: "agents",
                title: "Remote Hosts",
                state: state.fleet.hosts.isEmpty ? "not-connected" : "connected",
                docs: state.fleet.cards.count,
                age: nil,
                readAt: ProbeRFC3339.format(state.collectedAt),
                reason: nil,
                stale: nil
            ))
            if !shown.isEmpty {
                groups.append(SearchGroup(
                    domain: "agents",
                    title: "Remote Hosts",
                    total: cardHits.count,
                    results: shown,
                    truncated: truncated > 0 ? truncated : nil
                ))
            }
        }

        return SearchReport(
            schemaVersion: Contract.supportedSchemaVersion,
            demo: false,
            query: trimmed,
            total: totalHits,
            domains: domainInfos,
            groups: groups
        )
    }

    /// Cycle-safe topological layered graph projection over `SourceTaskItem.dependsOn`.
    static func buildGraphReport(items: [SourceTaskItem], request: GraphRequest) -> GraphReport {
        let byID = Dictionary(items.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })

        let scopedItems: [SourceTaskItem]
        if let focusID = request.id, let root = byID[focusID] {
            var included: Set<String> = [root.id]
            var frontier: Set<String> = [root.id]
            var dependents: [String: [String]] = [:]
            for item in items {
                for dep in item.dependsOn where byID[dep] != nil {
                    dependents[dep, default: []].append(item.id)
                }
            }
            let hops = max(1, request.depth)
            for _ in 0..<hops {
                var next: Set<String> = []
                for current in frontier {
                    for dep in byID[current]?.dependsOn ?? [] where byID[dep] != nil && included.insert(dep).inserted {
                        next.insert(dep)
                    }
                    for child in dependents[current] ?? [] where included.insert(child).inserted {
                        next.insert(child)
                    }
                }
                if next.isEmpty { break }
                frontier = next
            }
            scopedItems = items.filter { included.contains($0.id) }
        } else {
            scopedItems = items
        }

        let scopedIDs = Set(scopedItems.map(\.id))
        var edges: [GraphEdge] = []
        var outgoing: [String: [String]] = [:]
        var indegree: [String: Int] = [:]
        for item in scopedItems { indegree[item.id] = 0 }

        for item in scopedItems {
            for dep in item.dependsOn where scopedIDs.contains(dep) {
                edges.append(GraphEdge(from: dep, to: item.id, drawn: true))
                if dep != item.id {
                    outgoing[dep, default: []].append(item.id)
                    indegree[item.id, default: 0] += 1
                }
            }
        }

        // Kahn's topological layering (cycles remain at max layer + 1 without looping).
        var layerByID: [String: Int] = [:]
        var queue = scopedItems.map(\.id).filter { (indegree[$0] ?? 0) == 0 }.sorted()
        for id in queue { layerByID[id] = 0 }
        var head = 0
        while head < queue.count {
            let current = queue[head]
            head += 1
            let currentLayer = layerByID[current] ?? 0
            for target in (outgoing[current] ?? []).sorted() {
                layerByID[target] = max(layerByID[target] ?? 0, currentLayer + 1)
                let remaining = (indegree[target] ?? 1) - 1
                indegree[target] = remaining
                if remaining == 0 {
                    queue.append(target)
                }
            }
        }

        let maxResolvedLayer = layerByID.values.max() ?? 0
        var inCycleIDs = Set<String>()
        for item in scopedItems where layerByID[item.id] == nil {
            layerByID[item.id] = maxResolvedLayer + 1
            inCycleIDs.insert(item.id)
        }

        var rowIndexByLayer: [Int: Int] = [:]
        let orderedItems = scopedItems.sorted { ($0.priority, $0.id) < ($1.priority, $1.id) }
        var nodes: [GraphNode] = []
        nodes.reserveCapacity(orderedItems.count)
        for item in orderedItems {
            let layer = layerByID[item.id] ?? 0
            let order = rowIndexByLayer[layer, default: 0]
            rowIndexByLayer[layer] = order + 1
            let openDeps = item.dependsOn.filter { depID in
                if let dep = byID[depID] { return dep.status != .closed }
                return false
            }
            let blockCount = (outgoing[item.id] ?? []).count
            let isSelfDep = item.dependsOn.contains(item.id)
            nodes.append(GraphNode(
                id: item.id,
                title: item.title,
                status: item.status,
                priority: item.priority,
                layer: layer,
                order: order,
                blocked: item.status == .blocked || !openDeps.isEmpty,
                blockedBy: openDeps.count,
                blocks: blockCount,
                bottleneck: nil,
                focus: item.id == request.id,
                inCycle: inCycleIDs.contains(item.id) ? true : nil,
                missing: nil,
                onChain: nil,
                ready: item.status == .open && openDeps.isEmpty,
                selfDependency: isSelfDep ? true : nil
            ))
        }

        return GraphReport(
            domain: "tasks",
            title: "Task graph",
            state: .connected,
            source: "sandbox",
            summary: "\(nodes.count) tasks, \(edges.count) dependencies",
            reason: nil,
            howToConnect: nil,
            setup: nil,
            demo: false,
            schemaVersion: Contract.supportedSchemaVersion,
            mode: request.id == nil ? "whole" : "focus",
            nodes: nodes,
            total: nodes.count,
            edges: edges,
            layers: nil,
            outline: nil,
            chain: nil,
            components: nil,
            crossLinks: nil,
            cycles: nil,
            depth: request.depth,
            focus: request.id,
            hidden: nil,
            isolated: nil,
            marksSource: nil,
            openBlockers: nil,
            selfDependencies: nil,
            unblocks: nil
        )
    }
}
