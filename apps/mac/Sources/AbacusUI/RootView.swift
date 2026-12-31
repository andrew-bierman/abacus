import AbacusKit
import SwiftUI

public extension FocusedValues {
    @Entry var appModel: AppModel?
}

/// What a screen's first load is keyed on: the window's model and the section shown.
private struct LoadKey: Hashable {
    let model: ObjectIdentifier
    let section: AppSection
    let engine: Int
}

public struct RootView: View {
    @Bindable var model: AppModel
    @SceneStorage("abacus.restoration") private var restored = ""
    @FocusState private var searchFocused: Bool
    @Environment(\.openWindow) private var openWindow
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @State private var morePath: [AppSection] = []
    #endif

    var onTryDemo: (() -> Void)?
    var onLeaveDemo: (() -> Void)?
    var updates: UpdateModel?
    /// The sidebar as the user left it; a narrow window with the inspector open hides it without forgetting this.
    @State private var sidebarChoice = NavigationSplitViewVisibility.all
    /// True from when the inspector hides the sidebar until it has slid away again.
    @State private var sidebarHeldBack = false

    public init(model: AppModel, updates: UpdateModel? = nil, onTryDemo: (() -> Void)? = nil, onLeaveDemo: (() -> Void)? = nil) {
        self.model = model
        self.updates = updates
        self.onTryDemo = onTryDemo
        self.onLeaveDemo = onLeaveDemo
    }

    private var sidebarSelection: Binding<AppSection?> {
        Binding(
            get: { model.selection },
            set: { if let s = $0 { model.selection = s } }
        )
    }

    private var isCompactWidth: Bool {
        #if os(iOS)
        horizontalSizeClass == .compact
        #else
        false
        #endif
    }

    public var body: some View {
        Group {
            #if os(iOS)
            if isCompactWidth {
                compactBody
            } else {
                regularBody
            }
            #else
            regularBody
            #endif
        }
        .searchable(text: $model.globalQuery, placement: .toolbar, prompt: "Search everything") // short, so a narrow window shows all of it; the Search screen explains `in:`
        .searchFocused($searchFocused)
        .onSubmit(of: .search) {
            model.selection = .search
            Task { await model.runSearch() }
        }
        .onChange(of: model.searchFocusToken) { searchFocused = true }
        .sheet(isPresented: Binding(get: { model.write.isPresented }, set: { if !$0 { model.write.dismiss() } })) {
            WriteSheet(flow: model.write, channels: (model.board.value?.channels ?? []).map(\.path))
        }
        // After the sheet: a sheet sees only the environment set outside the view it hangs on.
        .environment(\.appVersions, AppVersions(app: model.versions.app, engine: model.versions.engine))
        .groupBoxStyle(PanelGroupBoxStyle())
        .focusedSceneValue(\.appModel, model)
        .task(id: ObjectIdentifier(model)) { updates?.busy = { [model] in model.write.updateWait } } // the model is replaced when settings change
        .environment(\.openSetup, { model.welcomeDismissed = false })
        .environment(\.tryDemo, onTryDemo)
        .environment(\.leaveDemo, onLeaveDemo)
        .task(id: ObjectIdentifier(model)) { await model.launch() }  // settings, then the screen and the setup report side by side, Doctor last
        .onChange(of: model.store.generation) { Task { await model.engineReplaced() } } // a changed setting or the demo switch replaced the engine for every window
        .task(id: ObjectIdentifier(model)) { // the footer's health dot: after the launch read of Doctor, on a timer (and after every live change, in `flushLive`)
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(AppModel.healthEvery))
                guard !Task.isCancelled else { return }
                await model.refreshHealth()
            }
        }
        .task(id: LoadKey(model: ObjectIdentifier(model), section: model.selection, engine: model.store.generation)) {
            await model.whenLaunched()
            await model.refreshCurrent()
        }
        .onAppear { if restored.isEmpty { model.applyPendingSeed() } else { model.restorationJSON = restored } }
        .onChange(of: model.restoration) { restored = model.restorationJSON }
    }

    /// A narrow window has no room for the sidebar beside the inspector.
    private var inspectorCrowdsSidebar: Bool { model.narrowWindow && inspectorShown.wrappedValue }
    /// The sidebar also waits for a closing inspector, or the window would widen to hold all three panes meanwhile.
    private var sidebarHidden: Bool { inspectorCrowdsSidebar || (model.narrowWindow && sidebarHeldBack) }

    private var sidebarVisibility: Binding<NavigationSplitViewVisibility> {
        Binding(
            get: { sidebarHidden ? .detailOnly : sidebarChoice },
            set: { new in
                if sidebarHidden {
                    guard new != .detailOnly else { return } // the split view repeating what it was told
                    inspectorShown.wrappedValue = false // asking for the sidebar puts the inspector away
                }
                sidebarChoice = new
            }
        )
    }

    private var regularBody: some View {
        NavigationSplitView(columnVisibility: sidebarVisibility) {
            List(selection: sidebarSelection) {
                sidebarSection("Work", AppSection.work)
                sidebarSection("Fleet", AppSection.fleet)
                sidebarSection("System", AppSection.system)
            }
            .navigationSplitViewColumnWidth(min: Layout.sidebar.min, ideal: Layout.sidebar.ideal, max: Layout.sidebar.max)
            .accessibilityLabel("Sections")
            #if os(macOS)
            .background(SidebarKeepsWindowSize())
            #endif
            .contextMenu(forSelectionType: AppSection.self) { sections in
                if let s = sections.first { Button("Open in New Window") { openWindow(value: WindowSeed(section: s.rawValue)) } }
            }
            .safeAreaInset(edge: .bottom, spacing: Space.none) {
                VStack(spacing: Space.xxs) {
                    if let updates { UpdateIndicator(updates: updates) }
                    HealthFooter(model: model)
                }
                .padding(.bottom, Space.sm)
            }
        } detail: {
            detailContainer
        }
        .task(id: inspectorCrowdsSidebar) {
            if !inspectorCrowdsSidebar {
                try? await Task.sleep(for: Motion.paneClose)
                if Task.isCancelled { return }
            }
            sidebarHeldBack = inspectorCrowdsSidebar
        }
        #if os(macOS)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { model.windowWidthChanged($0) }
        #endif
    }

    private var detailContainer: some View {
        // A stack, not a safe-area inset: an inspector inside a screen extends under an inset bar and hides its bottom.
        VStack(spacing: Space.none) {
            // The window never waits for data: until the setup report says the app needs the welcome screen, the
            // screen itself shows (and explains) its own loading.
            Group {
                if model.showsWelcome { WelcomeView(model: model) }
                else { detail }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            StatusBar(model: model)
        }
        .navigationTitle(model.windowTitle)
        .platformNavigationSubtitle(model.windowSubtitle)
        // After the screen and its status bar, so the panel runs to the bottom edge beside the footer, not under it.
        .inspector(isPresented: inspectorShown) {
            inspectorContent.inspectorColumnWidth(min: Layout.inspector.min, ideal: Layout.inspector.ideal, max: Layout.inspector.max)
        }
    }

    #if os(iOS)
    private var compactTabBinding: Binding<CompactTab> {
        Binding(
            get: { CompactTab.tab(for: model.selection) },
            set: { tab in
                if let section = tab.section {
                    model.selection = section
                } else if CompactTab.tab(for: model.selection) != .more {
                    morePath = []
                }
            }
        )
    }

    @ViewBuilder
    private var compactBody: some View {
        if model.showsWelcome {
            NavigationStack {
                VStack(spacing: Space.none) {
                    WelcomeView(model: model)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    StatusBar(model: model)
                }
                .navigationTitle(model.windowTitle)
            }
        } else {
            TabView(selection: compactTabBinding) {
                ForEach(CompactTab.primarySections) { section in
                    NavigationStack {
                        detailContainer
                    }
                    .tabItem {
                        Label(LocalizedStringKey(section.title), systemImage: section.symbol)
                    }
                    .badge(badge(section))
                    .tag(CompactTab.tab(for: section))
                }

                NavigationStack(path: $morePath) {
                    List {
                        compactMoreSection("Work", AppSection.work)
                        compactMoreSection("Fleet", AppSection.fleet)
                        compactMoreSection("System", AppSection.system)
                        Section {
                            if let updates { UpdateIndicator(updates: updates) }
                            HealthFooter(model: model)
                        }
                    }
                    .navigationTitle("More")
                    .navigationDestination(for: AppSection.self) { section in
                        detailContainer
                            .onAppear {
                                if model.selection != section {
                                    model.selection = section
                                }
                            }
                    }
                }
                .tabItem {
                    Label("More", systemImage: CompactTab.more.symbol)
                }
                .tag(CompactTab.more)
            }
            .onChange(of: model.selection) { _, newValue in
                if CompactTab.tab(for: newValue) == .more, morePath.last != newValue {
                    morePath = [newValue]
                }
            }
        }
    }

    @ViewBuilder
    private func compactMoreSection(_ title: LocalizedStringKey, _ items: [AppSection]) -> some View {
        let visible = CompactTab.moreSections(from: items, hides: model.hides)
        if !visible.isEmpty {
            Section(title) {
                ForEach(visible) { section in
                    NavigationLink(value: section) {
                        Label(LocalizedStringKey(section.title), systemImage: section.symbol)
                    }
                }
            }
        }
    }
    #endif

    func sidebarSection(_ title: LocalizedStringKey, _ items: [AppSection]) -> some View {
        Section(title) {
            ForEach(items.filter { !model.hides($0) }) { s in
                // `.tag` goes last: modifiers after it (`.badge`) hide the tag from the List on macOS 27, so no row could be selected.
                Label(LocalizedStringKey(s.title), systemImage: s.symbol)
                    .badge(badge(s))
                    .accessibilityLabel(s.title)
                    .tag(s)
            }
        }
    }

    func badge(_ s: AppSection) -> Int {
        switch s {
        case .tasks: model.marks.count
        default: 0
        }
    }

    /// Tasks and Agents have a detail panel beside the list; it spans the window's full height, status bar included.
    private var inspectorShown: Binding<Bool> {
        Binding(
            get: {
                if model.showsWelcome { return false }
                switch model.selection {
                case .tasks: return model.taskInspectorOpen
                case .agents: return model.selectedAgentID != nil
                default: return false
                }
            },
            set: { shown in
                switch model.selection {
                case .tasks: model.taskInspectorOpen = shown
                // Dismissing the agent panel (a sheet on iPhone) clears the selection, or it would not close.
                case .agents: if !shown { model.selectedAgentID = nil }
                default: break
                }
            }
        )
    }

    @ViewBuilder private var inspectorContent: some View {
        switch model.selection {
        case .tasks: TaskInspector(model: model)
        case .agents:
            if let a = model.agents.value?.agents.first(where: { $0.id == model.selectedAgentID }) { AgentInspector(agent: a) }
        default: EmptyView()
        }
    }

    @ViewBuilder var detail: some View {
        switch model.selection {
        case .factory: FactoryView(model: model)
        case .board: BoardView(model: model)
        case .tasks: TasksView(model: model)
        case .kanban: KanbanView(model: model)
        case .graph: GraphView(model: model)
        case .history: HistoryView(model: model)
        case .insights: InsightsView(model: model)
        case .search: SearchView(model: model)
        case .leases: LeasesView(model: model)
        case .queues: QueuesView(model: model)
        case .agents: AgentsView(model: model)
        case .settings: SettingsScreen(model: model)
        }
    }
}

/// The foot of the sidebar: the health item, a dot and what needs attention. It opens Settings > Diagnostics.
struct HealthFooter: View {
    let model: AppModel
    var overview: Overview? { model.doctor.value?.overview }
    var level: HealthLevel? { preview?.level ?? HealthLevel(overview) }
    private let preview = HealthLevel.launchPreview
    private var isDemo: Bool { model.isDemo && preview == nil }
    private var selected: Bool { model.selection == .settings && model.settingsPage == .diagnostics }
    /// The tooltip lists what needs a look; Diagnostics has the steps.
    private var helpText: String {
        let items = (preview?.items ?? overview?.attention ?? []).map(Sanitize.line)
        return items.isEmpty ? "Open Settings > Doctor: check connections and find setup steps" : items.joined(separator: "\n") + "\nOpen Settings > Doctor for the steps."
    }

    var body: some View {
        Button { model.showDiagnostics() } label: {
            HStack(spacing: Space.sm) {
                if isDemo {
                    Image(systemName: "checkmark.circle.fill").foregroundStyle(.secondary).frame(width: IconSize.slot)
                } else if let level {
                    Image(systemName: level.symbol).foregroundStyle(level.tone.color).frame(width: IconSize.slot)
                } else {
                    Image(systemName: SettingsPage.diagnostics.symbol).foregroundStyle(.secondary).frame(width: IconSize.slot)
                }
                Text("Health").lineLimit(1).fixedSize()
                Spacer()
                if isDemo {
                    Text("demo").foregroundStyle(.secondary)
                } else if let level {
                    Group {
                        if level == .ok { Text("ok") }
                        else if level == .preparing { Text("preparing") }
                        else if level == .setup { Text("finish setup") }
                        else { Text(verbatim: HealthLevel.footerText(level, attention: preview?.items ?? overview?.attention ?? [], count: preview?.count ?? overview?.attention?.count ?? 0)) }
                    }
                    .foregroundStyle(.secondary).lineLimit(1).minimumScaleFactor(0.75).layoutPriority(1)
                }
            }
            .font(.callout)
            .sidebarFooterRow(selected: selected)
        }
        .buttonStyle(.plain)
        .help(helpText)
        .accessibilityHint("Opens Doctor in Settings")
        .accessibilityElement(children: .combine)
    }
}

/// Bottom line: how the data stays fresh, whether it is demo data, and any engine trouble.
struct StatusBar: View {
    let model: AppModel
    @Environment(\.leaveDemo) private var leave
    var body: some View {
        ScrollView(.horizontal) {
            HStack(spacing: Space.md) {
                if model.isDemo {
                    Label("Demo data", systemImage: "theatermasks").foregroundStyle(Tone.demo.color)
                    if let leave { Button("Use my own data") { leave() }.linkButtonStyle() }
                }
                Label { Text(LocalizedStringKey(StatusBar.liveText(mode: model.mode, state: model.connection))) } icon: {
                    Image(systemName: StatusBar.liveSymbol(mode: model.mode, state: model.connection))
                }
                if let n = model.engineNote { CopyableMessage(report: ErrorReport.text(message: n, app: model.versions.app, engine: model.versions.engine)) { Label { Text(verbatim: n) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) } } }
                if case .failed? = model.connection { Button("Reconnect") { Task { await model.reconnect() } }.linkButtonStyle() }
                if model.checkingSetup { Label("Checking your setup", systemImage: "hourglass") }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .scrollIndicators(.hidden)
        .fixedSize(horizontal: false, vertical: true)
        .hint()
        .windowFooterBar()
        .accessibilityElement(children: .combine)
    }

    static func liveText(mode: EngineMode?, state: ServeState?) -> String {
        switch (mode, state) {
        case (nil, _): return "Starting"
        case (.spawn?, _): return "Refreshes every 30 seconds"
        case (.serve?, .restarting?): return "Reconnecting"
        case (.serve?, .failed?): return "Disconnected"
        case (.serve?, _): return "Live"
        }
    }
    static func liveSymbol(mode: EngineMode?, state: ServeState?) -> String {
        switch (mode, state) {
        case (.serve?, .restarting?), (.serve?, .failed?): return "bolt.slash"
        case (.serve?, _): return "bolt.fill"
        default: return "arrow.clockwise"
        }
    }
}

/// Every keyboard shortcut the app defines, in one table, so a test can see collisions with each other and with
/// the shortcuts the system menus already own.
public enum Shortcuts {
    public struct Binding: Equatable, Sendable {
        public let id: String
        public let key: Character
        public let modifiers: EventModifiers
        var keyboardShortcut: KeyboardShortcut { KeyboardShortcut(KeyEquivalent(key), modifiers: modifiers) }
        /// Two bindings with the same signature fight for the same keys.
        public var signature: String { "\(modifiers.rawValue)+\(key.lowercased())" }
    }

    static func b(_ id: String, _ key: Character, _ m: EventModifiers = .command) -> Binding { Binding(id: id, key: key, modifiers: m) }

    /// Command-N is New Window (the system's, as in other Mac apps).
    public static let newTask = b("newTask", "n", [.command, .shift])
    public static let newPost = b("newPost", "n", [.command, .option])
    public static let searchAll = b("searchAll", "f", [.command, .shift])
    public static let listOrTree = b("listOrTree", "l", [.command, .option])
    public static let inspector = b("inspector", "i", [.command, .option])
    public static let refresh = b("refresh", "r")
    public static let history = b("history", "y")
    public static let markSelected = b("markSelected", "m", [.command, .shift])
    public static let changeMarked = b("changeMarked", "b", [.command, .shift])
    public static let checkForUpdates = b("checkForUpdates", "u", [.command, .shift])
    /// Settings > Diagnostics. Not Command-Option-D: macOS owns that one (show or hide the Dock).
    public static let diagnostics = b("diagnostics", "d", [.command, .shift])

    /// Sections get Command-1 ... Command-9, then Command-0; one past ten takes Shift-Command-0. Search has its own.
    public static let sections: [(AppSection, Binding)] = {
        let digits: [Character] = Array("1234567890")
        return AppSection.allCases.filter { $0 != .search }.enumerated().map { i, s in
            (s, i < digits.count ? b("show.\(s.rawValue)", digits[i]) : b("show.\(s.rawValue)", digits[(i - digits.count + 9) % digits.count], [.command, .shift]))
        }
    }()

    public static var all: [Binding] { [newTask, newPost, searchAll, listOrTree, inspector, refresh, history, markSelected, changeMarked, checkForUpdates, diagnostics] + sections.map(\.1) }

    /// What the standard macOS menus (App, File, Edit, View, Window, Help) already use. The app uses Refresh (Command-R)
    /// on purpose, so it is not listed.
    public static let reserved: [Binding] = [
        b("quit", "q"), b("close", "w"), b("closeAll", "w", [.command, .option]), b("settings", ","), b("hide", "h"), b("hideOthers", "h", [.command, .option]),
        b("minimize", "m"), b("cut", "x"), b("copy", "c"), b("paste", "v"), b("selectAll", "a"), b("undo", "z"), b("redo", "z", [.command, .shift]),
        b("find", "f"), b("findNext", "g"), b("print", "p"), b("save", "s"), b("open", "o"), b("tab", "t"),
        b("toolbar", "t", [.command, .option]), b("fullScreen", "f", [.command, .control]), b("sidebar", "s", [.command, .control]),
        b("help", "?", [.command, .shift]), b("cycleWindows", "`"), b("newWindow", "n"),
    ]
}

/// Menu commands and their keyboard shortcuts. They act on the focused window's model.
public struct AbacusCommands: Commands {
    @FocusedValue(\.appModel) private var model: AppModel?
    private let updates: UpdateModel?
    public init(updates: UpdateModel? = nil) { self.updates = updates }

    public var body: some Commands {
        CommandGroup(after: .appInfo) {
            if let u = updates {
                if u.hasUpdate {
                    Button("Update Available...") { u.showUpdate() }.keyboardShortcut(Shortcuts.checkForUpdates.keyboardShortcut)
                } else {
                    Button("Check for Updates...") { u.checkNow() }.keyboardShortcut(Shortcuts.checkForUpdates.keyboardShortcut).disabled(!u.enabled)
                }
            }
        }
        CommandGroup(after: .newItem) { // File > New Window (Command-N) stays the system's
            Button("New Task...") { model?.beginNewTask() }.keyboardShortcut(Shortcuts.newTask.keyboardShortcut)
            Button("New Board Post...") { model?.write.begin(.boardPost) }.keyboardShortcut(Shortcuts.newPost.keyboardShortcut)
        }
        CommandGroup(after: .sidebar) {
            ForEach(Shortcuts.sections, id: \.0) { s, k in
                Button("Show \(s.title)") { model?.selection = s }.keyboardShortcut(k.keyboardShortcut).disabled(model == nil)
            }
            Button("Search Everything") { model?.focusSearch() }.keyboardShortcut(Shortcuts.searchAll.keyboardShortcut).disabled(model == nil)
            Divider()
            Button("List or Tree") { if let m = model { m.tasksMode = m.tasksMode == .list ? .tree : .list } }.keyboardShortcut(Shortcuts.listOrTree.keyboardShortcut).disabled(model == nil)
            Button("Show or Hide Inspector") { model?.taskInspectorOpen.toggle() }.keyboardShortcut(Shortcuts.inspector.keyboardShortcut).disabled(model == nil)
        }
        CommandGroup(after: .help) {
            Button("Doctor") { model?.showDiagnostics() }.keyboardShortcut(Shortcuts.diagnostics.keyboardShortcut).disabled(model == nil)
        }
        CommandMenu("Task") {
            Button("Refresh") { if let m = model { Task { await m.refreshByHand() } } }.keyboardShortcut(Shortcuts.refresh.keyboardShortcut).disabled(model == nil)
            Divider()
            Menu("Change Selected Task") {
                ForEach(ChangeKind.forTask) { k in
                    Button(LocalizedStringKey(k.title + "...")) { if let id = model?.selectedTaskID { model?.write.begin(k, taskID: id) } }
                }
            }.disabled(model?.selectedTaskID == nil)
            Button("Show History") { if let id = model?.selectedTaskID { model?.showHistory(of: id) } }.keyboardShortcut(Shortcuts.history.keyboardShortcut).disabled(model?.selectedTaskID == nil)
            Divider()
            Button("Mark or Unmark Selected") { if let m = model { m.toggleMarks(m.selectedTaskIDs.sorted()) } }.keyboardShortcut(Shortcuts.markSelected.keyboardShortcut).disabled(model?.selectedTaskIDs.isEmpty ?? true)
            Button("Change Marked Tasks...") { if let m = model { m.write.beginBulk(ids: m.marks) } }.keyboardShortcut(Shortcuts.changeMarked.keyboardShortcut).disabled(model?.marks.isEmpty ?? true)
            Button("Clear Marks") { model?.clearMarks() }.disabled(model?.marks.isEmpty ?? true)
        }
    }
}

public struct SettingsView: View {
    @Binding var settings: AppSettings
    var updates: UpdateModel?
    @State private var choosingBinary = false

    public init(settings: Binding<AppSettings>, updates: UpdateModel? = nil) { _settings = settings; self.updates = updates }

    public var body: some View {
        Form {
            Section("Engine") {
                LabeledContent("Location") {
                    HStack(spacing: Space.sm) {
                        TextField("Built in", text: $settings.binaryPath).labelsHidden()
                        Button("Choose...") { choosingBinary = true }
                    }
                }
                Text("Leave empty to use the engine inside the app.").hint()
            }
            if let updates { UpdatesSection(updates: updates, engineIsBuiltIn: settings.binaryPath.isEmpty) }
            Section("Data") {
                Toggle("Use demo data", isOn: $settings.demo)
                Text("Invented data for screenshots and trying the app. Nothing real is read. You can review a change, but applying it is refused.").hint()
            }
            Section {
                Text("The tracker folder, your name, the board address and the agent command are settings of the engine, not of the app. Change them under Settings in the sidebar, where each change is reviewed first.")
                    .hint()
            }
        }
        .formStyle(.grouped)
        .frame(width: Layout.settingsWidth)
        .fileImporter(isPresented: $choosingBinary, allowedContentTypes: [.unixExecutable, .item]) { if case .success(let u) = $0 { settings.binaryPath = u.path } }
    }
}
