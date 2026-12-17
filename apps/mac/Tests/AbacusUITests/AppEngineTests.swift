import Foundation
import Testing
@testable import AbacusMac

/// SwiftUI builds the App value more than once, and each build once started its own engine that never ended.
@MainActor @Suite struct AppEngineTests {
    @Test func oneEngineHoweverOftenTheAppIsBuilt() {
        UserDefaults.standard.set("/nonexistent/abacus", forKey: "binaryPath") // no helper is started by this test
        defer { UserDefaults.standard.removeObject(forKey: "binaryPath") }
        for _ in 0..<4 { _ = AbacusMacApp() }
        #expect(AbacusMacApp.enginesMade == 1)
    }
}
