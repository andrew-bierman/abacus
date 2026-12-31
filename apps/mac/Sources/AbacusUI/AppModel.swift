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
    /// Version 2 adds the project filter, the scope and the inspector (windows are independent now). Every key is optional on
    /// decode, so a saved string from before (no `version`) and one from a later build (unknown keys) both restore.
    public var version = 2
    public var projectFilter = ""
    public var allWorkspaces = false
    public var inspectorShown = true
    public init() {}

    private enum CodingKeys: String, CodingKey {
        case section, preset, sort, reverse, tasksMode, kanbanGroup, graphDepth, selectedTaskID, historyTaskID, settingsPage
        case version, projectFilter, allWorkspaces, inspectorShown
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        self.init()
        section = try c.decodeIfPresent(String.self, forKey: .section) ?? section
        preset = try c.decodeIfPresent(String.self, forKey: .preset) ?? preset
        sort = try c.decodeIfPresent(String.self, forKey: .sort) ?? sort
        reverse = try c.decodeIfPresent(Bool.self, forKey: .reverse) ?? reverse
        tasksMode = try c.decodeIfPresent(TasksMode.self, forKey: .tasksMode) ?? tasksMode
        kanbanGroup = try c.decodeIfPresent(String.self, forKey: .kanbanGroup) ?? kanbanGroup
        graphDepth = try c.decodeIfPresent(Int.self, forKey: .graphDepth) ?? graphDepth
        selectedTaskID = try c.decodeIfPresent(String.self, forKey: .selectedTaskID)
        historyTaskID = try c.decodeIfPresent(String.self, forKey: .historyTaskID)
        settingsPage = try c.decodeIfPresent(String.self, forKey: .settingsPage)
        version = try c.decodeIfPresent(Int.self, forKey: .version) ?? 1
        projectFilter = try c.decodeIfPresent(String.self, forKey: .projectFilter) ?? ""
        allWorkspaces = try c.decodeIfPresent(Bool.self, forKey: .allWorkspaces) ?? false
        inspectorShown = try c.decodeIfPresent(Bool.self, forKey: .inspectorShown) ?? true
    }
}

/// Where a new window starts (Open in New Window, a launch option). A fresh id per seed makes each one its own window;
/// the seed only sets the first view, the window's own state takes over from there.
public struct WindowSeed: Codable, Hashable, Sendable {
    public var id = UUID()
    public var section: String?
    public var project: String?
    public var taskID: String?
    public init(section: String? = nil, project: String? = nil, taskID: String? = nil) {
        self.section = section; self.project = project; self.taskID = taskID
    }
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
    /// Tasks of every workspace under the roots instead of the one tracker.
    public var allWorkspaces = false
    /// The "N projects need attention" line was dismissed (until the next launch).
    public var attentionDismissed = false
    public var kanbanGroup = "status"
    public var graphDepth = 2
    public var graphWhole = true
    public var selectedTaskIDs: Set<String> = []
    public var marks: [String] = []     // ordered: bulk keeps the order the person marked in
    public var historyTaskID: String?
    public var selectedAgentID: String?
    public var searchFocusToken = 0
    public var inspectorShown = true
    /// The window is too narrow for both side panes (see `Layout.twoPaneMinWidth`), and whether the inspector was opened anyway.
    /// A Mac window counts as narrow until it is measured: the inspector must not be in its first layout pass, made at the
    /// minimum width, where the split view would collapse it and then report that as the user's choice (seen on macOS 15).
    #if os(macOS)
    var narrowWindow = true
    #else
    var narrowWindow = false
    #endif
    var narrowInspector = false
    /// The app-wide half: the engine, its connection and the reports that take no query (shared by every window).
    public let store: EngineStore
    /// Where this window starts, for a window opened with a seed and nothing saved (`applyPendingSeed`).
    public var pendingSeed: WindowSeed?
    private var ownsStore = false

    /// "Skip for now" on the first-run screen; lasts until the app is opened again.
    public var welcomeDismissed: Bool { get { store.welcomeDismissed } set { store.welcomeDismissed = newValue } }

    // engine state (the store's)
    public var settings: AppSettings { store.settings }
    public var mode: EngineMode? { store.mode }
    public var connection: ServeState? { store.connection }
    public var engineNote: String? { get { store.engineNote } set { store.engineNote = newValue } }
    public static let healthEvery = EngineStore.healthEvery

    public var api: any AbacusAPI { store.api }
    /// Runs one engine command line (`abacus ARGS`), for the few fixes that go through the tool bridge (set by the app).
    public var runEngine: (@Sendable ([String]) async throws -> CommandResult)? { get { store.runEngine } set { store.runEngine = newValue } }
    public var board: Loader<BoardReport> { store.board }
    public var leases: Loader<LeasesReport> { store.leases }
    public var queues: Loader<QueuesReport> { store.queues }
    public var agents: Loader<AgentsReport> { store.agents }
    public var doctor: Loader<Report> { store.doctor }
    public var setup: Loader<SetupReport> { store.setup }
    public var config: Loader<ConfigShow> { store.config }
    public var suggestions: Loader<WorkspacesReport> { store.suggestions }
    public var projects: Loader<WorkspacesReport> { store.projects }
    public var insights: Loader<TasksReport> { store.insights }
    // this window's own reads: they depend on its section, selection and filters
    public let tasks: Loader<TaskListReport>
    public let tree: Loader<TaskTreeReport>
    public let detail: Loader<TaskDetailReport>
    public let kanban: Loader<KanbanReport>
    public let graph: Loader<GraphReport>
    public let history: Loader<HistoryReport>
    public let search: Loader<SearchReport>
    public private(set) var write: WriteFlow!

    private var eventTask: Task<Void, Never>?
    private var debounce: Task<Void, Never>?
    private let debounceInterval: Duration

    /// A window over a store shared with the other windows.
    public init(store: EngineStore, debounce: Duration = .milliseconds(250)) {
        self.store = store
        debounceInterval = debounce
        tasks = Loader { throw AbacusError.malformedOutput("nothing to read") } // replaced by `refreshTasks`, which carries the query
        tasks.same = { $0 == $1 }
        tree = Loader { throw AbacusError.malformedOutput("nothing to read") }
        detail = Loader { throw AbacusError.malformedOutput("no task selected") }
        kanban = Loader { throw AbacusError.malformedOutput("nothing to read") }
        graph = Loader { throw AbacusError.malformedOutput("nothing to read") }
        history = Loader { throw AbacusError.malformedOutput("no task selected") }
        search = Loader { throw AbacusError.malformedOutput("nothing to search for") }
        makeWrite()
    }

    /// One window with its own store (the app has one store for all windows; this is for a single window and for tests).
    public convenience init(settings: AppSettings, api: any AbacusAPI, debounce: Duration = .milliseconds(250), pollInterval: Duration? = .seconds(30)) {
        self.init(store: EngineStore(settings: settings, api: api, pollInterval: pollInterval), debounce: debounce)
        ownsStore = true
    }

    private func makeWrite() {
        write = WriteFlow(api: store.api) { [weak self] in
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
    /// The Tasks table, kept while the window lives (see `TasksTableHost`).
    @ObservationIgnored lazy var tasksTable = TasksTableHost()
    /// A different view of the tasks starts again at the first page.
    public func viewChanged() async { taskPages = 1; await refreshTasks(reuse: true) }
    public func showMoreTasks() async { taskPages += 1; await refreshTasks(reuse: true) }
    /// A project name the filter language takes as one word (`^[A-Za-z0-9][A-Za-z0-9._-]*$`).
    nonisolated static func filterable(_ name: String) -> Bool {
        let bytes = name.utf8
        guard let first = bytes.first, Self.isASCIIAlnum(first) else { return false }
        return bytes.dropFirst().allSatisfy { b in
            Self.isASCIIAlnum(b) || b == 0x2E || b == 0x5F || b == 0x2D
        }
    }

    private nonisolated static func isASCIIAlnum(_ b: UInt8) -> Bool {
        (b >= 0x30 && b <= 0x39) || (b >= 0x41 && b <= 0x5A) || (b >= 0x61 && b <= 0x7A)
    }
    /// The projects the picker offers (names that cannot be written as one filter word are left out).
    public var projectChoices: [String] { (projects.value?.workspaces ?? []).map(\.name).filter(Self.filterable) }
    /// File > New Task. In All workspaces the person picks the project (a readable one: the selection's, the filter's, else
    /// the first); otherwise the engine's own tracker takes it.
    public func beginNewTask() {
        guard allWorkspaces else { write.beginCreate(choices: nil, preferred: nil); return }
        let readable = (projects.value?.workspaces ?? []).filter { $0.state == "ready" }.map(\.name).filter(TaskChange.validWord)
        let fromSelection = selectedTaskID.flatMap { TaskChange.split($0)?.project }
        write.beginCreate(choices: readable, preferred: fromSelection ?? (projectFilter.isEmpty ? nil : projectFilter))
    }
    /// The Tasks filter, with the chosen project added in All workspaces.
    var effectiveQuery: String {
        var q = searchText.trimmingCharacters(in: .whitespaces)
        if allWorkspaces, Self.filterable(projectFilter) { q += (q.isEmpty ? "" : " ") + "workspace:" + projectFilter }
        return q
    }
    public var kanbanQuery: KanbanQuery { KanbanQuery(query: effectiveQuery, group: kanbanGroup, all: allWorkspaces) }
    public var graphRequest: GraphRequest { GraphRequest(id: graphWhole ? nil : (selectedTaskID ?? historyTaskID), depth: graphDepth) }

    // MARK: answers that could not be read

    /// A read of this window that failed because its answer could not be read (or was too large, or is newer than this app),
    /// with the way to ask again. Diagnostics lists them with what to do.
    public struct ReadProblem: Identifiable {
        public let id: String
        public let screen: String
        public let error: AbacusError
        public let retry: @MainActor () async -> Void
    }

    public var readProblems: [ReadProblem] {
        var out: [ReadProblem] = []
        func add<V: Sendable>(_ name: String, _ l: Loader<V>) {
            if let e = l.error, e.isUnreadable { out.append(ReadProblem(id: name, screen: name, error: e, retry: { await l.restart() })) }
        }
        if tasksMode == .tree { add("Tasks", tree) } else { add("Tasks", tasks) }; add("Task details", detail); add("Kanban", kanban); add("Graph", graph)
        add("History", history); add("Search", search); add("Board", board); add("Leases", leases); add("Queues", queues)
        add("Agents", agents); add("Insights", insights); add("Settings", config); add("Projects", projects)
        return out
    }

    /// The versions of the app and of its engine, when both are known (the engine's comes with its last Doctor read).
    public var versions: (app: String, engine: String?) { (store.appVersion, store.doctor.value?.version) }

    // MARK: lifecycle and live refresh

    /// Starts the engine if no window has yet, and follows what the store hands on: notifications, or the fallback's tick.
    public func start() {
        store.ensureStarted()
        guard eventTask == nil else { return }
        let events = store.subscribe()
        eventTask = Task { [weak self] in
            await self?.store.started()
            self?.leaveHiddenSelection()
            for await e in events { await self?.receive(e) }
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
        await store.reconnect()
        await refreshCurrent()
    }

    /// Closes this window's work. A model that made its own store (one window, tests) also shuts the engine down.
    public func stop() async {
        eventTask?.cancel(); debounce?.cancel()
        eventTask = nil; debounce = nil
        if ownsStore { await store.stop() }
    }

    /// The store replaced the engine (a setting or the demo switch): this window keeps its view state, drops what it had
    /// read from the old engine, and reads what it shows again.
    public func engineReplaced() async {
        eventTask?.cancel(); debounce?.cancel()
        eventTask = nil; debounce = nil
        pending = LiveChanges(); primed = []
        tasks.reset(); tree.reset(); detail.reset(); kanban.reset(); graph.reset(); history.reset(); search.reset()
        if !write.isPresented { makeWrite() }
        await launch()
    }

    /// An event handed straight to this window (tests): the store takes it in first, as it does for a real one.
    func handle(_ e: ServeEvent) { handle(e, wasLost: store.absorb(e)) }

    /// What the store hands every window: the window's own part of an engine event.
    func handle(_ e: ServeEvent, wasLost: Bool) {
        switch e {
        case .state:
            if wasLost { Task { await refreshCurrent(joining: true) } } // reconnected: what is on screen may be stale
        case .notification(let n):
            if n.method == "engine.degraded", n.reason?.hasPrefix(Self.toolsReady) == true {
                // The engine reuses this notice to say its first-run preparation is over: read again, no warning.
                Task { await refreshSetup(); await refreshCurrent(joining: true) }
            } else if n.method == "engine.degraded" { return } // the store keeps the warning
            else if LiveChanges.topic(of: n.method) != nil { scheduleLive(n) }
        }
    }

    private func receive(_ e: StoreEvent) async {
        switch e {
        case .serve(let s, let lost): handle(s, wasLost: lost)
        case .tick: await refreshCurrent(joining: true)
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
    }

    /// The footer's health dot reads Doctor again, but never more often than every 30 seconds and never twice at
    /// once (the loader holds one read in flight). A fix made outside the app shows up on the next change or tick.
    public func refreshHealth(now: Date = Date()) async { await store.refreshHealth(now: now) }

    /// What to refetch for what changed. Core owns sorting, filtering and membership, so a list, board, graph or
    /// insight screen is read again whole; what an id list saves is the per-task reads: the open task's detail
    /// and one task's history are read again only when that task is one of the ids.
    func apply(live changes: LiveChanges) async {
        let onTasks = AppSection.taskDomain.contains(selection)
        switch changes.scope(.tasks) {
        case .full? where onTasks: await refreshCurrent(joining: true)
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
        if changes.scope(.workspace) != nil, AppSection.workspaceDomain.contains(selection) { await refreshCurrent(joining: true) }
        // agents: one read of the agents report, whichever ids changed
        else if changes.scope(.agents) != nil, (selection == .agents || selection == .factory) { await refreshCurrent(joining: true) }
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
        guard let id = selectedTaskID, TaskChange.validID(id) else { detail.reset(); return }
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
        if let id = r.id, !TaskChange.validID(id) { graph.reset(); return }
        graph.fetch = { try await a.taskGraph(r) }
        await graph.refresh()
    }

    public func refreshHistory() async {
        guard let id = historyTaskID ?? selectedTaskID, TaskChange.validID(id) else { history.reset(); return }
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

    /// `joining`: for what a live notice or the tick asks, so windows showing the same shared report share one read.
    public func refresh(_ section: AppSection, joining: Bool = false) async {
        defer { markFirstScreenDone() }
        switch section {
        case .factory:
            async let q: Void = queues.refresh(joining: joining)
            async let a: Void = agents.refresh(joining: joining)
            _ = await (q, a)
        case .board: await board.refresh(joining: joining)
        case .tasks: await refreshTasks(); await refreshDetail()
        case .kanban: await refreshKanban()
        case .graph: await refreshGraph()
        case .history: await refreshHistory()
        case .search: await runSearch()
        case .insights: await insights.refresh(joining: joining)
        case .leases: await leases.refresh(joining: joining)
        case .queues: await queues.refresh(joining: joining)
        case .agents: await agents.refresh(joining: joining)
        case .settings: await setup.refresh(); await config.refresh(); if settingsPage == .diagnostics { await doctor.refresh() }
        }
    }

    public func refreshCurrent(joining: Bool = false) async { await refresh(selection, joining: joining) }

    func refreshAfterWrite() async {
        await config.refresh() // the sidebar follows a changed Interface setting at once
        leaveHiddenSelection()
        await refreshSetup() // the first-run screen moves on once the step landed
        await refreshCurrent()
        if allWorkspaces { await projects.refresh() } // a change to what is excluded moves projects out of "need attention"
        if selection != .tasks { await refreshDetail() }
    }

    /// The toolbar's Refresh: the screen, and the project list behind the "need attention" line.
    public func refreshByHand() async {
        await refreshCurrent()
        if allWorkspaces { await projects.refresh() }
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
        guard !ids.isEmpty else { return }
        var marked = Set(marks)
        if ids.allSatisfy(marked.contains) {
            let drop = Set(ids)
            marks.removeAll { drop.contains($0) }
        } else {
            for id in ids where marked.insert(id).inserted {
                marks.append(id)
            }
        }
    }
    public func clearMarks() { marks = [] }
    /// All workspaces went on or off: a selection or mark from the other scope names no task here (All workspaces ids are
    /// `PROJECT:id`). One that fits stays: a restored window sets the scope after its selection, and must keep it.
    public func scopeChanged() {
        let fits: (String) -> Bool = { (TaskChange.split($0)?.project != nil) == self.allWorkspaces }
        if !selectedTaskIDs.allSatisfy(fits) { selectedTaskIDs = selectedTaskIDs.filter(fits) }
        marks.removeAll { !fits($0) }
    }

    // MARK: restoration

    public var restoration: Restoration {
        get {
            var r = Restoration()
            r.section = selection.rawValue; r.settingsPage = selection == .settings ? settingsPage.rawValue : nil; r.preset = preset; r.sort = sort; r.reverse = reverse; r.tasksMode = tasksMode
            r.kanbanGroup = kanbanGroup; r.graphDepth = graphDepth; r.selectedTaskID = selectedTaskID; r.historyTaskID = historyTaskID
            r.projectFilter = projectFilter; r.allWorkspaces = allWorkspaces; r.inspectorShown = inspectorShown
            return r
        }
        set {
            let d = AppSection.destination(newValue.section)
            selection = d?.section ?? .tasks
            settingsPage = d?.page ?? newValue.settingsPage.flatMap(SettingsPage.init(rawValue:)) ?? .general
            preset = newValue.preset; sort = UIStrings.sorts.contains(newValue.sort) ? newValue.sort : ""; reverse = newValue.reverse; tasksMode = newValue.tasksMode
            kanbanGroup = newValue.kanbanGroup; graphDepth = min(6, max(1, newValue.graphDepth))
            selectedTaskIDs = newValue.selectedTaskID.flatMap { TaskChange.validID($0) ? Set([$0]) : nil } ?? []
            historyTaskID = newValue.historyTaskID.flatMap { TaskChange.validID($0) ? $0 : nil }
            if newValue.version >= 2 { // an older string says nothing of these: the launch defaults stand
                projectFilter = Self.filterable(newValue.projectFilter) ? newValue.projectFilter : ""
                allWorkspaces = newValue.allWorkspaces; scopeDefaulted = true
                inspectorShown = newValue.inspectorShown
            }
        }
    }

    /// A window opened with a seed (and nothing saved to restore) starts where the seed says.
    public func applyPendingSeed() {
        guard let s = pendingSeed else { return }
        pendingSeed = nil
        if let d = s.section.flatMap(AppSection.destination) { selection = d.section; if let p = d.page { settingsPage = p } }
        if let p = s.project, Self.filterable(p) { allWorkspaces = true; scopeDefaulted = true; projectFilter = p }
        if let t = s.taskID, TaskChange.validID(t) { selection = .tasks; selectedTaskIDs = [t] }
    }

    /// The window's title: the section; the subtitle names the one project a window is filtered to.
    public var windowTitle: String { selection.title }
    public var windowSubtitle: String { allWorkspaces && Self.filterable(projectFilter) ? projectFilter : "" }

    private static let restorationEncoder = JSONEncoder()
    private static let restorationDecoder = JSONDecoder()

    public var restorationJSON: String {
        get { (try? String(decoding: Self.restorationEncoder.encode(restoration), as: UTF8.self)) ?? "" }
        set {
            guard !newValue.isEmpty, let r = try? Self.restorationDecoder.decode(Restoration.self, from: Data(newValue.utf8)) else { return }
            restoration = r
        }
    }
}
