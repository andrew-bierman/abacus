@testable import AbacusKit
import AbacusTestSupport
import Foundation
import SwiftUI
import Testing
@testable import AbacusUI

/// Returns as soon as cond holds. The limit is only for a real failure: every test starts at once, and a busy runner
/// can leave the main actor waiting for seconds.
func eventually(_ seconds: Double = 30, _ cond: @MainActor @Sendable () async -> Bool) async -> Bool {
    let end = Date().addingTimeInterval(seconds)
    while Date() < end { if await cond() { return true }; try? await Task.sleep(for: .milliseconds(10)) }
    return await cond()
}

@MainActor
func serveModel(_ names: [String] = ["demo-reads", "plan-apply"], settings: AppSettings = .init()) throws -> (AppModel, ReplayServe) {
    let r = try ReplayServe(names)
    return (AppModel(settings: settings, api: ServeBackend(r), debounce: .milliseconds(30), pollInterval: nil), r)
}

func count(_ r: ReplayServe, _ m: String) -> Int { r.calls.filter { $0.method == m }.count }

@MainActor @Suite struct ServeReadModelTests {
    @Test func everyScreenLoadsFromTheRecordedServerAnswers() async throws {
        let (m, _) = try serveModel()
        for s in AppSection.allCases where s != .search {
            if s == .history { m.historyTaskID = "ac-12" }
            await m.refresh(s)
        }
        m.settingsPage = .diagnostics // Diagnostics reads the health report
        await m.refresh(.settings)
        #expect(m.tasks.value?.rows.count == 12 && m.kanban.value?.columns?.count == 5 && m.graph.value?.nodes?.isEmpty == false)
        #expect(m.history.value?.events?.isEmpty == false && m.insights.value?.insights?.topPicks?.isEmpty == false)
        #expect(m.board.value != nil && m.leases.value != nil && m.queues.value != nil && m.agents.value != nil && m.doctor.value != nil && m.setup.value != nil)
        for l in [m.tasks.error, m.kanban.error, m.graph.error, m.history.error, m.insights.error, m.agents.error, m.doctor.error, m.setup.error] { #expect(l == nil) }
    }

    @Test func theHealthDotReadsDoctorAgainAtMostEveryThirtySeconds() async throws {
        let (m, r) = try serveModel()
        let t0 = Date(timeIntervalSince1970: 1_000)
        await m.refreshHealth(now: t0)
        await m.refreshHealth(now: t0.addingTimeInterval(10))
        #expect(count(r, "doctor") == 1)
        await m.refreshHealth(now: t0.addingTimeInterval(31))
        #expect(count(r, "doctor") == 2)
    }

    @Test func theToolbarFieldBecomesQueryPlusDomains() async throws {
        let (m, r) = try serveModel()
        m.globalQuery = "  in:tasks in:board lease  "
        await m.runSearch()
        #expect(r.calls.last?.params == ["query": "lease", "domains": ["tasks", "board"], "limit": 20])
        #expect(m.submittedQuery == "in:tasks in:board lease" && m.search.value?.groups?.isEmpty == false)
        m.globalQuery = "in:tasks"          // only a filter: nothing to search for
        await m.runSearch()
        #expect(m.search.value == nil && count(r, "search") == 1)
    }

    @Test func kanbanGraphAndHistoryCarryTheirParameters() async throws {
        let (m, r) = try serveModel()
        m.kanbanGroup = "priority"; m.searchText = "label:ui"
        await m.refreshKanban()
        m.graphWhole = false; m.graphDepth = 3; m.selectedTaskIDs = ["ac-12"]
        await m.refreshGraph()
        m.historyTaskID = "ac-09"
        await m.refreshHistory()
        let by = Dictionary(grouping: r.calls, by: \.method)
        #expect(by["tasks.board"]?.first?.params == ["group": "priority", "query": "label:ui"])
        #expect(by["tasks.graph"]?.first?.params == ["id": "ac-12", "depth": 3])
        #expect(by["tasks.history"]?.first?.params == ["id": "ac-09"])
    }

    @Test func treeModeReadsTheTree() async throws {
        let (m, r) = try serveModel()
        m.tasksMode = .tree
        await m.refreshTasks()
        #expect(m.tree.value?.rows?.isEmpty == false && count(r, "tasks.tree") == 1 && count(r, "tasks.list") == 0)
    }

    @Test func revealOpensTheTaskInTheTasksScreenAndRejectsHostileIDs() throws {
        let (m, _) = try serveModel()
        m.selection = .search
        m.reveal(task: "ac-12")
        #expect(m.selection == .tasks && m.selectedTaskID == "ac-12")
        m.reveal(task: "--help"); m.showHistory(of: "a b")
        #expect(m.selectedTaskID == "ac-12" && m.historyTaskID == nil)
    }

    @Test func marksKeepTheirOrderAndToggleAsAGroup() throws {
        let (m, _) = try serveModel()
        m.toggleMarks(["ac-30", "ac-12"])
        m.toggleMarks(["ac-09"])
        #expect(m.marks == ["ac-30", "ac-12", "ac-09"])
        m.toggleMarks(["ac-30", "ac-12", "ac-09"])        // all marked: unmark them
        #expect(m.marks.isEmpty)
        m.toggleMarks(["ac-30"]); m.toggleMarks(["ac-30", "ac-12"]) // partly marked: mark the rest
        #expect(m.marks == ["ac-30", "ac-12"])
        m.clearMarks()
        #expect(m.marks.isEmpty)
    }
}

@Suite struct LiveChangesTests {
    func n(_ method: String = "tasks.changed", kind: String? = nil, _ ids: [String]? = nil) -> ServeNotification {
        ServeNotification(method: method, kind: kind, changedIds: ids)
    }

    @Test func idsAddUpAndAFullNoticeAbsorbsThem() {
        var c = LiveChanges()
        #expect(c.isEmpty)
        c.add(n(kind: "ids", ["a", "b"])); c.add(n(kind: "ids", ["b", "c"]))
        #expect(c.scope(.tasks) == .ids(["a", "b", "c"]) && c.scope(.agents) == nil)
        c.add(n())                                                      // no kind: full
        #expect(c.scope(.tasks) == .full)
        c.add(n(kind: "ids", ["z"]))                                    // later ids cannot narrow it again
        #expect(c.scope(.tasks) == .full)
    }

    @Test func workspaceIsAlwaysFullAndUnknownMethodsAreIgnored() {
        var c = LiveChanges()
        c.add(n("workspace.changed", kind: "ids", ["x"]))
        c.add(n("engine.degraded")); c.add(n("something.else"))
        #expect(c.scope(.workspace) == .full && c.scope(.tasks) == nil && c.scope(.agents) == nil)
    }

    @Test func anUnknownKindIsTreatedAsFull() {
        var c = LiveChanges()
        c.add(n(kind: "delta", ["a"]))
        #expect(c.scope(.tasks) == .full)
    }
}

@MainActor @Suite(.serialized) struct LiveRefreshTests {
    func started(_ m: AppModel) async { m.start(); _ = await eventually { m.mode != nil } }
    func note(_ r: ReplayServe, _ method: String = "tasks.changed") {
        r.emit(.notification(ServeNotification(method: method, topic: "tasks", seq: 1, reason: "fingerprint")))
    }

    @Test func aTasksNotificationRefetchesTheVisibleTaskScreen() async throws {
        let (m, r) = try serveModel()
        await started(m)
        #expect(m.mode == .serve)
        await m.refreshTasks()
        #expect(count(r, "tasks.list") == 1)
        note(r)
        #expect(await eventually { count(r, "tasks.list") == 2 })
        await m.stop()
    }

    @Test func aBurstIsOneRefetch() async throws {
        let (m, r) = try serveModel()
        await started(m)
        await m.refreshTasks()
        for _ in 0..<6 { note(r) }
        #expect(await eventually { count(r, "tasks.list") == 2 })
        try await Task.sleep(for: .milliseconds(250))
        #expect(count(r, "tasks.list") == 2)
        await m.stop()
    }

    @Test func aScreenThatShowsNoTasksIsNotRefetched() async throws {
        let (m, r) = try serveModel()
        await started(m)
        m.selection = .leases
        note(r)
        try await Task.sleep(for: .milliseconds(250))
        #expect(r.calls.allSatisfy { $0.method == "doctor" || $0.method == "config.show" }, "nothing is refetched but the sidebar's health read and the settings it honors") // at most one, rate-limited
        #expect(count(r, "doctor") <= 1)
        await m.stop()
    }

    @Test func workspaceNotificationsRefreshAgents() async throws {
        let (m, r) = try serveModel()
        await started(m)
        m.selection = .agents
        r.emit(.notification(ServeNotification(method: "workspace.changed", topic: "workspace", seq: 1, reason: "x")))
        #expect(await eventually { count(r, "agents") == 1 })
        await m.stop()
    }

    func ids(_ r: ReplayServe, _ list: [String], method: String = "tasks.changed", topic: String = "tasks", kind: String = "ids") {
        r.emit(.notification(ServeNotification(method: method, topic: topic, seq: 1, reason: "snapshot", kind: kind, fingerprint: "f", changedIds: list)))
    }

    @Test func anIdsNoticeRereadsTheListButTheDetailOnlyWhenItsTaskChanged() async throws {
        let (m, r) = try serveModel()
        await started(m)
        m.selectedTaskIDs = ["ac-12"]
        await m.refresh(.tasks)
        #expect(count(r, "tasks.list") == 1 && count(r, "tasks.show") == 1)
        ids(r, ["ac-30"])                                              // someone else's task
        #expect(await eventually { count(r, "tasks.list") == 2 })
        try await Task.sleep(for: .milliseconds(150))
        #expect(count(r, "tasks.show") == 1)                           // the open task was not touched
        ids(r, ["ac-12", "ac-31"])
        #expect(await eventually { count(r, "tasks.show") == 2 && count(r, "tasks.list") == 3 })
        await m.stop()
    }

    @Test func aFullNoticeInTheSameBurstWinsOverIds() async throws {
        let (m, r) = try serveModel()
        await started(m)
        m.selectedTaskIDs = ["ac-12"]
        await m.refresh(.tasks)
        ids(r, ["ac-30"]); note(r); ids(r, ["ac-31"])
        #expect(await eventually { count(r, "tasks.show") == 2 && count(r, "tasks.list") == 2 })
        await m.stop()
    }

    @Test func historyIsRereadOnlyWhenItsTaskIsListed() async throws {
        let (m, r) = try serveModel()
        await started(m)
        m.historyTaskID = "ac-12"; m.selection = .history
        await m.refresh(.history)
        ids(r, ["ac-30"])
        try await Task.sleep(for: .milliseconds(200))
        #expect(count(r, "tasks.history") == 1)
        ids(r, ["ac-12"])
        #expect(await eventually { count(r, "tasks.history") == 2 })
        await m.stop()
    }

    @Test func agentsNoticesRefreshOnlyTheAgentsScreen() async throws {
        let (m, r) = try serveModel()
        await started(m)
        m.selection = .agents
        ids(r, ["a1"], method: "agents.changed", topic: "agents")
        #expect(await eventually { count(r, "agents") == 1 })
        m.selection = .tasks
        ids(r, ["a1"], method: "agents.changed", topic: "agents")
        try await Task.sleep(for: .milliseconds(200))
        #expect(count(r, "agents") == 1 && count(r, "tasks.list") == 0)
        await m.stop()
    }

    @Test func aTaskThatNoLongerExistsLeavesTheSelectionAndTheMarks() async throws {
        let (m, r) = try serveModel()
        m.selectedTaskIDs = ["ac-12"]; m.marks = ["ac-12", "ac-30"]
        r.stub("tasks.show") { _ in .failure(ServeFailure(error: .tool(code: .notFound, message: "no task", retryable: false))) }
        await m.refreshDetail()
        #expect(m.selectedTaskIDs.isEmpty && m.marks == ["ac-30"])
    }

    @Test func connectionTroubleIsShownAndReconnectingRefreshes() async throws {
        let (m, r) = try serveModel()
        await started(m)
        r.emit(.state(.ready))
        r.emit(.state(.restarting(attempt: 1)))
        #expect(await eventually { m.engineNote == "The engine stopped. Reconnecting." })
        m.selection = .leases
        r.emit(.state(.ready))
        #expect(await eventually { m.engineNote == nil && count(r, "leases") == 1 })
        r.emit(.notification(ServeNotification(method: "engine.degraded", topic: "engine", seq: 1, reason: "the built-in tools are ready")))
        try await Task.sleep(for: .milliseconds(150))
        #expect(m.engineNote == nil) // first-run preparation finishing is not a degraded tracker
        r.emit(.notification(ServeNotification(method: "engine.degraded", topic: "engine", seq: 2, reason: "x")))
        #expect(await eventually { m.engineNote != nil })
        r.emit(.state(.failed(.unsupportedSchema(found: 2))))
        #expect(await eventually { m.engineNote == "This data is newer than the app understands. Update the app." })
        await m.stop()
    }

    @Test func theSpawnFallbackPollsInsteadOfWaitingForNotifications() async throws {
        let board = String(decoding: try Data(contentsOf: Transcript.fixturesDir.appendingPathComponent("contract/board.golden.json")), as: UTF8.self)
        let runner = ScriptedRunner(Array(repeating: .json(board, exit: 0), count: 20))
        let api = AdaptiveBackend(spawn: AbacusClient(runner: runner), makeServe: { let r = try! ReplayServe(["demo-reads"]); r.setInfo(nil); return ServeBackend(r) })
        let m = AppModel(settings: .init(), api: api, pollInterval: .milliseconds(40))
        m.selection = .board
        m.start()
        #expect(await eventually { m.mode == .spawn })
        #expect(await eventually { (await runner.requests.filter { $0.arguments == ["board", "--json"] }.count) >= 2 })
        await m.stop()
    }

    @Test func statusBarWordsFollowTheEngineState() {
        #expect(StatusBar.liveText(mode: nil, state: nil) == "Starting")
        #expect(StatusBar.liveText(mode: .serve, state: .ready) == "Live")
        #expect(StatusBar.liveText(mode: .serve, state: .restarting(attempt: 2)) == "Reconnecting")
        #expect(StatusBar.liveText(mode: .serve, state: .failed(.crashed(signal: 9))) == "Disconnected")
        #expect(StatusBar.liveText(mode: .spawn, state: nil) == "Refreshes every 30 seconds")
    }
}

@MainActor @Suite struct ServeWriteFlowTests {
    @Test func aBulkChangeOfMarkedRowsIsReviewedAndAppliedOnce() async throws {
        let (m, r) = try serveModel(["plan-apply"])
        m.toggleMarks(["ac-30", "ac-33"])
        m.write.beginBulk(ids: m.marks)
        m.write.form.bulkOp = .priority; m.write.form.priority = 1
        await m.write.preview()
        guard case .review(let p) = m.write.phase else { Issue.record("\(m.write.phase)"); return }
        #expect(p.items.map(\.id) == ["ac-30", "ac-33"] && p.commandLines == ["bd update ac-30 --json --priority=1", "bd update ac-33 --json --priority=1"])
        #expect(r.calls.last?.method == "plan.tasks.bulk" && r.calls.last?.params?["ids"] == ["ac-30", "ac-33"])
        await m.write.confirm()                               // the end of the plan was not scrolled to
        #expect(count(r, "apply") == 0)
        m.write.markReviewed()
        await m.write.confirm()
        #expect(m.write.phase == .finished(.applied(planDigest: p.digest, headline: "2 applied, 0 skipped, 0 failed")))
        #expect(count(r, "apply") == 1 && r.calls.last?.write == true)
    }

    @Test func aKanbanDropGoesStraightToAPlanNeverToAWrite() async throws {
        let (m, r) = try serveModel(["plan-apply"])
        let digest = String(repeating: "b", count: 64)
        r.stub("plan.task.update", line: #"{"jsonrpc":"2.0","id":1,"result":{"plan_id":"plan_9","plan_digest":"\#(digest)","kind":"task","op":"update","lines":["set status"],"argv":["bd","update","ac-12","--status=in_progress"],"expires_at":"t","schema_version":1}}"#)
        guard case .change(let c) = KanbanMove.verdict(id: "ac-12", from: "open", to: "in_progress") else { Issue.record("verdict"); return }
        await m.write.start(c)
        guard case .review = m.write.phase else { Issue.record("\(m.write.phase)"); return }
        #expect(r.calls.map(\.method) == ["plan.task.update"] && r.calls[0].params == ["id": "ac-12", "status": "in_progress"])
        #expect(!m.write.canConfirm)
    }

    @Test func cancellingAReviewTellsTheEngineToForgetThePlan() async throws {
        let (m, r) = try serveModel(["plan-apply"])
        m.write.begin(.priority, taskID: "ac-12"); m.write.form.priority = 3
        await m.write.preview()
        m.write.dismiss()
        #expect(await eventually { count(r, "plan.cancel") == 1 })
        #expect(count(r, "apply") == 0 && m.write.phase == .idle)
    }

    @Test func theChangedAnswerWritesNothingAndSaysSo() async throws {
        let (m, _) = try serveModel(["plan-apply"])
        m.write.begin(.priority, taskID: "ac-12"); m.write.form.priority = 3
        await m.write.preview(); m.write.markReviewed(); await m.write.confirm()
        guard case .finished(.notApplied(let msg)) = m.write.phase else { Issue.record("\(m.write.phase)"); return }
        #expect(msg == "The task changed since you looked. Nothing was written. Review it again.")
    }

    @Test func anUnknownOutcomeOffersARefreshAndNeverARetry() async throws {
        var refreshed = 0
        let r = try ReplayServe(["unknown-outcome"])
        let f = WriteFlow(api: ServeBackend(r), onFinished: { refreshed += 1 })
        f.begin(.close, taskID: "ac-12"); f.form.text = "done"
        await f.preview(); f.markReviewed(); await f.confirm()
        guard case .finished(.unknown(let msg)) = f.phase else { Issue.record("\(f.phase)"); return }
        #expect(msg.contains("result unknown"))
        f.dismiss()
        #expect(refreshed == 1 && count(r, "apply") == 1)
    }

    @Test func partialMismatchAndPlanFailureHaveTheirOwnResults() async throws {
        let r = try ReplayServe(["plan-apply"])
        let f = WriteFlow(api: ServeBackend(r))
        r.stub("apply") { _ in .success(Data(#"{"jsonrpc":"2.0","id":1,"result":{"plan_id":"p","plan_digest":"d","kind":"bulk","outcome":"partial","schema_version":1,"bulk":{"schema_version":1,"batch_id":"b","op":"close","applied":1,"skipped":1,"failed":0,"unknown":0,"not_run":0,"items":[{"id":"ac-1","outcome":"applied"},{"id":"ac-2","outcome":"skipped","detail":"changed since read"}]}}}"#.utf8)) }
        f.beginBulk(ids: ["ac-1", "ac-2"]); await f.preview(); f.markReviewed(); await f.confirm()
        #expect(f.phase == .finished(.partial(headline: "1 applied, 1 skipped, 0 failed", details: ["ac-2: skipped (changed since read)"])))
        f.dismiss()

        r.stub("apply") { _ in .success(Data(#"{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"m","data":{"code":"applied_mismatch","message":"m","outcome":"applied_mismatch"}}}"#.utf8)) }
        f.begin(.priority, taskID: "ac-12"); await f.preview(); f.markReviewed(); await f.confirm()
        guard case .finished(.mismatch) = f.phase else { Issue.record("\(f.phase)"); return }
        f.dismiss()

        r.stub("plan.task.close") { _ in .failure(ServeFailure(error: .tool(code: .refused, message: "demo data cannot be changed", retryable: false))) }
        f.begin(.close, taskID: "ac-12"); await f.preview()
        #expect(f.phase == .finished(.planFailed(message: "demo data cannot be changed")))
    }

    @Test func everyVerbTheServerOffersHasAForm() {
        var f = ChangeForm(kind: .create, taskID: "")
        #expect(f.build().change == nil)
        f.title = "T"; f.type = "bug"; f.priority = 1; f.text = "d"
        #expect(f.build().change == .create(title: "T", description: "d", priority: 1, type: "bug"))
        f = ChangeForm(kind: .dependency, taskID: "a-1"); f.otherID = "a-2"; f.depBlockedBy = false; f.depAdd = false
        #expect(f.build().change == .dependency(id: "a-1", other: "a-2", blockedBy: false, add: false))
        f = ChangeForm(kind: .edit, taskID: "a-1")
        #expect(f.build().change == nil)
        f.title = "New"; #expect(f.build().change == .update(id: "a-1", title: "New", status: nil, priority: nil, description: nil))
        f = ChangeForm(kind: .boardPost, taskID: ""); f.text = "hi"
        #expect(f.build().change == nil && f.build().problem == "Choose a channel.")
        f.channel = "dev"; f.again = true
        #expect(f.build().change == .boardPost(channel: "dev", text: "hi", again: true))
        f = ChangeForm(kind: .boardReply, taskID: "9"); f.text = "ok"
        #expect(f.build().change == .boardReply(id: "9", text: "ok", again: false))
        f = ChangeForm(kind: .bulk, taskID: "")
        #expect(f.build().problem == "Mark some tasks first.")
        f.ids = (0..<26).map { "a-\($0)" }
        #expect(f.build().problem?.hasPrefix("At most 25") == true)
        f.ids = ["a-1", "a-2"]; f.bulkOp = .labelAdd; f.text = "ui"
        #expect(f.build().change == .bulk(ids: ["a-1", "a-2"], op: .labelAdd, value: "ui", clear: false))
        f.bulkOp = .assign; f.clearAssignee = true
        #expect(f.build().change == .bulk(ids: ["a-1", "a-2"], op: .assign, value: nil, clear: true))
        // the per-task menu offers the single-task verbs the server has
        #expect(Set(ChangeKind.forTask) == [.edit, .status, .priority, .assign, .label, .dependency, .comment, .close, .reopen])
    }

    @Test func demoDataShowsTheRealConfirmSheetAndApplyIsRefusedHonestly() async throws {
        let r = try ReplayServe(["demo-reads", "demo-plans"])
        let m = AppModel(settings: .init(demo: true), api: ServeBackend(r), pollInterval: nil)
        #expect(m.isDemo)
        m.write.begin(.close, taskID: "ac-12")
        await m.write.preview()
        guard case .review(let p) = m.write.phase else { Issue.record("\(m.write.phase)"); return }
        #expect(p.demo && p.lines == ["close task ac-12"] && p.commandLines == ["bd close ac-12"])
        #expect(!m.write.canConfirm)                         // the same scroll gate as real data
        m.write.markReviewed()
        await m.write.confirm()
        guard case .finished(.notApplied(let msg)) = m.write.phase else { Issue.record("\(m.write.phase)"); return }
        #expect(msg.contains("demo data cannot be changed"))
        #expect(r.calls.filter { $0.method == "apply" }.count == 1)
    }

    func expiringFlow() throws -> (WriteFlow, ReplayServe) {
        let r = try ReplayServe(["demo-reads", "plan-apply"])
        let digest = String(repeating: "c", count: 64)
        r.stub("plan.task.priority") { _ in .success(Data(#"{"jsonrpc":"2.0","id":1,"result":{"plan_id":"plan_1","plan_digest":"\#(digest)","kind":"task","op":"priority","lines":["set priority"],"argv":["bd","priority","ac-12","--priority=3"],"expires_at":"2026-11-24T09:10:00Z","schema_version":1}}"#.utf8)) }
        return (WriteFlow(api: ServeBackend(r)), r)
    }

    @Test func aPlanPastItsTimeToLiveCannotBeAppliedAndOffersReplan() async throws {
        let (f, r) = try expiringFlow()
        f.begin(.priority, taskID: "ac-12"); f.form.priority = 3
        await f.preview(); f.markReviewed()
        let before = PlanExpiry.date("2026-11-24T09:10:00Z")!.addingTimeInterval(-30)
        f.tick(now: before)
        guard case .review = f.phase else { Issue.record("still valid 30 s before: \(f.phase)"); return }
        f.tick(now: before.addingTimeInterval(30))
        guard case .finished(.replan(let msg)) = f.phase else { Issue.record("\(f.phase)"); return }
        #expect(msg.contains("expired") && !f.canConfirm && r.calls.filter { $0.method == "apply" }.isEmpty)
        await f.replan()
        guard case .review = f.phase else { Issue.record("replan shows the new plan: \(f.phase)"); return }
        #expect(r.calls.filter { $0.method == "plan.task.priority" }.count == 2 && !f.reviewedAll) // scroll gate starts over
    }

    @Test func anExpiredAnswerFromTheServerOffersReplanToo() async throws {
        let (f, r) = try expiringFlow()
        r.stub("apply") { _ in .success(Data(#"{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"expired","data":{"code":"expired","message":"expired","retryable":true,"outcome":"expired","expires_at":"2026-11-24T09:10:00Z"}}}"#.utf8)) }
        f.begin(.priority, taskID: "ac-12"); f.form.priority = 3
        await f.preview(); f.markReviewed(); await f.confirm()
        guard case .finished(.replan) = f.phase else { Issue.record("\(f.phase)"); return }
        await f.replan()
        guard case .review = f.phase else { Issue.record("\(f.phase)"); return }
    }

    @Test func replanDoesNothingOutsideItsOwnResult() async throws {
        let (f, r) = try expiringFlow()
        await f.replan()
        #expect(f.phase == .idle && r.calls.isEmpty)
    }

    @Test func aPlanWithoutAnExpiryNeverExpiresLocally() async throws {
        let (f, r) = try expiringFlow()
        r.stub("plan.task.priority") { _ in .success(Data(#"{"jsonrpc":"2.0","id":1,"result":{"plan_id":"plan_1","plan_digest":"\#(String(repeating: "c", count: 64))","kind":"task","op":"priority","lines":["x"],"expires_at":"garbage","schema_version":1}}"#.utf8)) }
        f.begin(.priority, taskID: "ac-12"); await f.preview()
        f.tick(now: .distantFuture)
        guard case .review = f.phase else { Issue.record("\(f.phase)"); return }
    }
}

@Suite struct KanbanMoveTests {
    @Test func dropsBecomeGatedChangesOrAreRefusedInPlainWords() {
        #expect(KanbanMove.verdict(id: "a-1", from: "open", to: "open") == .same)
        #expect(KanbanMove.verdict(id: "a-1", from: "open", to: "in_progress") == .change(.update(id: "a-1", title: nil, status: "in_progress", priority: nil)))
        #expect(KanbanMove.verdict(id: "a-1", from: "blocked", to: "closed") == .change(.close(id: "a-1", reason: nil)))
        #expect(KanbanMove.verdict(id: "a-1", from: "closed", to: "open") == .change(.reopen(id: "a-1", reason: nil)))
        #expect(KanbanMove.verdict(id: "a-1", from: "closed", to: "blocked") == .refused("A closed task is reopened first. Drop it on Open."))
        #expect(KanbanMove.verdict(id: "a-1", from: "open", to: "p2") == .refused("Tasks cannot be moved to this column."))
    }
}

@MainActor @Suite struct RestorationTests {
    @Test func whereYouWereComesBackAndNothingElse() throws {
        let (m, _) = try serveModel()
        m.selection = .kanban; m.preset = "ready"; m.sort = "updated"; m.reverse = true; m.tasksMode = .tree
        m.kanbanGroup = "type"; m.graphDepth = 4; m.selectedTaskIDs = ["ac-12"]; m.historyTaskID = "ac-09"
        let saved = m.restorationJSON
        let (n, _) = try serveModel()
        n.restorationJSON = saved
        #expect(n.restoration == m.restoration)
        #expect(n.selection == .kanban && n.selectedTaskID == "ac-12" && n.tasksMode == .tree)
        #expect(!saved.contains("title") && !saved.contains("marks")) // no task content, no marks
    }

    @Test func staleOrHostileStateIsIgnoredOrClamped() throws {
        let (m, _) = try serveModel()
        m.restorationJSON = "not json"
        #expect(m.selection == .tasks)
        m.restorationJSON = #"{"section":"gone","preset":"open","sort":"","reverse":false,"tasksMode":"list","kanbanGroup":"status","graphDepth":99,"selectedTaskID":"--help","historyTaskID":"a b"}"#
        #expect(m.selection == .tasks && m.graphDepth == 6 && m.selectedTaskID == nil && m.historyTaskID == nil)
    }
}

@Suite struct ViewHelpersTests {
    func node(_ id: String, layer: Int, order: Int, title: String = "t") -> GraphNode {
        GraphNode(id: id, title: title, status: .open, priority: 1, layer: layer, order: order)
    }

    @Test func graphLayoutPutsLayersLeftToRightAndOrderTopToBottomWithoutOverlap() {
        let ns = [node("c", layer: 1, order: 0), node("a", layer: 0, order: 0), node("b", layer: 0, order: 1), node("d", layer: 1, order: 1)]
        let l = GraphLayout(nodes: ns)
        #expect(l.rects["a"]!.minX < l.rects["c"]!.minX && l.rects["a"]!.minY < l.rects["b"]!.minY)
        #expect(l.rects["a"]!.minX == l.rects["b"]!.minX)
        for x in ns { for y in ns where x.id != y.id { #expect(!l.rects[x.id]!.intersects(l.rects[y.id]!)) } }
        #expect(l.size.width >= l.rects["c"]!.maxX && l.size.height >= l.rects["d"]!.maxY)
        #expect(l.node(at: CGPoint(x: l.rects["b"]!.midX, y: l.rects["b"]!.midY))?.id == "b")
        #expect(l.node(at: CGPoint(x: 0, y: 0)) == nil)
    }

    @Test func negativeLayersAreShiftedIntoView() {
        let l = GraphLayout(nodes: [node("a", layer: -2, order: 0), node("b", layer: 0, order: 0)])
        #expect(l.rects["a"]!.minX == GraphLayout.margin && l.rects["b"]!.minX > l.rects["a"]!.maxX)
    }

    @Test func edgesRunFromTheBlockerToTheBlockedAndMissingEndsAreSkipped() {
        let l = GraphLayout(nodes: [node("a", layer: 0, order: 0), node("b", layer: 1, order: 0)])
        let (from, to) = l.endpoints(GraphEdge(from: "a", to: "b", drawn: true))!
        #expect(from.x == l.rects["a"]!.maxX && to.x == l.rects["b"]!.minX)
        #expect(l.endpoints(GraphEdge(from: "a", to: "zzz", drawn: false)) == nil)
    }

    @Test func graphLayoutHandlesTheRealWholeGraphGolden() throws {
        let d = try Data(contentsOf: Transcript.fixturesDir.appendingPathComponent("testdata/tasks-graph-whole.golden.json"))
        let g = try Contract.decoder.decode(GraphReport.self, from: d)
        let l = GraphLayout(nodes: g.nodes ?? [])
        #expect(l.rects.count == (g.nodes ?? []).count && l.size.width > 0)
        #expect((g.edges ?? []).allSatisfy { l.endpoints($0) != nil })
    }

    @Test func spokenLabelsAreSanitizedAndPlain() {
        let c = KanbanCard(id: "a-1", title: "evil\u{202E}title\u{0}", status: .blocked, priority: 0, assignee: "mei", blocked: true)
        let s = A11y.card(c)
        #expect(s == "eviltitle, a-1, Blocked, priority 0, assigned to mei, blocked")
        #expect(!s.unicodeScalars.contains { $0.value == 0x202E })
        let n = GraphNode(id: "g-1", title: "T", status: .open, priority: 2, layer: 0, order: 0, inCycle: true, onChain: true)
        #expect(A11y.node(n) == "T, g-1, Open, priority 2, on the critical chain, in a dependency cycle")
        #expect(A11y.gauge("5 hours", pct: 88, stale: true) == "5 hours, 88 percent used, figure may be out of date")
        #expect(A11y.gauge("7 days", pct: nil) == "7 days, no data")
        #expect(A11y.context(pct: 72, tokens: 144000, window: 200000) == "Context window, 72 percent full, 144000 of 200000 tokens")
        #expect(A11y.sparkline([1, 5, 3]) == "Tokens per turn, 3 turns, latest 3, highest 5")
        #expect(A11y.sparkline([]) == "Tokens per turn, no data")
    }

    @Test func toolTextNeverReachesTheScreenWithControlOrBidiCharacters() {
        let hostile = "a\u{202E}b\u{200B}c\u{0007}d\u{2066}e"
        #expect(Sanitize.line(hostile) == "abcde")
        #expect(WritePlan.shellQuote(hostile) == "'abcde'")
        #expect(AppError.shown("x\u{202E}y") == "xy")
    }

    @Test func sectionsAreGroupedOnceAndEveryOneHasAShortcutOrTheSearchField() {
        #expect(Set(AppSection.work + AppSection.fleet + AppSection.system) == Set(AppSection.allCases))
        #expect((AppSection.work + AppSection.fleet + AppSection.system).count == AppSection.allCases.count)
        #expect(AppSection.system == [.settings]) // health is a footer item and a Settings page, not a sidebar row
        #expect(Set(Shortcuts.sections.map(\.0)) == Set(AppSection.allCases).subtracting([.search])) // search has its own
    }

    @MainActor @Test func doctorIsAnAliasForSettingsDiagnostics() {
        #expect(AppSection.destination("doctor")?.section == .settings && AppSection.destination("doctor")?.page == .diagnostics)
        #expect(AppSection.destination("Diagnostics")?.page == .diagnostics)
        #expect(AppSection.destination("kanban")?.section == .kanban && AppSection.destination("kanban")?.page == nil)
        #expect(AppSection.destination("nope") == nil)
        let m = AppModel(settings: AppSettings(demo: true), api: ServeBackend(PreviewServe()), pollInterval: nil)
        m.restorationJSON = #"{"section":"doctor","preset":"open","sort":"","reverse":false,"tasksMode":"list","kanbanGroup":"status","graphDepth":2}"#
        #expect(m.selection == .settings && m.settingsPage == .diagnostics) // a window saved before the move
        m.selection = .tasks
        m.showDiagnostics()
        #expect(m.selection == .settings && m.settingsPage == .diagnostics && m.restoration.settingsPage == "diagnostics")
        #expect(!Shortcuts.reserved.contains { $0.signature == Shortcuts.diagnostics.signature })
    }

    @Test func theCopiedReportListsChecksWithTheirStatusWords() throws {
        let r = try Contract.decoder.decode(Report.self, from: Data(#"{"schema_version":1,"version":"1.2.3","modules":[{"id":"tasks","name":"Tasks","detection":{"state":"found"},"checks":[{"name":"Tracker","status":"fail","detail":"not found","fix":"Run setup"}]}]}"#.utf8))
        let t = DiagnosticsText.report(r)
        #expect(t.contains("Abacus 1.2.3 doctor") && t.contains("[Fail] Tracker: not found") && t.contains("Fix: Run setup"))
    }

    private func report(_ modules: String) throws -> Report {
        try Contract.decoder.decode(Report.self, from: Data(#"{"schema_version":1,"version":"1.2.3","modules":[\#(modules)]}"#.utf8))
    }

    @Test func aFailedCheckMakesTheSectionNeedAttentionAndAnOkSectionHasNoWord() throws {
        let r = try report(#"""
        {"id":"lambe","name":"Lambe","detection":{"state":"ready"},"checks":[{"name":"harness","status":"fail","detail":"gone"},{"name":"rex","status":"skip","detail":"s"}]},
        {"id":"bd","name":"bd","detection":{"state":"ready"},"checks":[{"name":"tracker","status":"ok","detail":"fine"},{"name":"w","status":"warn","detail":"w"}]}
        """#)
        let t = DiagnosticsText.report(r)
        #expect(t.contains("Queues (needs attention)"))
        #expect(!t.contains("(ready)"))
        #expect(t.contains("\nTasks\n"))
    }

    @Test func modulesOfOneTitleAreOneSection() throws {
        let r = try report(#"""
        {"id":"agents","name":"agents","detection":{"state":"ready"},"checks":[{"name":"processes","status":"ok","detail":"d"}]},
        {"id":"abtop","name":"abtop","detection":{"state":"ready"},"checks":[{"name":"live session monitor","status":"ok","detail":"d"}]}
        """#)
        let secs = DiagnosticsSection.group(r.modules)
        #expect(secs.count == 1 && secs[0].title == "Agents" && secs[0].checks.count == 2 && secs[0].word == nil)
        #expect(DiagnosticsText.report(r).components(separatedBy: "Agents").count == 2)
    }

    @Test func aToolThatIsNotReadyNamesItsStateWhenNothingFailed() throws {
        let r = try report(#"{"id":"lambe","name":"Lambe","detection":{"state":"incompatible"},"checks":[{"name":"compatibility","status":"warn","detail":"old"}]}"#)
        #expect(DiagnosticsSection.group(r.modules)[0].word == "incompatible")
    }

    @Test func theServiceReloadIsOfferedOnlyForTheServiceWarning() throws {
        let warn = try report(#"{"id":"lambe","name":"Lambe","detection":{"state":"ready"},"checks":[{"name":"background service","status":"warn","detail":"d","fix":"`abacus tool lambe service install --force`"}]}"#)
        let ok = try report(#"{"id":"lambe","name":"Lambe","detection":{"state":"ready"},"checks":[{"name":"background service","status":"ok","detail":"d"}]}"#)
        #expect(ServiceReloader.offered(warn.modules) && !ServiceReloader.offered(ok.modules))
        #expect(ServiceReloader.arguments == ["tool", "lambe", "service", "install", "--force"])
    }

    @MainActor @Test func theServiceReloadRunsTheBridgeCommandAndReportsItsLastLine() async {
        let r = ServiceReloader()
        final class Box: @unchecked Sendable { var args: [String] = [] }
        let box = Box()
        await r.run { a in box.args = a; return CommandResult(exitCode: 0, stdout: Data("wrote unit\nstarted\n".utf8)) }
        #expect(box.args == ServiceReloader.arguments && r.state == .done("started"))
        await r.run { _ in CommandResult(exitCode: 1, stdout: Data(), stderr: "no config") }
        #expect(r.state == .failed("no config"))
        await r.run(nil)
        #expect(r.state == .failed("This build cannot run it."))
    }

    @Test func insightsCountCellsMatchTheCounts() {
        let c = TasksCounts(blocked: 2, closed: 3, deferred: 1, inProgress: 4, open: 5, ready: 6, total: 15)
        #expect(InsightsView.countCells(c).map(\.1) == [15, 5, 4, 2, 1, 3, 6])
    }
}

enum AppError {
    static func shown(_ s: String) -> String { AbacusError.tool(code: .failed, message: s, retryable: false).userMessage }
}

@MainActor @Suite struct EngineSettingsTests {
    @Test func aSettingChangeGoesThroughTheSameReviewAndRefreshesTheScreen() async throws {
        let r = try ReplayServe(["config-setup-expiry", "demo-reads"])
        let m = AppModel(settings: .init(), api: ServeBackend(r), pollInterval: nil)
        m.selection = .settings
        await m.refresh(.settings)
        #expect(m.config.value != nil && m.setup.value?.steps?.isEmpty == false)
        await m.write.start(.configSet(key: "actor", value: "zed")) // (the recorded demo refusal is for "mei": replay prefers an exact match)
        guard case .review(let p) = m.write.phase else { Issue.record("\(m.write.phase)"); return }
        #expect(r.calls.contains { $0.method == "plan.config.set" && $0.params == ["key": "actor", "value": "zed"] })
        #expect(p.lines == ["set search_history to off"] && !m.write.canConfirm)
        m.write.markReviewed()
        await m.write.confirm()
        #expect(m.write.phase == .finished(.applied(planDigest: p.digest, headline: "search_history set")))
        let before = count(r, "config.show")
        m.write.dismiss()
        #expect(await eventually { count(r, "config.show") > before })     // the screen reads the engine's value again
    }

    @Test func setupStepsOpenTheSameSheet() async throws {
        let r = try ReplayServe(["config-setup-expiry", "demo-reads"])
        let m = AppModel(settings: .init(), api: ServeBackend(r), pollInterval: nil)
        await m.write.start(.setup(step: "actor"))
        guard case .review(let p) = m.write.phase else { Issue.record("\(m.write.phase)"); return }
        #expect(r.calls.last?.method == "plan.setup" && r.calls.last?.params == ["step": "actor"])
        #expect(p.commandLines == ["abacus config set actor me-mac"] && !p.change.isDangerous)
    }

    @Test func theAgentCommandIsMarkedDangerousInTheReview() async throws {
        let r = try ReplayServe(["config-setup-expiry", "demo-reads"])
        let m = AppModel(settings: .init(), api: ServeBackend(r), pollInterval: nil)
        await m.write.start(.configSet(key: "agent_command", value: #"["prog","Work on {task_id}"]"#))
        guard case .review(let p) = m.write.phase else { Issue.record("\(m.write.phase)"); return }
        #expect(p.change.isDangerous)
    }

    @Test func offeredStepsAreTheOnesTheEngineCanStillDo() {
        func step(_ s: String, _ state: String) -> SetupStep { SetupStep(domain: "d", message: "m", state: state, step: s, command: nil, plan: nil) }
        #expect(SetupStateView.offered(step("actor", "needed")) && SetupStateView.offered(step("repair", "repair")))
        #expect(!SetupStateView.offered(step("actor", "done")) && !SetupStateView.offered(step("actor", "unavailable")))
        #expect(!SetupStateView.offered(step("rm", "needed")))
    }

    @Test func aDraftBecomesATypedChangeOrAProblemInPlainWords() {
        let cfg = ConfigShow(schemaVersion: 1, demo: nil, path: "/c", actor: "ada", agentCommand: ["prog", "Work on {task_id}"], boardUrl: "https://b.example", lambeConfig: nil, searchHistory: nil, trackerDir: "/t")
        #expect(ConfigEdit.current("agent_command", in: cfg) == #"["prog","Work on {task_id}"]"#)
        #expect(ConfigEdit.change(key: "actor", draft: "ada", current: cfg) == (nil, nil))                         // unchanged
        #expect(ConfigEdit.change(key: "actor", draft: " mei ", current: cfg).change == .configSet(key: "actor", value: "mei"))
        #expect(ConfigEdit.change(key: "actor", draft: "", current: cfg).problem == "Enter a value.")
        #expect(ConfigEdit.change(key: "board_url", draft: "ftp://x", current: cfg).problem != nil)
        #expect(ConfigEdit.change(key: "board_url", draft: "https://c.example", current: cfg).change != nil)
        #expect(ConfigEdit.change(key: "agent_command", draft: "rm -rf /", current: cfg).problem?.contains("JSON list") == true)
        #expect(ConfigEdit.change(key: "agent_command", draft: "[]", current: cfg).change == nil)
        #expect(ConfigEdit.change(key: "agent_command", draft: #"["  "]"#, current: cfg).change == nil)
        #expect(ConfigEdit.change(key: "agent_command", draft: #"["prog","x"]"#, current: cfg).change == .configSet(key: "agent_command", value: #"["prog","x"]"#))
        #expect(ConfigEdit.change(key: "lambe_config", draft: "x", current: cfg).change == nil)                   // not a setting the app edits
        #expect(ConfigEdit.change(key: "tracker_dir", draft: "/new", current: nil).change == .configSet(key: "tracker_dir", value: "/new"))
    }
}
