import AbacusKit
import AbacusUI
import SwiftUI

@main
struct AbacusMacApp: App {
    private static let menuOnly = CommandLine.arguments.contains("--menu-bar-only")
    // SwiftUI may build the App value more than once: anything that starts work is made once, in a `static let`, never in `init`.
    private static let updater = SparkleUpdater(appVersion: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0")
    private static let store = makeStore()
    @State private var settings: AppSettings

    init() {
        _settings = State(initialValue: Self.store.settings)
        _ = Self.updater
    }

    private static func makeStore() -> EngineStore {
        let d = UserDefaults.standard
        // `--demo` on the command line (or ABACUS_MAC_DEMO=1) starts on invented data, for screenshots and tests.
        let demoFlag = CommandLine.arguments.contains("--demo") || ProcessInfo.processInfo.environment["ABACUS_MAC_DEMO"] == "1"
        let s = AppSettings(binaryPath: d.string(forKey: "binaryPath") ?? "", demo: demoFlag || d.bool(forKey: "demo"))
        let (api, run) = makeEngine(s)
        let store = EngineStore(settings: s, api: api)
        store.runEngine = run
        store.startMenuBar()
        // A regular window reads Doctor after its first screen has settled.
        if menuOnly { Task { await store.refreshHealth() } }
        return store
    }

    /// What the launch test reads: one for the app, one more for each change of engine settings.
    private(set) static var enginesMade = 0

    /// Builds the zero-subprocess backend used by Mac App Store sandboxed builds (`-DAPP_STORE`).
    /// 1-click "Explore Demo" activates `DemoBackend` in-process; otherwise `SandboxFleetBackend`
    /// aggregates configured remote HTTPS probes, GitHub repositories, and security-scoped local
    /// task folders (or clean onboarding guidance when none are configured yet) with zero child binaries.
    static func makeAppStoreEngine(_ s: AppSettings, version: String) -> (any AbacusAPI, @Sendable ([String]) async throws -> CommandResult) {
        let api: any AbacusAPI = s.demo
            ? DemoBackend()
            : SandboxFleetBackend(appVersion: version)
        return (api, { _ in
            throw AbacusError.tool(
                code: .unsupported,
                message: "CLI commands are unavailable in the sandboxed App Store build.",
                retryable: false
            )
        })
    }

    /// Builds the engine backend for a given `AppSettings` without mutating `enginesMade`.
    static func buildEngine(_ s: AppSettings, version: String) -> (any AbacusAPI, @Sendable ([String]) async throws -> CommandResult) {
        #if APP_STORE
        // Sandboxed Mac App Store builds never spawn child CLI/serve binaries via ProcessTransport.
        return makeAppStoreEngine(s, version: version)
        #else
        let locator = BinaryLocator(configuredPath: s.binaryPath.isEmpty ? nil : s.binaryPath)
        // If Demo Mode is requested without an installed CLI helper, run the in-process DemoBackend directly.
        if s.demo, (try? locator.resolve()) == nil {
            let api = DemoBackend()
            return (api, { _ in
                throw AbacusError.tool(
                    code: .unsupported,
                    message: "CLI commands are disabled in Demo Mode.",
                    retryable: false
                )
            })
        }
        // The tracker is the engine's own setting (`tracker_dir`), changed from the Settings screen, not from here.
        let spawn = AbacusClient(runner: CLIRunner(locator: locator), settings: ClientSettings(trackerDir: nil, demo: s.demo))
        let options = ProcessTransport.Options(locator: locator, trackerDir: nil, demo: s.demo)
        var config = ServeClient.Config()
        config.clientVersion = version
        let serve = ServeClient(config: config) { ProcessTransport(options) }
        let api = AdaptiveBackend(spawn: spawn) { ServeBackend(serve) }
        let runner = CLIRunner(locator: locator)
        return (api, { args in try await runner.run(CommandRequest(arguments: args, deadline: 60)) })
        #endif
    }

    /// One engine for every window: the client (and its `abacus serve` helper) is made here, once per settings.
    static func makeEngine(_ s: AppSettings) -> (any AbacusAPI, @Sendable ([String]) async throws -> CommandResult) {
        enginesMade += 1
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        return buildEngine(s, version: version)
    }

    /// Every window moves to the new engine; the old one shuts down cleanly. Windows keep their own view state.
    /// Opening the Settings window writes the unchanged settings back (three times): that must not start new engines.
    func apply(_ new: AppSettings) {
        guard new != settings else { return }
        settings = new
        let d = UserDefaults.standard
        d.set(new.binaryPath, forKey: "binaryPath")
        d.set(new.demo, forKey: "demo")
        let (api, run) = Self.makeEngine(new)
        let store = Self.store
        Task { await store.replaceEngine(settings: new, api: api, runEngine: run) }
    }

    private func setDemo(_ on: Bool) {
        var new = settings
        new.demo = on
        apply(new)
    }

    /// The value of a launch option, as `--name value` or `--name=value`. `open --args` hands a bare value to AppKit as a
    /// file to open, which suppresses the first window, so the `=` form is the one to use there.
    fileprivate static func launchValue(_ name: String) -> String? {
        let args = CommandLine.arguments
        if let i = args.firstIndex(of: name), args.indices.contains(i + 1) { return args[i + 1] }
        return args.first { $0.hasPrefix(name + "=") }.map { String($0.dropFirst(name.count + 1)) }
    }

    /// `--window-size 1080x700` opens the window at that size (never below the minimum), for screenshots at a known
    /// width on a Mac where nothing can drag the edge. Pair it with `-ApplePersistenceIgnoreState YES`.
    private static let launchWindowSize: CGSize? = {
        let p = (launchValue("--window-size") ?? "").split(separator: "x").compactMap { Double($0) }
        return p.count == 2 ? CGSize(width: p[0], height: p[1]) : nil
    }()

    /// `--update-state=available|ready|relaunch` shows that sidebar footer row, for screenshots; the updater stays off.
    private static let previewUpdates: UpdateModel? = {
        let state: UpdateModel.State
        switch launchValue("--update-state") {
        case "available": state = .available(version: "0.21.0")
        case "ready": state = .deferred(version: "0.21.0", wait: .applying)
        case "relaunch": state = .relaunchNeeded(version: "0.21.0")
        default: return nil
        }
        return UpdateModel(appVersion: "0.20.4", enabled: false, state: state)
    }()

    var body: some Scene {
        // A window with no seed is File > New Window; Open in New Window carries a `WindowSeed`. Each window has its own `AppModel`
        // over the one store.
        WindowGroup(AppBrand.name, id: "main", for: WindowSeed.self) { $seed in
            WindowRoot(store: Self.store, seed: seed, updates: Self.previewUpdates ?? Self.updater.model, onTryDemo: { setDemo(true) }, onLeaveDemo: { setDemo(false) })
        }
        .defaultLaunchBehavior(Self.menuOnly ? .suppressed : .automatic)
        .defaultSize(Self.launchWindowSize ?? CGSize(width: Layout.windowDefaultWidth, height: Layout.windowDefaultHeight))
        .commands { AbacusCommands(updates: Self.updater.model) }
        MenuBarExtra {
            HealthMenu(store: Self.store)
        } label: {
            Label("\(Self.store.staleLeaseCount.map(String.init) ?? "–") / \(Self.store.attentionRunCount.map(String.init) ?? "–")",
                  systemImage: Self.store.menuHealth?.symbol ?? (Self.store.isDemo ? "checkmark.circle.fill" : "questionmark.circle"))
                .labelStyle(.titleAndIcon)
                .accessibilityLabel(HealthMenu.summary(Self.store))
        }
        Settings {
            SettingsView(settings: Binding(get: { settings }, set: { apply($0) }), updates: Self.updater.model)
        }
    }
}

private struct HealthMenu: View {
    let store: EngineStore
    @Environment(\.openWindow) private var openWindow

    private static func status(_ store: EngineStore) -> String {
        switch store.menuHealth {
        case .ok: "Healthy"
        case .attention: "Needs attention"
        case .blocked: "Blocked"
        case .preparing: "Preparing"
        case .setup: "Finish setup"
        case nil: store.isDemo ? "Demo" : "Unavailable"
        }
    }

    static func summary(_ store: EngineStore) -> String {
        "Abacus, Doctor \(status(store)), stale leases \(store.staleLeaseCount.map(String.init) ?? "unavailable"), runs needing attention \(store.attentionRunCount.map(String.init) ?? "unavailable")"
    }

    var body: some View {
        Button("Doctor — \(Self.status(store))") { openWindow(value: WindowSeed(section: "doctor")) }
        Button("Stale leases — \(store.staleLeaseCount.map(String.init) ?? "Unavailable")") { openWindow(value: WindowSeed(section: "leases")) }
        Button("Runs needing attention — \(store.attentionRunCount.map(String.init) ?? "Unavailable")") { openWindow(value: WindowSeed(section: "queues")) }
        Divider()
        Button("Open Abacus") { openWindow(id: "main") }
        Button("Quit Abacus") { NSApplication.shared.terminate(nil) }
    }
}

/// One window: its own `AppModel` over the app's store. The first window takes the launch options (`--section`, `--perf-bench`, ...).
private struct WindowRoot: View {
    let store: EngineStore
    let updates: UpdateModel
    let onTryDemo: () -> Void
    let onLeaveDemo: () -> Void
    @State private var holder: Holder
    @Environment(\.openWindow) private var openWindow

    init(store: EngineStore, seed: WindowSeed?, updates: UpdateModel, onTryDemo: @escaping () -> Void, onLeaveDemo: @escaping () -> Void) {
        self.store = store; self.updates = updates; self.onTryDemo = onTryDemo; self.onLeaveDemo = onLeaveDemo
        _holder = State(initialValue: Holder(store: store, seed: seed))
    }

    /// Made once per window (`State` keeps the first one); the model is built when the window first reads it.
    @MainActor final class Holder {
        let store: EngineStore
        let seed: WindowSeed?
        init(store: EngineStore, seed: WindowSeed?) { self.store = store; self.seed = seed }
        lazy var model: AppModel = {
            let m = AppModel(store: store)
            m.pendingSeed = seed
            if seed == nil { LaunchOptions.applyOnce(to: m) }
            return m
        }()
    }

    var body: some View {
        RootView(model: holder.model, updates: updates, onTryDemo: onTryDemo, onLeaveDemo: onLeaveDemo)
            .frame(minWidth: Layout.windowMinWidth, minHeight: Layout.windowMinHeight)
            .onDisappear { Task { await holder.model.stop() } } // drop this window's subscription, keep the menu
            .task { for seed in LaunchOptions.extraWindows(for: holder.seed) { openWindow(value: seed) } }
    }
}

/// The launch options apply to the first window only.
@MainActor private enum LaunchOptions {
    private static var used = false
    private static var opened = false
    /// `--also-open=kanban,board` opens one more window per section after the first, for screenshots of several windows on a Mac where
    /// nothing can click.
    static func extraWindows(for seed: WindowSeed?) -> [WindowSeed] {
        guard seed == nil, !opened, let v = AbacusMacApp.launchValue("--also-open") else { return [] }
        opened = true
        return v.split(separator: ",").map { WindowSeed(section: String($0)) }
    }
    static func applyOnce(to m: AppModel) {
        guard !used else { return }
        used = true
        // `--section kanban` (or `--section=kanban`) and `--all-workspaces` open on that screen, for screenshots and acceptance runs on a Mac
        // where nothing can click (like `--demo`, they change only where the window starts).
        if let v = AbacusMacApp.launchValue("--section"), let d = AppSection.destination(v) { m.selection = d.section; if let p = d.page { m.settingsPage = p } }
        // `--section=settings --settings-page=diagnostics` opens Settings > Diagnostics; the old `--section=doctor` still does.
        if let v = AbacusMacApp.launchValue("--settings-page"), let p = SettingsPage(rawValue: v.lowercased()) { m.settingsPage = p }
        if CommandLine.arguments.contains("--all-workspaces") { m.allWorkspaces = true }
        // `--task=ac-12` and `--agent=ID` start with that task or agent selected (its detail panel open), for screenshots.
        if let t = AbacusMacApp.launchValue("--task"), TaskChange.validID(t) { m.selectedTaskIDs = [t] }
        if let a = AbacusMacApp.launchValue("--agent"), !a.isEmpty { m.selectedAgentID = a }
        // `--snapshot=PATH.png` writes the window as an image once the tasks are on screen and quits: a picture of the app at a
        // known width (`--window-size`) and in either appearance on a Mac where nothing can click and the window may sit behind others.
        if let path = AbacusMacApp.launchValue("--snapshot") {
            Task { @MainActor in
                await Snapshot.take(of: m, to: path)
                NSApplication.shared.terminate(nil)
            }
        }
        // `--perf-bench=PATH` times the app opening on its own data and a fixed run of view changes, writes the report to PATH and quits
        // (docs/scale.md says what the numbers are and their budgets).
        if let path = PerfBench.requested() {
            Task { @MainActor in
                await PerfBench.run(model: m, to: path)
                NSApplication.shared.terminate(nil)
            }
        }
    }
}

/// `--snapshot=PATH.png [--appearance=light|dark]`: the first window as a PNG (its title bar and toolbar included), drawn by the app itself, so it does not
/// need the window to be in front or the screen to be recorded.
@MainActor private enum Snapshot {
    static func take(of model: AppModel, to path: String) async {
        switch AbacusMacApp.launchValue("--appearance") {
        case "light": NSApp.appearance = NSAppearance(named: .aqua)
        case "dark": NSApp.appearance = NSAppearance(named: .darkAqua)
        default: break
        }
        let clock = ContinuousClock(), start = clock.now
        while (model.tasks.value == nil || model.tasks.isLoading) && clock.now - start < .seconds(60) { try? await Task.sleep(for: .milliseconds(100)) }
        try? await Task.sleep(for: .seconds(3)) // layout and the detail pane settle
        guard let frame = NSApp.windows.first(where: { $0.contentView != nil && $0.frame.width > 400 })?.contentView?.superview,
              let rep = frame.bitmapImageRepForCachingDisplay(in: frame.bounds) else {
            try? "no window (\(NSApp.windows.count) known)".write(toFile: path + ".txt", atomically: true, encoding: .utf8)
            return
        }
        frame.cacheDisplay(in: frame.bounds, to: rep)
        try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: path))
    }
}
