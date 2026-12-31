import AbacusKit
import Charts
import SwiftUI

/// Pure cross-platform formatting helpers shared by compact iOS/iPadOS cards and desktop tables in Fleet views.
enum CompactDomainFormatting {
    /// Formats `"repo · branch"`, `"repo"`, `"branch"`, or `nil` after sanitizing untrusted strings.
    static func locationLine(repo: String?, branch: String?) -> String? {
        cleanPair(repo, branch)
    }

    /// Formats lease holder and expiry into a single compact metadata line.
    static func leaseSubtitle(holder: String?, expiresAt: String?) -> String? {
        cleanPair(holder, expiresAt)
    }

    private static func cleanPair(_ first: String?, _ second: String?) -> String? {
        let lhs = first.map { Sanitize.line($0).trimmingCharacters(in: .whitespacesAndNewlines) }
        let rhs = second.map { Sanitize.line($0).trimmingCharacters(in: .whitespacesAndNewlines) }
        switch (lhs?.isEmpty == false ? lhs : nil, rhs?.isEmpty == false ? rhs : nil) {
        case let (a?, b?): return "\(a) · \(b)"
        case let (a?, nil): return a
        case let (nil, b?): return b
        case (nil, nil): return nil
        }
    }

    /// Semantic tone for lease state badges so stale leases stand out visually alongside their icon and label.
    static func leaseTone(_ state: LeaseState) -> Tone {
        switch state {
        case .held: .success
        case .stale: .warning
        case .free, .unknown: .neutral
        }
    }
}

struct BoardView: View {
    let model: AppModel
    var body: some View {
        content
            .screenToolbar(model) {
                ToolbarItem {
                    Button { model.write.begin(.boardPost) } label: { Label("New Post", systemImage: "square.and.pencil") }
                        .help("Post to a channel. You review the exact message first.")
                }
            }
    }
    var content: some View {
        DomainScreen(loader: model.board, notice: { notice($0) }) { r in
            List {
                if let s = r.summary { Section { Safe(s).foregroundStyle(.secondary) } }
                if let ch = r.channels, !ch.isEmpty {
                    Section("Channels") {
                        ForEach(ch) { c in
                            LabeledContent { Text("\(c.threads ?? 0) threads") } label: { Label { Safe(c.path) } icon: { Image(systemName: "number") } }
                        }
                    }
                }
                if let th = r.threads, !th.isEmpty {
                    Section("Recent threads") {
                        ForEach(th) { t in
                            RowContainer {
                                HStack { Safe(t.root.author).font(.sectionTitle); if let c = t.root.channel { Safe("#" + c).foregroundStyle(.secondary) }; Spacer(); Text("\(t.replies) replies").foregroundStyle(.secondary) }
                                Safe(t.root.text, multiline: true)
                                    .contextMenu { Button("Reply...") { model.write.begin(.boardReply, taskID: t.root.id) } }
                                if let l = t.last, t.replies > 0 { Safe("\(Sanitize.line(l.author ?? "")): \(Sanitize.line(l.text ?? ""))").foregroundStyle(.secondary).lineLimit(2) }
                                Button("Reply...") { model.write.begin(.boardReply, taskID: t.root.id) }.linkButtonStyle()
                            }
                        }
                    }
                }
                if let ts = r.tasks, !ts.isEmpty {
                    Section("Open tasks") {
                        ForEach(ts) { t in
                            LabeledContent { Safe(t.claimant ?? t.state).foregroundStyle(.secondary) } label: { Safe(t.text) }
                        }
                    }
                }
            }
            .refreshable { await model.refreshCurrent() }
        }
    }
}

struct LeasesView: View {
    let model: AppModel
    @State private var selection: String?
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

    var body: some View {
        screen.screenToolbar(model)
    }

    private var screen: some View {
        DomainScreen(loader: model.leases, notice: { notice($0) }) { r in
            Group {
                if isCompactWidth {
                    List(r.leases) { l in
                        RowContainer {
                            HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                                Safe(l.resource, selectable: false).font(.rowTitle).lineLimit(1)
                                Spacer(minLength: Space.sm)
                                StatusBadge(
                                    verbatim: l.state.label,
                                    symbol: l.state.symbol,
                                    tone: CompactDomainFormatting.leaseTone(l.state)
                                )
                                .font(.rowDetail)
                            }
                            if let subtitle = CompactDomainFormatting.leaseSubtitle(holder: l.holder, expiresAt: l.expiresAt) {
                                Text(verbatim: subtitle)
                                    .rowDetail()
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                            }
                        }
                        .accessibilityElement(children: .combine)
                    }
                    .refreshable { await model.refreshCurrent() }
                } else {
                    Table(r.leases, selection: $selection) {
                        TableColumn("Resource") { l in Safe(l.resource) }
                        TableColumn("State") { l in
                            StatusBadge(
                                verbatim: l.state.label,
                                symbol: l.state.symbol,
                                tone: CompactDomainFormatting.leaseTone(l.state)
                            )
                        }
                        TableColumn("Holder") { l in Safe(l.holder) }
                        TableColumn("Expires") { l in Safe(l.expiresAt) }
                    }
                    .platformNoAlternatingRowBackgrounds()
                }
            }
            .overlay { if r.leases.isEmpty { EmptyState("No leases", symbol: "key") } }
        }
    }
}

/// An issue that needs attention and is also running is listed once, under Needs attention, with its run state beneath;
/// Runs holds only the other runs.
struct QueueSplit {
    let attention: [(QueueAttention, QueueRun?)]
    let runs: [QueueRun]
    init(_ r: QueuesReport) {
        let allRuns = r.runs ?? []
        let allAttention = r.attention ?? []
        guard !allAttention.isEmpty else {
            attention = []
            runs = allRuns
            return
        }
        var firstRunByIssue: [String: QueueRun] = Dictionary(minimumCapacity: allRuns.count)
        for run in allRuns where firstRunByIssue[run.issue] == nil {
            firstRunByIssue[run.issue] = run
        }
        var flagged: Set<String> = Set(minimumCapacity: allAttention.count)
        var paired: [(QueueAttention, QueueRun?)] = []
        paired.reserveCapacity(allAttention.count)
        for item in allAttention {
            flagged.insert(item.issue)
            paired.append((item, firstRunByIssue[item.issue]))
        }
        attention = paired
        runs = allRuns.filter { !flagged.contains($0.issue) }
    }
    static func runText(_ x: QueueRun) -> String {
        // "deferred / deferred" says it once.
        let base: String
        switch (x.state, x.phase) {
        case let (s?, p?): base = s == p ? s : "\(s) / \(p)"
        case let (s?, nil): base = s
        case let (nil, p?): base = p
        case (nil, nil): base = ""
        }
        return x.stalled == true ? "\(base) (stalled)" : base
    }
}

struct QueuesView: View {
    let model: AppModel
    var body: some View {
        screen.screenToolbar(model)
    }
    private var screen: some View {
        DomainScreen(loader: model.queues, notice: { notice($0) }) { r in
            List {
                if let s = r.summary { Section { Safe(s).foregroundStyle(.secondary) } }
                let split = QueueSplit(r)
                if !split.attention.isEmpty {
                    Section("Needs attention") {
                        ForEach(split.attention, id: \.0.id) { x, run in
                            RowContainer {
                                Label { Safe(x.issue) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
                                Safe([x.reason, x.detail].compactMap { $0 }.joined(separator: ": ")).foregroundStyle(.secondary)
                                if let run { Safe("Run: " + QueueSplit.runText(run)).rowDetail() }
                            }
                        }
                    }
                }
                if !split.runs.isEmpty {
                    Section("Runs") {
                        ForEach(split.runs) { x in
                            LabeledContent { Safe(QueueSplit.runText(x)).foregroundStyle(.secondary) } label: { Safe(x.issue) }
                        }
                    }
                }
                if let q = r.queue, !q.isEmpty {
                    Section("Queue") {
                        ForEach(q) { x in
                            if x.blocked == true { LabeledContent { Text("Blocked").foregroundStyle(.secondary) } label: { Safe(x.title ?? x.id) } }
                            else { Safe(x.title ?? x.id) }
                        }
                    }
                }
                if let h = r.history, !h.isEmpty {
                    Section("History") {
                        ForEach(h) { x in
                            if let o = x.outcome { LabeledContent { Safe(o).foregroundStyle(.secondary) } label: { Safe(x.title ?? x.issue) } }
                            else { Safe(x.title ?? x.issue) }
                        }
                    }
                }
            }
            .refreshable { await model.refreshCurrent() }
        }
    }
}

/// The agents table's optional columns at a given width. Agent, State and Task always stay; Last activity, then Context,
/// Branch and Repo join as the table widens.
struct AgentColumns: Hashable {
    let age: Bool, context: Bool, branch: Bool, repo: Bool
    static var core: [CGFloat] { [Column.agent, Column.state, Column.wide].map(ColumnFit.need) }
    init(width: CGFloat) {
        let p = ColumnFit.plan(width: width, core: Self.core, optional: [Column.age, Column.name, Column.branch, Column.person])
        age = p[0]; context = p[1]; branch = p[2]; repo = p[3]
        let shown = [Column.agent, Column.state, Column.wide] + zip([Column.age, Column.name, Column.branch, Column.person], p).filter(\.1).map(\.0)
        tight = width < shown.reduce(ColumnFit.slack) { $0 + $1.ideal + ColumnFit.cellPadding }
    }
    /// Too narrow for every shown column at its preferred width: each then asks for its least. macOS 15 does not shrink a
    /// table's columns from the preferred width by itself.
    let tight: Bool
    func ideal(_ b: Column.Bounds) -> CGFloat { tight ? b.min : b.ideal }
}

struct AgentsView: View {
    @Bindable var model: AppModel
    @State private var tableWidth: CGFloat = .infinity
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

    var body: some View {
        DomainScreen(loader: model.agents, notice: { notice($0) }) { r in
            let cols = AgentColumns(width: tableWidth)
            VStack(spacing: Space.sm) {
                if HostStrip.hasAny(r.host, tokenRate: r.tokenRate) { HostStrip(host: r.host, tokenRate: r.tokenRate) }
                if let limits = r.rateLimits, !limits.isEmpty { RateLimitStrip(limits: limits) }
                Group {
                    if isCompactWidth {
                        List(r.agents) { a in
                            Button {
                                PlatformHaptics.selection()
                                model.selectedAgentID = a.id
                            } label: {
                                CompactAgentCardRow(agent: a).contentShape(Rectangle()) // the whole card is tappable
                            }
                            .buttonStyle(.plain)
                        }
                        .refreshable { await model.refreshCurrent() }
                    } else {
                        Table(r.agents, selection: $model.selectedAgentID) {
                            TableColumn("Agent") { a in Safe(a.harness).accessibilityLabel(A11y.agent(a)).lineLimit(1) }.width(min: Column.agent.min, ideal: cols.ideal(Column.agent))
                            TableColumn("State") { a in StatusBadge(verbatim: a.state.label, symbol: a.state.symbol, tone: a.state.tone) }.width(min: Column.state.min, ideal: cols.ideal(Column.state))
                            if cols.repo { TableColumn("Repo") { a in Safe(a.repo, selectable: false).lineLimit(1) }.width(min: Column.person.min, ideal: cols.ideal(Column.person)) }
                            if cols.branch { TableColumn("Branch") { a in Safe(a.branch, selectable: false).lineLimit(1) }.width(min: Column.branch.min, ideal: cols.ideal(Column.branch)) }
                            TableColumn("Task") { a in Safe(a.task, selectable: false).lineLimit(1).truncationMode(.tail) }.width(min: Column.wide.min, ideal: cols.ideal(Column.wide))
                            if cols.context {
                                TableColumn("Context") { a in
                                    if let p = a.contextPct { ContextBar(pct: p, tokens: a.contextTokens, window: a.contextWindow).frame(maxWidth: RowMetrics.cellGauge) } else { Text(verbatim: "") }
                                }.width(min: Column.name.min, ideal: cols.ideal(Column.name))
                            }
                            if cols.age { TableColumn("Last activity") { a in a.lastActivity.map { Text(verbatim: Sanitize.line(TimeText.relative($0))).lineLimit(1).help(Sanitize.line($0)) } }.width(min: Column.age.min, ideal: cols.ideal(Column.age)) }
                        }
                        .platformNoAlternatingRowBackgrounds()
                        .id(cols) // a table keeps the widths it was made with, so a different set of columns is a new table
                        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { tableWidth = $0 }
                    }
                }
                .overlay { if r.agents.isEmpty { EmptyState("No agents running", symbol: "terminal") } }
            }
        }
        .screenToolbar(model)
    }
}

/// Multi-line adaptive card row rendered for each coding agent on compact iPhone/iPad widths
/// where SwiftUI `Table` would collapse to a single column.
private struct CompactAgentCardRow: View {
    let agent: Agent

    var body: some View {
        RowContainer {
            HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                Safe(agent.harness, selectable: false).font(.sectionTitle).lineLimit(1)
                Spacer(minLength: Space.sm)
                StatusBadge(verbatim: agent.state.label, symbol: agent.state.symbol, tone: agent.state.tone)
                    .font(.rowDetail)
            }
            if let loc = CompactDomainFormatting.locationLine(repo: agent.repo, branch: agent.branch) {
                Text(verbatim: loc)
                    .font(.codeCaption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            if let task = agent.task, !task.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Safe(task, selectable: false)
                    .rowDetail()
                    .lineLimit(2)
            }
            if agent.contextPct != nil || agent.lastActivity != nil {
                HStack(spacing: Space.sm) {
                    if let pct = agent.contextPct {
                        ContextBar(pct: pct, tokens: agent.contextTokens, window: agent.contextWindow)
                            .frame(maxWidth: RowMetrics.cellGauge)
                    }
                    Spacer(minLength: Space.xs)
                    if let last = agent.lastActivity {
                        Text(verbatim: Sanitize.line(TimeText.relative(last)))
                            .rowDetail()
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}

/// A compact strip of the machine's CPU, memory and load. Wraps onto more lines where one is too short,
/// and hides automatically when no vitals are available.
struct HostStrip: View {
    let host: HostVitals?
    let tokenRate: Double?
    static func hasAny(_ h: HostVitals?, tokenRate: Double?) -> Bool {
        tokenRate != nil || h.map { cpuText($0) != nil || memText($0) != nil || loadText($0) != nil } == true
    }
    static func cpuText(_ h: HostVitals) -> String? { h.cpuPercent.map { "\(Int(min(100, max(0, $0)).rounded()))%" } }
    static func memText(_ h: HostVitals) -> String? {
        guard let u = h.memUsed, let t = h.memTotal, t > 0 else { return nil }
        return String(format: "%.1f / %.1f GB", Double(u) / 1_073_741_824, Double(t) / 1_073_741_824)
    }
    static func loadText(_ h: HostVitals) -> String? {
        guard let l = h.load, l.count == 3 else { return nil }
        return String(format: "%.2f %.2f %.2f", l[0], l[1], l[2])
    }
    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Space.xl) { items }
            LazyVGrid(columns: [GridItem(.adaptive(minimum: Layout.fieldWidth), alignment: .leading)], alignment: .leading, spacing: Space.xs) { items }
        }
        .font(.callout)
        .screenInset()
        .frame(maxWidth: .infinity, alignment: .leading)
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityElement(children: .combine)
    }
    @ViewBuilder private var items: some View {
        if let h = host {
            if let c = Self.cpuText(h) { item(Text("CPU"), c) }
            if let m = Self.memText(h) { item(Text("Memory"), m) }
            if let l = Self.loadText(h) { item(Text("Load"), l) }
        }
        if let r = tokenRate { item(Text("Token rate"), "\(Int(r)) per minute") }
    }
    private func item(_ title: Text, _ value: String) -> some View {
        HStack(spacing: Space.sm) { title.foregroundStyle(.secondary); Text(verbatim: value).monospacedDigit() }
            .lineLimit(1).fixedSize()
    }
}

/// One line of gauges per harness: how much of its 5-hour and 7-day allowance is used.
struct RateLimitStrip: View {
    let limits: [RateLimit]
    var body: some View {
        // Scroll only when the cards don't fit: an always-visible scroll bar ignores `.scrollIndicators(.hidden)`
        // and would otherwise cover the foot of the cards.
        ViewThatFits(in: .horizontal) {
            cards
            ScrollView(.horizontal) { cards.padding(.bottom, Self.scrollBarRoom) }
                .scrollIndicators(.hidden)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .fixedSize(horizontal: false, vertical: true) // as tall as its cards, so the table below keeps the room
    }
    private var cards: some View {
        HStack(alignment: .top, spacing: Space.lg) {
            ForEach(limits, id: \.harness) { l in
                GroupBox {
                    VStack(alignment: .leading, spacing: Space.sm) {
                        HStack { Safe(l.harness).font(.sectionTitle); if l.stale == true { Pill("out of date", tone: .warning) } }
                        LimitGauge(title: "5 hours", pct: l.fiveHourPct, resets: l.fiveHourResetsAt, stale: l.stale == true)
                        LimitGauge(title: Self.windowTitle(l.longWindowMinutes), pct: l.sevenDayPct, resets: l.sevenDayResetsAt, stale: l.stale == true)
                    }.frame(width: Layout.gaugeCard)
                }
            }
        }
        .screenInset()
    }
    private static var scrollBarRoom: CGFloat {
        #if os(macOS)
        NSScroller.preferredScrollerStyle == .legacy ? NSScroller.scrollerWidth(for: .regular, scrollerStyle: .legacy) : 0
        #else
        0
        #endif
    }
    nonisolated static func windowTitle(_ minutes: Int?) -> String {
        guard let m = minutes else { return "7 days" }
        if m % 1440 == 0 { return m == 1440 ? "1 day" : "\(m / 1440) days" }
        return m == 60 ? "1 hour" : "\(m / 60) hours"
    }
}

struct LimitGauge: View, Equatable {
    let title: String
    let pct: Double?
    let resets: String?
    let stale: Bool
    var body: some View {
        RowContainer {
            Gauge(value: min(100, max(0, pct ?? 0)), in: 0...100) { Text(verbatim: title) } currentValueLabel: {
                if let pct { Text(verbatim: "\(Int(pct.rounded()))%") } else { Text("n/a") }
            }
            .gaugeStyle(.accessoryLinearCapacity)
            .tint(Self.tint(pct))
            .opacity(stale ? Fade.stale : 1)
            if let r = resets { Text(verbatim: Sanitize.line(TimeText.resets(r))).font(.canvasDetail).foregroundStyle(.secondary).help(Sanitize.line(r)) }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(A11y.gauge(title, pct: pct, stale: stale))
    }
    static func tint(_ p: Double?) -> Color { Tone.usage(p).color }
}

struct ContextBar: View, Equatable {
    let pct: Double
    let tokens: Int?
    let window: Int?
    var body: some View {
        ProgressView(value: min(100, max(0, pct)), total: 100)
            .tint(LimitGauge.tint(pct))
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(A11y.context(pct: pct, tokens: tokens, window: window))
            .help(A11y.context(pct: pct, tokens: tokens, window: window))
    }
}

struct AgentInspector: View {
    let agent: Agent
    var body: some View {
        Form {
            Section("Agent") {
                LabeledContent("Harness") { Safe(agent.harness) }
                LabeledContent("State") { Text(verbatim: agent.state.label) }
                LabeledContent("Model") { Safe(agent.model) }
                LabeledContent("Task") { Safe(agent.task) }
            }
            Section("Where") {
                LabeledContent("Repo") { Safe(agent.repo) }
                LabeledContent("Branch") { Safe(agent.branch) }
                LabeledContent("Folder") { Safe(agent.cwd) }
                if let g = agent.git { LabeledContent("Changes") { Text("\(g.added) added, \(g.modified) modified") } }
                if let t = agent.term { LabeledContent("Terminal") { Safe("\(t.kind) \(t.ref)") } }
            }
            Section("Usage") {
                if let t = agent.tokens { LabeledContent("Tokens") { Text(t, format: .number) } }
                if let c = agent.contextPct {
                    VStack(alignment: .leading, spacing: Space.xs) {
                        LabeledContent("Context") { Text(verbatim: "\(Int(c))%") }
                        ContextBar(pct: c, tokens: agent.contextTokens, window: agent.contextWindow)
                        if let t = agent.contextTokens, let w = agent.contextWindow { Text("\(t) of \(w) tokens").rowDetail() }
                    }
                }
                if let turns = agent.turnTokens, !turns.isEmpty {
                    VStack(alignment: .leading, spacing: Space.xs) {
                        Text("Tokens per turn")
                        Chart(Array(turns.enumerated()), id: \.offset) { i, v in
                            AreaMark(x: .value("Turn", i), y: .value("Tokens", v)).foregroundStyle(.tint.opacity(Fade.border))
                            LineMark(x: .value("Turn", i), y: .value("Tokens", v)).foregroundStyle(.tint)
                        }
                        .chartXAxis(.hidden).chartYAxis(.hidden)
                        .frame(height: RowMetrics.sparkline)
                        .accessibilityLabel(A11y.sparkline(turns))
                    }
                }
                if let c = agent.costUsd { LabeledContent("Cost") { Text(c, format: .currency(code: "USD")) } }
            }
            if let ch = agent.children, !ch.isEmpty {
                Section("Processes") { ForEach(Array(ch.enumerated()), id: \.offset) { _, x in LabeledContent { Text(verbatim: x.port.map { ":\($0)" } ?? "") } label: { Safe(x.command) } } }
            }
            if let s = agent.subagents, !s.isEmpty {
                Section("Subagents") { ForEach(Array(s.enumerated()), id: \.offset) { _, x in LabeledContent { Safe(x.state) } label: { Safe(x.name) } } }
            }
        }
        .formStyle(.grouped)
    }
}
