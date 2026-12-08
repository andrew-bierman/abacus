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
        // `--section kanban` and `--all-workspaces` open on that screen, for screenshots and acceptance runs on a Mac
        // where nothing can click (like `--demo`, they change only where the window starts).
        let args = CommandLine.arguments
        if let i = args.firstIndex(of: "--section"), args.indices.contains(i + 1), let sec = AppSection(rawValue: args[i + 1]) { m.selection = sec }
        if args.contains("--all-workspaces") { m.allWorkspaces = true }
        _model = State(initialValue: m)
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
        return AppModel(settings: s, api: api)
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

    var body: some Scene {
        WindowGroup(AppBrand.name) {
            RootView(model: model, updates: updater.model, onTryDemo: { setDemo(true) }, onLeaveDemo: { setDemo(false) })
                .frame(minWidth: Layout.windowMinWidth, minHeight: Layout.windowMinHeight)
        }
        .defaultSize(width: Layout.windowDefaultWidth, height: Layout.windowDefaultHeight)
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
