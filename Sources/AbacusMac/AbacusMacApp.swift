import AbacusKit
import AbacusUI
import SwiftUI

@main
struct AbacusMacApp: App {
    @State private var settings = AppSettings(
        binaryPath: UserDefaults.standard.string(forKey: "binaryPath") ?? "",
        trackerDir: UserDefaults.standard.string(forKey: "trackerDir") ?? "")
    @State private var model: AppModel

    init() {
        let s = AppSettings(binaryPath: UserDefaults.standard.string(forKey: "binaryPath") ?? "",
                            trackerDir: UserDefaults.standard.string(forKey: "trackerDir") ?? "")
        _model = State(initialValue: Self.makeModel(s))
    }

    static func makeModel(_ s: AppSettings) -> AppModel {
        let runner = CLIRunner(locator: BinaryLocator(configuredPath: s.binaryPath.isEmpty ? nil : s.binaryPath))
        let client = AbacusClient(runner: runner, settings: ClientSettings(trackerDir: s.trackerDir.isEmpty ? nil : s.trackerDir))
        return AppModel(settings: s, client: client)
    }

    var body: some Scene {
        WindowGroup(AppBrand.name) {
            RootView(model: model)
                .frame(minWidth: 900, minHeight: 560)
        }
        Settings {
            SettingsView(settings: Binding(
                get: { settings },
                set: { new in
                    settings = new
                    UserDefaults.standard.set(new.binaryPath, forKey: "binaryPath")
                    UserDefaults.standard.set(new.trackerDir, forKey: "trackerDir")
                    model = Self.makeModel(new)
                }))
        }
    }
}
