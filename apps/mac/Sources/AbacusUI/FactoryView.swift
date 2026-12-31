import AbacusKit
import SwiftUI

enum FactoryNavigationTarget: Equatable, Sendable {
    case tasks(id: String)
    case agents(id: String?)
    case queues

    var section: AppSection {
        switch self {
        case .tasks: .tasks
        case .agents: .agents
        case .queues: .queues
        }
    }
}

struct FactoryInspectorItem: Identifiable, Equatable, Sendable {
    enum SourceKind: Equatable, Sendable {
        case attention
        case laneItem
        case event
    }

    let id: String
    let sourceKind: SourceKind
    let kind: String
    let title: String?
    let host: String?
    let state: String
    let step: String?
    let workflow: String?
    let actor: String?
    let duration: String?
    let detail: String?
    let transition: String?
    let timestamp: String?
    let tone: FactoryTone
    /// The coding agent behind this row. Lane and attention ids are the agent's repo, not its id.
    let agentID: String?

    init(attention: FactoryAttentionItem, lanes: [FactoryHostLane] = []) {
        // Agent attention carries only the repo name; find its lane item, unless a run owns that id.
        let matches = lanes.flatMap(\.items).filter { $0.id == attention.id }
        let agent = attention.host == "local" && !matches.contains { $0.kind == "run" }
            ? matches.first { $0.kind == "agent" && $0.tone == attention.tone } : nil
        self.agentID = agent.flatMap(Self.agentID(of:))
        self.id = attention.id
        self.sourceKind = .attention
        self.kind = attention.kind
        self.title = nil
        self.host = attention.host
        self.state = attention.reason
        self.step = nil
        self.workflow = nil
        self.actor = nil
        self.duration = nil
        self.detail = attention.detail
        self.transition = nil
        self.timestamp = attention.since
        self.tone = attention.tone
    }

    /// Lane keys are `agent:<host>:<agent id>`.
    private static func agentID(of item: FactoryLaneItem) -> String? {
        guard item.kind == "agent" else { return nil }
        return item.key.split(separator: ":", maxSplits: 2).dropFirst(2).first.map(String.init)
    }

    init(laneItem: FactoryLaneItem) {
        self.agentID = Self.agentID(of: laneItem)
        self.id = laneItem.id
        self.sourceKind = .laneItem
        self.kind = laneItem.kind
        self.title = laneItem.title
        self.host = laneItem.host
        self.state = laneItem.stalled ? "stalled" : laneItem.state
        self.step = laneItem.step
        self.workflow = laneItem.workflow
        self.actor = laneItem.actor
        self.duration = laneItem.duration
        self.detail = laneItem.detail
        self.transition = nil
        self.timestamp = nil
        self.tone = laneItem.tone
    }

    init(event: FactoryEvent) {
        self.agentID = nil
        self.id = event.id
        self.sourceKind = .event
        self.kind = "event"
        self.title = event.title
        self.host = event.host
        self.state = event.toStage
        self.step = nil
        self.workflow = nil
        self.actor = nil
        self.duration = nil
        self.detail = event.detail
        self.transition = "\(event.fromStage) → \(event.toStage)"
        self.timestamp = event.at
        self.tone = event.tone
    }

    var clipboardSummary: String {
        var parts = [Sanitize.line(id)]
        if let title, !title.isEmpty { parts.append(Sanitize.line(title)) }
        parts.append("[\(Sanitize.line(state))]")
        if let host, !host.isEmpty { parts.append("@\(Sanitize.line(host))") }
        if let step, !step.isEmpty { parts.append(Sanitize.line(step)) }
        if let detail, !detail.isEmpty { parts.append("— \(Sanitize.line(detail))") }
        return parts.joined(separator: " ")
    }
}

struct FactoryView: View {
    private struct ProbeReloadKey: Equatable {
        let generation: Int
        let queuesAt: Date?
        let agentsAt: Date?
    }

    let model: AppModel
    @Environment(\.openURL) private var openURL
    @State private var searchText = ""
    @State private var attentionOnly = false
    @State private var selectedHost: String?
    @State private var collapsedHosts: Set<String> = []
    @State private var inspectedItem: FactoryInspectorItem?
    @State private var probeCards: [ProbeCardPayload] = []
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    #endif

    private var probeReloadKey: ProbeReloadKey {
        ProbeReloadKey(
            generation: model.store.generation,
            queuesAt: model.queues.refreshedAt,
            agentsAt: model.agents.refreshedAt
        )
    }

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
        filterable
            .task(id: probeReloadKey) {
                await reloadProbeCards()
            }
            .sheet(item: $inspectedItem) { item in
                FactoryInspectorSheet(
                    item: item,
                    canOpen: !model.hides(Self.navigationTarget(for: item).section),
                    onOpenTarget: { target in
                        inspectedItem = nil
                        navigate(to: target)
                    },
                    onFilterHost: { host in
                        inspectedItem = nil
                        selectedHost = host
                    }
                )
            }
    }

    /// The window already has a search field (everything), and a toolbar holds only one: a second `.searchable` makes
    /// AppKit abort. So the Mac filters this screen with a field of its own, like Tasks does.
    @ViewBuilder
    private var filterable: some View {
        #if os(macOS)
        screen.screenToolbar(model) {
            ToolbarItem {
                TextField("Filter factory", text: $searchText).filterField().accessibilityLabel("Filter factory")
            }
        }
        #else
        screen.screenToolbar(model).searchable(text: $searchText)
        #endif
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
            let allHosts = Self.hosts(in: snap, probeCards: probeCards)
            let activeHost = allHosts.first { $0.caseInsensitiveCompare(selectedHost ?? "") == .orderedSame }
            let filtered = Self.filter(snapshot: snap, query: searchText, attentionOnly: attentionOnly, host: activeHost)
            let visibleProbeCards = ProbeCardDeckView.filter(
                cards: probeCards,
                query: searchText,
                host: activeHost,
                attentionOnly: attentionOnly
            )
            List {
                summarySection(snap, allHosts: allHosts, activeHost: activeHost)
                if !filtered.attention.isEmpty {
                    needsYouSection(filtered.attention, lanes: snap.lanes)
                }
                if !filtered.lanes.isEmpty {
                    lanesSection(filtered.lanes)
                }
                if !visibleProbeCards.isEmpty {
                    probeCardsSection(visibleProbeCards)
                }
                if !filtered.events.isEmpty {
                    eventsSection(filtered.events)
                }
            }
            .refreshable {
                await refreshFactory()
            }
            .overlay {
                if snap.attention.isEmpty && snap.lanes.isEmpty && snap.events.isEmpty && probeCards.isEmpty {
                    EmptyState("Factory is idle", symbol: "gearshape.2")
                } else if filtered.attention.isEmpty && filtered.lanes.isEmpty && filtered.events.isEmpty && visibleProbeCards.isEmpty {
                    VStack(spacing: Space.md) {
                        ContentUnavailableView.search(text: searchText)
                        if activeHost != nil || attentionOnly {
                            Button("Show all of them") {
                                selectedHost = nil
                                attentionOnly = false
                                searchText = ""
                            }
                            .buttonStyle(.bordered)
                        }
                    }
                }
            }
        }
    }

    static func hosts(in snapshot: FactorySnapshot) -> [String] {
        hosts(in: snapshot, probeCards: [])
    }

    static func hosts(in snapshot: FactorySnapshot, probeCards: [ProbeCardPayload]) -> [String] {
        var seen = Set<String>()
        var result: [String] = []
        for lane in snapshot.lanes {
            let clean = Sanitize.line(lane.host).trimmingCharacters(in: .whitespacesAndNewlines)
            guard !clean.isEmpty else { continue }
            if seen.insert(clean.lowercased()).inserted {
                result.append(clean)
            }
        }
        for card in probeCards {
            guard let rawHost = card.host else { continue }
            let clean = Sanitize.line(rawHost).trimmingCharacters(in: .whitespacesAndNewlines)
            guard !clean.isEmpty else { continue }
            if seen.insert(clean.lowercased()).inserted {
                result.append(clean)
            }
        }
        return result
    }

    static func safeActionURL(_ raw: String?) -> URL? {
        guard let raw, !raw.isEmpty else { return nil }
        guard !raw.utf8.contains(where: { $0 < 0x20 || $0 == 0x7F }) else { return nil }
        guard let components = URLComponents(string: raw),
              let scheme = components.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let host = components.host, !host.isEmpty,
              components.user == nil && components.password == nil else {
            return nil
        }
        return components.url
    }

    private func refreshFactory() async {
        if let backend = model.api as? SandboxFleetBackend {
            await backend.invalidateCache()
        }
        await reloadProbeCards(force: true)
        await model.refreshCurrent()
    }

    private func reloadProbeCards(force: Bool = false) async {
        guard let provider = model.api as? any ProbeCardProviding else {
            if !probeCards.isEmpty { probeCards = [] }
            return
        }
        let cards = await provider.probeCards(force: force)
        guard !Task.isCancelled else { return }
        if cards != probeCards {
            probeCards = cards
        }
    }

    private func handleProbeCardAction(_ action: ProbeCardAction) {
        switch action.kind {
        case .refresh:
            PlatformHaptics.selection()
            Task {
                await refreshFactory()
            }
        case .copy:
            if let value = action.value {
                Pasteboard.copy(value)
                PlatformHaptics.success()
            }
        case .openURL:
            if let url = Self.safeActionURL(action.url) {
                openURL(url)
            } else {
                PlatformHaptics.warning()
            }
        case .pigeonCall, .rexFocus, .unknown:
            PlatformHaptics.warning()
        }
    }

    static func toggleHostCollapsed(_ host: String, in collapsed: inout Set<String>) {
        let key = host.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !key.isEmpty else { return }
        if !collapsed.insert(key).inserted {
            collapsed.remove(key)
        }
    }

    static func isHostCollapsed(_ host: String, in collapsed: Set<String>) -> Bool {
        collapsed.contains(host.trimmingCharacters(in: .whitespacesAndNewlines).lowercased())
    }

    static func navigationTarget(for item: FactoryInspectorItem) -> FactoryNavigationTarget {
        if let agentID = item.agentID { return .agents(id: agentID) }
        switch item.sourceKind {
        case .laneItem:
            if item.kind.lowercased() == "agent" {
                return .agents(id: nil)
            }
            return .tasks(id: item.id)
        case .attention:
            switch item.kind.lowercased() {
            case "quota":
                return .agents(id: nil)
            case "unreachable":
                return .queues
            default:
                return .tasks(id: item.id)
            }
        case .event:
            return .tasks(id: item.id)
        }
    }

    static func filter(
        snapshot: FactorySnapshot,
        query: String,
        attentionOnly: Bool
    ) -> (attention: [FactoryAttentionItem], lanes: [FactoryHostLane], events: [FactoryEvent]) {
        filter(snapshot: snapshot, query: query, attentionOnly: attentionOnly, host: nil)
    }

    static func filter(
        snapshot: FactorySnapshot,
        query: String,
        attentionOnly: Bool,
        host: String?
    ) -> (attention: [FactoryAttentionItem], lanes: [FactoryHostLane], events: [FactoryEvent]) {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let hostNeedle = host?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""

        let attention = snapshot.attention.filter { item in
            if !hostNeedle.isEmpty {
                let itemHost = item.host?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
                let itemID = item.id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                if itemHost != hostNeedle && itemID != hostNeedle {
                    return false
                }
            }
            guard !needle.isEmpty else { return true }
            return [item.kind, item.id, item.host ?? "", item.reason, item.detail ?? ""]
                .contains { $0.lowercased().contains(needle) }
        }

        let lanes: [FactoryHostLane] = snapshot.lanes.compactMap { lane in
            if !hostNeedle.isEmpty, lane.host.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() != hostNeedle {
                return nil
            }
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
            if !hostNeedle.isEmpty {
                let evHost = ev.host?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
                if evHost != hostNeedle {
                    return false
                }
            }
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

    private func navigate(to target: FactoryNavigationTarget) {
        switch target {
        case .tasks(let id):
            model.reveal(task: id)
        case .agents(let id):
            if let id { model.selectedAgentID = id }
            model.selection = .agents
        case .queues:
            model.selection = .queues
        }
    }

    @ViewBuilder
    private func summarySection(_ snap: FactorySnapshot, allHosts: [String], activeHost: String?) -> some View {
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
            if allHosts.count > 1 || activeHost != nil {
                hostFilterBar(snap: snap, allHosts: allHosts, activeHost: activeHost)
            }
        }
    }

    @ViewBuilder
    private func hostFilterBar(snap: FactorySnapshot, allHosts: [String], activeHost: String?) -> some View {
        let laneByHost = Dictionary(
            snap.lanes.map { ($0.host.lowercased(), $0) },
            uniquingKeysWith: { first, _ in first }
        )
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Space.xs) {
                Button("All") {
                    selectedHost = nil
                }
                .buttonStyle(.borderedProminent)
                .tint(activeHost == nil ? Tone.accent.color : Color.secondary.opacity(Fade.border))
                .controlSize(.small)

                ForEach(allHosts, id: \.self) { host in
                    let isSelected = activeHost?.caseInsensitiveCompare(host) == .orderedSame
                    let lane = laneByHost[host.lowercased()]
                    let isOffline = lane?.offline == true
                    let hasAlert = (lane?.stalledCount ?? 0) > 0 || (lane?.blockedCount ?? 0) > 0
                    let pillTint: Color = if isSelected {
                        Tone.accent.color
                    } else if isOffline {
                        Tone.danger.color.opacity(Fade.quiet)
                    } else if hasAlert {
                        Tone.warning.color.opacity(Fade.quiet)
                    } else {
                        Color.secondary.opacity(Fade.border)
                    }
                    let countLabel = lane.map { isOffline ? host : "\(host) (\($0.items.count))" } ?? host
                    Button {
                        selectedHost = isSelected ? nil : host
                    } label: {
                        HStack(spacing: Space.xxs) {
                            if isOffline {
                                Image(systemName: "wifi.slash")
                            }
                            Text(verbatim: countLabel)
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(pillTint)
                    .controlSize(.small)
                }
            }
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
    private func needsYouSection(_ items: [FactoryAttentionItem], lanes: [FactoryHostLane]) -> some View {
        Section("Needs You / Blocked") {
            ForEach(items, id: \.stableID) { item in
                let inspected = FactoryInspectorItem(attention: item, lanes: lanes)
                Button {
                    inspectedItem = inspected
                } label: {
                    RowContainer {
                        HStack(spacing: Space.sm) {
                            StatusBadge(
                                verbatim: item.reason,
                                symbol: item.tone == .fail ? "exclamationmark.octagon.fill" : "exclamationmark.triangle.fill",
                                tone: item.tone.uiTone
                            )
                            Safe(item.id, selectable: false).font(.sectionTitle)
                            Spacer()
                            if let host = item.host {
                                Safe(host, selectable: false).foregroundStyle(.secondary).font(.caption)
                            }
                            if let since = item.since {
                                Safe(since, selectable: false).foregroundStyle(.secondary).font(.caption)
                            }
                            Image(systemName: "chevron.right")
                                .font(.caption)
                                .foregroundStyle(.tertiary)
                        }
                        if let detail = item.detail {
                            Safe(detail, selectable: false).foregroundStyle(.secondary).lineLimit(2)
                        }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .contextMenu { itemContextMenu(for: inspected) }
            }
        }
    }

    @ViewBuilder
    private func lanesSection(_ lanes: [FactoryHostLane]) -> some View {
        Section {
            ForEach(lanes) { lane in
                let collapsed = Self.isHostCollapsed(lane.host, in: collapsedHosts)
                VStack(alignment: .leading, spacing: Space.xs) {
                    Button {
                        Self.toggleHostCollapsed(lane.host, in: &collapsedHosts)
                    } label: {
                        HStack(spacing: Space.sm) {
                            if !lane.items.isEmpty {
                                Image(systemName: collapsed ? "chevron.right" : "chevron.down")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            Label { Safe(lane.host, selectable: false).font(.sectionTitle) } icon: {
                                Image(systemName: lane.offline ? "exclamationmark.icloud" : "desktopcomputer")
                            }
                            if lane.offline {
                                StatusBadge("offline", symbol: "wifi.slash", tone: .danger)
                            }
                            Spacer()
                            if let spend = lane.spendSummary {
                                Safe(spend, selectable: false).font(.caption).monospacedDigit().foregroundStyle(.secondary)
                            }
                            if let quota = lane.quotaSummary {
                                Safe(quota, selectable: false).font(.caption).monospacedDigit().foregroundStyle(.secondary)
                            }
                            if lane.stalledCount > 0 {
                                StatusBadge("\(lane.stalledCount) stalled", symbol: "exclamationmark.triangle.fill", tone: .danger)
                            }
                            if lane.blockedCount > 0 {
                                StatusBadge("\(lane.blockedCount) blocked", symbol: "pause.circle.fill", tone: .warning)
                            }
                            StatusBadge("\(lane.activeCount) active", symbol: "bolt.fill", tone: lane.activeCount > 0 ? .success : .neutral)
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .contextMenu {
                        Button("Show \(Sanitize.line(lane.host))") {
                            selectedHost = lane.host
                        }
                        Button("Copy Details") {
                            Pasteboard.copy(Sanitize.line(lane.host))
                        }
                    }

                    if !collapsed {
                        ForEach(lane.items, id: \.key) { item in
                            let inspected = FactoryInspectorItem(laneItem: item)
                            Button {
                                inspectedItem = inspected
                            } label: {
                                HStack(spacing: Space.sm) {
                                    StatusBadge(
                                        verbatim: item.state,
                                        symbol: item.kind == "run" ? "play.circle.fill" : "terminal",
                                        tone: item.tone.uiTone
                                    )
                                    Safe(item.id, selectable: false).lineLimit(1)
                                    if let step = item.step {
                                        Safe(step, selectable: false).foregroundStyle(.secondary).lineLimit(1)
                                    }
                                    Spacer()
                                    if let actor = item.actor {
                                        Safe(actor, selectable: false).foregroundStyle(.secondary).font(.caption)
                                    }
                                    if let duration = item.duration {
                                        Safe(duration, selectable: false).foregroundStyle(.secondary).font(.caption).monospacedDigit()
                                    }
                                    Image(systemName: "chevron.right")
                                        .font(.caption)
                                        .foregroundStyle(.tertiary)
                                }
                                .padding(.leading, Space.md)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .contextMenu { itemContextMenu(for: inspected) }
                        }
                    }
                }
                .padding(.vertical, Space.xxs)
            }
        } header: {
            HStack {
                Text("Live Host Lanes")
                Spacer()
                if !collapsedHosts.isEmpty {
                    Button("Show all of them") {
                        collapsedHosts.removeAll()
                    }
                    .font(.caption)
                }
            }
        }
    }

    @ViewBuilder
    private func probeCardsSection(_ cards: [ProbeCardPayload]) -> some View {
        Section("Host Cards") {
            ProbeCardDeckView(cards: cards, onAction: handleProbeCardAction)
                .listRowInsets(EdgeInsets(top: Space.xs, leading: Space.xs, bottom: Space.xs, trailing: Space.xs))
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
        }
    }

    @ViewBuilder
    private func eventsSection(_ events: [FactoryEvent]) -> some View {
        Section("Moving Cards") {
            ForEach(Array(events.enumerated()), id: \.offset) { _, event in
                let inspected = FactoryInspectorItem(event: event)
                Button {
                    inspectedItem = inspected
                } label: {
                    HStack(spacing: Space.sm) {
                        StatusBadge(
                            verbatim: event.toStage,
                            symbol: "arrow.right.circle.fill",
                            tone: event.tone.uiTone
                        )
                        Safe(event.title ?? event.id, selectable: false).lineLimit(1)
                        Spacer()
                        Safe("\(event.fromStage) → \(event.toStage)", selectable: false)
                            .foregroundStyle(.secondary)
                            .font(.caption)
                        if let host = event.host {
                            Safe(host, selectable: false).foregroundStyle(.secondary).font(.caption)
                        }
                        if let at = event.at {
                            Safe(at, selectable: false).foregroundStyle(.secondary).font(.caption)
                        }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .contextMenu { itemContextMenu(for: inspected) }
            }
        }
    }

    @ViewBuilder
    private func itemContextMenu(for item: FactoryInspectorItem) -> some View {
        let target = Self.navigationTarget(for: item)
        if !model.hides(target.section) {
            Button("Open \(target.section.title)") {
                navigate(to: target)
            }
        }
        if let host = item.host, !host.isEmpty {
            Button("Show \(Sanitize.line(host))") {
                selectedHost = host
            }
        }
        Button("Copy Details") {
            Pasteboard.copy(item.clipboardSummary)
        }
    }
}

private struct FactoryInspectorSheet: View {
    let item: FactoryInspectorItem
    let canOpen: Bool
    let onOpenTarget: @MainActor (FactoryNavigationTarget) -> Void
    let onFilterHost: @MainActor (String) -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        let target = FactoryView.navigationTarget(for: item)
        NavigationStack {
            Form {
                Section("Summary") {
                    KeyValueRow("ID", item.id, mono: true)
                    if let title = item.title, !title.isEmpty {
                        KeyValueRow("Title", title)
                    }
                    LabeledContent("State") {
                        StatusBadge(
                            verbatim: item.state,
                            symbol: item.tone == .fail ? "exclamationmark.octagon.fill" : "circle.fill",
                            tone: item.tone.uiTone
                        )
                    }
                    KeyValueRow("Type", item.kind, mono: true)
                    if let host = item.host, !host.isEmpty {
                        KeyValueRow("Host name", host, mono: true)
                    }
                    if let step = item.step, !step.isEmpty {
                        KeyValueRow("Where", step, mono: true)
                    }
                    if let transition = item.transition, !transition.isEmpty {
                        KeyValueRow("Status", transition)
                    }
                    if let workflow = item.workflow, !workflow.isEmpty {
                        KeyValueRow("Queue", workflow, mono: true)
                    }
                    if let actor = item.actor, !actor.isEmpty {
                        KeyValueRow("Assignee", actor, mono: true)
                    }
                    if let duration = item.duration, !duration.isEmpty {
                        KeyValueRow("Age", duration, mono: true)
                    }
                    if let timestamp = item.timestamp, !timestamp.isEmpty {
                        KeyValueRow("Updated", timestamp, mono: true)
                    }
                    if let detail = item.detail, !detail.isEmpty {
                        KeyValueRow("Message", detail)
                    }
                }

                Section {
                    HStack(spacing: Space.sm) {
                        if canOpen {
                            Button("Open \(target.section.title)") {
                                onOpenTarget(target)
                            }
                            .buttonStyle(.borderedProminent)
                        }

                        if let host = item.host, !host.isEmpty {
                            Button("Show \(Sanitize.line(host))") {
                                onFilterHost(host)
                            }
                            .buttonStyle(.bordered)
                        }

                        Button("Copy Details") {
                            Pasteboard.copy(item.clipboardSummary)
                        }
                        .buttonStyle(.bordered)
                    }
                }
            }
            .formStyle(.grouped)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: Layout.sheetMinWidth, idealWidth: Layout.sheetIdealWidth, minHeight: Layout.sheetMinHeight)
        #else
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        #endif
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
        .padding(Space.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
        .liquidGlassCard(tone: tone == .neutral ? nil : tone, prominence: .subtle)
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
