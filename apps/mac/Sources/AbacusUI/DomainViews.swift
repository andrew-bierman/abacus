import AbacusKit
import Charts
import SwiftUI

struct BoardView: View {
    let model: AppModel
    var body: some View {
        content
            .toolbar {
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
                                Button("Reply...") { model.write.begin(.boardReply, taskID: t.root.id) }.buttonStyle(.link)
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
        }
    }
}

struct LeasesView: View {
    let model: AppModel
    @State private var selection: String?
    var body: some View {
        DomainScreen(loader: model.leases, notice: { notice($0) }) { r in
            Table(r.leases, selection: $selection) {
                TableColumn("Resource") { l in Safe(l.resource) }
                TableColumn("State") { l in StatusBadge(verbatim: l.state.label, symbol: l.state.symbol) }
                TableColumn("Holder") { l in Safe(l.holder) }
                TableColumn("Expires") { l in Safe(l.expiresAt) }
            }
            .alternatingRowBackgrounds(.disabled)
            .overlay { if r.leases.isEmpty { EmptyState("No leases", symbol: "key") } }
        }
    }
}

struct QueuesView: View {
    let model: AppModel
    var body: some View {
        DomainScreen(loader: model.queues, notice: { notice($0) }) { r in
            List {
                if let s = r.summary { Section { Safe(s).foregroundStyle(.secondary) } }
                if let a = r.attention, !a.isEmpty {
                    Section("Needs attention") {
                        ForEach(a) { x in
                            RowContainer { Label { Safe(x.issue) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }; Safe([x.reason, x.detail].compactMap { $0 }.joined(separator: ": ")).foregroundStyle(.secondary) }
                        }
                    }
                }
                if let runs = r.runs, !runs.isEmpty {
                    Section("Runs") {
                        ForEach(runs) { x in
                            LabeledContent { Safe([x.state, x.phase].compactMap { $0 }.joined(separator: " / ") + (x.stalled == true ? " (stalled)" : "")).foregroundStyle(.secondary) } label: { Safe(x.issue) }
                        }
                    }
                }
                if let q = r.queue, !q.isEmpty {
                    Section("Queue") {
                        ForEach(q) { x in LabeledContent { if x.blocked == true { Text("Blocked").foregroundStyle(.secondary) } } label: { Safe(x.title ?? x.id) } }
                    }
                }
                if let h = r.history, !h.isEmpty {
                    Section("History") {
                        ForEach(h) { x in LabeledContent { Safe(x.outcome).foregroundStyle(.secondary) } label: { Safe(x.title ?? x.issue) } }
                    }
                }
            }
        }
    }
}

struct AgentsView: View {
    @Bindable var model: AppModel
    var body: some View {
        DomainScreen(loader: model.agents, notice: { notice($0) }) { r in
        Table(r.agents, selection: $model.selectedAgentID) {
                TableColumn("Agent") { a in Safe(a.harness).accessibilityLabel(A11y.agent(a)) }.width(Column.name)
                TableColumn("State") { a in StatusBadge(verbatim: a.state.label, symbol: a.state.symbol, tone: a.state.tone) }.width(Column.state)
                TableColumn("Repo") { a in Safe(a.repo) }.width(Column.person)
                TableColumn("Branch") { a in Safe(a.branch) }.width(Column.branch)
                TableColumn("Task") { a in Safe(a.task) }.width(Column.wide)
                TableColumn("Context") { a in
                    if let p = a.contextPct { ContextBar(pct: p, tokens: a.contextTokens, window: a.contextWindow).frame(width: RowMetrics.cellGauge) } else { Text(verbatim: "") }
                }.width(Column.name)
                TableColumn("Last activity") { a in a.lastActivity.map { Text(verbatim: Sanitize.line(TimeText.relative($0))).help(Sanitize.line($0)) } }.width(Column.age)
            }
            .alternatingRowBackgrounds(.disabled)
            // An inset, not a stack row: the system keeps it below the toolbar and scrolls the table under it.
            .safeAreaInset(edge: .top, spacing: Space.sm) {
                VStack(spacing: Space.sm) {
                    if let h = r.host, HostStrip.hasAny(h) { HostStrip(host: h) }
                    if let limits = r.rateLimits, !limits.isEmpty { RateLimitStrip(limits: limits, tokenRate: r.tokenRate) }
                }
                .padding(.top, Layout.toolbarClearance)
            }
            .overlay { if r.agents.isEmpty { EmptyState("No agents running", symbol: "terminal") } }
            // On the whole screen, as the tasks screen does, so the table sits in the same place with or without it.
            .inspector(isPresented: .constant(model.selectedAgentID != nil)) {
                if let a = r.agents.first(where: { $0.id == model.selectedAgentID }) { AgentInspector(agent: a) }
            }
        }
    }
}

/// A compact strip of the machine's CPU, memory and load. Parts that could not be read are left out; the
/// whole strip is hidden when none could.
struct HostStrip: View {
    let host: HostVitals
    static func hasAny(_ h: HostVitals) -> Bool { cpuText(h) != nil || memText(h) != nil || loadText(h) != nil }
    static func cpuText(_ h: HostVitals) -> String? { h.cpuPercent.map { "\(Int(min(100, max(0, $0)).rounded()))%" } }
    static func memText(_ h: HostVitals) -> String? {
        guard let u = h.memUsed, let t = h.memTotal, t > 0 else { return nil }
        let gb = { (b: Int64) in String(format: "%.1f", Double(b) / 1_073_741_824) }
        return "\(gb(u)) / \(gb(t)) GB"
    }
    static func loadText(_ h: HostVitals) -> String? {
        guard let l = h.load, l.count == 3 else { return nil }
        return l.map { String(format: "%.2f", $0) }.joined(separator: " ")
    }
    var body: some View {
        HStack(spacing: Space.xl) {
            if let c = Self.cpuText(host) { item(Text("CPU"), c) }
            if let m = Self.memText(host) { item(Text("Memory"), m) }
            if let l = Self.loadText(host) { item(Text("Load"), l) }
            Spacer()
        }
        .font(.callout)
        .screenInset()
        .accessibilityElement(children: .combine)
    }
    private func item(_ title: Text, _ value: String) -> some View {
        HStack(spacing: Space.sm) { title.foregroundStyle(.secondary); Text(verbatim: value).monospacedDigit() }
    }
}

/// One line of gauges per harness: how much of its 5-hour and 7-day allowance is used.
struct RateLimitStrip: View {
    let limits: [RateLimit]
    let tokenRate: Double?
    var body: some View {
        ScrollView(.horizontal) {
            HStack(alignment: .top, spacing: Space.lg) {
                ForEach(limits, id: \.harness) { l in
                    GroupBox {
                        VStack(alignment: .leading, spacing: Space.sm) {
                            HStack { Safe(l.harness).font(.sectionTitle); if l.stale == true { Pill("out of date", tone: .warning) } }
                            LimitGauge(title: "5 hours", pct: l.fiveHourPct, resets: l.fiveHourResetsAt, stale: l.stale == true)
                            LimitGauge(title: windowTitle(l.longWindowMinutes), pct: l.sevenDayPct, resets: l.sevenDayResetsAt, stale: l.stale == true)
                        }.frame(width: Layout.gaugeCard)
                    }
                }
                if let r = tokenRate { GroupBox { VStack(alignment: .leading) { Text("Token rate").font(.sectionTitle); Text("\(Int(r)) per minute").foregroundStyle(.secondary) }.frame(width: Layout.statCard) } }
            }
            .screenInset()
        }
        .scrollIndicators(.hidden)
        .fixedSize(horizontal: false, vertical: true) // as tall as its cards, so the table below keeps the room
    }
    func windowTitle(_ minutes: Int?) -> String {
        guard let m = minutes else { return "7 days" }
        return m % 1440 == 0 ? "\(m / 1440) days" : "\(m / 60) hours"
    }
}

struct LimitGauge: View {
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

struct ContextBar: View {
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
        .inspectorColumnWidth(min: Layout.inspector.min, ideal: Layout.inspector.ideal, max: Layout.inspector.max)
    }
}

struct DoctorView: View {
    let model: AppModel
    var body: some View {
        VStack(spacing: Space.none) {
            SetupStateView(loader: model.setup, demo: model.isDemo) { id in Task { await model.write.start(.setup(step: id)) } }
                .screenInset().padding(.top, Space.sm)
            DomainScreen(loader: model.doctor, notice: { _ in nil }) { r in
                List {
                    if let o = r.overview {
                        Section {
                            Label { Safe(o.headline).font(.sectionTitle) } icon: { Image(systemName: o.onboarding == true ? "info.circle" : o.ready ? "checkmark.seal.fill" : "exclamationmark.triangle.fill").foregroundStyle((o.onboarding == true ? Tone.neutral : o.ready ? Tone.success : Tone.warning).color) }
                            ForEach(Array((o.attention ?? []).enumerated()), id: \.offset) { _, a in Safe(a).foregroundStyle(.secondary) }
                            let shown = Set(DoctorLines.distinct(o.domainLines.map(\.line), besides: o.attention ?? []))
                            ForEach(Array(o.domainLines.enumerated()), id: \.offset) { _, d in
                                if case .connected = d.state {} else if shown.contains(d.line) {
                                    RowContainer {
                                        Label { Safe(d.line) } icon: { Image(systemName: "info.circle") }
                                        if let g = d.guide { Safe(g.detail ?? g.message).rowDetail() }
                                    }
                                }
                            }
                        }
                    }
                    ForEach(r.modules) { m in
                        Section {
                            ForEach(m.checks ?? []) { c in
                                RowContainer {
                                    Label { Safe(c.name) } icon: { Image(systemName: c.status.symbol).foregroundStyle(c.status.tone.color) }
                                    Safe(c.detail).foregroundStyle(.secondary)
                                    if let f = c.fix { Text("Fix: \(Sanitize.line(f))").foregroundStyle(.secondary) }
                                }
                                .accessibilityElement(children: .combine)
                            }
                        } header: { HStack { Safe(m.name); Spacer(); Safe(m.detection.state).foregroundStyle(.secondary) } }
                    }
                }
            }
        }
    }
}
