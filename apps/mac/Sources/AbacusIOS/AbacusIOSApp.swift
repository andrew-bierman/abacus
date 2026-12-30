import AbacusKit
import AbacusUI
import SwiftUI

/// Thin iOS/iPadOS `@main` entry point sharing `AbacusKit` and `AbacusUI`.
/// Runs strictly in-process (`SandboxFleetBackend` / `DemoBackend`) with zero Sparkle or child CLI subprocesses.
@main
struct AbacusIOSApp: App {
    private static let store = makeStore()
    @State private var settings: AppSettings

    init() {
        _settings = State(initialValue: Self.store.settings)
    }

    private static func makeStore() -> EngineStore {
        let d = UserDefaults.standard
        let env = ProcessInfo.processInfo.environment
        let demoFlag = env["ABACUS_IOS_DEMO"] == "1" || env["ABACUS_MAC_DEMO"] == "1"
        let settings = AppSettings(binaryPath: "", demo: demoFlag || d.bool(forKey: "demo"))
        let (api, run) = makeEngine(settings)
        let store = EngineStore(settings: settings, api: api)
        store.runEngine = run
        return store
    }

    private static func makeEngine(_ settings: AppSettings) -> (any AbacusAPI, @Sendable ([String]) async throws -> CommandResult) {
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        let api: any AbacusAPI = settings.demo
            ? DemoBackend()
            : SandboxFleetBackend(appVersion: version)
        return (api, { _ in
            throw AbacusError.tool(
                code: .unsupported,
                message: "CLI commands are unavailable on iOS and iPadOS.",
                retryable: false
            )
        })
    }

    private func apply(_ new: AppSettings) {
        guard new != settings else { return }
        settings = new
        UserDefaults.standard.set(new.demo, forKey: "demo")
        let (api, run) = Self.makeEngine(new)
        let store = Self.store
        Task { await store.replaceEngine(settings: new, api: api, runEngine: run) }
    }

    private func setDemo(_ on: Bool) {
        var new = settings
        new.demo = on
        apply(new)
    }

    var body: some Scene {
        WindowGroup(AppBrand.name, id: "main") {
            IOSWindowRoot(
                store: Self.store,
                onTryDemo: { setDemo(true) },
                onLeaveDemo: { setDemo(false) }
            )
        }
    }
}

private struct IOSWindowRoot: View {
    let store: EngineStore
    let onTryDemo: () -> Void
    let onLeaveDemo: () -> Void
    @State private var holder: Holder
    @Environment(\.scenePhase) private var scenePhase

    init(store: EngineStore, onTryDemo: @escaping () -> Void, onLeaveDemo: @escaping () -> Void) {
        self.store = store
        self.onTryDemo = onTryDemo
        self.onLeaveDemo = onLeaveDemo
        _holder = State(initialValue: Holder(store: store))
    }

    @MainActor final class Holder {
        let store: EngineStore
        init(store: EngineStore) { self.store = store }
        lazy var model = AppModel(store: store)
    }

    var body: some View {
        RootView(model: holder.model, updates: nil, onTryDemo: onTryDemo, onLeaveDemo: onLeaveDemo)
            .onChange(of: scenePhase) { oldPhase, newPhase in
                guard newPhase == .active, oldPhase != .active else { return }
                HostConfigSyncStore.shared.mergeRemotePayload()
                Task {
                    if let backend = holder.model.api as? SandboxFleetBackend {
                        await backend.invalidateCache()
                    }
                    await holder.model.refreshCurrent()
                }
            }
            .onDisappear { Task { await holder.model.stop() } }
    }
}
