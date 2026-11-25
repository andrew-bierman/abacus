import AbacusKit
import AbacusUI
import SwiftUI

@main
struct AbacusMacApp: App {
    @State private var settings: AppSettings
    @State private var model: AppModel

    init() {
        let d = UserDefaults.standard
        // `--demo` on the command line (or ABACUS_MAC_DEMO=1) starts on invented data, for screenshots and tests.
        let demoFlag = CommandLine.arguments.contains("--demo") || ProcessInfo.processInfo.environment["ABACUS_MAC_DEMO"] == "1"
        let s = AppSettings(binaryPath: d.string(forKey: "binaryPath") ?? "", trackerDir: d.string(forKey: "trackerDir") ?? "",
                            demo: demoFlag || d.bool(forKey: "demo"))
        _settings = State(initialValue: s)
        _model = State(initialValue: Self.makeModel(s))
    }

    static func makeModel(_ s: AppSettings) -> AppModel {
        let locator = BinaryLocator(configuredPath: s.binaryPath.isEmpty ? nil : s.binaryPath)
        let tracker = s.trackerDir.isEmpty ? nil : s.trackerDir
        let spawn = AbacusClient(runner: CLIRunner(locator: locator), settings: ClientSettings(trackerDir: tracker, demo: s.demo))
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        let options = ProcessTransport.Options(locator: locator, trackerDir: tracker, demo: s.demo)
        var config = ServeClient.Config()
        config.clientVersion = version
        let serve = ServeClient(config: config) { ProcessTransport(options) }
        let api = AdaptiveBackend(spawn: spawn) { ServeBackend(serve) }
        return AppModel(settings: s, api: api)
    }

    var body: some Scene {
        WindowGroup(AppBrand.name) {
            RootView(model: model)
                .frame(minWidth: 960, minHeight: 600)
        }
        .commands { AbacusCommands() }
        Settings {
            SettingsView(settings: Binding(
                get: { settings },
                set: { new in
                    let old = model
                    settings = new
                    let d = UserDefaults.standard
                    d.set(new.binaryPath, forKey: "binaryPath")
                    d.set(new.trackerDir, forKey: "trackerDir")
                    d.set(new.demo, forKey: "demo")
                    model = Self.makeModel(new)
                    Task { await old.stop() } // the old engine shuts down cleanly
                }))
        }
    }
}
