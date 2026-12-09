@testable import AbacusKit
import AbacusTestSupport
import Foundation
import Testing
@testable import AbacusUI

/// The owner's report: a task picked in All workspaces has the id "project:id". The app refused it (details, history,
/// graph, every change) with a message to switch to This workspace; the engine takes the id, so the app now sends it.
@MainActor @Suite struct UnreadableScreensTests {
    @Test func aProjectQualifiedTaskIdIsSentToTheEngineAsItIs() async throws {
        let (m, r) = try serveModel()
        let id = "agent-coordination:pg-1690ac0457cdbba9c20e"
        m.allWorkspaces = true
        m.selectedTaskIDs = [id]
        m.graphWhole = false
        await m.refresh(.tasks)
        await m.refresh(.history)
        await m.refresh(.graph)
        for method in ["tasks.show", "tasks.history", "tasks.graph"] {
            let c = r.calls.filter { $0.method == method }
            #expect(c.count == 1 && c.first?.params?["id"] == .string(id), "\(method): \(c)")
        }
        #expect(m.detail.error == nil && m.history.error == nil && m.graph.error == nil && m.readProblems.isEmpty)
    }

    @Test func aWriteOnAQualifiedTaskNamesTheProjectTaskToTheEngine() async throws {
        let id = "agent-coordination:pg-1690ac0457cdbba9c20e"
        let (name, params) = try TaskChange.comment(id: id, text: "hi").serveCall()
        #expect(name == "plan.task.comment" && params["id"] == .string(id))
        let bulk = try TaskChange.bulk(ids: [id, "agent-coordination:ac-2"], op: .close, value: nil, clear: false).serveCall()
        #expect(bulk.method == "plan.tasks.bulk")
    }

    @Test func anAnswerThatCannotBeReadIsListedWithTheRequestAndTheStep() async throws {
        let (m, r) = try serveModel()
        r.stub("tasks.list", line: #"{"jsonrpc":"2.0","id":1,"result":{"schema_version":1,"domain":"tasks","title":"Task list","state":"connected"}}"#)
        await m.refresh(.tasks)
        let p = try #require(m.readProblems.first)
        #expect(p.screen == "Tasks")
        #expect(p.error == .malformedOutput("tasks.list: missing matched"))
        #expect(p.error.userMessage.hasPrefix("The engine's answer could not be read."))
        let report = DiagnosticsText.report(try await m.store.api.doctor(), problems: [(p.screen, p.error)], app: "0.21.0")
        #expect(report.contains("- Tasks: The engine's answer could not be read. (tasks.list: missing matched) Next: "))
        // asking again after the engine answers properly clears it
        r.unstub("tasks.list")
        await p.retry()
        #expect(m.readProblems.isEmpty)
    }

    @Test func aFailureThatIsNotAnEngineAnswerIsNamedByItsKind() async throws {
        let l = Loader<Int> { throw TaskChange.Invalid.id("project:secret-title") }
        await l.refresh()
        #expect(l.error?.isUnreadable == false && !"\(l.error as Any)".contains("secret"))
        struct Odd: Error, CustomStringConvertible { var description: String { "private text" } }
        let k = Loader<Int> { throw Odd() }
        await k.refresh()
        #expect(k.error == .malformedOutput("unexpected Odd"))
    }
}

/// With a real engine (`ABACUS_BIN`, the demo data): every screen of the window, in both scopes, reads without an error.
@MainActor @Suite(.enabled(if: ProcessInfo.processInfo.environment["ABACUS_BIN"] != nil)) struct RealEngineScreensTests {
    @Test func everyScreenReadsInAllWorkspacesAndInOne() async throws {
        let bin = try #require(ProcessInfo.processInfo.environment["ABACUS_BIN"])
        let home = FileManager.default.temporaryDirectory.appendingPathComponent("abacus-screens-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: home) }
        let env = ["HOME": home.path, "TMPDIR": home.path, "XDG_CONFIG_HOME": home.path + "/c", "XDG_STATE_HOME": home.path + "/s", "XDG_DATA_HOME": home.path + "/d", "XDG_CACHE_HOME": home.path + "/k"]
        let locator = BinaryLocator(configuredPath: bin, bundleURL: nil)
        let opts = ProcessTransport.Options(locator: locator, baseEnvironment: env, demo: true)
        let api = ServeBackend(ServeClient { ProcessTransport(opts) })
        let m = AppModel(settings: AppSettings(binaryPath: bin, demo: true), api: api, pollInterval: nil)
        defer { Task { await api.shutdown() } }
        for all in [true, false] {
            m.allWorkspaces = all
            for mode in [TasksMode.list, .tree] { m.tasksMode = mode; await m.refreshTasks() }
            m.selectedTaskIDs = [try #require(m.tasks.value?.rows.first?.id)] // "project:id" in All workspaces
            m.graphWhole = false
            m.globalQuery = "lease"
            for s in AppSection.allCases { m.selection = s; await m.refresh(s) }
            #expect(m.readProblems.isEmpty, "all workspaces \(all): \(m.readProblems.map { "\($0.screen): \($0.error)" })")
            if all { #expect(m.history.error == nil && m.graph.error == nil && m.detail.error == nil, "a qualified task opens in All workspaces") }
            for e in [m.tasks.error, m.tree.error, m.kanban.error, m.search.error, m.board.error, m.agents.error, m.insights.error] { #expect(e == nil, "all workspaces \(all): \(String(describing: e))") }
        }
    }
}
