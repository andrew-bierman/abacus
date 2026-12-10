import AppKit
import SwiftUI
import AbacusClient

@MainActor
final class AppTerminationCoordinator: NSObject, NSApplicationDelegate {
    weak var viewModel: AppViewModel?
    private var hasCompletedShutdown = false

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard !hasCompletedShutdown, let viewModel else {
            return .terminateNow
        }

        viewModel.cancelPendingLoads()

        Task { @MainActor in
            await viewModel.disconnect()
            self.hasCompletedShutdown = true
            sender.reply(toApplicationShouldTerminate: true)
        }

        // Ensure termination cannot hang indefinitely if the child process stalls.
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(2))
            guard !self.hasCompletedShutdown else { return }
            self.hasCompletedShutdown = true
            sender.reply(toApplicationShouldTerminate: true)
        }

        return .terminateLater
    }

    func applicationWillTerminate(_ notification: Notification) {
        viewModel?.cancelPendingLoads()
    }
}

@main
struct AbacusApp: App {
    @NSApplicationDelegateAdaptor(AppTerminationCoordinator.self) private var terminationCoordinator
    @State private var viewModel = AppViewModel()

    var body: some Scene {
        WindowGroup {
            ContentView(viewModel: viewModel)
                .onAppear {
                    terminationCoordinator.viewModel = viewModel
                }
                .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in
                    viewModel.cancelPendingLoads()
                    Task {
                        await viewModel.disconnect()
                    }
                }
                .onDisappear {
                    viewModel.cancelPendingLoads()
                }
        }
        .defaultSize(width: 960, height: 640)
    }
}

private struct ContentView: View {
    @Bindable var viewModel: AppViewModel

    var body: some View {
        NavigationSplitView {
            List(SidebarSection.allCases, selection: $viewModel.selectedSection) { section in
                Label(section.title, systemImage: section.systemImage)
                    .tag(section)
            }
            .navigationTitle("Abacus")
            .navigationSplitViewColumnWidth(min: 170, ideal: 200, max: 260)
        } detail: {
            Group {
                switch viewModel.selectedSection ?? .tasks {
                case .tasks:
                    TasksDetailView(viewModel: viewModel)
                case .agents:
                    AgentsDetailView(viewModel: viewModel)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        Task {
                            await viewModel.refreshSelected()
                        }
                    } label: {
                        Label("Refresh", systemImage: "arrow.clockwise")
                    }
                    .keyboardShortcut("r", modifiers: .command)
                    .disabled(viewModel.isRefreshingCurrentSection)
                }
            }
        }
        .task(id: viewModel.selectedSection) {
            await viewModel.loadSelectedIfNeeded()
        }
    }
}

// MARK: - Tasks

private struct TasksDetailView: View {
    let viewModel: AppViewModel

    var body: some View {
        Group {
            if viewModel.isLoadingTasks && viewModel.tasks.isEmpty {
                ProgressView("Loading tasks…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let error = viewModel.tasksError, viewModel.tasks.isEmpty {
                ErrorUnavailableView(error: error) {
                    Task {
                        await viewModel.refreshTasks()
                    }
                }
            } else if viewModel.hasLoadedTasks && viewModel.tasks.isEmpty {
                ContentUnavailableView {
                    Label("No Tasks", systemImage: "checklist")
                } description: {
                    Text("No tasks were returned by abacus.")
                } actions: {
                    Button("Refresh") {
                        Task {
                            await viewModel.refreshTasks()
                        }
                    }
                }
            } else {
                VStack(spacing: 0) {
                    if let error = viewModel.tasksError {
                        InlineErrorBanner(error: error) {
                            Task {
                                await viewModel.refreshTasks()
                            }
                        }
                    }

                    List(viewModel.tasks) { task in
                        TaskRowItemView(task: task)
                    }
                    .listStyle(.inset)
                }
            }
        }
        .navigationTitle("Tasks")
        .navigationSubtitle(tasksSubtitle)
    }

    private var tasksSubtitle: String {
        if let tracker = viewModel.tasksTracker, !tracker.isEmpty, viewModel.hasLoadedTasks {
            return "\(viewModel.tasks.count) tasks • \(tracker)"
        }
        if viewModel.hasLoadedTasks {
            return "\(viewModel.tasks.count) tasks"
        }
        return ""
    }
}

private struct TaskRowItemView: View {
    let task: TaskRow

    private var isBlocked: Bool {
        (task.blocked ?? false) || (task.blockedBy ?? 0) > 0
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(task.id)
                    .font(.caption.monospaced())
                    .foregroundStyle(.secondary)

                Text(task.title)
                    .font(.headline)
                    .lineLimit(2)

                Spacer(minLength: 8)

                if isBlocked {
                    BlockedBadge(blockedByCount: task.blockedBy)
                }

                PriorityBadge(priority: task.priority)
                StatusBadge(status: task.status)
            }

            if hasMetadataRow {
                HStack(spacing: 8) {
                    if let labels = task.labels, !labels.isEmpty {
                        ForEach(labels, id: \.self) { label in
                            Text(label)
                                .font(.caption2)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(Color.secondary.opacity(0.12), in: Capsule())
                        }
                    }

                    if let type = task.type, !type.isEmpty {
                        Text(type)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }

                    if let assignee = task.assignee, !assignee.isEmpty {
                        Label(assignee, systemImage: "person")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }

                    if let childDone = task.childDone, let childTotal = task.childTotal, childTotal > 0 {
                        Label("\(childDone)/\(childTotal)", systemImage: "checklist")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }

                    if let age = task.age, !age.isEmpty {
                        Spacer(minLength: 4)
                        Text(age)
                            .font(.caption)
                            .foregroundStyle(.tertiary)
                    }
                }
            }
        }
        .padding(.vertical, 4)
    }

    private var hasMetadataRow: Bool {
        !(task.labels?.isEmpty ?? true)
            || !(task.type?.isEmpty ?? true)
            || !(task.assignee?.isEmpty ?? true)
            || (task.childTotal ?? 0) > 0
            || !(task.age?.isEmpty ?? true)
    }
}

// MARK: - Agents

private struct AgentsDetailView: View {
    let viewModel: AppViewModel

    var body: some View {
        Group {
            if viewModel.isLoadingAgents && viewModel.agentsResponse == nil {
                ProgressView("Loading agents…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let error = viewModel.agentsError, viewModel.agentsResponse == nil {
                ErrorUnavailableView(error: error) {
                    Task {
                        await viewModel.refreshAgents()
                    }
                }
            } else if let response = viewModel.agentsResponse, response.state == "not-connected" {
                ContentUnavailableView {
                    Label(
                        response.title.isEmpty ? "Agents Not Connected" : response.title,
                        systemImage: "antenna.radiowaves.left.and.right.slash"
                    )
                } description: {
                    VStack(spacing: 6) {
                        if let reason = response.reason, !reason.isEmpty {
                            Text(reason)
                        }
                        if let howToConnect = response.howToConnect, !howToConnect.isEmpty {
                            Text(howToConnect)
                                .font(.callout)
                                .foregroundStyle(.secondary)
                        }
                    }
                } actions: {
                    Button("Refresh") {
                        Task {
                            await viewModel.refreshAgents()
                        }
                    }
                }
            } else if viewModel.hasLoadedAgents && viewModel.agents.isEmpty {
                ContentUnavailableView {
                    Label("No Active Agents", systemImage: "cpu")
                } description: {
                    Text(viewModel.agentsResponse?.summary ?? "No agents are currently reported.")
                } actions: {
                    Button("Refresh") {
                        Task {
                            await viewModel.refreshAgents()
                        }
                    }
                }
            } else {
                VStack(spacing: 0) {
                    if let error = viewModel.agentsError {
                        InlineErrorBanner(error: error) {
                            Task {
                                await viewModel.refreshAgents()
                            }
                        }
                    }

                    List(viewModel.agents) { agent in
                        AgentRowItemView(agent: agent)
                    }
                    .listStyle(.inset)
                }
            }
        }
        .navigationTitle("Agents")
        .navigationSubtitle(agentsSubtitle)
    }

    private var agentsSubtitle: String {
        guard let response = viewModel.agentsResponse else { return "" }
        if response.state == "not-connected" {
            return "Not connected"
        }
        return "\(viewModel.agents.count) agents • \(response.state)"
    }
}

private struct AgentRowItemView: View {
    let agent: Agent

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(agent.id)
                    .font(.headline.monospaced())

                BadgePill(text: agent.harness, color: .accentColor)

                Spacer(minLength: 8)

                StatusBadge(status: agent.state)
            }

            HStack(spacing: 12) {
                if let repoBranch = formattedRepoBranch {
                    Label(repoBranch, systemImage: "arrow.triangle.branch")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }

                if let task = agent.task, !task.isEmpty {
                    Label(task, systemImage: "checklist")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }

                Spacer(minLength: 4)

                if let tokens = agent.tokens {
                    Text("\(tokens.formatted()) tokens")
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(.secondary)
                }
            }
        }
        .padding(.vertical, 4)
    }

    private var formattedRepoBranch: String? {
        switch (agent.repo, agent.branch) {
        case (.some(let repo), .some(let branch)) where !repo.isEmpty && !branch.isEmpty:
            return "\(repo) (\(branch))"
        case (.some(let repo), _) where !repo.isEmpty:
            return repo
        case (_, .some(let branch)) where !branch.isEmpty:
            return branch
        default:
            return nil
        }
    }
}

// MARK: - Shared UI Components

private struct StatusBadge: View {
    let status: String

    var body: some View {
        BadgePill(text: status, color: badgeColor)
    }

    private var badgeColor: Color {
        switch status.lowercased() {
        case "open", "ready", "idle", "connected":
            return .blue
        case "in_progress", "working", "running", "active":
            return .orange
        case "closed", "done", "completed":
            return .green
        case "blocked", "error", "failed", "not-connected":
            return .red
        default:
            return .secondary
        }
    }
}

private struct PriorityBadge: View {
    let priority: Int

    var body: some View {
        BadgePill(text: "P\(priority)", color: priority <= 1 ? .red : .secondary)
    }
}

private struct BlockedBadge: View {
    let blockedByCount: Int?

    private var label: String {
        if let blockedByCount, blockedByCount > 0 {
            return "Blocked (\(blockedByCount))"
        }
        return "Blocked"
    }

    var body: some View {
        Label(label, systemImage: "hand.raised.fill")
            .font(.caption2.weight(.medium))
            .foregroundStyle(.red)
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .background(Color.red.opacity(0.12), in: Capsule())
    }
}

private struct BadgePill: View {
    let text: String
    let color: Color

    var body: some View {
        Text(text)
            .font(.caption2.weight(.medium))
            .foregroundStyle(color)
            .padding(.horizontal, 7)
            .padding(.vertical, 2)
            .background(color.opacity(0.12), in: Capsule())
    }
}

private struct ErrorUnavailableView: View {
    let error: AppErrorInfo
    let onRetry: () -> Void

    var body: some View {
        ContentUnavailableView {
            Label(
                error.title,
                systemImage: error.isMissingBinary ? "terminal.fill" : "exclamationmark.triangle"
            )
        } description: {
            VStack(spacing: 6) {
                Text(error.message)
                if let guidance = error.guidance, !guidance.isEmpty {
                    Text(guidance)
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
            }
        } actions: {
            Button("Retry", action: onRetry)
        }
    }
}

private struct InlineErrorBanner: View {
    let error: AppErrorInfo
    let onRetry: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(.orange)
            VStack(alignment: .leading, spacing: 2) {
                Text(error.title)
                    .font(.caption.weight(.semibold))
                Text(error.message)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
            Spacer()
            Button("Retry", action: onRetry)
                .buttonStyle(.bordered)
                .controlSize(.small)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .background(Color.orange.opacity(0.1))
    }
}
