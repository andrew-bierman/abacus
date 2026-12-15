import AbacusKit
import Foundation
import Observation

/// What the store tells every window: an engine event (with whether it ends a lost connection), or the fallback mode's refresh tick.
public enum StoreEvent: Sendable {
    case serve(ServeEvent, wasLost: Bool)
    case tick
}

/// The app-wide half of the Mac app: one engine, its connection, and the reports that take no query. Every window has its own
/// `AppModel` (view state, selection, filters, the loaders that depend on them) over the one store, so a second window costs no
/// engine, no event reader and no copy of these reports. The store is the only reader of the engine's event stream and hands each
/// event to every window (`subscribe`). See docs/design/2026-12-09-mac-multi-window.md.
@MainActor @Observable
public final class EngineStore {
    public private(set) var settings: AppSettings
    public private(set) var api: any AbacusAPI
    /// Runs one engine command line (`abacus ARGS`), for the few fixes that go through the tool bridge (set by the app).
    public var runEngine: (@Sendable ([String]) async throws -> CommandResult)?
    public private(set) var mode: EngineMode?
    public private(set) var connection: ServeState?
    public var engineNote: String?
    /// The version of this app, what the engine is compared with (Diagnostics).
    public var appVersion = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
    /// When the sidebar's health dot last asked the engine (Doctor feeds it); at most one read per `healthEvery`.
    public private(set) var lastHealthRead: Date?
    public static let healthEvery: TimeInterval = 30
    /// "Skip for now" on the first-run screen; lasts until the app is opened again.
    public var welcomeDismissed = false
    /// Counts engine replacements (a changed setting or the demo switch): a window refetches what it shows when it changes.
    public private(set) var generation = 0

    public private(set) var board: Loader<BoardReport>!
    public private(set) var leases: Loader<LeasesReport>!
    public private(set) var queues: Loader<QueuesReport>!
    public private(set) var agents: Loader<AgentsReport>!
    public private(set) var doctor: Loader<Report>!
    public private(set) var setup: Loader<SetupReport>!
    public private(set) var config: Loader<ConfigShow>!
    /// The trackers found in the usual project folders, for the Welcome screen (read only; nothing is saved).
    public private(set) var suggestions: Loader<WorkspacesReport>!
    /// The projects under the saved folders, with counts: the choices of the project filter.
    public private(set) var projects: Loader<WorkspacesReport>!
    public private(set) var insights: Loader<TasksReport>!

    private let pollInterval: Duration?
    private var startTask: Task<Void, Never>?
    private var eventTask: Task<Void, Never>?
    private var pollTask: Task<Void, Never>?
    private var menuEnabled = false
    private var menuTask: Task<Void, Never>?
    private var healthTask: Task<Void, Never>?
    private var subscribers: [UUID: AsyncStream<StoreEvent>.Continuation] = [:]

    public init(settings: AppSettings, api: any AbacusAPI, pollInterval: Duration? = .seconds(30)) {
        self.settings = settings
        self.api = api
        self.pollInterval = pollInterval
        makeLoaders()
    }

    /// Give each engine its own loaders. Reads still in flight at a swap finish into the old ones.
    private func makeLoaders() {
        let api = self.api
        func read<T: Sendable>(_ f: @escaping @Sendable (any AbacusAPI) async throws -> T) -> @Sendable () async throws -> T {
            { try await f(api) }
        }
        board = Loader(fetch: read { try await $0.board() })
        leases = Loader(fetch: read { try await $0.leases() })
        queues = Loader(fetch: read { try await $0.queues() })
        agents = Loader(fetch: read { try await $0.agents() })
        doctor = Loader(fetch: read { try await $0.doctor() })
        setup = Loader(fetch: read { try await $0.setupState() })
        config = Loader(fetch: read { try await $0.configShow() })
        suggestions = Loader(fetch: read { try await $0.suggestedWorkspaces() })
        projects = Loader(fetch: read { try await $0.workspaces() })
        insights = Loader(fetch: read { try await $0.tasksSummary() })
    }

    public var isDemo: Bool { settings.demo }

    // MARK: menu bar

    public var menuHealth: HealthLevel? { doctor.error == nil ? HealthLevel(doctor.value?.overview) : nil }
    public var staleLeaseCount: Int? {
        guard leases.error == nil, let report = leases.value, report.state == .connected || report.state == .degraded else { return nil }
        return report.leases.count { $0.state == .stale }
    }
    public var attentionRunCount: Int? {
        guard queues.error == nil, let report = queues.value, report.state == .connected || report.state == .degraded else { return nil }
        return report.attention?.count ?? 0
    }

    /// The menu belongs to the application. It still hears the engine when there are no windows.
    public func startMenuBar() {
        guard !menuEnabled else { return }
        menuEnabled = true
        ensureStarted()
        scheduleMenuRefresh()
    }

    /// Batch a burst of notices. Loader queues a trailing read if a change arrives during a fetch.
    private func scheduleMenuRefresh() {
        guard menuEnabled, menuTask == nil else { return }
        menuTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled, let self else { return }
            self.menuTask = nil
            async let l: Void = self.leases.refresh()
            async let q: Void = self.queues.refresh()
            _ = await (l, q)
        }
    }

    /// A change just after a health read must reach the dot even if no window is running its timer.
    private func scheduleMenuHealth() {
        guard menuEnabled, healthTask == nil else { return }
        let delay = lastHealthRead.map { max(0, Self.healthEvery + $0.timeIntervalSinceNow) } ?? 0
        healthTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(delay))
            guard !Task.isCancelled, let self else { return }
            self.healthTask = nil
            await self.refreshHealth()
        }
    }

    // MARK: windows

    /// Every event the store sees from now on. A window that joins late is told the connection as it stands.
    public func subscribe() -> AsyncStream<StoreEvent> {
        let id = UUID()
        let (stream, out) = AsyncStream.makeStream(of: StoreEvent.self, bufferingPolicy: .bufferingNewest(64))
        if let c = connection { out.yield(.serve(.state(c), wasLost: false)) }
        subscribers[id] = out
        out.onTermination = { [weak self] _ in Task { @MainActor in self?.subscribers[id] = nil } }
        return stream
    }

    var subscriberCount: Int { subscribers.count }

    private func broadcast(_ e: StoreEvent) { for c in subscribers.values { c.yield(e) } }

    // MARK: lifecycle

    /// Starts the engine once, whoever asks first: connects, learns its mode, reads the settings, then follows events
    /// (and polls, on the fallback). Later calls do nothing until the engine is replaced.
    public func ensureStarted() {
        guard startTask == nil else { return }
        let api = api
        let start = Task { [weak self] in
            await api.start()
            let m = await api.mode
            guard !Task.isCancelled else { return }
            self?.setMode(m)
            await self?.config.refresh() // the sidebar honors the user's ui.* settings
        }
        startTask = start
        eventTask = Task { [weak self] in
            await start.value
            for await e in api.events {
                guard !Task.isCancelled, let self else { return }
                self.broadcast(.serve(e, wasLost: self.absorb(e)))
            }
        }
    }

    /// Returns when the engine has started and the settings are read.
    public func started() async { ensureStarted(); await startTask?.value }

    /// The engine's own news, kept once for every window. Returns whether this event ends a lost connection.
    @discardableResult
    func absorb(_ e: ServeEvent) -> Bool {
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
            if wasLost { scheduleMenuRefresh(); scheduleMenuHealth() }
            return wasLost
        case .notification(let n):
            if n.method == "agents.changed" || n.method == "tasks.changed" ||
                (n.method == "engine.degraded" && n.reason?.hasPrefix(AppModel.toolsReady) == true) {
                scheduleMenuRefresh()
                scheduleMenuHealth()
            }
            if n.method == "engine.degraded", n.reason?.hasPrefix(AppModel.toolsReady) != true {
                engineNote = "The tracker could not be checked. Showing the last data."
            }
            return false
        }
    }

    private func setMode(_ m: EngineMode) {
        mode = m
        if m == .spawn, pollTask == nil, let every = pollInterval {
            pollTask = Task { [weak self] in
                while !Task.isCancelled {
                    try? await Task.sleep(for: every)
                    if Task.isCancelled { return }
                    self?.broadcast(.tick)
                }
            }
        }
    }

    /// A manual retry after the engine gave up (`failed`).
    public func reconnect() async {
        engineNote = nil
        await api.start()
    }

    /// The footer's health dot reads Doctor again, but never more often than every 30 seconds and never twice at once.
    public func refreshHealth(now: Date = Date()) async {
        if let t = lastHealthRead, now.timeIntervalSince(t) < Self.healthEvery { return }
        lastHealthRead = now
        await doctor.refresh(joining: true)
    }

    private func stopTasks() {
        menuTask?.cancel(); healthTask?.cancel()
        menuTask = nil; healthTask = nil
        startTask?.cancel(); eventTask?.cancel(); pollTask?.cancel()
        startTask = nil; eventTask = nil; pollTask = nil
    }

    /// Quit: the engine shuts down cleanly and every window's stream ends.
    public func stop() async {
        stopTasks()
        for c in subscribers.values { c.finish() }
        subscribers = [:]
        await api.shutdown()
    }

    /// A changed setting or the demo switch: a new engine for every window at once. Windows keep their view state; each sees
    /// `generation` change and reads what it shows from the new engine.
    public func replaceEngine(settings: AppSettings, api new: any AbacusAPI, runEngine: (@Sendable ([String]) async throws -> CommandResult)?) async {
        stopTasks()
        let old = api
        self.settings = settings
        api = new
        self.runEngine = runEngine
        mode = nil; connection = nil; engineNote = nil; lastHealthRead = nil
        welcomeDismissed = false
        makeLoaders()
        generation += 1
        if menuEnabled { ensureStarted(); scheduleMenuRefresh(); scheduleMenuHealth() }
        await old.shutdown() // the old engine shuts down cleanly
    }
}
