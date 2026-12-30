import AbacusKit
import Charts
import SwiftUI

// MARK: Kanban

struct KanbanView: View {
    @Bindable var model: AppModel
    @State private var refusal: String?
    @State private var targeted: String?

    var body: some View {
        DomainScreen(loader: model.kanban, notice: { notice($0) }) { r in
            VStack(spacing: Space.sm) {
                if let m = refusal { Label { Text(verbatim: m) } icon: { Image(systemName: "hand.raised.fill") }.screenInset().transition(.opacity) }
                GeometryReader { geo in
                    let cols = r.columns ?? []
                    let width = KanbanLayout.columnWidth(available: geo.size.width, count: cols.count)
                    ScrollView(.horizontal) {
                        HStack(alignment: .top, spacing: Space.md) {
                            ForEach(cols) { col in column(col, report: r, width: width) }
                        }
                        .padding(Space.md)
                    }
                }
                if let h = r.closedHidden, h > 0 {
                    Text("\(h) closed tasks hidden").hint().padding(.bottom, Space.sm)
                }
            }
            .motion(value: refusal)
        }
        .screenToolbar(model) {
            ToolbarItem {
                Menu {
                    Picker("Group by", selection: $model.kanbanGroup) {
                        ForEach(UIStrings.groups, id: \.self) { Text(UIStrings.key($0)).tag($0) }
                    }
                    .pickerStyle(.inline)
                } label: { Label("Group by \(UIStrings.display(model.kanbanGroup))", systemImage: "rectangle.3.group") }
                    .labelStyle(.titleAndIcon)
                    .help("Group cards into columns. Only Status columns accept drops.")
            }
        }
        .onChange(of: model.kanbanGroup) { Task { await model.refreshKanban() } }
    }

    func column(_ col: KanbanColumn, report: KanbanReport, width: Double) -> some View {
        let draggable = report.group == "status"
        return VStack(alignment: .leading, spacing: Space.sm) {
            HStack {
                Safe(col.title).font(.sectionTitle)
                Text(col.count, format: .number).foregroundStyle(.secondary)
                Spacer()
                if let b = col.blocked, b > 0 { Label { Text(b, format: .number) } icon: { Image(systemName: "nosign") }.labelStyle(.titleAndIcon).foregroundStyle(Tone.danger.color).accessibilityLabel("\(b) blocked") }
            }
            .accessibilityElement(children: .combine)
            if (col.cards ?? []).isEmpty, col.count > 0 { Text("Not shown on the board").hint() }
            ScrollView {
                LazyVStack(spacing: Space.sm) {
                    ForEach(col.cards ?? []) { card in
                        KanbanCardView(card: card, selected: model.selectedTaskID == card.id)
                            .draggable(draggable ? "\(col.key)\u{1F}\(card.id)" : "") // only a status column can be a source
                            .onTapGesture(count: 2) {
                                PlatformHaptics.selection()
                                model.reveal(task: card.id)
                            }
                            .onTapGesture {
                                PlatformHaptics.selection()
                                model.selectedTaskIDs = [card.id]
                            }
                    }
                }
            }
            .refreshable { await model.refreshCurrent() }
        }
        .frame(maxHeight: .infinity, alignment: .top)
        .panel(.column, highlighted: targeted == col.key)
        .frame(width: width)
        .motion(Motion.quick, value: targeted == col.key)
        .dropDestination(for: String.self) { items, _ in
            guard draggable, let payload = items.first else { return false }
            let parts = payload.split(separator: "\u{1F}", maxSplits: 1).map(String.init)
            guard parts.count == 2 else { return false }
            switch KanbanMove.verdict(id: parts[1], from: parts[0], to: col.key) {
            case .same: return false
            case .refused(let why):
                PlatformHaptics.warning()
                refusal = why
                return false
            case .change(let c):
                PlatformHaptics.impact()
                refusal = nil
                Task { await model.write.start(c) } // a drop is a plan to review, never a write
                return true
            }
        } isTargeted: { targeted = $0 ? col.key : (targeted == col.key ? nil : targeted) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(Sanitize.line(col.title)) column, \(col.count) tasks")
    }
}

struct KanbanCardView: View, Equatable {
    let card: KanbanCard
    let selected: Bool
    var body: some View {
        RowContainer {
            Safe(card.title).font(.rowTitle).lineLimit(3)
            HStack(spacing: Space.sm) {
                Safe(card.id).font(.codeCaption).foregroundStyle(.secondary)
                Text("P\(card.priority)").rowDetail()
                if let t = card.type { Safe(t).rowDetail() }
                Spacer()
                if card.blocked == true { Image(systemName: "nosign").foregroundStyle(Tone.danger.color) }
                else if card.ready == true { Image(systemName: "checkmark.circle").foregroundStyle(Tone.success.color) }
            }
            if let a = card.assignee { Safe(a).rowDetail() }
            if let w = card.workspace { Label { Safe(w) } icon: { Image(systemName: "folder") }.rowDetail() }
        }
        .panel(.card)
        .cardOutline(selected: selected)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(A11y.card(card))
        .accessibilityHint("Double tap to open. Drag to another column to change its status after review.")
        .accessibilityAddTraits(.isButton)
    }
}

// MARK: Graph

/// Precomputed dependency graph layout, routed edges, and sanitized labels so selection changes
/// or canvas redraws do not recompute `GraphLayout` or cubic edge routing on every SwiftUI body pass.
struct GraphRenderPlan: Equatable {
    struct RoutedEdge: Equatable {
        let drawn: Bool
        let points: [CGPoint]
    }

    struct RenderedNode: Equatable {
        let node: GraphNode
        let rect: CGRect
        let title: String
        let subtitle: String
    }

    let nodes: [GraphNode]
    let edges: [GraphEdge]
    let layout: GraphLayout
    let routedEdges: [RoutedEdge]
    let renderedNodes: [RenderedNode]

    init(nodes: [GraphNode], edges: [GraphEdge]) {
        self.nodes = nodes
        self.edges = edges
        let layout = GraphLayout(nodes: nodes)
        self.layout = layout

        var validEdges: [GraphEdge] = []
        validEdges.reserveCapacity(edges.count)
        for edge in edges where layout.rects[edge.from] != nil && layout.rects[edge.to] != nil {
            validEdges.append(edge)
        }
        let paths = layout.routes(validEdges)
        var routed: [RoutedEdge] = []
        routed.reserveCapacity(paths.count)
        for (edge, points) in zip(validEdges, paths) where !points.isEmpty {
            routed.append(RoutedEdge(drawn: edge.drawn, points: points))
        }
        self.routedEdges = routed

        var rendered: [RenderedNode] = []
        rendered.reserveCapacity(layout.nodes.count)
        for n in layout.nodes {
            guard let r = layout.rects[n.id] else { continue }
            let cleanTitle = Sanitize.line(n.title)
            let cleanID = Sanitize.line(n.id)
            rendered.append(RenderedNode(
                node: n,
                rect: r,
                title: cleanTitle,
                subtitle: "\(cleanID)  P\(n.priority)  \(n.status.label)"
            ))
        }
        self.renderedNodes = rendered
    }

    static func == (lhs: GraphRenderPlan, rhs: GraphRenderPlan) -> Bool {
        lhs.nodes == rhs.nodes && lhs.edges == rhs.edges
    }
}

/// Per-view memoizer for `GraphRenderPlan` so tapping nodes or changing selection reuses the
/// already computed layout and edge routes without rebuilding `GraphLayout`.
@MainActor
final class GraphRenderMemo {
    private var cached: GraphRenderPlan?
    private(set) var rebuildCount = 0

    func plan(nodes: [GraphNode], edges: [GraphEdge]) -> GraphRenderPlan {
        if let cached, cached.nodes == nodes, cached.edges == edges {
            return cached
        }
        let next = GraphRenderPlan(nodes: nodes, edges: edges)
        cached = next
        rebuildCount += 1
        return next
    }
}

struct GraphView: View {
    @Bindable var model: AppModel
    @State private var renderMemo = GraphRenderMemo()

    var body: some View {
        DomainScreen(loader: model.graph, notice: { notice($0) }) { r in
            let plan = renderMemo.plan(nodes: r.nodes ?? [], edges: r.edges ?? [])
            VStack(spacing: Space.none) {
                if plan.layout.nodes.isEmpty {
                    EmptyState("No dependencies to show", symbol: "point.3.connected.trianglepath.dotted", detail: "Tasks that wait for each other appear here.")
                } else {
                    ScrollView([.horizontal, .vertical]) {
                        GraphCanvas(plan: plan, selected: model.selectedTaskID) {
                            PlatformHaptics.selection()
                            model.selectedTaskIDs = [$0]
                        }
                        .frame(width: plan.layout.size.width, height: plan.layout.size.height)
                    }
                }
                summary(r)
            }
        }
        .screenToolbar(model) {
            ToolbarItem {
                Menu {
                    Picker("Scope", selection: $model.graphWhole) {
                        Text("Whole graph").tag(true)
                        Text("Around selected task").tag(false)
                    }
                    .pickerStyle(.inline)
                    if !model.graphWhole {
                        Picker("Steps around the task", selection: $model.graphDepth) {
                            ForEach(1...6, id: \.self) { Text($0, format: .number).tag($0) }
                        }
                        .pickerStyle(.menu)
                    }
                } label: { Label(scopeLabel, systemImage: "point.3.connected.trianglepath.dotted") }
                    .labelStyle(.titleAndIcon)
                    .help("The whole graph, or the tasks within a few steps of the selected one")
            }
        }
        .onChange(of: model.graphWhole) { Task { await model.refreshGraph() } }
        .onChange(of: model.graphDepth) { Task { await model.refreshGraph() } }
        .onChange(of: model.selectedTaskIDs) { if !model.graphWhole { Task { await model.refreshGraph() } } }
    }

    var scopeLabel: LocalizedStringKey { model.graphWhole ? "Whole graph" : "Around selected task, \(model.graphDepth) steps" }

    func summary(_ r: GraphReport) -> some View {
        HStack(spacing: Space.lg) {
            Text("Tasks: \(r.nodes?.count ?? 0) of \(r.total)")
            if let c = r.components { Text("\(c) groups") }
            if let b = r.openBlockers { Text("\(b) open blockers") }
            if !(r.cycles ?? []).isEmpty { Label("Cycle", systemImage: "arrow.triangle.2.circlepath").foregroundStyle(Tone.danger.color) }
            Spacer()
            if let id = model.selectedTaskID { Button("Open \(Sanitize.line(id))") { model.reveal(task: id) } }
        }
        .hint().footerBar()
        .accessibilityElement(children: .combine)
        .accessibilityLabel(A11y.graph(r))
    }
}

struct GraphCanvas: View {
    let plan: GraphRenderPlan
    let selected: String?
    let onSelect: (String) -> Void

    var body: some View {
        Canvas { ctx, _ in
            let arrow = GraphMetrics.arrow
            for e in plan.routedEdges {
                guard let b = e.points.last else { continue }
                var p = Path()
                p.addLines(e.points)
                ctx.stroke(p, with: .color(e.drawn ? .secondary : .secondary.opacity(Fade.border)), style: StrokeStyle(lineWidth: Stroke.hairline, lineJoin: .round, dash: e.drawn ? [] : Stroke.dash))
                var head = Path()
                head.move(to: b); head.addLine(to: CGPoint(x: b.x - arrow.width, y: b.y - arrow.height)); head.addLine(to: CGPoint(x: b.x - arrow.width, y: b.y + arrow.height)); head.closeSubpath()
                ctx.fill(head, with: .color(.secondary))
            }
            let inset = GraphMetrics.titleInset
            for item in plan.renderedNodes {
                let n = item.node
                let r = item.rect
                let box = Path(roundedRect: r, cornerRadius: Radius.card)
                ctx.fill(box, with: .color(n.status.tone.color.opacity(Fade.wash)))
                let edge: Color = n.inCycle == true ? Tone.danger.color : (n.onChain == true ? Tone.warning.color : (n.id == selected ? Tone.accent.color : .secondary.opacity(Fade.quiet)))
                ctx.stroke(box, with: .color(edge), lineWidth: (n.id == selected || n.focus == true || n.onChain == true) ? Stroke.emphasis : Stroke.hairline)
                ctx.draw(Text(verbatim: item.title).font(.canvasTitle),
                         in: CGRect(x: r.minX + inset.leading, y: r.minY + inset.top, width: r.width - inset.leading - inset.trailing, height: GraphMetrics.titleHeight))
                ctx.draw(Text(verbatim: item.subtitle).font(.canvasDetail).foregroundStyle(.secondary),
                         in: CGRect(x: r.minX + inset.leading, y: r.minY + GraphMetrics.subtitleTop, width: r.width - inset.leading - inset.trailing, height: GraphMetrics.subtitleHeight))
            }
        }
        .onTapGesture { p in if let n = plan.layout.node(at: p) { onSelect(n.id) } }
        .accessibilityRepresentation {
            // The canvas is a picture: VoiceOver gets the same tasks as a list.
            List(plan.layout.nodes) { n in
                Button { onSelect(n.id) } label: { Text(verbatim: A11y.node(n)) }
            }
            .accessibilityLabel("Dependency graph")
        }
    }
}

// MARK: History

struct HistoryView: View {
    @Bindable var model: AppModel
    @State private var field = ""

    var body: some View {
        content.screenToolbar(model) {
            ToolbarItem {
                TextField("Task id", text: $field, prompt: Text("ac-12")).filterField()
                    .onSubmit(load).accessibilityLabel("Task id")
            }
            ToolbarItem { Button("Show") { load() } }
            if let id = model.selectedTaskID, id != model.historyTaskID {
                ToolbarItem { Button("Use selected task (\(Sanitize.line(id)))") { field = id; load() } }
            }
        }
        .onAppear { field = model.historyTaskID ?? model.selectedTaskID ?? "" }
    }

    @ViewBuilder private var content: some View {
        if model.historyTaskID == nil && model.selectedTaskID == nil {
            EmptyState("Show a task's history", symbol: "clock.arrow.circlepath", detail: "Type a task id in the toolbar and press Return, or select a task in Tasks and press Command-Y.")
        } else {
            DomainScreen(loader: model.history, notice: { _ in nil }) { r in
            List {
                Section { Text("History of \(Sanitize.line(r.id))").font(.sectionTitle) }
                ForEach(Array((r.events ?? []).enumerated()), id: \.offset) { _, e in
                    HStack(alignment: .top, spacing: Space.md) {
                        Image(systemName: Self.symbol(e.kind)).frame(width: IconSize.slot).foregroundStyle(.secondary).accessibilityHidden(true)
                        RowContainer {
                            HStack { Safe(Self.title(e.kind)).font(.rowTitle); if let a = e.actor { Text("by \(Sanitize.line(a))").foregroundStyle(.secondary) }; Spacer(); Safe(e.at).rowDetail() }
                            if let d = e.detail { Safe(d, multiline: true).foregroundStyle(.secondary) }
                        }
                    }
                    .accessibilityElement(children: .combine)
                }
                if r.truncated == true { Text("Older events are not shown.").foregroundStyle(.secondary) }
                if (r.events ?? []).isEmpty { Text("Nothing recorded yet.").foregroundStyle(.secondary) }
            }
            .refreshable { await model.refreshCurrent() }
        }
        }
    }

    func load() {
        let id = field.trimmingCharacters(in: .whitespaces)
        guard TaskChange.validID(id) else { return }
        model.historyTaskID = id
        Task { await model.refreshHistory() }
    }

    static func symbol(_ kind: String) -> String {
        switch kind {
        case "created": "plus.circle"
        case "commented": "text.bubble"
        case "status_changed": "arrow.left.arrow.right"
        case "assigned", "assignee_changed": "person"
        case "closed": "checkmark.circle"
        case "reopened": "arrow.uturn.backward.circle"
        default: "circle.dotted"
        }
    }
    static func title(_ kind: String) -> String {
        switch kind {
        case "created": "Created"
        case "commented": "Commented"
        case "status_changed": "Status Changed"
        case "assigned": "Assigned"
        case "assignee_changed": "Assignee Changed"
        case "closed": "Closed"
        case "reopened": "Reopened"
        default: Sanitize.line(kind).replacingOccurrences(of: "_", with: " ").capitalized
        }
    }
}

// MARK: Insights

struct InsightsView: View {
    let model: AppModel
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
        DomainScreen(loader: model.insights, notice: { notice($0) }) { r in
            ScrollView {
                VStack(alignment: .leading, spacing: Space.xl) {
                    counts(r.counts)
                    if let i = r.insights {
                        if let s = i.summary { Safe(s).foregroundStyle(.secondary) }
                        picks("Work on next", i.topPicks)
                        picks("Unblock these", i.blockers)
                        metricChart("Critical path", i.criticalPath, note: i.criticalPathNote)
                        metricChart("Bottlenecks", i.bottlenecks, note: nil)
                        if let c = i.cycles?.compactMap({ $0 }), !c.isEmpty {
                            GroupBox("Dependency cycles") {
                                VStack(alignment: .leading) { ForEach(Array(c.enumerated()), id: \.offset) { _, cyc in Safe(cyc.joined(separator: " > ")).foregroundStyle(Tone.danger.color) } }
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                        }
                        if let t = i.tracks, !t.isEmpty {
                            GroupBox("Parallel tracks") {
                                VStack(alignment: .leading, spacing: Space.xs) { ForEach(t) { x in LabeledContent { Safe((x.items ?? []).joined(separator: ", ")).foregroundStyle(.secondary) } label: { Safe(x.id) } } }
                            }
                        }
                    }
                }
                .padding(Space.lg)
            }
            .refreshable { await model.refreshCurrent() }
        }
    }

    @ViewBuilder
    func counts(_ c: TasksCounts) -> some View {
        let cells = Self.countCells(c)
        if isCompactWidth {
            LazyVGrid(
                columns: [GridItem(.adaptive(minimum: Layout.fieldMinWidth), spacing: Space.sm)],
                spacing: Space.md
            ) {
                ForEach(cells, id: \.0) { cell in
                    InsightCountCell(label: cell.0, value: cell.1)
                }
            }
        } else {
            Grid(horizontalSpacing: Space.xl, verticalSpacing: Space.xs) {
                GridRow {
                    ForEach(cells, id: \.0) { cell in
                        InsightCountCell(label: cell.0, value: cell.1)
                    }
                }
            }
        }
    }

    nonisolated static func countCells(_ c: TasksCounts) -> [(String, Int)] {
        [("Total", c.total), ("Open", c.open), ("In progress", c.inProgress), ("Blocked", c.blocked), ("Deferred", c.deferred), ("Closed", c.closed), ("Ready", c.ready)]
    }

    @ViewBuilder func picks(_ title: LocalizedStringKey, _ p: [Pick]?) -> some View {
        if let p, !p.isEmpty {
            GroupBox(title) {
                VStack(alignment: .leading, spacing: Space.sm) {
                    ForEach(p) { x in
                        Button { model.reveal(task: x.id) } label: {
                            RowContainer {
                                HStack { Safe(x.title ?? x.id).font(.rowTitle); Spacer(); Safe(x.id).font(.codeCaption).foregroundStyle(.secondary) }
                                if let r = x.reasons, !r.isEmpty { Safe(r.joined(separator: ". ")).rowDetail() }
                                if let u = x.unblocks, u > 0 { Text("Unblocks \(u)").rowDetail() }
                            }
                        }.buttonStyle(.plain)
                    }
                }
            }
        }
    }

    @ViewBuilder func metricChart(_ title: LocalizedStringKey, _ m: [Metric]?, note: String?) -> some View {
        if let m, !m.isEmpty {
            GroupBox(title) {
                VStack(alignment: .leading) {
                    Chart(m) { x in BarMark(x: .value("Score", x.value), y: .value("Task", Sanitize.line(x.id))).foregroundStyle(.tint) }
                        .frame(height: CGFloat(m.count) * RowMetrics.chartBar + RowMetrics.chartPadding)
                        .accessibilityLabel(Text(title))
                        .accessibilityValue(m.map { "\(Sanitize.line($0.id)) \($0.value)" }.joined(separator: ", "))
                    if let note { Safe(note).rowDetail() }
                }
            }
        }
    }
}

// MARK: Search

struct SearchView: View {
    let model: AppModel

    var body: some View {
        content.screenToolbar(model)
    }

    private var content: some View {
        Group {
            if model.submittedQuery.isEmpty {
                EmptyState("Search everything", symbol: "magnifyingglass", detail: "Type in the toolbar field. Narrow it with in:tasks, in:board, in:leases, in:queues or in:agents.")
            } else {
                DomainScreen(loader: model.search, notice: { _ in nil }) { r in
                    List {
                        Section {
                            Text("\(r.total) results for \(Sanitize.line(r.query))").font(.sectionTitle)
                            ForEach(r.domains ?? []) { d in
                                if d.state != "searched" {
                                    Label { Safe("\(d.title): \(d.reason ?? d.state.replacingOccurrences(of: "_", with: " "))") } icon: { Image(systemName: "info.circle") }.foregroundStyle(.secondary)
                                }
                            }
                        }
                        ForEach(r.groups ?? []) { g in
                            Section {
                                ForEach(g.results ?? []) { x in
                                    Button { open(x) } label: {
                                        RowContainer {
                                            HStack { Safe(x.title).font(.rowTitle); Spacer(); Safe(x.label).font(.codeCaption).foregroundStyle(.secondary) }
                                            if let m = x.meta { Safe(m).rowDetail() }
                                            if let s = x.snippet { Safe(s).rowDetail().lineLimit(2) }
                                        }
                                    }.buttonStyle(.plain)
                                }
                                if let t = g.truncated, t > 0 { Text("\(t) more not shown. Narrow the search.").hint() }
                            } header: { Safe("\(g.title) (\(g.total))") }
                        }
                    }
                    .refreshable { await model.refreshCurrent() }
                }
            }
        }
    }

    func open(_ x: SearchResult) {
        switch x.domain {
        case "tasks": model.reveal(task: x.id)
        case "board": model.selection = .board
        case "leases": model.selection = .leases
        case "queues": model.selection = .queues
        case "agents": model.selection = .agents
        default: break
        }
    }
}

private struct InsightCountCell: View, Equatable {
    let label: String
    let value: Int

    var body: some View {
        VStack {
            Text(value, format: .number).font(.metric)
            Text(LocalizedStringKey(label)).rowDetail()
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(label), \(value)")
    }
}
