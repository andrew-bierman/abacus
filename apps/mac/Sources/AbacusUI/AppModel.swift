import AbacusKit
import Foundation
import Observation

public struct AppSettings: Equatable, Sendable {
    public var binaryPath: String
    /// Invented data from the engine's `--demo`; nothing can be changed.
    public var demo: Bool
    public init(binaryPath: String = "", demo: Bool = false) {
        self.binaryPath = binaryPath
        self.demo = demo
    }
}

public enum TasksMode: String, Codable, Sendable, CaseIterable { case list, tree }

/// What a window remembers between launches: where it was, never data.
public struct Restoration: Codable, Equatable, Sendable {
    public var section: String = AppSection.tasks.rawValue
    public var preset = "open"
    public var sort = ""
    public var reverse = false
    public var tasksMode = TasksMode.list
    public var kanbanGroup = "status"
    public var graphDepth = 2
    public var selectedTaskID: String?
    public var historyTaskID: String?
    public var settingsPage: String?
    public init() {}
}

/// What notifications asked for since the last refetch. A `full` notice for a topic wins over any id list;
/// otherwise the ids add up. A notice never carries data, so there is nothing else to merge.
struct LiveChanges: Equatable {
    enum Topic: Hashable { case tasks, workspace, agents }
    private(set) var full: Set<Topic> = []
    private(set) var ids: [Topic: Set<String>] = [:]

    var isEmpty: Bool { full.isEmpty && ids.isEmpty }

    static func topic(of method: String) -> Topic? {
        switch method {
        case "tasks.changed": .tasks
        case "workspace.changed": .workspace
        case "agents.changed": .agents
        default: nil
        }
    }

    mutating func add(_ n: ServeNotification) {
        guard let t = Self.topic(of: n.method) else { return }
        if full.contains(t) { return }
        if t != .workspace, let narrow = n.narrowedIDs { ids[t, default: []].formUnion(narrow) }
        else { full.insert(t); ids[t] = nil }
    }

    /// nil: the topic did not change. An empty-or-not set: only these ids changed. `.full`: refetch the topic.
    enum Scope: Equatable { case full, ids(Set<String>) }
    func scope(_ t: Topic) -> Scope? {
        if full.contains(t) { return .full }
        return ids[t].map { .ids($0) }
    }
}

@MainActor @Observable
public final class AppModel {
    // navigation and view state
    public var selection: AppSection = .tasks
    /// Which page Settings shows: General, or Diagnostics (the health checks, once the Doctor screen).
    public var settingsPage: SettingsPage = .general
    /// In All workspaces: show one project only (its name, as in the `workspace:` filter); empty shows every project.
    public var projectFilter = ""
    public var searchText = ""          // the Tasks filter (a core `--query`)
    public var globalQuery = ""         // the toolbar field: global search
    public private(set) var submittedQuery = ""
    public var preset = "open"
    public var sort = ""
    public var reverse = false
    public var tasksMode: TasksMode = .list
    /// Tasks of every workspace under the roots instead of the one tracker. Read only: no changes, no detail.
    public var allWorkspaces = false
    public var kanbanGroup = "status"
    public var graphDepth = 2
    public var graphWhole = true
    public var selectedTaskIDs: Set<String> = []
    public var marks: [String] = []     // ordered: bulk keeps the order the person marked in
    public var historyTaskID: String?
    public var selectedAgentID: String?
    public var searchFocusToken = 0
    public var inspectorShown = true
    /// "Skip for now" on the first-run screen; lasts until the app is opened again.
    public var welcomeDismissed = false

    // engine state
    public private(set) var settings: AppSettings
    public private(set) var mode: EngineMode?
    public private(set) var connection: ServeState?
    public private(set) var engineNote: String?
    public private(set) var lastLiveRefresh: Date?
    /// When the sidebar's health dot last asked the engine (Doctor feeds it); at most one read per `healthEvery`.
    public private(set) var lastHealthRead: Date?
    public static let healthEvery: TimeInterval = 30

    public let api: any AbacusAPI
    /// Runs one engine command line (`abacus ARGS`), for the few fixes that go through the tool bridge (set by the app).
    public var runEngine: (@Sendable ([String]) async throws -> CommandResult)?
    public let board: Loader<BoardReport>
    public let leases: Loader<LeasesReport>
    public let queues: Loader<QueuesReport>
    public let agents: Loader<AgentsReport>
    public let doctor: Loader<Report>
    public let setup: Loader<SetupReport>
    public let config: Loader<ConfigShow>
    /// The trackers found in the usual project folders, for the Welcome screen (read only; nothing is saved).
    public let suggestions: Loader<WorkspacesReport>
    /// The projects under the saved folders, with counts: the choices of the project filter.
    public let projects: Loader<WorkspacesReport>
    public let tasks: Loader<TaskListReport>
    public let tree: Loader<TaskTreeReport>
    public let detail: Loader<TaskDetailReport>
    public let kanban: Loader<KanbanReport>
    public let graph: Loader<GraphReport>
    public let history: Loader<HistoryReport>
    public let search: Loader<SearchReport>
    public let insights: Loader<TasksReport>
    public private(set) var write: WriteFlow!

    private var eventTask: Task<Void, Never>?
    private var pollTask: Task<Void, Never>?
    private var debounce: Task<Void, Never>?
    private let debounceInterval: Duration
    private let pollInterval: Duration?

    public init(settings: AppSettings, api: any AbacusAPI, debounce: Duration = .milliseconds(250), pollInterval: Duration? = .seconds(30)) {
        self.settings = settings
        self.api = api
        self.debounceInterval = debounce
        self.pollInterval = pollInterval
        board = Loader { try await api.board() }
        leases = Loader { try await api.leases() }
        queues = Loader { try await api.queues() }
        agents = Loader { try await api.agents() }
        doctor = Loader { try await api.doctor() }
        setup = Loader { try await api.setupState() }
        config = Loader { try await api.configShow() }
        suggestions = Loader { try await api.suggestedWorkspaces() }
        projects = Loader { try await api.workspaces() }
        tasks = Loader { try await api.taskList(.init()) } // replaced by `refreshTasks`, which carries the query
        tasks.same = { $0 == $1 }
        tree = Loader { try await api.taskTree(.init()) }
        detail = Loader { throw AbacusError.malformedOutput("no task selected") }
        kanban = Loader { try await api.taskBoard(.init()) }
        graph = Loader { try await api.taskGraph(.init()) }
        history = Loader { throw AbacusError.malformedOutput("no task selected") }
        search = Loader { throw AbacusError.malformedOutput("nothing to search for") }
        insights = Loader { try await api.tasksSummary() }
        write = WriteFlow(api: api) { [weak self] in
            guard let self else { return }
            Task { await self.refreshAfterWrite() }
        }
    }

    // MARK: first run

    /// The first-run checklist, once the engine has answered (or failed). Never in demo data.
    public var onboarding: Onboarding? {
        guard !isDemo, setup.value != nil || setup.error != nil else { return nil }
        return Onboarding(setup: setup.value, setupError: setup.error, overview: doctor.value?.overview, roots: config.value?.roots ?? [])
    }
    /// The welcome screen replaces the tabs while there is nothing for them to show.
    /// Settings (with its Diagnostics page) stays reachable from it: it explains and fixes what the welcome screen asks for.
    public var showsWelcome: Bool { !welcomeDismissed && (onboarding?.blocksApp ?? false) && selection != .settings }
    /// First read of the setup report is still running: show a short wait, not five empty tabs.
    public var checkingSetup: Bool { !isDemo && !welcomeDismissed && setup.value == nil && setup.error == nil }

    /// The three first-run reads side by side. Doctor is the slowest of them and only the footer dot and the
    /// welcome screen's detail need it, so the first launch leaves it for after the first screen (`launch`).
    public func refreshSetup(includingDoctor: Bool = true) async {
        async let s: Void = setup.refresh()
        async let c: Void = config.refresh()
        async let d: Void = { if includingDoctor { await doctor.refresh() } }()
        _ = await (s, c, d)
        useAllWorkspacesWhenOnlyFoldersAreKnown()
        if onboarding?.needsProjects == true { await suggestions.refresh() }
    }

    // MARK: launch

    /// The window is up before any data: this orders what is read, cheapest and most visible first, so one slow
    /// read never holds another back. The settings (a local file) decide the scope and the hidden tabs; then the
    /// screen the app opens on and the setup report load side by side, each filling in as its own answer arrives;
    /// Doctor, the slowest, runs last.
    public func launch() async {
        await config.refresh()
        useAllWorkspacesWhenOnlyFoldersAreKnown()
        leaveHiddenSelection()
        start()
        openLaunchGate()
        async let setupRead: Void = refreshSetup(includingDoctor: false)
        await firstScreenSettled(within: Self.healthWaitCap)
        await setupRead
        await refreshHealth()
    }

    /// The most Doctor waits for the first screen; a screen that never answers must not hide the health dot for good.
    static let healthWaitCap: Duration = .seconds(20)

    public private(set) var launched = false
    private var gateWaiters: [CheckedContinuation<Void, Never>] = []
    private var settledWaiters: [CheckedContinuation<Void, Never>] = []
    private var firstScreenDone = false

    private func openLaunchGate() {
        launched = true
        let w = gateWaiters; gateWaiters = []
        w.forEach { $0.resume() }
    }

    /// The screen's own first load waits here until the settings are known (a moment: they are a local file), so it
    /// reads once with the right scope instead of twice.
    public func whenLaunched() async {
        if launched { return }
        await withCheckedContinuation { gateWaiters.append($0) }
    }

    private func firstScreenSettled(within cap: Duration) async {
        if firstScreenDone { return }
        let cutoff = Task { [weak self] in try? await Task.sleep(for: cap); self?.markFirstScreenDone() }
        await withCheckedContinuation { settledWaiters.append($0) }
        cutoff.cancel()
    }

    private func markFirstScreenDone() {
        firstScreenDone = true
        let w = settledWaiters; settledWaiters = []
        w.forEach { $0.resume() }
    }

    /// Project folders are saved but no single tracker is selected: the tasks to show are the all-workspaces ones.
    /// Done once, so a later choice of "This workspace" sticks.
    private func useAllWorkspacesWhenOnlyFoldersAreKnown() {
        guard !scopeDefaulted, let c = config.value, !(c.roots ?? []).isEmpty, (c.trackerDir ?? "").isEmpty else { return }
        scopeDefaulted = true
        allWorkspaces = true
    }
    private var scopeDefaulted = false

    // MARK: derived

    public var isDemo: Bool { settings.demo }
    /// The single selected task, when exactly one row is selected.
    public var selectedTaskID: String? { selectedTaskIDs.count == 1 ? selectedTaskIDs.first : nil }
    /// The list is fetched a page at a time: the rows a Table lays out and a person scrolls are the first few
    /// hundred, and "Show more" asks for the next page (the engine pages and counts: matched is the whole).
    public static let taskPage = 500
    public var taskPages = 1
    /// How old a read of the tracker a change of view accepts, in milliseconds: a filter, sort or tab changes
    /// the view, not the tracker, so it need not read every workspace again.
    static let viewReuseMS = 10_000
    public func taskQuery(reuse: Bool = false) -> TaskQuery {
        TaskQuery(query: effectiveQuery, sort: sort.isEmpty ? nil : sort, reverse: reverse, preset: preset, all: allWorkspaces,
                  limit: Self.taskPage * taskPages, maxAgeMS: reuse ? Self.viewReuseMS : 0)
    }
    public var taskQuery: TaskQuery { taskQuery() }
    /// A different view of the tasks starts again at the first page.
    public func viewChanged() async { taskPages = 1; await refreshTasks(reuse: true) }
    public func showMoreTasks() async { taskPages += 1; await refreshTasks(reuse: true) }
    /// A project name the filter language takes as one word.
    static func filterable(_ name: String) -> Bool { name.range(of: #"^[A-Za-z0-9][A-Za-z0-9._-]*$"#, options: .regularExpression) != nil }
    /// The projects the picker offers (names that cannot be written as one filter word are left out).
    public var projectChoices: [String] { (projects.value?.workspaces ?? []).map(\.name).filter(Self.filterable) }
    /// The Tasks filter, with the chosen project added in All workspaces.
    var effectiveQuery: String {
        var q = searchText.trimmingCharacters(in: .whitespaces)
        if allWorkspaces, Self.filterable(projectFilter) { q += (q.isEmpty ? "" : " ") + "workspace:" + projectFilter }
        return q
    }
    public var kanbanQuery: KanbanQuery { KanbanQuery(query: effectiveQuery, group: kanbanGroup, all: allWorkspaces) }
    public var graphRequest: GraphRequest { GraphRequest(id: graphWhole ? nil : (selectedTaskID ?? historyTaskID), depth: graphDepth) }

    // MARK: lifecycle and live refresh

    /// Connects the engine, learns its mode, and starts following notifications (or polling, on the fallback).
    public func start() {
        guard eventTask == nil else { return }
        let api = api
        eventTask = Task { [weak self] in
            await api.start()
            let m = await api.mode
            await self?.setMode(m)
            await self?.config.refresh() // the sidebar honors the user's ui.* settings
            await self?.leaveHiddenSelection()
            for await e in api.events { await self?.handle(e) }
        }
    }

    /// Whether the user's settings (ui.hidden_tabs, ui.hidden_views) leave a sidebar item out. Settings never hides.
    public func hides(_ s: AppSection) -> Bool {
        guard s != .settings else { return false }
        return config.value?.ui?.hides(s.rawValue) ?? false
    }

    /// Moves off a section the settings hide (the app opens on Tasks, which may be hidden).
    func leaveHiddenSelection() {
        guard hides(selection) else { return }
        if let first = (AppSection.work + AppSection.fleet).first(where: { !hides($0) }) { selection = first }
    }

    /// A manual retry after the engine gave up (`failed`).
    public func reconnect() async {
        engineNote = nil
        await api.start()
        await refreshCurrent()
    }

    public func stop() async {
        eventTask?.cancel(); pollTask?.cancel(); debounce?.cancel()
        eventTask = nil; pollTask = nil; debounce = nil
        await api.shutdown()
    }

    private func setMode(_ m: EngineMode) {
        mode = m
        if m == .spawn, pollTask == nil, let every = pollInterval {
            pollTask = Task { [weak self] in
                while !Task.isCancelled {
                    try? await Task.sleep(for: every)
                    if Task.isCancelled { return }
                    await self?.refreshCurrent()
                }
            }
        }
    }

    func handle(_ e: ServeEvent) {
        switch e {
        case .state(let s):
            let wasLost: Bool = { if case .ready = s { connection != nil && connection != .ready && connection != .starting } else { false } }()
            connection = s
            switch s {
            case .restarting: engineNote = "The engine stopped. Reconnecting."
            case .failed(let err): engineNote = err.userMessage
            case .ready: engineNote = nil
            default: break
            }
            if wasLost { Task { await refreshCurrent() } } // reconnected: what is on screen may be stale
        case .notification(let n):
            if n.method == "engine.degraded", n.reason?.hasPrefix(Self.toolsReady) == true {
                // The engine reuses this notice to say its first-run preparation is over: read again, no warning.
                Task { await refreshSetup(); await refreshCurrent() }
            } else if n.method == "engine.degraded" { engineNote = "The tracker could not be checked. Showing the last data." }
            else if LiveChanges.topic(of: n.method) != nil { scheduleLive(n) }
        }
    }

    static let toolsReady = "the built-in tools are ready"
    private var pending = LiveChanges()

    /// Notifications say "something changed", and at most which ids: coalesce a burst into one refetch of what is visible.
    private func scheduleLive(_ n: ServeNotification) {
        pending.add(n)
        guard debounce == nil else { return }
        debounce = Task { [weak self] in
            guard let self else { return }
            try? await Task.sleep(for: debounceInterval)
            if Task.isCancelled { return }
            await self.flushLive()
        }
    }

    private func flushLive() async {
        let changes = pending
        pending = LiveChanges()
        debounce = nil
        engineNote = engineNote == "The tracker could not be checked. Showing the last data." ? nil : engineNote
        await apply(live: changes)
        await refreshHealth() // a change made elsewhere may have fixed (or broken) something Doctor reports
        lastLiveRefresh = Date()
    }

    /// What to refetch for what changed. Core owns sorting, filtering and membership, so a list, board, graph or
    /// insight screen is read again whole; what an id list saves is the per-task reads: the open task's detail
    /// and one task's history are read again only when that task is one of the ids.
    /// The footer's health dot reads Doctor again, but never more often than every 30 seconds and never twice at
    /// once (the loader holds one read in flight). A fix made outside the app shows up on the next change or tick.
    public func refreshHealth(now: Date = Date()) async {
        if let t = lastHealthRead, now.timeIntervalSince(t) < Self.healthEvery { return }
        lastHealthRead = now
        await doctor.refresh()
    }

    func apply(live changes: LiveChanges) async {
        let onTasks = AppSection.taskDomain.contains(selection)
        switch changes.scope(.tasks) {
        case .full? where onTasks: await refreshCurrent()
        case .ids(let ids)? where onTasks:
            switch selection {
            case .tasks:
                await refreshTasks()
                if let id = selectedTaskID, ids.contains(id) { await refreshDetail() }
            case .history:
                if let id = historyTaskID ?? selectedTaskID, ids.contains(id) { await refreshHistory() }
            default: await refreshCurrent()
            }
        default: break
        }
        if changes.scope(.workspace) != nil, AppSection.workspaceDomain.contains(selection) { await refreshCurrent() }
        // agents: one read of the agents report, whichever ids changed
        else if changes.scope(.agents) != nil, selection == .agents { await refreshCurrent() }
    }

    // MARK: refresh

    public func refreshTasks(reuse: Bool = false) async {
        let q = taskQuery(reuse: reuse), a = api, c = q.hinted
        if tasksMode == .tree {
            await read(tree, real: { try await a.taskTree(q) }, hint: { try await a.taskTree(c) })
        } else {
            await read(tasks, real: { try await a.taskList(q) }, hint: { try await a.taskList(c) })
        }
        // the project picker reads after the tasks, from the engine's warm answer, so it never holds the list back
        if allWorkspaces, projects.value == nil { await projects.refresh() }
    }

    /// One read of a task screen of every project. With nothing on screen yet it asks the engine for the last read first,
    /// then reads for real, and while that runs (a first read of many projects takes a while) it shows what the engine
    /// has read so far, so the list fills in instead of waiting whole.
    private func read<V: Sendable>(_ loader: Loader<V>, real: @escaping @Sendable () async throws -> V, hint: @escaping @Sendable () async throws -> V) async {
        if primeFromLastRead(loader) { loader.fetch = { try await Self.hint(hint) }; await loader.refresh() }
        loader.fetch = real
        let watch: Task<Void, Never>? = allWorkspaces && !isDemo && (loader.value == nil || loader.isPartial)
            ? Task { [weak loader, weak self] in
                while !Task.isCancelled {
                    try? await Task.sleep(for: self?.partialEvery ?? .seconds(2))
                    if Task.isCancelled { return }
                    if let v = try? await Self.hint(hint) { loader?.showPartial(v) }
                }
            } : nil
        await loader.refresh()
        watch?.cancel()
    }
    /// How often a first read in flight is asked what it has so far.
    public var partialEvery: Duration = .seconds(2)

    /// Reading every project is the slow read of this app. Before the first answer the engine is asked once for what it
    /// last read (a few milliseconds), so a reopened window has its tasks at once and the real read only updates them.
    private func primeFromLastRead<V>(_ loader: Loader<V>) -> Bool {
        guard allWorkspaces, !isDemo, loader.value == nil, !primed.contains(ObjectIdentifier(loader)) else { return false }
        primed.insert(ObjectIdentifier(loader))
        return true
    }
    private var primed: Set<ObjectIdentifier> = []

    /// The first-paint read is a hint: when the engine has nothing kept (or cannot answer it) the loader is left as it
    /// was, with no error shown, and the real read follows.
    private nonisolated static func hint<T: Sendable>(_ read: @Sendable () async throws -> T) async throws -> T {
        do { return try await read() } catch { throw CancellationError() }
    }

    public func refreshDetail() async {
        guard !allWorkspaces, let id = selectedTaskID else { detail.reset(); return }
        let a = api
        detail.fetch = { try await a.taskDetail(id: id) }
        await detail.refresh()
        // the task is gone (closed away, deleted elsewhere): drop it from the selection and the marks
        if case .tool(.notFound, _, _)? = detail.error { selectedTaskIDs.remove(id); marks.removeAll { $0 == id } }
    }

    public func refreshKanban() async {
        let q = kanbanQuery, a = api
        kanban.fetch = { try await a.taskBoard(q) }
        await kanban.refresh()
    }

    public func refreshGraph() async {
        let r = graphRequest, a = api
        graph.fetch = { try await a.taskGraph(r) }
        await graph.refresh()
    }

    public func refreshHistory() async {
        guard let id = historyTaskID ?? selectedTaskID else { history.reset(); return }
        let a = api
        history.fetch = { try await a.taskHistory(id: id, limit: nil) }
        await history.refresh()
    }

    /// Runs a global search for what the toolbar field holds (with `in:` filters lifted into `domains`).
    public func runSearch() async {
        let q = globalQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        submittedQuery = q
        guard !q.isEmpty else { search.reset(); return }
        let input = SearchInput(parsing: q), a = api
        guard !input.query.isEmpty else { search.reset(); return }
        search.fetch = { try await a.search(input, limit: 20) }
        await search.refresh()
    }

    public func refresh(_ section: AppSection) async {
        defer { markFirstScreenDone() }
        switch section {
        case .board: await board.refresh()
        case .tasks: await refreshTasks(); await refreshDetail()
        case .kanban: await refreshKanban()
        case .graph: await refreshGraph()
        case .history: await refreshHistory()
        case .search: await runSearch()
        case .insights: await insights.refresh()
        case .leases: await leases.refresh()
        case .queues: await queues.refresh()
        case .agents: await agents.refresh()
        case .settings: await setup.refresh(); await config.refresh(); if settingsPage == .diagnostics { await doctor.refresh() }
        }
    }

    public func refreshCurrent() async { await refresh(selection) }

    func refreshAfterWrite() async {
        await config.refresh() // the sidebar follows a changed Interface setting at once
        leaveHiddenSelection()
        await refreshSetup() // the first-run screen moves on once the step landed
        await refreshCurrent()
        if selection != .tasks { await refreshDetail() }
    }

    // MARK: navigation

    /// Show one task in the Tasks screen (from search, insights, the graph, a Kanban card).
    public func reveal(task id: String) {
        guard TaskChange.validID(id) else { return }
        selection = .tasks
        selectedTaskIDs = [id]
    }

    public func showHistory(of id: String) {
        guard TaskChange.validID(id) else { return }
        historyTaskID = id
        selection = .history
    }

    /// Open Settings on its Diagnostics page (the footer's health item, the Help menu, the welcome screen).
    public func showDiagnostics() {
        settingsPage = .diagnostics
        selection = .settings
    }

    public func focusSearch() { searchFocusToken += 1 }

    // MARK: marks (feed the bulk change)

    public func toggleMarks(_ ids: some Collection<String>) {
        let allMarked = !ids.isEmpty && ids.allSatisfy(marks.contains)
        if allMarked { marks.removeAll { ids.contains($0) } }
        else { for i in ids where !marks.contains(i) { marks.append(i) } }
    }
    public func clearMarks() { marks = [] }
    public var markedForBulk: [String] { marks }

    // MARK: restoration

    public var restoration: Restoration {
        get {
            var r = Restoration()
            r.section = selection.rawValue; r.settingsPage = selection == .settings ? settingsPage.rawValue : nil; r.preset = preset; r.sort = sort; r.reverse = reverse; r.tasksMode = tasksMode
            r.kanbanGroup = kanbanGroup; r.graphDepth = graphDepth; r.selectedTaskID = selectedTaskID; r.historyTaskID = historyTaskID
            return r
        }
        set {
            let d = AppSection.destination(newValue.section)
            selection = d?.section ?? .tasks
            settingsPage = d?.page ?? newValue.settingsPage.flatMap(SettingsPage.init(rawValue:)) ?? .general
            preset = newValue.preset; sort = newValue.sort; reverse = newValue.reverse; tasksMode = newValue.tasksMode
            kanbanGroup = newValue.kanbanGroup; graphDepth = min(6, max(1, newValue.graphDepth))
            selectedTaskIDs = newValue.selectedTaskID.flatMap { TaskChange.validID($0) ? Set([$0]) : nil } ?? []
            historyTaskID = newValue.historyTaskID.flatMap { TaskChange.validID($0) ? $0 : nil }
        }
    }

    public var restorationJSON: String {
        get { (try? String(decoding: JSONEncoder().encode(restoration), as: UTF8.self)) ?? "" }
        set {
            guard !newValue.isEmpty, let r = try? JSONDecoder().decode(Restoration.self, from: Data(newValue.utf8)) else { return }
            restoration = r
        }
    }
}
