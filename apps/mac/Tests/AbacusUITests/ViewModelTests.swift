@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct WriteFlowTests {
    func flow(_ replies: [ScriptedRunner.Reply], finished: @escaping @MainActor () -> Void = {}) -> (WriteFlow, ScriptedRunner) {
        let r = ScriptedRunner(replies)
        return (WriteFlow(api: AbacusClient(runner: r), onFinished: finished), r)
    }

    @Test func nothingRunsUntilConfirmAndConfirmNeedsTheWholePlanShown() async throws {
        let (f, r) = flow([.json(J.dryRun, exit: 0), .json(J.applied, exit: 0)])
        f.begin(.close, taskID: "ac-1")
        await f.preview()
        guard case .review = f.phase else { Issue.record("\(f.phase)"); return }
        let rq1 = await r.requests; #expect(rq1.count == 1) // only the dry run so far
        let rq2 = await r.requests; #expect(rq2[0].arguments.contains("--dry-run"))
        await f.confirm()                    // not reviewed yet: ignored
        let rq3 = await r.requests; #expect(rq3.count == 1)
        #expect(!f.canConfirm)
        f.markReviewed()
        #expect(f.canConfirm)
        await f.confirm()
        #expect(f.phase == .finished(.applied(planDigest: J.digest, headline: "Done")))
        let rq4 = await r.requests; #expect(rq4[1].arguments.suffix(3) == [J.digest, "--json"] || (rq4[1].arguments.contains("--expect-digest")))
    }

    @Test func unknownOutcomeIsShownHonestlyAndRefreshesOnDismiss() async throws {
        var refreshed = 0
        let (f, _) = flow([.json(J.dryRun, exit: 0), .json(J.unknown, exit: 1)], finished: { refreshed += 1 })
        f.begin(.close, taskID: "ac-1"); await f.preview(); f.markReviewed(); await f.confirm()
        guard case .finished(.unknown(let m)) = f.phase else { Issue.record("\(f.phase)"); return }
        #expect(m.contains("result unknown"))
        f.dismiss()
        #expect(f.phase == .idle && refreshed == 1)
    }

    @Test func aFailedPlanNeverReachesConfirm() async throws {
        let (f, r) = flow([.error(.binaryNotFound(searched: ["x"]))])
        f.begin(.close, taskID: "ac-1"); await f.preview()
        guard case .finished(.planFailed) = f.phase else { Issue.record("\(f.phase)"); return }
        let rq5 = await r.requests; #expect(!f.canConfirm && rq5.count == 1)
    }

    @Test func formProblemStaysInTheEditor() async throws {
        let (f, r) = flow([])
        f.begin(.comment, taskID: "ac-1")
        await f.preview()
        #expect(f.phase == .editing && f.formProblem == "Write a comment first.")
        let rq6 = await r.requests; #expect(rq6.isEmpty)
    }

    @Test func cancelFromReviewRunsNothingAndDoesNotRefresh() async throws {
        var refreshed = 0
        let (f, r) = flow([.json(J.dryRun, exit: 0)], finished: { refreshed += 1 })
        f.begin(.close, taskID: "ac-1"); await f.preview(); f.dismiss()
        #expect(f.phase == .idle && refreshed == 0 && f.reviewedAll == false)
        let rq7 = await r.requests; #expect(rq7.count == 1)
    }

    @Test func formsBuildTypedChanges() {
        var f = ChangeForm(kind: .assign, taskID: "a-1")
        #expect(f.build().change == nil)
        f.clearAssignee = true
        #expect(f.build().change == .assign(id: "a-1", name: nil))
        f = ChangeForm(kind: .close, taskID: "a-1")
        #expect(f.build().change == .close(id: "a-1", reason: nil))
        f.text = " dup "
        #expect(f.build().change == .close(id: "a-1", reason: "dup"))
        f = ChangeForm(kind: .label, taskID: "a-1"); f.text = "ui"; f.labelAdd = false
        #expect(f.build().change == .label(id: "a-1", label: "ui", add: false))
    }
}

@MainActor @Suite struct LoaderAndModelTests {
    func model(_ replies: [ScriptedRunner.Reply]) -> (AppModel, ScriptedRunner) {
        let r = ScriptedRunner(replies)
        return (AppModel(settings: .init(), api: AbacusClient(runner: r), pollInterval: nil), r)
    }

    @Test func tasksQueryGoesToCoreAsFlagsAndRowsKeepCoreOrder() async throws {
        let (m, r) = model([.json(J.taskList(ids: ["z-9", "a-1"]), exit: 0)])
        m.searchText = " label:ui "; m.preset = "ready"; m.sort = "updated"; m.reverse = true
        await m.refreshTasks()
        let rq8 = await r.requests; #expect(rq8[0].arguments == ["tasks", "list", "--preset=ready", "--query=label:ui", "--sort=updated", "--reverse", "--json"])
        #expect(m.tasks.value?.rows.map(\.id) == ["z-9", "a-1"])
    }

    @Test func theListIsFetchedAPageAtATimeAndAViewChangeAcceptsARecentRead() async throws {
        let (m, _) = model([])
        #expect(m.taskQuery.params["limit"] == .int(AppModel.taskPage))
        #expect(m.taskQuery.params["max_age_ms"] == nil)            // a live refresh reads fresh
        #expect(m.taskQuery(reuse: true).params["max_age_ms"] == .int(AppModel.viewReuseMS))
        m.taskPages = 3
        #expect(m.taskQuery.params["limit"] == .int(3 * AppModel.taskPage))
    }

    /// A header click and the Sort menu are one state: the header shows the column of the active key, in the direction the
    /// list runs, and a click sends the engine the key and a Reverse that gives that direction.
    @Test func theTableHeaderAndTheSortMenuAreOneSortState() async throws {
        let (m, _) = model([])
        #expect(m.headerSort == [ColumnSort(column: .priority, order: .forward)])      // the default is priority, P0 first
        m.sortFromHeader(ColumnSort(column: .priority, order: .reverse))
        #expect(m.sort == "priority" && m.reverse && m.sortDescending)
        m.sortFromHeader(ColumnSort(column: .title, order: .forward))                  // A to Z is the title's natural direction
        #expect(m.sort == "title" && !m.reverse && m.headerSort == [ColumnSort(column: .title, order: .forward)])
        m.sortFromHeader(ColumnSort(column: .age, order: .forward))                    // youngest first is the newest first: created, descending
        #expect(m.sort == "created" && !m.reverse && m.sortDescending)
        #expect(m.headerSort == [ColumnSort(column: .age, order: .forward)])
        m.sortFromHeader(ColumnSort(column: .age, order: .reverse))                    // oldest first
        #expect(m.sort == "created" && m.reverse && !m.sortDescending)
        m.sort = "updated"; m.reverse = false                                          // a key with no column leaves no header marked
        #expect(m.headerSort.isEmpty)
        #expect(m.taskQuery.params["sort"] == .string("updated"))
    }

    @Test func aSavedSortTheEngineDoesNotKnowIsDroppedOnRestore() async throws {
        let (m, _) = model([])
        m.restorationJSON = #"{"section":"tasks","preset":"open","sort":"nosuch","reverse":true,"tasksMode":"list","kanbanGroup":"status","graphDepth":2}"#
        #expect(m.sort == "" && m.reverse)
        m.restorationJSON = #"{"section":"tasks","preset":"open","sort":"created","reverse":true,"tasksMode":"list","kanbanGroup":"status","graphDepth":2}"#
        #expect(m.sort == "created")
    }

    @Test func aRefreshThatFoundNothingNewKeepsTheValueOnScreen() async throws {
        let (m, _) = model([.json(J.taskList(ids: ["a-1", "b-2"]), exit: 0), .json(J.taskList(ids: ["a-1", "b-2"]), exit: 0), .json(J.taskList(ids: ["a-1"]), exit: 0)])
        await m.refreshTasks()
        let at = m.tasks.refreshedAt
        await m.refreshTasks()
        #expect(m.tasks.value?.rows.map(\.id) == ["a-1", "b-2"])
        #expect(m.tasks.refreshedAt != nil && at != nil)
        await m.refreshTasks()
        #expect(m.tasks.value?.rows.map(\.id) == ["a-1"])
    }

    @Test func theProjectFilterBecomesAWorkspaceTermOnlyInAllWorkspaces() async throws {
        let (m, _) = model([])
        m.searchText = "label:ui"; m.projectFilter = "api-server"
        #expect(m.taskQuery.query == "label:ui")
        m.allWorkspaces = true
        #expect(m.taskQuery.query == "label:ui workspace:api-server")
        #expect(m.kanbanQuery.query == "label:ui workspace:api-server")
        m.projectFilter = "has space"
        #expect(m.taskQuery.query == "label:ui")
    }

    @Test func aFailedRefreshKeepsTheLastGoodValueAndShowsTheError() async throws {
        let (m, _) = model([.json(J.taskList(ids: ["a-1"]), exit: 0), .error(.timedOut(seconds: 30))])
        await m.refreshTasks()
        await m.refreshTasks()
        #expect(m.tasks.value?.rows.count == 1)
        #expect(m.tasks.error == .timedOut(seconds: 30))
        #expect(m.tasks.error?.userMessage == "This took too long. Try again.")
    }

    @Test func oneReadInFlightAndALaterRequestRunsOnce() async throws {
        let gate = ScriptedRunner.Gate()
        let r = ScriptedRunner([.json(J.taskList(ids: ["a-1"]), exit: 0), .json(J.taskList(ids: ["b-2"]), exit: 0)], gate: gate)
        let m = AppModel(settings: .init(), api: AbacusClient(runner: r), pollInterval: nil)
        let first = Task { await m.refreshTasks() }
        #expect(await eventually { await r.requests.count == 1 }) // not a fixed wait: a busy runner starts the read late
        #expect(m.tasks.isLoading)
        m.searchText = "x"
        await m.refreshTasks()          // returns at once: one in flight
        let rq9 = await r.requests; #expect(rq9.count == 1)
        gate.release()
        await first.value
        try await Task.sleep(for: .milliseconds(300))
        let rq10 = await r.requests; #expect(rq10.count == 2)
        let rq11 = await r.requests; #expect(rq11[1].arguments.contains("--query=x"))
    }

    @Test func notConnectedIsANoticeNotAnError() async throws {
        let (m, _) = model([.json(J.leases, exit: 0)])
        await m.leases.refresh()
        let n = m.leases.value.flatMap { notice($0) }
        #expect(m.leases.error == nil)
        #expect(n == DomainNotice(state: .notConnected, reason: "no lease tool", howToConnect: "Run setup", setup: nil))
        #expect(n?.headline == "Not connected")
    }

    @Test func connectedHasNoNotice() {
        #expect(DomainNotice(state: .connected, reason: "x", howToConnect: nil, setup: nil) == nil)
    }

    @Test func toolTextInErrorsIsSanitized() {
        let e = AbacusError.tool(code: .failed, message: "bad\u{202E}txt\u{0}\nnext", retryable: false)
        #expect(e.userMessage == "badtxt next")
    }
}

@Suite struct NoToolNamesInUITests {
    @Test func sidebarTitlesAreTheDomains() {
        #expect(AppSection.allCases.map(\.title) == ["Tasks", "Kanban", "Graph", "History", "Insights", "Search", "Factory", "Board", "Agents", "Leases", "Queues", "Settings"])
    }
}

@Suite struct HealthLevelTests {
    private func overview(ready: Bool, attention: [String]?, tools: String = "[]", onboarding: Bool = false) -> Overview {
        let att = (onboarding ? ",\"onboarding\":true" : "") + (attention.map { ",\"attention\":[" + $0.map { "\"\($0)\"" }.joined(separator: ",") + "]" } ?? "")
        let json = "{\"headline\":\"\",\"ready\":\(ready)\(att),\"bundled\":{\"embedded\":true,\"line\":\"\",\"total\":0,\"verified\":0},\"domain_lines\":[],\"tools\":\(tools)}"
        return try! Contract.decoder.decode(Overview.self, from: Data(json.utf8))
    }

    @Test func levelsFollowTheOverview() {
        #expect(HealthLevel(nil) == nil)
        #expect(HealthLevel(overview(ready: true, attention: nil)) == .ok)
        #expect(HealthLevel(overview(ready: true, attention: ["Board: not connected"])) == .attention)
        #expect(HealthLevel(overview(ready: false, attention: ["Tasks: no tracker"])) == .blocked)
        #expect(HealthLevel(overview(ready: false, attention: ["Tasks: no tracker"], onboarding: true)) == .setup)
        let preparing = #"[{"id":"bd","name":"bd","state":"preparing","where":"built in"}]"#
        #expect(HealthLevel(overview(ready: false, attention: ["Tasks: not connected"], tools: preparing)) == .preparing)
    }

    @Test func theCountNeverSaysZeroWhenNotOk() {
        #expect(HealthLevel.count(.ok, attention: 0) == 0)
        #expect(HealthLevel.count(.attention, attention: 2) == 2)
        #expect(HealthLevel.count(.blocked, attention: 0) == 1)
        #expect(HealthLevel.count(.preparing, attention: 3) == 0)
        #expect(HealthLevel.count(.setup, attention: 3) == 0)
    }
}
