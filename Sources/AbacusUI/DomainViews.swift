import AbacusKit
import SwiftUI

struct BoardView: View {
    let model: AppModel
    var body: some View {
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
                            VStack(alignment: .leading, spacing: 2) {
                                HStack { Safe(t.root.author).font(.headline); if let c = t.root.channel { Safe("#" + c).foregroundStyle(.secondary) }; Spacer(); Text("\(t.replies) replies").foregroundStyle(.secondary) }
                                Safe(t.root.text, multiline: true)
                                if let l = t.last, t.replies > 0 { Safe("\(Sanitize.line(l.author ?? "")): \(Sanitize.line(l.text ?? ""))").foregroundStyle(.secondary).lineLimit(2) }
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
                TableColumn("State") { l in Label { Text(verbatim: l.state.label) } icon: { Image(systemName: l.state.symbol) } }
                TableColumn("Holder") { l in Safe(l.holder) }
                TableColumn("Expires") { l in Safe(l.expiresAt) }
            }
            .overlay { if r.leases.isEmpty { ContentUnavailableView("No leases", systemImage: "key") } }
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
                            VStack(alignment: .leading) { Label { Safe(x.issue) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange) }; Safe([x.reason, x.detail].compactMap { $0 }.joined(separator: ": ")).foregroundStyle(.secondary) }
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
    @State private var inspector = true
    var body: some View {
        DomainScreen(loader: model.agents, notice: { notice($0) }) { r in
            Table(r.agents, selection: $model.selectedAgentID) {
                TableColumn("Agent") { a in Safe(a.harness) }
                TableColumn("State") { a in Label { Text(verbatim: a.state.label) } icon: { Image(systemName: a.state.symbol) } }
                TableColumn("Repo") { a in Safe(a.repo) }
                TableColumn("Branch") { a in Safe(a.branch) }
                TableColumn("Task") { a in Safe(a.task) }
                TableColumn("Last activity") { a in Safe(a.lastActivity) }
            }
            .overlay { if r.agents.isEmpty { ContentUnavailableView("No agents running", systemImage: "terminal") } }
            .inspector(isPresented: .constant(model.selectedAgentID != nil)) {
                if let a = r.agents.first(where: { $0.id == model.selectedAgentID }) { AgentInspector(agent: a) }
            }
        }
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
                if let t = agent.term { LabeledContent("Terminal") { Safe("\(t.kind) \(t.ref)") } }
            }
            Section("Usage") {
                if let t = agent.tokens { LabeledContent("Tokens") { Text("\(t)") } }
                if let c = agent.contextPct { LabeledContent("Context") { Text("\(Int(c))%") } }
            }
            if let s = agent.subagents, !s.isEmpty {
                Section("Subagents") { ForEach(Array(s.enumerated()), id: \.offset) { _, x in LabeledContent { Safe(x.state) } label: { Safe(x.name) } } }
            }
        }
        .formStyle(.grouped)
        .inspectorColumnWidth(min: 260, ideal: 320, max: 480)
    }
}

struct DoctorView: View {
    let model: AppModel
    var body: some View {
        DomainScreen(loader: model.doctor, notice: { _ in nil }) { r in
            List {
                if let o = r.overview {
                    Section {
                        Label { Safe(o.headline).font(.headline) } icon: { Image(systemName: o.ready ? "checkmark.seal.fill" : "exclamationmark.triangle.fill").foregroundStyle(o.ready ? .green : .orange) }
                        ForEach(Array((o.attention ?? []).enumerated()), id: \.offset) { _, a in Safe(a).foregroundStyle(.secondary) }
                    }
                }
                ForEach(r.modules) { m in
                    Section {
                        ForEach(m.checks ?? []) { c in
                            VStack(alignment: .leading, spacing: 2) {
                                Label { Safe(c.name) } icon: { Image(systemName: c.status.symbol).foregroundStyle(tint(c.status)) }
                                Safe(c.detail).foregroundStyle(.secondary)
                                if let f = c.fix { Safe("Fix: " + f).foregroundStyle(.secondary) }
                            }
                        }
                    } header: { HStack { Safe(m.name); Spacer(); Safe(m.detection.state).foregroundStyle(.secondary) } }
                }
            }
        }
    }
    func tint(_ s: CheckStatus) -> Color {
        switch s { case .ok: .green; case .warn: .orange; case .fail: .red; default: .secondary }
    }
}
