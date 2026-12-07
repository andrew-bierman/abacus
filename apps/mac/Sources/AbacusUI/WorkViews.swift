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
            VStack(spacing: 6) {
                if let m = refusal { Label { Text(verbatim: m) } icon: { Image(systemName: "hand.raised.fill") }.padding(.horizontal).transition(.opacity) }
                GeometryReader { geo in
                    let cols = r.columns ?? []
                    let width = KanbanLayout.columnWidth(available: geo.size.width, count: cols.count)
                    ScrollView(.horizontal) {
                        HStack(alignment: .top, spacing: 12) {
                            ForEach(cols) { col in column(col, report: r, width: width) }
                        }
                        .padding(12)
                    }
                }
                if let h = r.closedHidden, h > 0 {
                    Text("\(h) closed tasks hidden").font(.footnote).foregroundStyle(.secondary).padding(.bottom, 6)
                }
            }
        }
        .toolbar {
            ToolbarItem {
                Picker("Group by", selection: $model.kanbanGroup) {
                    ForEach(UIStrings.groups, id: \.self) { Text(UIStrings.key($0)).tag($0) }
                }
                .pickerStyle(.menu)
                .help("Group cards into columns. Only Status columns accept drops.")
            }
        }
        .onChange(of: model.kanbanGroup) { Task { await model.refreshKanban() } }
    }

    func column(_ col: KanbanColumn, report: KanbanReport, width: Double) -> some View {
        let draggable = report.group == "status"
        return VStack(alignment: .leading, spacing: 8) {
            HStack {
                Safe(col.title).font(.headline)
                Text(col.count, format: .number).foregroundStyle(.secondary)
                Spacer()
                if let b = col.blocked, b > 0 { Label { Text(b, format: .number) } icon: { Image(systemName: "nosign") }.labelStyle(.titleAndIcon).foregroundStyle(.red).accessibilityLabel("\(b) blocked") }
            }
            .accessibilityElement(children: .combine)
            ScrollView {
                LazyVStack(spacing: 8) {
                    ForEach(col.cards ?? []) { card in
                        KanbanCardView(card: card, selected: model.selectedTaskID == card.id)
                            .draggable(draggable ? "\(col.key)\u{1F}\(card.id)" : "") // only a status column can be a source
                            .onTapGesture(count: 2) { model.reveal(task: card.id) }
                            .onTapGesture { model.selectedTaskIDs = [card.id] }
                    }
                }
            }
        }
        .padding(10)
        .frame(width: width)
        .frame(maxHeight: .infinity, alignment: .top)
        .background(targeted == col.key ? Color.accentColor.opacity(0.15) : Color.secondary.opacity(0.08), in: RoundedRectangle(cornerRadius: 10))
        .dropDestination(for: String.self) { items, _ in
            guard draggable, let payload = items.first else { return false }
            let parts = payload.split(separator: "\u{1F}", maxSplits: 1).map(String.init)
            guard parts.count == 2 else { return false }
            switch KanbanMove.verdict(id: parts[1], from: parts[0], to: col.key) {
            case .same: return false
            case .refused(let why): refusal = why; return false
            case .change(let c):
                refusal = nil
                Task { await model.write.start(c) } // a drop is a plan to review, never a write
                return true
            }
        } isTargeted: { targeted = $0 ? col.key : (targeted == col.key ? nil : targeted) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(Sanitize.line(col.title)) column, \(col.count) tasks")
    }
}

struct KanbanCardView: View {
    let card: KanbanCard
    let selected: Bool
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Safe(card.title).font(.subheadline.weight(.medium)).lineLimit(3)
            HStack(spacing: 6) {
                Safe(card.id).font(.caption.monospaced()).foregroundStyle(.secondary)
                Text("P\(card.priority)").font(.caption).foregroundStyle(.secondary)
                if let t = card.type { Safe(t).font(.caption).foregroundStyle(.secondary) }
                Spacer()
                if card.blocked == true { Image(systemName: "nosign").foregroundStyle(.red) }
                else if card.ready == true { Image(systemName: "checkmark.circle").foregroundStyle(.green) }
            }
            if let a = card.assignee { Safe(a).font(.caption).foregroundStyle(.secondary) }
        }
        .padding(8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.background, in: RoundedRectangle(cornerRadius: 8))
        .overlay(RoundedRectangle(cornerRadius: 8).stroke(selected ? Color.accentColor : Color.secondary.opacity(0.25), lineWidth: selected ? 2 : 1))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(A11y.card(card))
        .accessibilityHint("Double tap to open. Drag to another column to change its status after review.")
        .accessibilityAddTraits(.isButton)
    }
}

// MARK: Graph

struct GraphView: View {
    @Bindable var model: AppModel

    var body: some View {
        DomainScreen(loader: model.graph, notice: { notice($0) }) { r in
            let layout = GraphLayout(nodes: r.nodes ?? [])
            VStack(spacing: 0) {
                summary(r)
                if layout.nodes.isEmpty {
                    ContentUnavailableView("No dependencies to show", systemImage: "point.3.connected.trianglepath.dotted",
                                           description: Text("Tasks that wait for each other appear here."))
                } else {
                    ScrollView([.horizontal, .vertical]) {
                        GraphCanvas(layout: layout, edges: r.edges ?? [], selected: model.selectedTaskID) { model.selectedTaskIDs = [$0] }
                            .frame(width: layout.size.width, height: layout.size.height)
                    }
                }
            }
        }
        .toolbar {
            ToolbarItem {
                Picker("Scope", selection: $model.graphWhole) {
                    Text("Whole graph").tag(true)
                    Text("Around selected task").tag(false)
                }
                .pickerStyle(.menu)
            }
            ToolbarItem {
                Stepper("Depth \(model.graphDepth)", value: $model.graphDepth, in: 1...6)
                    .disabled(model.graphWhole)
                    .help("How many steps around the selected task")
            }
        }
        .onChange(of: model.graphWhole) { Task { await model.refreshGraph() } }
        .onChange(of: model.graphDepth) { Task { await model.refreshGraph() } }
        .onChange(of: model.selectedTaskIDs) { if !model.graphWhole { Task { await model.refreshGraph() } } }
    }

    func summary(_ r: GraphReport) -> some View {
        HStack(spacing: 16) {
            Text("\(r.nodes?.count ?? 0) of \(r.total) tasks")
            if let c = r.components { Text("\(c) groups") }
            if let b = r.openBlockers { Text("\(b) open blockers") }
            if !(r.cycles ?? []).isEmpty { Label("Cycle", systemImage: "arrow.triangle.2.circlepath").foregroundStyle(.red) }
            Spacer()
            if let id = model.selectedTaskID { Button("Open \(Sanitize.line(id))") { model.reveal(task: id) } }
        }
        .font(.footnote).foregroundStyle(.secondary).padding(.horizontal).padding(.bottom, 6)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(A11y.graph(r))
    }
}

struct GraphCanvas: View {
    let layout: GraphLayout
    let edges: [GraphEdge]
    let selected: String?
    let onSelect: (String) -> Void

    var body: some View {
        Canvas { ctx, _ in
            for e in edges {
                guard let (a, b) = layout.endpoints(e) else { continue }
                var p = Path()
                p.move(to: a)
                let dx = max(30, abs(b.x - a.x) / 2)
                p.addCurve(to: b, control1: CGPoint(x: a.x + dx, y: a.y), control2: CGPoint(x: b.x - dx, y: b.y))
                ctx.stroke(p, with: .color(e.drawn ? .secondary : .secondary.opacity(0.3)), style: StrokeStyle(lineWidth: 1.2, dash: e.drawn ? [] : [4, 3]))
                var head = Path()
                head.move(to: b); head.addLine(to: CGPoint(x: b.x - 8, y: b.y - 4)); head.addLine(to: CGPoint(x: b.x - 8, y: b.y + 4)); head.closeSubpath()
                ctx.fill(head, with: .color(.secondary))
            }
            for n in layout.nodes {
                guard let r = layout.rects[n.id] else { continue }
                let box = Path(roundedRect: r, cornerRadius: 8)
                ctx.fill(box, with: .color(n.status.tint.opacity(0.14)))
                let edge: Color = n.inCycle == true ? .red : (n.onChain == true ? .orange : (n.id == selected ? .accentColor : .secondary.opacity(0.5)))
                ctx.stroke(box, with: .color(edge), lineWidth: (n.id == selected || n.focus == true || n.onChain == true) ? 2.5 : 1)
                ctx.draw(Text(verbatim: Sanitize.line(n.title)).font(.system(size: 12, weight: .medium)),
                         in: CGRect(x: r.minX + 8, y: r.minY + 5, width: r.width - 16, height: 20))
                ctx.draw(Text(verbatim: "\(Sanitize.line(n.id))  P\(n.priority)  \(n.status.label)").font(.system(size: 10)).foregroundStyle(.secondary),
                         in: CGRect(x: r.minX + 8, y: r.minY + 28, width: r.width - 16, height: 16))
            }
        }
        .onTapGesture { p in if let n = layout.node(at: p) { onSelect(n.id) } }
        .accessibilityRepresentation {
            // The canvas is a picture: VoiceOver gets the same tasks as a list.
            List(layout.nodes) { n in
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
        VStack(spacing: 8) {
            HStack {
                TextField("Task id", text: $field, prompt: Text("ac-12")).textFieldStyle(.roundedBorder).frame(width: 180)
                    .onSubmit(load).accessibilityLabel("Task id")
                Button("Show") { load() }
                if let id = model.selectedTaskID, id != model.historyTaskID {
                    Button("Use selected task (\(Sanitize.line(id)))") { field = id; load() }
                }
                Spacer()
            }.padding(.horizontal)
            DomainScreen(loader: model.history, notice: { _ in nil }) { r in
                List {
                    Section { Text("History of \(Sanitize.line(r.id))").font(.headline) }
                    ForEach(Array((r.events ?? []).enumerated()), id: \.offset) { _, e in
                        HStack(alignment: .top, spacing: 10) {
                            Image(systemName: Self.symbol(e.kind)).frame(width: 20).foregroundStyle(.secondary).accessibilityHidden(true)
                            VStack(alignment: .leading, spacing: 2) {
                                HStack { Safe(Self.title(e.kind)).font(.subheadline.weight(.medium)); if let a = e.actor { Text("by \(Sanitize.line(a))").foregroundStyle(.secondary) }; Spacer(); Safe(e.at).font(.caption).foregroundStyle(.secondary) }
                                if let d = e.detail { Safe(d, multiline: true).foregroundStyle(.secondary) }
                            }
                        }
                        .accessibilityElement(children: .combine)
                    }
                    if r.truncated == true { Text("Older events are not shown.").foregroundStyle(.secondary) }
                    if (r.events ?? []).isEmpty { Text("Nothing recorded yet.").foregroundStyle(.secondary) }
                }
            }
        }
        .onAppear { field = model.historyTaskID ?? model.selectedTaskID ?? "" }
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
    static func title(_ kind: String) -> String { Sanitize.line(kind).replacingOccurrences(of: "_", with: " ").capitalized }
}

// MARK: Insights

struct InsightsView: View {
    let model: AppModel

    var body: some View {
        DomainScreen(loader: model.insights, notice: { notice($0) }) { r in
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    counts(r.counts)
                    if let i = r.insights {
                        if let s = i.summary { Safe(s).foregroundStyle(.secondary) }
                        picks("Work on next", i.topPicks)
                        picks("Unblock these", i.blockers)
                        metricChart("Critical path", i.criticalPath, note: i.criticalPathNote)
                        metricChart("Bottlenecks", i.bottlenecks, note: nil)
                        if let c = i.cycles?.compactMap({ $0 }), !c.isEmpty {
                            GroupBox("Dependency cycles") {
                                VStack(alignment: .leading) { ForEach(Array(c.enumerated()), id: \.offset) { _, cyc in Safe(cyc.joined(separator: " > ")).foregroundStyle(.red) } }
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                        }
                        if let t = i.tracks, !t.isEmpty {
                            GroupBox("Parallel tracks") {
                                VStack(alignment: .leading, spacing: 4) { ForEach(t) { x in LabeledContent { Safe((x.items ?? []).joined(separator: ", ")).foregroundStyle(.secondary) } label: { Safe(x.id) } } }
                            }
                        }
                    }
                }
                .padding()
            }
        }
    }

    func counts(_ c: TasksCounts) -> some View {
        Grid(horizontalSpacing: 24, verticalSpacing: 4) {
            GridRow { ForEach(Self.countCells(c), id: \.0) { cell in VStack { Text(cell.1, format: .number).font(.title.weight(.semibold)); Text(LocalizedStringKey(cell.0)).font(.caption).foregroundStyle(.secondary) }
                .accessibilityElement(children: .combine).accessibilityLabel("\(cell.0), \(cell.1)") } }
        }
    }

    nonisolated static func countCells(_ c: TasksCounts) -> [(String, Int)] {
        [("Total", c.total), ("Open", c.open), ("In progress", c.inProgress), ("Blocked", c.blocked), ("Deferred", c.deferred), ("Closed", c.closed), ("Ready", c.ready)]
    }

    @ViewBuilder func picks(_ title: LocalizedStringKey, _ p: [Pick]?) -> some View {
        if let p, !p.isEmpty {
            GroupBox(title) {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(p) { x in
                        Button { model.reveal(task: x.id) } label: {
                            VStack(alignment: .leading, spacing: 2) {
                                HStack { Safe(x.title ?? x.id).font(.subheadline.weight(.medium)); Spacer(); Safe(x.id).font(.caption.monospaced()).foregroundStyle(.secondary) }
                                if let r = x.reasons, !r.isEmpty { Safe(r.joined(separator: ". ")).font(.caption).foregroundStyle(.secondary) }
                                if let u = x.unblocks, u > 0 { Text("Unblocks \(u)").font(.caption).foregroundStyle(.secondary) }
                            }.frame(maxWidth: .infinity, alignment: .leading)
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
                        .frame(height: CGFloat(m.count) * 26 + 20)
                        .accessibilityLabel(Text(title))
                        .accessibilityValue(m.map { "\(Sanitize.line($0.id)) \($0.value)" }.joined(separator: ", "))
                    if let note { Safe(note).font(.caption).foregroundStyle(.secondary) }
                }
            }
        }
    }
}

// MARK: Search

struct SearchView: View {
    let model: AppModel

    var body: some View {
        Group {
            if model.submittedQuery.isEmpty {
                ContentUnavailableView("Search everything", systemImage: "magnifyingglass",
                                       description: Text("Type in the toolbar field. Narrow it with in:tasks, in:board, in:leases, in:queues or in:agents."))
            } else {
                DomainScreen(loader: model.search, notice: { _ in nil }) { r in
                    List {
                        Section {
                            Text("\(r.total) results for \(Sanitize.line(r.query))").font(.headline)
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
                                        VStack(alignment: .leading, spacing: 2) {
                                            HStack { Safe(x.title).font(.subheadline.weight(.medium)); Spacer(); Safe(x.label).font(.caption.monospaced()).foregroundStyle(.secondary) }
                                            if let m = x.meta { Safe(m).font(.caption).foregroundStyle(.secondary) }
                                            if let s = x.snippet { Safe(s).font(.caption).foregroundStyle(.secondary).lineLimit(2) }
                                        }.frame(maxWidth: .infinity, alignment: .leading)
                                    }.buttonStyle(.plain)
                                }
                                if let t = g.truncated, t > 0 { Text("\(t) more not shown. Narrow the search.").font(.footnote).foregroundStyle(.secondary) }
                            } header: { Safe("\(g.title) (\(g.total))") }
                        }
                    }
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
