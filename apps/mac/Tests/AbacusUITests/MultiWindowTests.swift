@testable import AbacusKit
import AbacusTestSupport
import Foundation
import Testing
@testable import AbacusUI

/// Two windows over one store: one engine, one event reader, shared reports, independent view state.
@MainActor @Suite(.serialized) struct MultiWindowTests {
    func twoWindows() throws -> (EngineStore, AppModel, AppModel, ReplayServe) {
        let r = try ReplayServe(["demo-reads", "plan-apply"])
        let store = EngineStore(settings: .init(), api: ServeBackend(r), pollInterval: nil)
        return (store, AppModel(store: store, debounce: .milliseconds(30)), AppModel(store: store, debounce: .milliseconds(30)), r)
    }

    @Test func windowsKeepTheirOwnViewState() throws {
        let (_, a, b, _) = try twoWindows()
        a.selection = .kanban; a.searchText = "label:ui"; a.selectedTaskIDs = ["ac-12"]; a.marks = ["ac-12"]; a.inspectorShown = false
        #expect(b.selection == .tasks && b.searchText.isEmpty && b.selectedTaskIDs.isEmpty && b.marks.isEmpty && b.inspectorShown)
        #expect(a.tasks !== b.tasks) // the reads that depend on the view are the window's own
    }

    @Test func theSharedReportsAndTheEngineAreOnePerStore() throws {
        let (s, a, b, _) = try twoWindows()
        #expect(a.board === b.board && a.doctor === b.doctor && a.config === b.config && a.projects === b.projects)
        #expect(a.store === s && b.store === s)
        a.welcomeDismissed = true
        #expect(b.welcomeDismissed) // app-wide
    }

    @Test func oneEngineStartServesBothWindowsAndBothSeeTheEvent() async throws {
        let (s, a, b, r) = try twoWindows()
        a.start(); b.start()
        #expect(await eventually { a.mode != nil && s.subscriberCount == 2 })
        await a.refreshTasks(); await b.refreshTasks()
        let before = count(r, "tasks.list")
        r.emit(.notification(ServeNotification(method: "tasks.changed", topic: "tasks", seq: 1, reason: "fingerprint")))
        #expect(await eventually { count(r, "tasks.list") == before + 2 }) // each window reads what it shows, once
        await a.stop(); await b.stop(); await s.stop()
    }

    @Test func windowsOnTheSameSharedReportShareOneRead() async throws {
        let (s, a, b, r) = try twoWindows()
        a.selection = .board; b.selection = .board
        // The first window's read is held in flight, so the second one always arrives while it runs and joins it. (Two
        // `async let`s raced: the first could finish its whole read before the second began, which then read again.)
        r.hold("board")
        let x = Task { await a.refreshCurrent(joining: true) }
        #expect(await eventually { count(r, "board") == 1 })
        let y = Task { await b.refreshCurrent(joining: true) }
        for _ in 0..<5 { await Task.yield() } // y runs up to the point where it waits for x's read
        r.release("board")
        await x.value; await y.value
        #expect(count(r, "board") == 1)
        await s.stop()
    }

    @Test func aWindowThatClosesDropsItsSubscription() async throws {
        let (s, a, b, _) = try twoWindows()
        a.start(); b.start()
        #expect(await eventually { s.subscriberCount == 2 })
        await a.stop()
        #expect(await eventually { s.subscriberCount == 1 })
        await b.stop(); await s.stop()
    }

    @Test func replacingTheEngineMovesEveryWindowAndKeepsItsView() async throws {
        let (s, a, b, _) = try twoWindows()
        a.selection = .kanban; b.selection = .board; a.searchText = "x"
        await a.refreshCurrent(); await b.refreshCurrent() // each window has shown its first screen
        let r2 = try ReplayServe(["demo-reads", "plan-apply"])
        await s.replaceEngine(settings: AppSettings(binaryPath: "", demo: true), api: ServeBackend(r2), runEngine: nil)
        #expect(s.generation == 1 && a.isDemo && b.isDemo && s.board.value == nil)
        #expect(a.selection == .kanban && b.selection == .board && a.searchText == "x")
        await a.engineReplaced(); await b.engineReplaced()
        #expect(s.config.value != nil && s.setup.value != nil) // read once from the new engine, by whichever window asked first
        await a.refreshCurrent(); await b.refreshCurrent()
        #expect(count(r2, "board") == 1)
        await a.stop(); await b.stop(); await s.stop()
    }

    @Test func aStateEventLostAndRestoredIsNoticedByEveryWindowOnce() throws {
        let (s, a, b, _) = try twoWindows()
        s.absorb(.state(.ready)); s.absorb(.state(.restarting(attempt: 1)))
        #expect(s.engineNote != nil && a.engineNote == s.engineNote && b.engineNote == s.engineNote)
        #expect(s.absorb(.state(.ready)) == true) // the first to see it learns it was a reconnect
        #expect(s.absorb(.state(.ready)) == false)
        #expect(s.engineNote == nil)
    }
}

@MainActor @Suite struct WindowSeedTests {
    func model() throws -> AppModel { try serveModel().0 }

    @Test func eachSeedIsItsOwnWindow() {
        #expect(WindowSeed(section: "tasks") != WindowSeed(section: "tasks"))
        let s = WindowSeed(project: "abacus")
        let back = try? JSONDecoder().decode(WindowSeed.self, from: JSONEncoder().encode(s))
        #expect(back == s)
    }

    @Test func aSeedSetsTheFirstViewAndTheTitle() throws {
        let m = try model()
        m.pendingSeed = WindowSeed(project: "abacus")
        m.applyPendingSeed()
        #expect(m.allWorkspaces && m.projectFilter == "abacus" && m.windowTitle == "Tasks" && m.windowSubtitle == "abacus")
        let t = try model()
        t.pendingSeed = WindowSeed(taskID: "ac-12")
        t.applyPendingSeed()
        #expect(t.selection == .tasks && t.selectedTaskID == "ac-12" && t.windowSubtitle.isEmpty)
        let k = try model()
        k.pendingSeed = WindowSeed(section: "kanban")
        k.applyPendingSeed()
        #expect(k.selection == .kanban && k.windowTitle == AppSection.kanban.title)
    }

    @Test func aHostileSeedIsIgnored() throws {
        let m = try model()
        m.pendingSeed = WindowSeed(section: "gone", project: "a b; rm", taskID: "--help")
        m.applyPendingSeed()
        #expect(m.selection == .tasks && !m.allWorkspaces && m.projectFilter.isEmpty && m.selectedTaskID == nil)
    }

    @Test func aStringSavedBeforeWindowsRestoresAndAddsNothing() throws {
        let m = try model()
        m.allWorkspaces = true; m.inspectorShown = false
        m.restorationJSON = #"{"section":"kanban","preset":"ready","sort":"","reverse":false,"tasksMode":"list","kanbanGroup":"status","graphDepth":2}"#
        #expect(m.selection == .kanban && m.preset == "ready")
        #expect(m.allWorkspaces && !m.inspectorShown) // no version: the launch defaults stand
    }

    @Test func aVersionTwoStringRoundTripsAndUnknownKeysAreIgnored() throws {
        let m = try model()
        m.selection = .tasks; m.allWorkspaces = true; m.projectFilter = "abacus"; m.inspectorShown = false
        let saved = m.restorationJSON
        let n = try model()
        n.restorationJSON = saved
        #expect(n.allWorkspaces && n.projectFilter == "abacus" && !n.inspectorShown)
        let future = saved.dropLast() + #","fromTheFuture":{"x":1}}"#
        let o = try model()
        o.restorationJSON = String(future)
        #expect(o.projectFilter == "abacus")
        #expect(!saved.contains("title") && !saved.contains("marks"))
    }
}

@MainActor @Suite struct RestoredSelectionTests {
    /// The owner's report: after a relaunch the section came back but not the task. The window restores its selection and then its
    /// scope; the scope change used to clear the selection.
    @Test func aQualifiedSelectionSurvivesTheScopeItIsRestoredWith() throws {
        let m = try serveModel().0
        m.allWorkspaces = true; m.selectedTaskIDs = ["alpha:ac-12"]; m.historyTaskID = "alpha:ac-12"; m.marks = ["alpha:ac-12"]
        let saved = m.restorationJSON
        let n = try serveModel().0
        n.restorationJSON = saved
        n.scopeChanged() // what the Tasks view does when the scope it was just given differs from the default
        #expect(n.allWorkspaces && n.selectedTaskID == "alpha:ac-12" && n.historyTaskID == "alpha:ac-12")
        n.marks = ["alpha:ac-12", "ac-1"]; n.scopeChanged()
        #expect(n.marks == ["alpha:ac-12"])
    }

    @Test func switchingScopeStillDropsASelectionFromTheOtherScope() throws {
        let m = try serveModel().0
        m.allWorkspaces = true; m.selectedTaskIDs = ["alpha:ac-12"]; m.marks = ["alpha:ac-12"]
        m.allWorkspaces = false; m.scopeChanged()
        #expect(m.selectedTaskIDs.isEmpty && m.marks.isEmpty)
        m.selectedTaskIDs = ["ac-12"]; m.allWorkspaces = true; m.scopeChanged()
        #expect(m.selectedTaskIDs.isEmpty)
    }

    @Test func eachWindowRestoresItsOwnStateFromItsOwnString() throws {
        let r = try ReplayServe(["demo-reads", "plan-apply"])
        let store = EngineStore(settings: .init(), api: ServeBackend(r), pollInterval: nil)
        let a = AppModel(store: store), b = AppModel(store: store)
        a.selection = .tasks; a.allWorkspaces = true; a.projectFilter = "alpha"; a.selectedTaskIDs = ["alpha:ac-1"]
        b.selection = .kanban; b.allWorkspaces = false; b.selectedTaskIDs = ["ac-9"]; b.inspectorShown = false
        let (sa, sb) = (a.restorationJSON, b.restorationJSON)
        let (a2, b2) = (AppModel(store: store), AppModel(store: store))
        a2.restorationJSON = sa; b2.restorationJSON = sb
        #expect(a2.restoration == a.restoration && b2.restoration == b.restoration)
        #expect(a2.selectedTaskID == "alpha:ac-1" && a2.projectFilter == "alpha" && b2.selectedTaskID == "ac-9" && b2.selection == .kanban && !b2.inspectorShown)
    }
}

@MainActor @Suite struct NewTaskProjectTests {
    @Test func theChangeCarriesTheProjectOnBothPaths() throws {
        let c = TaskChange.create(title: "T", description: nil, priority: 2, type: nil, project: "alpha")
        let call = try c.serveCall()
        #expect(call.method == "plan.task.create" && call.params["project"] == .string("alpha"))
        #expect(try c.arguments() == ["tasks", "create", "--title=T", "--project=alpha", "--priority=2"])
        #expect(try TaskChange.create(title: "T", description: nil, priority: nil, type: nil).serveCall().params["project"] == nil)
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.create(title: "T", description: nil, priority: nil, type: nil, project: "--help").validate() }
    }

    @Test func allWorkspacesNeedsAProjectAndASingleWorkspaceDoesNot() {
        var f = ChangeForm(kind: .create, taskID: ""); f.title = "T"
        #expect(f.build().change == .create(title: "T", description: nil, priority: 2, type: nil))
        f.projectChoices = ["alpha", "beta"]
        #expect(f.build().change == nil && f.build().problem == "Choose a project.")
        f.project = "beta"
        #expect(f.build().change == .create(title: "T", description: nil, priority: 2, type: nil, project: "beta"))
        f.projectChoices = []; f.project = ""
        #expect(f.build().problem?.hasPrefix("No project can take") == true)
    }

    @Test func theDefaultIsTheSelectionsProjectElseTheFirst() throws {
        let (m, _) = try serveModel()
        m.write.beginCreate(choices: ["alpha", "beta"], preferred: "beta")
        #expect(m.write.form.project == "beta" && m.write.form.projectChoices == ["alpha", "beta"])
        m.write.dismiss()
        m.write.beginCreate(choices: ["alpha", "beta"], preferred: "gone")
        #expect(m.write.form.project == "alpha")
        m.write.dismiss()
        m.write.beginCreate(choices: nil, preferred: nil)
        #expect(m.write.form.projectChoices == nil)
    }

    @Test func theAppOffersOnlyReadableProjects() async throws {
        let (m, r) = try serveModel()
        func row(_ n: String, _ state: String, _ problem: String? = nil) -> String {
            let p = problem.map { ",\"problem\":\"\($0)\"" } ?? ""
            return "{\"name\":\"\(n)\",\"dir\":\"/code/\(n)\",\"source\":\"root\",\"state\":\"\(state)\",\"tasks\":1,\"open\":1,\"ready\":1,\"blocked\":0\(p)}"
        }
        let rows = [row("alpha", "ready"), row("clone", "error", "no_database"), row("beta", "ready")].joined(separator: ",")
        let zero = "{\"blocked\":0,\"closed\":0,\"deferred\":0,\"in_progress\":0,\"open\":2,\"ready\":2,\"total\":2}"
        r.stub("workspaces", line: "{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"schema_version\":1,\"roots\":[\"/code\"],\"workspaces\":[\(rows)],\"totals\":\(zero)}}")
        m.allWorkspaces = true
        await m.projects.refresh()
        m.beginNewTask()
        #expect(m.write.form.projectChoices == ["alpha", "beta"] && m.write.form.project == "alpha") // not-set-up projects are left out
        let pick = "beta"
        m.write.dismiss()
        m.selectedTaskIDs = ["\(pick):ac-1"]
        m.beginNewTask()
        #expect(m.write.form.project == pick)
        m.write.dismiss()
        m.allWorkspaces = false
        m.beginNewTask()
        #expect(m.write.form.projectChoices == nil)
    }

    @Test func theReviewNamesTheProject() {
        let p = WritePlan(change: .create(title: "T", description: nil, priority: nil, type: nil, project: "alpha"), digest: "d", lines: ["create a new task"])
        #expect(WriteSheet.lead(p) != nil)
    }
}

@Suite struct NewWindowShortcutTests {
    @Test func newWindowIsCommandNAndNewTaskIsShiftCommandN() {
        #expect(Shortcuts.newTask.key == "n" && Shortcuts.newTask.modifiers == [.command, .shift])
        #expect(Shortcuts.newPost.modifiers == [.command, .option])
        #expect(Shortcuts.reserved.contains { $0.id == "newWindow" && $0.key == "n" && $0.modifiers == .command })
    }
}

@MainActor @Suite struct MenuBarTests {
    @Test func countsFollowNoticesWithoutAWindow() async throws {
        let r = try ReplayServe()
        let store = EngineStore(settings: .init(), api: ServeBackend(r))
        #expect(store.staleLeaseCount == nil && store.attentionRunCount == nil)
        store.startMenuBar()
        store.startMenuBar()
        // Queues is a degraded snapshot in the recording, but it has one real attention item.
        #expect(await eventually { store.staleLeaseCount == 1 && store.attentionRunCount == 1 })
        #expect(store.subscriberCount == 0 && count(r, "leases") == 1 && count(r, "queues") == 1)

        r.stub("doctor", line: #"{"jsonrpc":"2.0","id":1,"result":{"schema_version":1,"version":"test","modules":[],"overview":{"headline":"Ready","ready":true,"bundled":{"embedded":false,"line":"","total":0,"verified":0},"domain_lines":[],"tools":[]}}}"#)
        r.stub("leases", line: #"{"jsonrpc":"2.0","id":1,"result":{"schema_version":1,"domain":"leases","title":"Leases","state":"connected","leases":[]}}"#)
        r.stub("queues", line: #"{"jsonrpc":"2.0","id":1,"result":{"schema_version":1,"domain":"queues","title":"Queues","state":"connected"}}"#)
        for seq in 1...5 {
            r.emit(.notification(ServeNotification(method: "tasks.changed", topic: "tasks", seq: seq, reason: "fingerprint")))
        }
        #expect(await eventually { store.staleLeaseCount == 0 && store.attentionRunCount == 0 && store.menuHealth == .ok })
        #expect(count(r, "leases") == 2 && count(r, "queues") == 2)
        r.unstub("leases"); r.unstub("queues")
        r.emit(.notification(ServeNotification(method: "agents.changed", topic: "agents", seq: 6, reason: "fingerprint")))
        #expect(await eventually { store.staleLeaseCount == 1 && store.attentionRunCount == 1 })
        #expect(count(r, "doctor") == 1) // the second notice respects the health rate limit
        #expect(count(r, "agents") == 0 && count(r, "tasks.list") == 0)
        await store.stop()
    }

    @Test func replacingAnEngineWithAReadInFlightRefreshesTheMenuWithoutAWindow() async throws {
        let old = try ReplayServe()
        old.hold("queues")
        let store = EngineStore(settings: .init(), api: ServeBackend(old))
        store.startMenuBar()
        #expect(await eventually { count(old, "queues") == 1 })
        let fresh = try ReplayServe()
        fresh.stub("queues", line: #"{"jsonrpc":"2.0","id":1,"result":{"schema_version":1,"domain":"queues","title":"Queues","state":"connected"}}"#)
        await store.replaceEngine(settings: .init(), api: ServeBackend(fresh), runEngine: nil)
        #expect(await eventually { store.attentionRunCount == 0 && store.staleLeaseCount == 1 })
        old.release("queues")
        await store.stop()
    }

    @Test func unavailableIsDistinctFromZero() async throws {
        let r = try ReplayServe()
        let store = EngineStore(settings: .init(), api: ServeBackend(r))
        await store.queues.refresh()
        #expect(store.attentionRunCount == 1)
        store.queues.fail(.launchFailed("offline"))
        r.stub("leases", line: #"{"jsonrpc":"2.0","id":1,"result":\#(J.leases)}"#)
        await store.leases.refresh()
        #expect(store.leases.value?.state == .notConnected)
        #expect(store.staleLeaseCount == nil && store.attentionRunCount == nil)
        await store.stop()
    }
}
