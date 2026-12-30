import AbacusKit
import Foundation
import Testing
@testable import AbacusMac
@testable import AbacusUI

@MainActor @Suite struct DemoAndSyncOnboardingTests {
    @Test func appStoreEngineShowsOnboardingThenSwitchesToInProcessDemoBackendOnOneClick() async throws {
        // 1. Default App Store launch (`demo: false`) uses SandboxFleetBackend and triggers WelcomeView onboarding until a source is configured.
        let (initialAPI, runInitial) = AbacusMacApp.makeAppStoreEngine(AppSettings(demo: false), version: "1.0.0")
        #expect(initialAPI is SandboxFleetBackend)
        await #expect(throws: AbacusError.self) {
            _ = try await runInitial(["version"])
        }

        let model = AppModel(settings: AppSettings(demo: false), api: initialAPI, pollInterval: nil)
        await model.setup.refresh()
        #expect(model.showsWelcome)
        #expect(model.onboarding?.needsProjects == true)

        // 2. 1-click "Explore Demo" (`demo: true`) switches to in-process DemoBackend (zero child binary).
        let (demoAPI, _) = AbacusMacApp.makeAppStoreEngine(AppSettings(demo: true), version: "1.0.0")
        #expect(demoAPI is DemoBackend)

        let demoModel = AppModel(settings: AppSettings(demo: true), api: demoAPI, pollInterval: nil)
        await demoModel.setup.refresh()
        await demoModel.refreshTasks()
        await demoModel.agents.refresh()
        await demoModel.queues.refresh()

        #expect(!demoModel.showsWelcome)
        #expect(demoModel.isDemo)
        #expect((demoModel.tasks.value?.rows.count ?? 0) >= 4)
        #expect((demoModel.agents.value?.agents.count ?? 0) >= 2)
        #expect((demoModel.agents.value?.rateLimits?.count ?? 0) >= 2)
        #expect(demoModel.queues.value?.state == .connected)
    }

    @Test func nonAppStoreDemoFallsBackToInProcessDemoBackendWhenBinaryIsMissing() async throws {
        let (api, _) = AbacusMacApp.buildEngine(AppSettings(binaryPath: "/nonexistent/abacus", demo: true), version: "1.0.0")
        #expect(api is DemoBackend)

        let report = try await api.status()
        #expect(report.demo == true)
    }

    @Test func welcomeViewBuildsWithIsolatedHostConfigSyncStore() throws {
        let kvs = InMemoryKeyValueBacking()
        let secrets = InMemorySecretBacking()
        let bookmarks = InMemoryBookmarkBacking()
        let syncStore = HostConfigSyncStore(kvs: kvs, secrets: secrets, bookmarks: bookmarks)
        try syncStore.addHost(name: "Studio", url: "https://studio.tail1.ts.net:7337", bearerToken: "secret-token")
        try syncStore.saveFolderBookmark(for: URL(fileURLWithPath: "/Users/example/Code/abacus"), bookmarkData: Data("bm".utf8))

        let (api, _) = AbacusMacApp.makeAppStoreEngine(AppSettings(demo: false), version: "1.0.0")
        let model = AppModel(settings: AppSettings(demo: false), api: api, pollInterval: nil)
        let view = WelcomeView(model: model, syncStore: syncStore)
        #expect(view.syncStore.currentConfig().hosts.count == 1)
        #expect(view.syncStore.savedFolderBookmarks().count == 1)
    }
}
