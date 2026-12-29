#if DEBUG
import AbacusKit
import SwiftUI

// Xcode previews of every screen, in light and dark, over the recorded demo transcript: no process, no tracker,
// no hub, nothing real. `PreviewTests` checks that no screen is missing.

/// Answers calls from the recorded demo transcript (`Tests/AbacusKitTests/Fixtures/serve/demo-reads.golden`), by method,
/// with a few lines of its own. Previews only: a debug build, on a machine that has the repository.
final class PreviewServe: ServeCalling, @unchecked Sendable {
    private var byMethod: [String: Data] = [:]
    private var overrides: [String: Data] = [:]
    let events = AsyncStream<ServeEvent> { _ in }
    private let initialize: ServeInfo?

    init(plan: String? = nil) {
        let file = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Tests/AbacusKitTests/Fixtures/serve/demo-reads.golden")
        var method: String?
        for line in ((try? String(contentsOf: file, encoding: .utf8)) ?? "").split(separator: "\n") {
            if line.hasPrefix("-> ") { method = (try? JSONSerialization.jsonObject(with: Data(line.dropFirst(3).utf8)) as? [String: Any])?["method"] as? String }
            else if line.hasPrefix("<- "), let m = method, byMethod[m] == nil { byMethod[m] = Data(line.dropFirst(3).utf8) }
        }
        if let plan { overrides["plan.task.close"] = Data(plan.utf8) }
        struct R: Decodable { var result: ServeInitialize }
        initialize = byMethod["initialize"].flatMap { try? Contract.decoder.decode(R.self, from: $0).result }.map { ServeInfo(initialize: $0, generation: 1) }
    }

    var info: ServeInfo? { get async { initialize } }
    func start() async throws -> ServeInfo {
        guard let initialize else { throw AbacusError.launchFailed("the demo transcript was not found") }
        return initialize
    }
    func shutdown() async {}
    func call(_ method: String, _ params: Params?, timeout: TimeInterval?, write: Bool) async throws -> Data {
        guard let line = overrides[method] ?? byMethod[method] else { throw AbacusError.tool(code: .unsupported, message: "no preview data for \(method)", retryable: false) }
        return line
    }
}

@MainActor
enum PreviewModels {
    static func model(_ section: AppSection) -> AppModel {
        let m = AppModel(settings: AppSettings(demo: true), api: ServeBackend(PreviewServe()), pollInterval: nil)
        m.selection = section
        m.searchText = ""
        if section == .settings { m.settingsPage = .general }
        if section == .history { m.historyTaskID = "ac-12" }
        if section == .search { m.globalQuery = "lease" }
        return m
    }

    static func diagnostics() -> AppModel {
        let m = model(.settings)
        m.showDiagnostics()
        return m
    }

    /// A flow showing the review of one change, with a plan that expires ten minutes from now.
    static func review(expiresIn seconds: TimeInterval = 600) -> WriteFlow {
        let at = ISO8601DateFormatter().string(from: Date().addingTimeInterval(seconds))
        let digest = String(repeating: "a", count: 64)
        let plan = #"{"jsonrpc":"2.0","id":1,"result":{"plan_id":"plan_1","plan_digest":"\#(digest)","kind":"task","op":"close","demo":true,"lines":["close task ac-12","title: wire the lease heartbeat"],"argv":["bd","close","ac-12"],"expires_at":"\#(at)","schema_version":1}}"#
        return WriteFlow(api: ServeBackend(PreviewServe(plan: plan)))
    }
}

private struct ReviewPreview: View {
    let flow: WriteFlow
    var body: some View {
        WriteSheet(flow: flow, channels: ["dev", "ops"])
            .task { await flow.start(.close(id: "ac-12", reason: nil)); flow.markReviewed() }
    }
}

/// The sidebar indicator over the Updates settings, for one state of `UpdateModel`.
@MainActor
private struct UpdatePreview: View {
    let model: UpdateModel
    var body: some View {
        VStack(spacing: 0) {
            UpdateIndicator(updates: model).frame(width: 220)
            Divider()
            SettingsView(settings: .constant(AppSettings()), updates: model)
        }
    }
    static func make(_ state: UpdateModel.State, brew: Bool = false) -> UpdatePreview {
        let m = UpdateModel(appVersion: "0.17.0", lastChecked: .now.addingTimeInterval(-3600), state: state)
        m.brewManaged = brew
        return UpdatePreview(model: m)
    }
}

#Preview("Tasks light") { RootView(model: PreviewModels.model(.tasks)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Tasks dark") { RootView(model: PreviewModels.model(.tasks)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Kanban light") { RootView(model: PreviewModels.model(.kanban)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Kanban dark") { RootView(model: PreviewModels.model(.kanban)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Graph light") { RootView(model: PreviewModels.model(.graph)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Graph dark") { RootView(model: PreviewModels.model(.graph)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("History light") { RootView(model: PreviewModels.model(.history)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("History dark") { RootView(model: PreviewModels.model(.history)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Insights light") { RootView(model: PreviewModels.model(.insights)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Insights dark") { RootView(model: PreviewModels.model(.insights)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Search light") { RootView(model: PreviewModels.model(.search)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Search dark") { RootView(model: PreviewModels.model(.search)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Board light") { RootView(model: PreviewModels.model(.board)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Board dark") { RootView(model: PreviewModels.model(.board)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Agents light") { RootView(model: PreviewModels.model(.agents)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Agents dark") { RootView(model: PreviewModels.model(.agents)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Leases light") { RootView(model: PreviewModels.model(.leases)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Leases dark") { RootView(model: PreviewModels.model(.leases)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Queues light") { RootView(model: PreviewModels.model(.queues)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Queues dark") { RootView(model: PreviewModels.model(.queues)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Factory light") { RootView(model: PreviewModels.model(.factory)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Factory dark") { RootView(model: PreviewModels.model(.factory)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Doctor light") { RootView(model: PreviewModels.diagnostics()).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Doctor dark") { RootView(model: PreviewModels.diagnostics()).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Settings light") { RootView(model: PreviewModels.model(.settings)).preferredColorScheme(.light).frame(width: 1000, height: 640) }
#Preview("Settings dark") { RootView(model: PreviewModels.model(.settings)).preferredColorScheme(.dark).frame(width: 1000, height: 640) }
#Preview("Confirm sheet light") { ReviewPreview(flow: PreviewModels.review()).preferredColorScheme(.light).frame(width: 600, height: 480) }
#Preview("Confirm sheet dark") { ReviewPreview(flow: PreviewModels.review()).preferredColorScheme(.dark).frame(width: 600, height: 480) }
#Preview("Expired plan light") { ReviewPreview(flow: PreviewModels.review(expiresIn: -5)).preferredColorScheme(.light).frame(width: 600, height: 480) }
#Preview("Expired plan dark") { ReviewPreview(flow: PreviewModels.review(expiresIn: -5)).preferredColorScheme(.dark).frame(width: 600, height: 480) }
#Preview("App settings light") { SettingsView(settings: .constant(AppSettings())).preferredColorScheme(.light).frame(width: 520, height: 360) }
#Preview("App settings dark") { SettingsView(settings: .constant(AppSettings())).preferredColorScheme(.dark).frame(width: 520, height: 360) }
#Preview("Update available light") { UpdatePreview.make(.available(version: "0.18.0")).preferredColorScheme(.light).frame(width: 520, height: 620) }
#Preview("Update available dark") { UpdatePreview.make(.available(version: "0.18.0")).preferredColorScheme(.dark).frame(width: 520, height: 620) }
#Preview("Update up to date light") { UpdatePreview.make(.upToDate(version: "0.17.0")).preferredColorScheme(.light).frame(width: 520, height: 620) }
#Preview("Update up to date dark") { UpdatePreview.make(.upToDate(version: "0.17.0")).preferredColorScheme(.dark).frame(width: 520, height: 620) }
#Preview("Update error light") { UpdatePreview.make(.failed(.unreachable)).preferredColorScheme(.light).frame(width: 520, height: 620) }
#Preview("Update error dark") { UpdatePreview.make(.failed(.unreachable)).preferredColorScheme(.dark).frame(width: 520, height: 620) }
#Preview("Update install error light") { UpdatePreview.make(.failed(.installer), brew: true).preferredColorScheme(.light).frame(width: 520, height: 680) }
#Preview("Update install error dark") { UpdatePreview.make(.failed(.installer), brew: true).preferredColorScheme(.dark).frame(width: 520, height: 680) }
#Preview("Update relaunch light") { UpdatePreview.make(.relaunchNeeded(version: "0.20.2")).preferredColorScheme(.light).frame(width: 520, height: 620) }
#Preview("Update relaunch dark") { UpdatePreview.make(.relaunchNeeded(version: "0.20.2")).preferredColorScheme(.dark).frame(width: 520, height: 620) }
#Preview("Update deferred light") { UpdatePreview.make(.deferred(version: "0.18.0", wait: .applying)).preferredColorScheme(.light).frame(width: 520, height: 620) }
#Preview("Update deferred dark") { UpdatePreview.make(.deferred(version: "0.18.0", wait: .applying)).preferredColorScheme(.dark).frame(width: 520, height: 620) }
#endif
