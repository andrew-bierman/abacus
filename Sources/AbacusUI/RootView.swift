import AbacusKit
import SwiftUI

public struct RootView: View {
    @Bindable var model: AppModel

    public init(model: AppModel) { self.model = model }

    public var body: some View {
        NavigationSplitView {
            List(AppSection.allCases, selection: $model.selection) { s in
                Label(s.title, systemImage: s.symbol).tag(s)
            }
            .navigationSplitViewColumnWidth(min: 160, ideal: 190, max: 260)
        } detail: {
            detail
                .navigationTitle(model.selection.title)
                .toolbar {
                    ToolbarItem(placement: .primaryAction) {
                        Button { Task { await model.refreshCurrent() } } label: { Label("Refresh", systemImage: "arrow.clockwise") }
                            .keyboardShortcut("r", modifiers: .command)
                            .help("Refresh (Command-R)")
                    }
                }
        }
        .sheet(isPresented: Binding(get: { model.write.isPresented }, set: { if !$0 { model.write.dismiss() } })) {
            WriteSheet(flow: model.write)
        }
        .task(id: model.selection) { await model.refreshCurrent() }
    }

    @ViewBuilder var detail: some View {
        switch model.selection {
        case .board: BoardView(model: model)
        case .tasks: TasksView(model: model)
        case .leases: LeasesView(model: model)
        case .queues: QueuesView(model: model)
        case .agents: AgentsView(model: model)
        case .doctor: DoctorView(model: model)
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
