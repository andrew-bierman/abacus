import AbacusKit
import SwiftUI

struct FactoryView: View {
    let model: AppModel
    @State private var searchText = ""
    @State private var attentionOnly = false
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    #endif

    private var isCompactWidth: Bool {
        #if os(iOS)
        horizontalSizeClass == .compact
        #else
        false
        #endif
    }

    private var snapshot: FactorySnapshot {
        FactorySnapshot.build(queues: model.queues.value, agents: model.agents.value)
    }

    private var isInitialLoading: Bool {
        model.queues.value == nil && model.agents.value == nil && (model.queues.isLoading || model.agents.isLoading)
    }

    var body: some View {
        screen.screenToolbar(model)
    }

    @ViewBuilder
    private var screen: some View {
        if isInitialLoading {
            ProgressView("Loading factory...")
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else if model.queues.value == nil, model.agents.value == nil, let err = model.queues.error ?? model.agents.error {
            EmptyState(LocalizedStringKey(err.userMessage), symbol: "exclamationmark.triangle")
        } else {
            let snap = snapshot
            let filtered = Self.filter(snapshot: snap, query: searchText, attentionOnly: attentionOnly)
            List {
                summarySection(snap)
                if !filtered.attention.isEmpty {
                    needsYouSection(filtered.attention)
                }
                if !filtered.lanes.isEmpty {
                    lanesSection(filtered.lanes)
                }
                if !filtered.events.isEmpty {
                    eventsSection(filtered.events)
                }
            }
            .searchable(text: $searchText)
            .overlay {
                if snap.attention.isEmpty && snap.lanes.isEmpty && snap.events.isEmpty {
                    EmptyState("Factory is idle", symbol: "gearshape.2")
                } else if filtered.attention.isEmpty && filtered.lanes.isEmpty && filtered.events.isEmpty {
                    ContentUnavailableView.search(text: searchText)
                }
            }
        }
    }

    static func filter(
        snapshot: FactorySnapshot,
        query: String,
        attentionOnly: Bool
    ) -> (attention: [FactoryAttentionItem], lanes: [FactoryHostLane], events: [FactoryEvent]) {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()

        let attention = snapshot.attention.filter { item in
            guard !needle.isEmpty else { return true }
            return [item.kind, item.id, item.host ?? "", item.reason, item.detail ?? ""]
                .contains { $0.lowercased().contains(needle) }
        }

        let lanes: [FactoryHostLane] = snapshot.lanes.compactMap { lane in
            let hostMatches = !needle.isEmpty && (
                lane.host.lowercased().contains(needle) ||
                    (lane.spendSummary?.lowercased().contains(needle) ?? false) ||
                    (lane.offline && "offline".contains(needle))
            )
            let keptItems = lane.items.filter { item in
                if attentionOnly && !isAttentionItem(item) {
                    return false
                }
                if needle.isEmpty || hostMatches {
                    return true
                }
                return [item.id, item.title ?? "", item.host, item.step ?? "", item.state, item.workflow ?? "", item.actor ?? ""]
                    .contains { $0.lowercased().contains(needle) }
            }
            let keepEmptyOfflineLane = lane.offline && keptItems.isEmpty && (needle.isEmpty || hostMatches)
            if keptItems.isEmpty && !keepEmptyOfflineLane {
                return nil
            }
            return FactoryHostLane(
                host: lane.host,
                quotaSummary: lane.quotaSummary,
                spendSummary: lane.spendSummary,
                offline: lane.offline,
                activeCount: lane.activeCount,
                blockedCount: lane.blockedCount,
                stalledCount: lane.stalledCount,
                items: keptItems
            )
        }

        let events = snapshot.events.filter { ev in
            if attentionOnly && ev.tone != .fail && ev.tone != .warn {
                return false
            }
            guard !needle.isEmpty else { return true }
            return [ev.id, ev.title ?? "", ev.fromStage, ev.toStage, ev.host ?? "", ev.detail ?? ""]
                .contains { $0.lowercased().contains(needle) }
        }

        return (attention, lanes, events)
    }

    private static func isAttentionItem(_ item: FactoryLaneItem) -> Bool {
        if item.stalled || item.tone == .fail || item.tone == .warn {
            return true
        }
        let st = item.state.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return st == "blocked" || st == "failed" || st == "waiting" || st == "error" || st == "deferred"
    }

    @ViewBuilder
    private func summarySection(_ snap: FactorySnapshot) -> some View {
        Section {
            if isCompactWidth {
                LazyVGrid(
                    columns: [
                        GridItem(.flexible(), spacing: Space.md),
                        GridItem(.flexible(), spacing: Space.md),
                    ],
                    spacing: Space.md
                ) {
                    summaryTiles(snap)
                }
                .padding(.vertical, Space.xxs)
            } else {
                HStack(spacing: Space.lg) {
                    summaryTiles(snap)
                }
                .padding(.vertical, Space.xxs)
            }
            Toggle("Needs You", isOn: $attentionOnly)
        }
    }

    @ViewBuilder
    private func summaryTiles(_ snap: FactorySnapshot) -> some View {
        MetricTile(title: "Hosts", value: "\(snap.hostCount)", tone: .neutral)
        MetricTile(title: "Runs", value: "\(snap.totalRuns)", tone: snap.totalRuns > 0 ? .accent : .neutral)
        MetricTile(title: "Agents", value: "\(snap.totalAgents)", tone: snap.totalAgents > 0 ? .success : .neutral)
        MetricTile(
            title: "Needs You",
            value: "\(snap.needsYouCount)",
            tone: snap.needsYouCount > 0 ? .danger : .success
        )
    }

    @ViewBuilder
    private func needsYouSection(_ items: [FactoryAttentionItem]) -> some View {
        Section("Needs You / Blocked") {
            ForEach(items, id: \.stableID) { item in
                RowContainer {
                    HStack(spacing: Space.sm) {
                        StatusBadge(
                            verbatim: item.reason,
                            symbol: item.tone == .fail ? "exclamationmark.octagon.fill" : "exclamationmark.triangle.fill",
                            tone: item.tone.uiTone
                        )
                        Safe(item.id).font(.sectionTitle)
                        Spacer()
                        if let host = item.host {
                            Safe(host).foregroundStyle(.secondary).font(.caption)
                        }
                        if let since = item.since {
                            Safe(since).foregroundStyle(.secondary).font(.caption)
                        }
                    }
                    if let detail = item.detail {
                        Safe(detail).foregroundStyle(.secondary).lineLimit(2)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func lanesSection(_ lanes: [FactoryHostLane]) -> some View {
        Section("Live Host Lanes") {
            ForEach(lanes) { lane in
                VStack(alignment: .leading, spacing: Space.xs) {
                    HStack(spacing: Space.sm) {
                        Label { Safe(lane.host).font(.sectionTitle) } icon: {
                            Image(systemName: lane.offline ? "exclamationmark.icloud" : "desktopcomputer")
                        }
                        if lane.offline {
                            StatusBadge(verbatim: "offline", symbol: "wifi.slash", tone: .danger)
                        }
                        Spacer()
                        if let spend = lane.spendSummary {
                            Safe(spend).font(.caption).monospacedDigit().foregroundStyle(.secondary)
                        }
                        if let quota = lane.quotaSummary {
                            Safe(quota).font(.caption).monospacedDigit().foregroundStyle(.secondary)
                        }
                        if lane.stalledCount > 0 {
                            StatusBadge("\(lane.stalledCount) stalled", symbol: "exclamationmark.triangle.fill", tone: .danger)
                        }
                        if lane.blockedCount > 0 {
                            StatusBadge("\(lane.blockedCount) blocked", symbol: "pause.circle.fill", tone: .warning)
                        }
                        StatusBadge("\(lane.activeCount) active", symbol: "bolt.fill", tone: lane.activeCount > 0 ? .success : .neutral)
                    }
                    ForEach(lane.items, id: \.key) { item in
                        HStack(spacing: Space.sm) {
                            StatusBadge(
                                verbatim: item.state,
                                symbol: item.kind == "run" ? "play.circle.fill" : "terminal",
                                tone: item.tone.uiTone
                            )
                            Safe(item.id).lineLimit(1)
                            if let step = item.step {
                                Safe(step).foregroundStyle(.secondary).lineLimit(1)
                            }
                            Spacer()
                            if let actor = item.actor {
                                Safe(actor).foregroundStyle(.secondary).font(.caption)
                            }
                            if let duration = item.duration {
                                Safe(duration).foregroundStyle(.secondary).font(.caption).monospacedDigit()
                            }
                        }
                        .padding(.leading, Space.md)
                    }
                }
                .padding(.vertical, Space.xxs)
            }
        }
    }

    @ViewBuilder
    private func eventsSection(_ events: [FactoryEvent]) -> some View {
        Section("Moving Cards") {
            ForEach(Array(events.enumerated()), id: \.offset) { _, event in
                HStack(spacing: Space.sm) {
                    StatusBadge(
                        verbatim: event.toStage,
                        symbol: "arrow.right.circle.fill",
                        tone: event.tone.uiTone
                    )
                    Safe(event.title ?? event.id).lineLimit(1)
                    Spacer()
                    Safe("\(event.fromStage) → \(event.toStage)")
                        .foregroundStyle(.secondary)
                        .font(.caption)
                    if let host = event.host {
                        Safe(host).foregroundStyle(.secondary).font(.caption)
                    }
                    if let at = event.at {
                        Safe(at).foregroundStyle(.secondary).font(.caption)
                    }
                }
            }
        }
    }
}

private struct MetricTile: View {
    let title: LocalizedStringKey
    let value: String
    let tone: Tone

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xxs) {
            Text(title)
                .font(.caption)
                .foregroundStyle(.secondary)
            Text(verbatim: value)
                .font(.title3.weight(.semibold))
                .monospacedDigit()
                .foregroundStyle(tone == .neutral ? .primary : tone.color)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private extension FactoryTone {
    var uiTone: Tone {
        switch self {
        case .ok: .success
        case .info: .accent
        case .warn: .warning
        case .fail: .danger
        case .muted: .neutral
        }
    }
}
