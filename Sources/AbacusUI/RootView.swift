import AbacusKit
import SwiftUI

public extension FocusedValues {
    @Entry var appModel: AppModel?
}

public struct RootView: View {
    @Bindable var model: AppModel
    @SceneStorage("abacus.restoration") private var restored = ""
    @FocusState private var searchFocused: Bool

    public init(model: AppModel) { self.model = model }

    public var body: some View {
        NavigationSplitView {
            List(selection: $model.selection) {
                sidebarSection("Work", AppSection.work)
                sidebarSection("Fleet", AppSection.fleet)
                sidebarSection("System", AppSection.system)
            }
            .navigationSplitViewColumnWidth(min: 170, ideal: 200, max: 260)
            .accessibilityLabel("Sections")
        } detail: {
            detail
                .navigationTitle(model.selection.title)
                .safeAreaInset(edge: .bottom, spacing: 0) { StatusBar(model: model) }
                .toolbar {
                    ToolbarItem(placement: .primaryAction) {
                        Button { Task { await model.refreshCurrent() } } label: { Label("Refresh", systemImage: "arrow.clockwise") }
                            .help("Refresh (Command-R)")
                    }
                }
        }
        .searchable(text: $model.globalQuery, placement: .toolbar, prompt: "Search everything, e.g. in:tasks lease")
        .searchFocused($searchFocused)
        .onSubmit(of: .search) {
            model.selection = .search
            Task { await model.runSearch() }
        }
        .onChange(of: model.searchFocusToken) { searchFocused = true }
        .sheet(isPresented: Binding(get: { model.write.isPresented }, set: { if !$0 { model.write.dismiss() } })) {
            WriteSheet(flow: model.write, channels: (model.board.value?.channels ?? []).map(\.path))
        }
        .focusedSceneValue(\.appModel, model)
        .task { model.start() }
        .task(id: model.selection) { await model.refreshCurrent() }
        .onAppear { model.restorationJSON = restored }
        .onChange(of: model.restoration) { restored = model.restorationJSON }
    }

    func sidebarSection(_ title: String, _ items: [AppSection]) -> some View {
        Section(title) {
            ForEach(items) { s in
                Label(s.title, systemImage: s.symbol).tag(s)
                    .badge(badge(s))
                    .accessibilityLabel(s.title)
            }
        }
    }

    func badge(_ s: AppSection) -> Int {
        switch s {
        case .tasks: model.marks.count
        default: 0
        }
    }

    @ViewBuilder var detail: some View {
        switch model.selection {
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
        case .doctor: DoctorView(model: model)
        }
    }
}

/// Bottom line: how the data stays fresh, whether it is demo data, and any engine trouble.
struct StatusBar: View {
    let model: AppModel
    var body: some View {
        HStack(spacing: 10) {
            if model.isDemo { Label("Demo data", systemImage: "theatermasks").foregroundStyle(.purple) }
            Label { Text(verbatim: StatusBar.liveText(mode: model.mode, state: model.connection)) } icon: {
                Image(systemName: StatusBar.liveSymbol(mode: model.mode, state: model.connection))
            }
            if let n = model.engineNote { Label { Text(verbatim: n) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange) } }
            if case .failed? = model.connection { Button("Reconnect") { Task { await model.reconnect() } }.buttonStyle(.link) }
            Spacer()
        }
        .font(.footnote).foregroundStyle(.secondary)
        .padding(.horizontal, 12).padding(.vertical, 4)
        .background(.bar)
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

/// Menu commands and their keyboard shortcuts. They act on the focused window's model.
public struct AbacusCommands: Commands {
    @FocusedValue(\.appModel) private var model: AppModel?
    public init() {}

    static let sectionKeys: [(AppSection, KeyEquivalent)] = Array(zip(AppSection.allCases.filter { $0 != .search }, "1234567890".map { KeyEquivalent($0) }))

    public var body: some Commands {
        CommandGroup(replacing: .newItem) {
            Button("New Task...") { model?.write.begin(.create) }.keyboardShortcut("n").disabled(!(model?.canWrite ?? false))
            Button("New Board Post...") { model?.write.begin(.boardPost) }.keyboardShortcut("n", modifiers: [.command, .option]).disabled(!(model?.canWrite ?? false))
        }
        CommandGroup(after: .sidebar) {
            ForEach(Self.sectionKeys, id: \.0) { s, k in
                Button("Show \(s.title)") { model?.selection = s }.keyboardShortcut(k).disabled(model == nil)
            }
            Button("Search Everything") { model?.focusSearch() }.keyboardShortcut("f", modifiers: [.command, .shift]).disabled(model == nil)
            Divider()
            Button("List or Tree") { if let m = model { m.tasksMode = m.tasksMode == .list ? .tree : .list } }.keyboardShortcut("t", modifiers: [.command, .option]).disabled(model == nil)
            Button("Show or Hide Inspector") { model?.inspectorShown.toggle() }.keyboardShortcut("i", modifiers: [.command, .option]).disabled(model == nil)
        }
        CommandMenu("Task") {
            Button("Refresh") { if let m = model { Task { await m.refreshCurrent() } } }.keyboardShortcut("r").disabled(model == nil)
            Divider()
            Menu("Change Selected Task") {
                ForEach(ChangeKind.forTask) { k in
                    Button(k.title + "...") { if let id = model?.selectedTaskID { model?.write.begin(k, taskID: id) } }
                }
            }.disabled(model?.selectedTaskID == nil || !(model?.canWrite ?? false))
            Button("Show History") { if let id = model?.selectedTaskID { model?.showHistory(of: id) } }.keyboardShortcut("y").disabled(model?.selectedTaskID == nil)
            Divider()
            Button("Mark or Unmark Selected") { if let m = model { m.toggleMarks(m.selectedTaskIDs.sorted()) } }.keyboardShortcut("m", modifiers: [.command, .shift]).disabled(model?.selectedTaskIDs.isEmpty ?? true)
            Button("Change Marked Tasks...") { if let m = model { m.write.beginBulk(ids: m.marks) } }.keyboardShortcut("b", modifiers: [.command, .shift]).disabled((model?.marks.isEmpty ?? true) || !(model?.canWrite ?? false))
            Button("Clear Marks") { model?.clearMarks() }.disabled(model?.marks.isEmpty ?? true)
        }
    }
}

public struct SettingsView: View {
    @Binding var settings: AppSettings
    @State private var choosingBinary = false
    @State private var choosingTracker = false

    public init(settings: Binding<AppSettings>) { _settings = settings }

    public var body: some View {
        Form {
            Section("Engine") {
                LabeledContent("Location") {
                    HStack {
                        TextField("Built in", text: $settings.binaryPath).labelsHidden()
                        Button("Choose...") { choosingBinary = true }
                    }
                }
                Text("Leave empty to use the engine inside the app.").font(.footnote).foregroundStyle(.secondary)
            }
            Section("Data") {
                Toggle("Use demo data", isOn: $settings.demo)
                Text("Invented data for screenshots and trying the app. Nothing real is read and nothing can be changed.").font(.footnote).foregroundStyle(.secondary)
            }
            Section("Tracker") {
                LabeledContent("Folder") {
                    HStack {
                        TextField("Default", text: $settings.trackerDir).labelsHidden()
                        Button("Choose...") { choosingTracker = true }
                    }
                }
            }
        }
        .formStyle(.grouped)
        .frame(width: 520)
        .fileImporter(isPresented: $choosingBinary, allowedContentTypes: [.unixExecutable, .item]) { if case .success(let u) = $0 { settings.binaryPath = u.path } }
        .fileImporter(isPresented: $choosingTracker, allowedContentTypes: [.folder]) { if case .success(let u) = $0 { settings.trackerDir = u.path } }
    }
}
