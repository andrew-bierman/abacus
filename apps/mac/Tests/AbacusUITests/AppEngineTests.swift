import AbacusKit
import Foundation
import Testing
import AbacusUI
@testable import AbacusMac

/// The app has one engine: not one per App value, and not one per write of unchanged settings.
@MainActor @Suite struct AppEngineTests {
    @Test func oneEngineHoweverOftenTheAppIsBuilt() {
        UserDefaults.standard.set("/nonexistent/abacus", forKey: "binaryPath") // no helper is started by this test
        defer { UserDefaults.standard.removeObject(forKey: "binaryPath") }
        for _ in 0..<4 { _ = AbacusMacApp() }
        let app = AbacusMacApp()
        for _ in 0..<3 { app.apply(AppSettings(binaryPath: "/nonexistent/abacus")) } // what opening Settings does
        #expect(AbacusMacApp.enginesMade == 1)
    }

    @Test func appStoreEngineUsesSandboxFleetBackendAndDemoBackend() {
        let (liveAPI, _) = AbacusMacApp.makeAppStoreEngine(AppSettings(binaryPath: "", demo: false), version: "0.26.0")
        #expect(liveAPI is SandboxFleetBackend)

        let (demoAPI, _) = AbacusMacApp.makeAppStoreEngine(AppSettings(binaryPath: "", demo: true), version: "0.26.0")
        #expect(demoAPI is DemoBackend)
    }
}
