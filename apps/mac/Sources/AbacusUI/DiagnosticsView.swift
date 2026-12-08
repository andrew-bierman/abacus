import AbacusKit
import AppKit
import SwiftUI

/// Settings: a page picker (General, Diagnostics) above the page. Diagnostics used to be its own screen (Doctor).
struct SettingsScreen: View {
    @Bindable var model: AppModel

    var body: some View {
        VStack(spacing: Space.none) {
            Picker("Settings page", selection: $model.settingsPage) {
                ForEach(SettingsPage.allCases) { Text(LocalizedStringKey($0.title)).tag($0) }
            }
            .pickerStyle(.segmented).labelsHidden().fixedSize()
            .padding(.vertical, Space.md)
            .accessibilityLabel("Settings page")
            switch model.settingsPage {
            case .general: EngineSettingsView(model: model)
            case .diagnostics: DiagnosticsView(model: model)
            }
        }
        .task(id: model.settingsPage) { if model.settingsPage == .diagnostics { await model.doctor.refresh() } }
    }
}

/// The health of the setup: a summary, the engine's setup steps, each area's checks (an icon and a word, never color
/// alone), the tools and their versions, and two actions: run the checks again and copy the report.
struct DiagnosticsView: View {
    let model: AppModel
    @State private var showComponents = false

    var body: some View {
        VStack(spacing: Space.none) {
            HStack(spacing: Space.md) {
                Button { Task { await model.doctor.refresh(); await model.setup.refresh() } } label: { Label("Run checks again", systemImage: "arrow.clockwise") }
                    .disabled(model.doctor.isLoading)
                Button { if let r = model.doctor.value { copy(DiagnosticsText.report(r)) } } label: { Label("Copy report", systemImage: "doc.on.doc") }
                    .disabled(model.doctor.value == nil)
                    .help("Copy these results as plain text, to paste into a message")
                Spacer()
            }
            .screenInset().padding(.bottom, Space.sm)
            SetupStateView(loader: model.setup, demo: model.isDemo) { id in Task { await model.write.start(.setup(step: id)) } }
                .screenInset()
            DomainScreen(loader: model.doctor, notice: { _ in nil }) { r in
                List {
                    if let o = r.overview {
                        Section("Summary") {
                            let tone = o.onboarding == true ? Tone.neutral : o.ready ? Tone.success : Tone.warning
                            Label { Safe(o.headline).font(.sectionTitle) } icon: { Image(systemName: o.onboarding == true ? "info.circle" : o.ready ? "checkmark.seal.fill" : "exclamationmark.triangle.fill").foregroundStyle(tone.color) }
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
                                    HStack {
                                        Label { Text(verbatim: DiagnosticsText.checkName(c.name)) } icon: { Image(systemName: c.status.symbol).foregroundStyle(c.status.tone.color) }
                                        Spacer()
                                        Text(verbatim: c.status.label).foregroundStyle(.secondary)
                                    }
                                    Safe(c.detail).foregroundStyle(.secondary)
                                    if let f = c.fix { Text("Fix: \(Sanitize.line(f))").foregroundStyle(.secondary) }
                                }
                                .accessibilityElement(children: .combine)
                            }
                        } header: { HStack { Text(verbatim: DiagnosticsText.title(m)); Spacer(); Safe(m.detection.state).foregroundStyle(.secondary) } }
                    }
                    if let tools = r.overview?.tools, !tools.isEmpty {
                        // Advanced: the tools behind the areas, with versions. Closed unless one needs a look.
                        Section {
                            DisclosureGroup("Built-in components", isExpanded: $showComponents) {
                                ForEach(tools) { t in
                                    LabeledContent {
                                        Text(verbatim: [t.version.map(Sanitize.line), Sanitize.line(t.state)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")).foregroundStyle(.secondary)
                                    } label: { Safe(t.name) }
                                    .accessibilityElement(children: .combine)
                                }
                                Text("Abacus version \(Sanitize.line(r.version))").foregroundStyle(.secondary)
                            }
                        }
                    }
                }
            }
        }
    }

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

/// The report as plain text for a message or a bug report: nothing but what the screen shows, no paths.
public enum DiagnosticsText {
    /// The words a person sees for a part of Abacus, not the tool behind it (the same table as the engine's own front ends).
    static let titles = ["bd": "Tasks", "graph": "Task graph", "beads-lease": "Leases", "lambe": "Queues", "board": "Board", "agents": "Agents", "abtop": "Agents", "rex": "Terminal sessions", "config": "Settings", "installs": "Installs"]
    static func title(_ m: Module) -> String { Sanitize.line(titles[m.id] ?? m.name) }
    static func checkName(_ n: String) -> String { n.hasSuffix(" doctor") ? "Self-check" : Sanitize.line(n) }

    public static func report(_ r: Report) -> String {
        var out = ["Abacus \(Sanitize.line(r.version)) diagnostics"]
        if let o = r.overview {
            out.append(Sanitize.line(o.headline))
            out += (o.attention ?? []).map { "- " + Sanitize.line($0) }
        }
        for m in r.modules {
            out.append("")
            out.append("\(title(m)) (\(Sanitize.line(m.detection.state)))")
            for c in m.checks ?? [] {
                out.append("  [\(c.status.label)] \(checkName(c.name)): \(Sanitize.line(c.detail))")
                if let f = c.fix { out.append("    Fix: " + Sanitize.line(f)) }
            }
        }
        if let tools = r.overview?.tools, !tools.isEmpty {
            out.append("")
            out.append("Built-in components")
            for t in tools { out.append("  \(Sanitize.line(t.name)): \([t.version.map(Sanitize.line), Sanitize.line(t.state)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", "))") }
        }
        return out.joined(separator: "\n")
    }
}
