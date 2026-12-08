import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct PerfBenchTests {
    @Test func theLaunchOptionNamesTheReportFile() {
        #expect(PerfBench.requested(["Abacus", "--perf-bench=/x/out.json"]) == "/x/out.json")
        #expect(PerfBench.requested(["Abacus", "--demo"]) == nil)
    }

    @Test func aRunTimesTheOpeningAndEveryViewChangeAndWritesTheReport() async throws {
        let (m, _) = try serveModel(["demo-reads"])
        let launch = Task { await m.launch() }
        let screen = Task { await m.whenLaunched(); await m.refreshCurrent() } // what the Tasks screen does when it appears
        let path = FileManager.default.temporaryDirectory.appendingPathComponent("perf-\(UUID().uuidString).json").path
        defer { try? FileManager.default.removeItem(atPath: path) }
        await PerfBench.run(model: m, to: path)
        await launch.value; await screen.value
        let report = try JSONDecoder().decode(PerfBench.Report.self, from: Data(contentsOf: URL(fileURLWithPath: path)))
        let names = report.steps.map(\.name)
        #expect(names.first == "first rows" && names.contains("filter keystroke 1") && names.contains("section: board") && names.last == "section: tasks")
        #expect(report.steps.allSatisfy { $0.ms >= 0 && $0.worstStallMS >= 0 })
        #expect(report.tasksShown > 0)
    }
}
