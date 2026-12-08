import AbacusKit
import AbacusUI
import SwiftUI

@main
struct AbacusMacApp: App {
    @State private var settings: AppSettings
    @State private var model: AppModel
    @State private var updater: SparkleUpdater

    init() {
        _updater = State(initialValue: SparkleUpdater(appVersion: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"))
        let d = UserDefaults.standard
        // `--demo` on the command line (or ABACUS_MAC_DEMO=1) starts on invented data, for screenshots and tests.
        let demoFlag = CommandLine.arguments.contains("--demo") || ProcessInfo.processInfo.environment["ABACUS_MAC_DEMO"] == "1"
        let s = AppSettings(binaryPath: d.string(forKey: "binaryPath") ?? "", demo: demoFlag || d.bool(forKey: "demo"))
        _settings = State(initialValue: s)
        let m = Self.makeModel(s)
        // `--section kanban` (or `--section=kanban`) and `--all-workspaces` open on that screen, for screenshots and acceptance runs on a Mac
        // where nothing can click (like `--demo`, they change only where the window starts).
        let args = CommandLine.arguments
        if let v = Self.launchValue("--section"), let d = AppSection.destination(v) { m.selection = d.section; if let p = d.page { m.settingsPage = p } }
        // `--section=settings --settings-page=diagnostics` opens Settings > Diagnostics; the old `--section=doctor` still does.
        if let v = Self.launchValue("--settings-page"), let p = SettingsPage(rawValue: v.lowercased()) { m.settingsPage = p }
        if args.contains("--all-workspaces") { m.allWorkspaces = true }
        _model = State(initialValue: m)
        // `--perf-bench=PATH` times the app opening on its own data and a fixed run of view changes, writes the report to PATH and quits
        // (docs/scale.md says what the numbers are and their budgets).
        if let path = PerfBench.requested() {
            Task { @MainActor in
                await PerfBench.run(model: m, to: path)
                NSApplication.shared.terminate(nil)
            }
        }
    }

    static func makeModel(_ s: AppSettings) -> AppModel {
        let locator = BinaryLocator(configuredPath: s.binaryPath.isEmpty ? nil : s.binaryPath)
        // The tracker is the engine's own setting (`tracker_dir`), changed from the Settings screen, not from here.
        let spawn = AbacusClient(runner: CLIRunner(locator: locator), settings: ClientSettings(trackerDir: nil, demo: s.demo))
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        let options = ProcessTransport.Options(locator: locator, trackerDir: nil, demo: s.demo)
        var config = ServeClient.Config()
        config.clientVersion = version
        let serve = ServeClient(config: config) { ProcessTransport(options) }
        let api = AdaptiveBackend(spawn: spawn) { ServeBackend(serve) }
        let model = AppModel(settings: s, api: api)
        let runner = CLIRunner(locator: locator)
        model.runEngine = { args in try await runner.run(CommandRequest(arguments: args, deadline: 60)) }
        return model
    }

    private func setDemo(_ on: Bool) {
        var new = settings
        new.demo = on
        let old = model
        settings = new
        UserDefaults.standard.set(on, forKey: "demo")
        model = Self.makeModel(new)
        Task { await old.stop() }
    }

    /// The value of a launch option, as `--name value` or `--name=value`. `open --args` hands a bare value to AppKit as a
    /// file to open, which suppresses the first window, so the `=` form is the one to use there.
    private static func launchValue(_ name: String) -> String? {
        let args = CommandLine.arguments
        if let i = args.firstIndex(of: name), args.indices.contains(i + 1) { return args[i + 1] }
        return args.first { $0.hasPrefix(name + "=") }.map { String($0.dropFirst(name.count + 1)) }
    }

    /// `--window-size 1080x700` opens the window at that size (never below the minimum), for screenshots at a known
    /// width on a Mac where nothing can drag the edge. Pair it with `-ApplePersistenceIgnoreState YES`.
    private static let launchWindowSize: CGSize? = {
        let p = (launchValue("--window-size") ?? "").split(separator: "x").compactMap { Double($0) }
        return p.count == 2 ? CGSize(width: p[0], height: p[1]) : nil
    }()

    /// `--update-state=available|ready|relaunch` shows that sidebar footer row, for screenshots; the updater stays off.
    private static let previewUpdates: UpdateModel? = {
        let state: UpdateModel.State
        switch launchValue("--update-state") {
        case "available": state = .available(version: "0.21.0")
        case "ready": state = .deferred(version: "0.21.0", wait: .applying)
        case "relaunch": state = .relaunchNeeded(version: "0.21.0")
        default: return nil
        }
        return UpdateModel(appVersion: "0.20.4", enabled: false, state: state)
    }()

    var body: some Scene {
        WindowGroup(AppBrand.name) {
            RootView(model: model, updates: Self.previewUpdates ?? updater.model, onTryDemo: { setDemo(true) }, onLeaveDemo: { setDemo(false) })
                .frame(minWidth: Layout.windowMinWidth, minHeight: Layout.windowMinHeight)
        }
        .defaultSize(Self.launchWindowSize ?? CGSize(width: Layout.windowDefaultWidth, height: Layout.windowDefaultHeight))
        .commands { AbacusCommands(updates: updater.model) }
        Settings {
            SettingsView(settings: Binding(
                get: { settings },
                set: { new in
                    let old = model
                    settings = new
                    let d = UserDefaults.standard
                    d.set(new.binaryPath, forKey: "binaryPath")
                    d.set(new.demo, forKey: "demo")
                    model = Self.makeModel(new)
                    Task { await old.stop() } // the old engine shuts down cleanly
                }), updates: updater.model)
        }
    }
}
