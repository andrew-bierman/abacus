@testable import AbacusKit
import AbacusTestSupport
import Foundation
import Testing
@testable import AbacusUI

/// The window is never held for data: each screen loads on its own answer, the slowest read (Doctor) goes last,
/// and a screen that waits says so and offers a way out.
@MainActor @Suite struct LaunchTests {
    /// What RootView does at launch, as two tasks.
    func open(_ m: AppModel) -> (launch: Task<Void, Never>, screen: Task<Void, Never>) {
        (Task { await m.launch() }, Task { await m.whenLaunched(); await m.refreshCurrent() })
    }

    @Test func aSlowSetupReadDoesNotHoldTheFirstScreen() async throws {
        let (m, r) = try serveModel(["demo-reads"])
        r.hold("setup.state")
        let t = open(m)
        #expect(await eventually { m.tasks.value != nil })
        #expect(m.setup.value == nil && m.checkingSetup && !m.showsWelcome)   // the screen is up; setup is still being read
        r.release("setup.state")
        await t.launch.value; await t.screen.value
        #expect(m.setup.value != nil && !m.checkingSetup)
    }

    @Test func doctorIsReadLastAfterTheFirstScreen() async throws {
        let (m, r) = try serveModel(["demo-reads"])
        r.hold("tasks.list")
        let t = open(m)
        #expect(await eventually { m.setup.value != nil && m.config.value != nil })
        try await Task.sleep(for: .milliseconds(100))
        #expect(count(r, "doctor") == 0 && m.tasks.value == nil)                // the screen has not answered: Doctor keeps waiting
        r.release("tasks.list")
        await t.launch.value; await t.screen.value
        #expect(m.tasks.value != nil && count(r, "doctor") == 1)
        let order = r.calls.map(\.method)
        #expect(order.firstIndex(of: "doctor")! > order.firstIndex(of: "tasks.list")!)
    }

    @Test func theFirstScreenReadsOnceAfterTheSettingsAreKnown() async throws {
        let (m, r) = try serveModel(["demo-reads"])
        let t = open(m)
        await t.launch.value; await t.screen.value
        #expect(count(r, "tasks.list") == 1 && count(r, "config.show") >= 1)
    }

    @Test func aReopenedWindowPaintsFromTheLastReadThenReadsForReal() async throws {
        let (m, r) = try serveModel(["demo-reads"])
        m.allWorkspaces = true
        r.hold("workspaces")
        let first = Task { await m.refreshTasks() }
        #expect(await eventually { count(r, "workspaces") == 1 })              // the project picker reads after the tasks
        let lists = r.calls.filter { $0.method == "tasks.list" }
        #expect(lists.count == 2 && lists[0].params?["cached"] == .bool(true) && lists[0].params?["scope"] == "all")
        #expect(lists[1].params?["cached"] == nil && lists[1].params?["scope"] == "all")
        r.release("workspaces")
        await first.value
        let again = r.calls.filter { $0.method == "tasks.list" }.count
        await m.refreshTasks()                                                 // the next refresh has data: no hint
        #expect(r.calls.filter { $0.method == "tasks.list" }.count == again + 1)
    }

    @Test func aHintTheEngineCannotAnswerLeavesNoErrorAndTheRealReadFollows() async throws {
        let (m, r) = try serveModel(["demo-reads"])
        m.allWorkspaces = true
        r.stub("tasks.list") { p in
            if p?["cached"] == .bool(true) { return .failure(ServeFailure(error: .tool(code: .notFound, message: "nothing has been read yet", retryable: false))) }
            return .success(Data(J.taskListReply.utf8))
        }
        await m.refreshTasks()
        #expect(m.tasks.error == nil && m.tasks.value?.rows.count == 2)
    }

    @Test func aFirstReadOfManyProjectsFillsInWhileItRuns() async throws {
        let (m, r) = try serveModel(["demo-reads"])
        m.allWorkspaces = true; m.partialEvery = .milliseconds(20)
        let real = DispatchSemaphore(value: 0), hints = Counter()
        r.stub("tasks.list") { p in
            guard p?["cached"] == .bool(true) else { _ = real.wait(timeout: .now() + 60); return .success(Data(J.taskListReply(ids: ["a-1", "a-2", "a-3"]).utf8)) }
            if hints.next() <= 2 { return .failure(ServeFailure(error: .tool(code: .notFound, message: "nothing has been read yet", retryable: false))) } // the priming hint, then a poll: nothing yet
            return .success(Data(J.taskListReply(ids: ["a-1"], progress: (1, 94)).utf8))                                                                    // then a project's tasks arrive, with how far the read is
        }
        let t = Task { await m.refreshTasks() }
        #expect(await eventually { m.tasks.isPartial && m.tasks.value?.rows.count == 1 })
        #expect(m.tasks.isLoading && m.tasks.error == nil)
        #expect(m.tasks.value?.progress == ReadingProgress(done: 1, total: 94))
        real.signal(); await t.value
        #expect(!m.tasks.isPartial && m.tasks.value?.rows.count == 3 && m.tasks.value?.progress == nil)       // the real answer replaces what was shown so far
    }

    @Test func demoDataNeverAsksForALastRead() async throws {
        let (m, r) = try serveModel(["demo-reads"], settings: .init(demo: true))
        m.allWorkspaces = true
        await m.refreshTasks()
        let hinted = r.calls.filter { $0.method == "tasks.list" && $0.params?["cached"] != nil }
        #expect(hinted.isEmpty)
    }
}

@MainActor @Suite struct LoaderWaitTests {
    @Test func theWaitCountsFromTheStartOfTheReadInFlight() async {
        let t0 = Date(timeIntervalSince1970: 100)
        let clock = Clock(t0)
        let gate = ScriptedRunner.Gate()
        let l = Loader<Int>(now: { clock.now }) { await gate.wait(); return 1 }
        #expect(l.loadingSince == nil)
        let t = Task { await l.refresh() }
        #expect(await eventually { l.isLoading })
        #expect(l.loadingSince == t0)
        gate.release(); await t.value
        #expect(l.loadingSince == nil && l.value == 1)
    }

    @Test func tryAgainDropsTheStaleAnswerAndReadsAgain() async {
        let gate = ScriptedRunner.Gate()
        let calls = Counter()
        let l = Loader<String>() { let n = calls.next(); if n == 1 { await gate.wait(); return "old" }; return "new" }
        let first = Task { await l.refresh() }
        #expect(await eventually { l.isLoading })
        await l.restart()                      // the screen waited too long: try again
        #expect(l.value == "new" && !l.isLoading && l.loadingSince == nil)
        gate.release(); await first.value      // the abandoned read answers late and changes nothing
        #expect(l.value == "new" && !l.isLoading)
    }

    @Test func aPartialAnswerNeverReplacesARealOneOrShowsWithNoReadRunning() async {
        let gate = ScriptedRunner.Gate()
        let l = Loader<Int>() { await gate.wait(); return 2 }
        l.showPartial(1)
        #expect(l.value == nil)                 // nothing is being read: a late hint is dropped
        let t = Task { await l.refresh() }
        #expect(await eventually { l.isLoading })
        l.showPartial(1)
        #expect(l.value == 1 && l.isPartial)
        l.showPartial(5)                        // a newer partial replaces an older one
        #expect(l.value == 5)
        gate.release(); await t.value
        #expect(l.value == 2 && !l.isPartial)
        l.showPartial(9)
        #expect(l.value == 2)
    }

    @Test func aScreenSaysItIsStillWorkingAfterFifteenSeconds() {
        let t0 = Date(timeIntervalSince1970: 1_000)
        #expect(LoadPhase(since: nil, now: t0) == .working)
        #expect(LoadPhase(since: t0, now: t0.addingTimeInterval(14.9)) == .working)
        #expect(LoadPhase(since: t0, now: t0.addingTimeInterval(15)) == .slow(seconds: 15))
        #expect(LoadPhase(since: t0, now: t0.addingTimeInterval(61.4)) == .slow(seconds: 61))
    }
}

final class Clock: @unchecked Sendable {
    private let lock = NSLock(); private var t: Date
    init(_ t: Date) { self.t = t }
    var now: Date { lock.withLock { t } }
    func advance(_ s: TimeInterval) { lock.withLock { t = t.addingTimeInterval(s) } }
}

final class Counter: @unchecked Sendable {
    private let lock = NSLock(); private var n = 0
    func next() -> Int { lock.withLock { n += 1; return n } }
}
