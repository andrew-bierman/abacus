import Foundation
import Testing
@testable import AbacusKit

struct LiveTrackerTests {
    private static let engine = ProcessInfo.processInfo.environment["ABACUS_LIVE_TEST_BIN"]

    @Test(.enabled(if: LiveTrackerTests.engine != nil, "Supply an engine with embedded Beads"))
    func createTaskThroughTheNativeBackend() async throws {
        let engine = try #require(Self.engine)
        try #require(FileManager.default.isExecutableFile(atPath: engine))
        let home = try Real.isolatedHome()
        defer { try? FileManager.default.removeItem(at: home) }

        let data = home.appendingPathComponent("data")
        let workspace = data.appendingPathComponent("abacus/workspace")
        let environment = [
            "HOME": home.path,
            "USER": "abacus-test",
            "TMPDIR": home.path,
            "XDG_CONFIG_HOME": home.appendingPathComponent("config").path,
            "XDG_DATA_HOME": data.path,
            "XDG_STATE_HOME": home.appendingPathComponent("state").path,
            "XDG_CACHE_HOME": home.appendingPathComponent("cache").path,
        ]
        let locator = BinaryLocator(configuredPath: engine, bundleURL: nil)
        let setup = ServeBackend(ServeClient { ProcessTransport(.init(locator: locator, baseEnvironment: environment)) })
        do {
            // A full release engine prepares all its built-in tools on first launch.
            let offered = await eventually(30) {
                let steps = try? await setup.setupState().steps
                return steps?.contains { $0.step == "workspace" && $0.state == "needed" } == true
            }
            try #require(offered, "The isolated engine did not offer workspace setup")
            let plan = try await setup.plan(.setup(step: "workspace"))
            try #require(!plan.demo)
            let outcome = await setup.apply(plan)
            guard case .applied = outcome else {
                Issue.record("Expected a new disposable tracker, got \(outcome)")
                await setup.shutdown()
                return
            }
        } catch {
            await setup.shutdown()
            throw error
        }
        await setup.shutdown()
        try #require(FileManager.default.fileExists(atPath: workspace.appendingPathComponent(".beads/metadata.json").path))

        let options = ProcessTransport.Options(locator: locator, baseEnvironment: environment, trackerDir: workspace.path)
        let backend = ServeBackend(ServeClient { ProcessTransport(options) })
        do {
            try await verifyCreate(backend)
        } catch {
            await backend.shutdown()
            throw error
        }
        await backend.shutdown()
    }

    private func verifyCreate(_ backend: ServeBackend) async throws {
        let title = "Native write acceptance"
        let before = try await backend.taskList(.init())
        try #require(before.state == .connected && before.total == 0)

        let plan = try await backend.plan(.create(title: title, description: nil, priority: 2, type: "task"))
        #expect(!plan.demo && !plan.lines.isEmpty)
        #expect(try await backend.taskList(.init()).total == 0)

        let outcome = await backend.apply(plan)
        guard case .applied(let result) = outcome else {
            Issue.record("Expected a created task, got \(outcome)")
            return
        }
        let id = try #require(result.taskID)
        let after = try await backend.taskList(.init())
        #expect(after.total == 1)
        #expect(after.rows.map(\.id) == [id])
        #expect(after.rows.first?.title == title)

        let repeated = await backend.apply(plan)
        guard case .notApplied(.tool(.alreadyApplied, _, _)) = repeated else {
            Issue.record("Expected the plan to be single-use, got \(repeated)")
            return
        }
        #expect(try await backend.taskList(.init()).total == 1)
    }
}
