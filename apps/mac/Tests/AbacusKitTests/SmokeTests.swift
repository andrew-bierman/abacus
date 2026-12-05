import Foundation
import Testing
@testable import AbacusKit

/// Optional: runs a real abacus binary (a development build is fine) in an isolated HOME with a scrubbed
/// environment and decodes its read-only output. Set ABACUS_SMOKE_BIN to enable. Touches no tracker,
/// hub or board: the missing task check uses the demo fixtures.
@Suite struct SmokeTests {
    static let bin = ProcessInfo.processInfo.environment["ABACUS_SMOKE_BIN"]

    @Test(.enabled(if: SmokeTests.bin != nil)) func realBinaryDecodes() async throws {
        let home = FileManager.default.temporaryDirectory.appendingPathComponent("abacus-smoke-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: home) }
        let runner = CLIRunner(locator: .init(configuredPath: Self.bin, bundleURL: nil),
                               baseEnvironment: ["HOME": home.path, "XDG_CONFIG_HOME": home.path + "/c", "XDG_DATA_HOME": home.path + "/d", "XDG_STATE_HOME": home.path + "/s"])
        let client = AbacusClient(runner: runner)
        let v = try await client.version()
        #expect(v.schemaVersion == 1 && !v.modules.isEmpty)
        let r = try await runner.run(.init(arguments: ["config", "show", "--json"], deadline: 20))
        let cfg = try Contract.decoder.decode(ConfigShow.self, from: r.stdout)
        #expect(cfg.path.hasPrefix(home.path))
        // A missing demo task takes the same error path with either an embedded or a development engine.
        let demo = AbacusClient(runner: runner, settings: .init(demo: true))
        await #expect(throws: AbacusError.self) { try await demo.taskDetail(id: "nope-1") }
    }
}
