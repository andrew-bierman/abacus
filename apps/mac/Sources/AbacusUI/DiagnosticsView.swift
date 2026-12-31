import AbacusKit
import SwiftUI

/// Settings: a page picker (General, Diagnostics) above the page. Diagnostics used to be its own screen (Doctor).
struct SettingsScreen: View {
    @Bindable var model: AppModel

    var body: some View {
        VStack(spacing: Space.none) {
            switch model.settingsPage {
            case .general: EngineSettingsView(model: model)
            case .diagnostics: DiagnosticsView(model: model)
            }
        }
        .task(id: model.settingsPage) { if model.settingsPage == .diagnostics { await model.doctor.refresh() } }
        .screenToolbar(model) {
            ToolbarItem(placement: .principal) {
                Picker("Settings page", selection: $model.settingsPage) {
                    ForEach(SettingsPage.allCases) { Text(LocalizedStringKey($0.title)).tag($0) }
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
                .accessibilityLabel("Settings page")
            }
        }
    }
}

/// The health of the setup: a summary, the engine's setup steps, each area's checks (an icon and a word, never color
/// alone), the tools and their versions, and two actions: run the checks again and copy the report.
struct DiagnosticsView: View {
    let model: AppModel
    @State private var showComponents = false
    @State private var installError: String?
    @State private var reloader = ServiceReloader()
    @State private var confirmReload = false

    var body: some View {
        VStack(spacing: Space.none) {
            ScrollView(.horizontal) {
                HStack(spacing: Space.md) {
                    Button { Task { await model.doctor.refresh(); await model.setup.refresh() } } label: { Label("Run checks again", systemImage: "arrow.clockwise") }
                        .disabled(model.doctor.isLoading)
                    Button { if let r = model.doctor.value { copy(DiagnosticsText.report(r, problems: model.readProblems.map { ($0.screen, $0.error) }, app: model.versions.app)) } } label: { Label("Copy report", systemImage: "doc.on.doc") }
                        .disabled(model.doctor.value == nil)
                        .help("Copy these results as plain text, to paste into a message")
                    if let r = model.doctor.value, ServiceReloader.offered(r.modules) {
                        Button { confirmReload = true } label: { Label("Reload background service", systemImage: "arrow.triangle.2.circlepath") }
                            .disabled(reloader.state == .running)
                            .help("Reinstall the Queues background service so it picks up the current PATH")
                    }
                }
                .screenInset().padding(.vertical, Space.sm)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .scrollIndicators(.hidden)
            .fixedSize(horizontal: false, vertical: true)
            .confirmationDialog("Reload the background service?", isPresented: $confirmReload, titleVisibility: .visible) {
                Button("Reload background service") { Task { await reloader.run(model.runEngine); await model.doctor.refresh() } }
                Button("Cancel", role: .cancel) {}
            } message: { Text(verbatim: ServiceReloader.summary) }
            ReloadOutcome(state: reloader.state).screenInset()
            ReadProblemsView(problems: model.readProblems, versions: model.versions).screenInset()
            ProjectsDiagnostics(model: model).screenInset()
            SetupStateView(loader: model.setup, demo: model.isDemo) { id in Task { await model.write.start(.setup(step: id)) } }
                .screenInset()
            DomainScreen(loader: model.doctor, notice: { _ in nil }) { r in
                List {
                    if let o = r.overview {
                        Section("Summary") {
                            let tone = o.onboarding == true ? Tone.neutral : o.ready ? Tone.success : Tone.warning
                            Label { Safe(o.headline).font(.sectionTitle) } icon: { Image(systemName: o.onboarding == true ? "info.circle" : o.ready ? "checkmark.seal.fill" : "exclamationmark.triangle.fill").foregroundStyle(tone.color) }
                            ForEach(Indexed.rows((o.attention ?? []).filter { !o.headline.contains($0) }, scope: "attention")) { r in Safe(r.value).foregroundStyle(.secondary) }
                            let shown = Set(DoctorLines.distinct(o.domainLines.map(\.line), besides: o.attention ?? []))
                            ForEach(Indexed.rows(o.domainLines, scope: "line")) { r in
                                let d = r.value
                                if case .connected = d.state {} else if shown.contains(d.line) {
                                    RowContainer {
                                        Label { Safe(d.line) } icon: { Image(systemName: "info.circle") }
                                        if let g = d.guide { Safe(g.detail ?? g.message).rowDetail() }
                                    }
                                }
                            }
                        }
                    }
                    ForEach(DiagnosticsSection.group(r.modules)) { sec in
                        Section {
                            ForEach(Indexed.rows(sec.checks, scope: sec.id)) { r in
                                let c = r.value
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
                        } header: { HStack { Text(verbatim: sec.title); Spacer(); if let w = sec.word { Text(verbatim: w).foregroundStyle(.secondary) } } }
                    }
                    if let tools = r.overview?.tools, !tools.isEmpty {
                        // Advanced: the tools behind the areas, with versions. Closed unless one needs a look.
                        Section {
                            DisclosureGroup("Add-on tools", isExpanded: $showComponents) {
                                ForEach(tools) { t in
                                    LabeledContent {
                                        Text(verbatim: [t.version.map(Sanitize.line), Sanitize.line(t.state)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")).foregroundStyle(.secondary)
                                    } label: { Safe(t.name) }
                                    .accessibilityElement(children: .combine)
                                    if t.addonTool == true && t.state == "absent" && t.id != "board" {
                                        Button("Install \(t.name)") {
                                            Task {
                                                do {
                                                    guard let result = try await model.runEngine?(["addon", "install", t.id]) else {
                                                        installError = "The engine is not running, so \(t.name) could not be installed."
                                                        return
                                                    }
                                                    if result.exitCode != 0 {
                                                        installError = "Could not install \(t.name): \(result.stderr.isEmpty ? "the engine exited \(result.exitCode)" : result.stderr)"
                                                    } else {
                                                        installError = nil
                                                    }
                                                } catch {
                                                    installError = "Could not install \(t.name): \(error.localizedDescription)"
                                                }
                                                await model.doctor.refresh()
                                            }
                                        }
                                        .help("Install the pinned, sha256-verified \(t.name) add-on")
                                    }
                                    if let installError {
                                        Text(verbatim: installError).foregroundStyle(Tone.warning.color)
                                    }
                                }
                                Text("Abacus version \(Sanitize.line(r.version))").foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                .refreshable {
                    await model.doctor.refresh()
                    await model.setup.refresh()
                }
            }
        }
    }

    private func copy(_ text: String) {
        PlatformClipboard.copy(text)
    }
}

/// A list row with an identity of its own: rows of different sections of one List must not share an id (0, 1, 2 ...), or the
/// List shows one section's row in another (the Summary's first line appeared as the first check of every area).
struct Indexed<Value>: Identifiable {
    let id: String
    let value: Value
    static func rows(_ values: [Value], scope: String) -> [Indexed] {
        values.enumerated().map { Indexed(id: "\(scope)#\($0.offset)", value: $0.element) }
    }
}

/// The report as plain text for a message or a bug report: nothing but what the screen shows, no paths.
public enum DiagnosticsText {
    /// The words a person sees for a part of Abacus, not the tool behind it (the same table as the engine's own front ends).
    static let titles = ["bd": "Tasks", "graph": "Task graph", "beads-lease": "Leases", "lambe": "Queues", "board": "Board", "agents": "Agents", "abtop": "Agents", "rex": "Terminal sessions", "config": "Settings", "installs": "Installs"]
    static func title(_ m: Module) -> String { Sanitize.line(titles[m.id] ?? m.name) }
    static func checkName(_ n: String) -> String { n.hasSuffix(" doctor") ? "Self-check" : Sanitize.line(n) }

    /// `problems`: the screens whose answer could not be read, each with what failed (no task text) and the next step.
    public static func report(_ r: Report, problems: [(screen: String, error: AbacusError)] = [], app: String? = nil) -> String {
        var out = ["Abacus \(Sanitize.line(r.version)) doctor"]
        if let a = app, a != "0", a != r.version { out.append("Abacus app \(Sanitize.line(a)) with engine \(Sanitize.line(r.version))") }
        for p in problems {
            let a = p.error.advice(app: app, engine: r.version)
            out.append("- \(p.screen): \(a.message)" + (a.detail.map { " (\($0))" } ?? "") + " Next: \(a.step)")
        }
        if let o = r.overview {
            out.append(Sanitize.line(o.headline))
            out += (o.attention ?? []).map { "- " + Sanitize.line($0) }
        }
        for sec in DiagnosticsSection.group(r.modules) {
            out.append("")
            out.append(sec.word.map { "\(sec.title) (\($0))" } ?? sec.title)
            for c in sec.checks {
                out.append("  [\(c.status.label)] \(checkName(c.name)): \(Sanitize.line(c.detail))")
                if let f = c.fix { out.append("    Fix: " + Sanitize.line(f)) }
            }
        }
        if let tools = r.overview?.tools, !tools.isEmpty {
            out.append("")
            out.append("Add-on tools")
            for t in tools { out.append("  \(Sanitize.line(t.name)): \([t.version.map(Sanitize.line), Sanitize.line(t.state)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", "))") }
        }
        return out.joined(separator: "\n")
    }
}

/// The screens whose answer could not be read: what failed, a calm explanation and one next step, and a way to ask again.
private struct ReadProblemsView: View {
    let problems: [AppModel.ReadProblem]
    let versions: (app: String, engine: String?)
    var body: some View {
        if !problems.isEmpty {
            VStack(alignment: .leading, spacing: Space.sm) {
                ForEach(problems) { p in
                    let a = p.error.advice(app: versions.app, engine: versions.engine)
                    VStack(alignment: .leading, spacing: Space.xs) {
                        CopyableMessage(report: ErrorReport.text(message: "\(p.screen): \(a.message) \(a.step)", detail: a.detail, app: versions.app, engine: versions.engine)) {
                            VStack(alignment: .leading, spacing: Space.xs) {
                                Label { Text(verbatim: "\(p.screen): \(a.message)").font(.sectionTitle) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
                                Text(verbatim: a.step)
                                if let d = a.detail { Text(verbatim: d).font(.footnote).foregroundStyle(.secondary) }
                            }
                        }
                        Button("Try again") { Task { await p.retry() } }.linkButtonStyle()
                    }
                    .accessibilityElement(children: .combine)
                }
            }
            .panel()
        }
    }
}

/// The result of the last "Reload background service": nothing until it is used.
private struct ReloadOutcome: View {
    let state: ServiceReloader.State
    @Environment(\.appVersions) private var versions
    var body: some View {
        switch state {
        case .idle: EmptyView()
        case .running: ProgressView("Reloading the background service…").controlSize(.small)
        case .done(let m): Label { Text("Background service reloaded. \(m)") } icon: { Image(systemName: "checkmark.circle.fill").foregroundStyle(Tone.success.color) }
        case .failed(let m):
            CopyableMessage(report: ErrorReport.text(message: "Could not reload the background service: \(m)", app: versions.app, engine: versions.engine)) {
                Label { Text("Could not reload the background service: \(m)") } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
            }
        }
    }
}
