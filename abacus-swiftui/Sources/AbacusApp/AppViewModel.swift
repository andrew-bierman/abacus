import Foundation
import Observation
import AbacusClient

/// Top-level navigation sections in the Abacus macOS sidebar.
enum SidebarSection: String, CaseIterable, Identifiable, Hashable, Sendable {
    case tasks
    case agents

    var id: String { rawValue }

    var title: String {
        switch self {
        case .tasks:
            return "Tasks"
        case .agents:
            return "Agents"
        }
    }

    var systemImage: String {
        switch self {
        case .tasks:
            return "checklist"
        case .agents:
            return "cpu"
        }
    }
}

/// User-facing error details derived from `AbacusClient` and transport failures.
struct AppErrorInfo: Equatable, Sendable {
    let title: String
    let message: String
    let guidance: String?
    let isMissingBinary: Bool

    init(
        title: String,
        message: String,
        guidance: String? = nil,
        isMissingBinary: Bool = false
    ) {
        self.title = title
        self.message = message
        self.guidance = guidance
        self.isMissingBinary = isMissingBinary
    }

    static func from(_ error: Error) -> AppErrorInfo {
        if let transportError = error as? TransportError {
            switch transportError {
            case .configuration(let configError):
                return fromConfigurationError(configError)
            case .launchFailed(let detail):
                return AppErrorInfo(
                    title: "Failed to Launch Abacus",
                    message: detail,
                    guidance: "Verify the abacus binary at \(AbacusConfiguration.defaultBinaryPath) can run `serve --stdio --demo`.",
                    isMissingBinary: true
                )
            case .rpcError(let rpcError):
                if let serveData = rpcError.decodeServeErrorData() {
                    return AppErrorInfo(
                        title: "Abacus Error (\(serveData.code))",
                        message: serveData.message,
                        guidance: serveData.retryable == true
                            ? "This error is marked retryable. Try refreshing again."
                            : nil
                    )
                }
                return AppErrorInfo(
                    title: "JSON-RPC Error (\(rpcError.code))",
                    message: rpcError.message
                )
            case .eof(_, let stderr):
                let trimmed = stderr.trimmingCharacters(in: .whitespacesAndNewlines)
                return AppErrorInfo(
                    title: "Abacus Process Exited",
                    message: trimmed.isEmpty ? (transportError.errorDescription ?? "Abacus stdout reached EOF.") : trimmed,
                    guidance: "Use Refresh to restart the connection."
                )
            case .shutDown, .writeFailed, .malformedResponse:
                return AppErrorInfo(
                    title: "Connection Error",
                    message: transportError.errorDescription ?? error.localizedDescription,
                    guidance: "Use Refresh to retry."
                )
            }
        }

        if let configError = error as? ConfigurationError {
            return fromConfigurationError(configError)
        }

        return AppErrorInfo(
            title: "Unable to Load Data",
            message: error.localizedDescription
        )
    }

    private static func fromConfigurationError(_ error: ConfigurationError) -> AppErrorInfo {
        switch error {
        case .binaryNotFound(let path):
            return AppErrorInfo(
                title: "Abacus Binary Not Found",
                message: "No executable was found at \(path).",
                guidance: "Build the abacus CLI binary at that path (for example: go build -o \(path) ./cmd/abacus) and click Retry.",
                isMissingBinary: true
            )
        case .binaryNotExecutable(let path):
            return AppErrorInfo(
                title: "Abacus Binary Not Executable",
                message: "The file at \(path) does not have executable permissions.",
                guidance: "Run `chmod +x \(path)` and click Retry.",
                isMissingBinary: true
            )
        case .emptyPath, .relativePath:
            return AppErrorInfo(
                title: "Invalid Abacus Binary Path",
                message: error.errorDescription ?? "The configured abacus binary path is invalid.",
                guidance: "Configure an absolute path to the abacus executable.",
                isMissingBinary: true
            )
        }
    }
}

/// Main-actor view model driving Tasks and Agents views directly from `AbacusClient`.
@MainActor
@Observable
final class AppViewModel {
    private let client: AbacusClient

    var selectedSection: SidebarSection? = .tasks

    private(set) var tasks: [TaskRow] = []
    private(set) var tasksTracker: String?
    private(set) var tasksTotal: Int = 0
    private(set) var isLoadingTasks = false
    private(set) var hasLoadedTasks = false
    private(set) var tasksError: AppErrorInfo?

    private(set) var agentsResponse: AgentsResponse?
    private(set) var isLoadingAgents = false
    private(set) var hasLoadedAgents = false
    private(set) var agentsError: AppErrorInfo?

    @ObservationIgnored
    private var tasksLoadTask: Task<Void, Never>?
    @ObservationIgnored
    private var agentsLoadTask: Task<Void, Never>?
    @ObservationIgnored
    private var isDisconnecting = false

    init(client: AbacusClient = AbacusClient()) {
        self.client = client
    }

    var agents: [Agent] {
        agentsResponse?.agents ?? []
    }

    var isAgentsNotConnected: Bool {
        agentsResponse?.state == "not-connected"
    }

    var isRefreshingCurrentSection: Bool {
        switch selectedSection ?? .tasks {
        case .tasks:
            return isLoadingTasks
        case .agents:
            return isLoadingAgents
        }
    }

    func loadSelectedIfNeeded() async {
        switch selectedSection ?? .tasks {
        case .tasks:
            await loadTasksIfNeeded()
        case .agents:
            await loadAgentsIfNeeded()
        }
    }

    func loadTasksIfNeeded() async {
        guard !hasLoadedTasks, !isLoadingTasks else { return }
        await refreshTasks()
    }

    func loadAgentsIfNeeded() async {
        guard !hasLoadedAgents, !isLoadingAgents else { return }
        await refreshAgents()
    }

    func refreshSelected() async {
        switch selectedSection ?? .tasks {
        case .tasks:
            await refreshTasks()
        case .agents:
            await refreshAgents()
        }
    }

    func refreshTasks() async {
        tasksLoadTask?.cancel()

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            self.isLoadingTasks = true
            self.tasksError = nil
            defer { self.isLoadingTasks = false }

            do {
                let response = try await self.client.fetchTasksSince()
                guard !Task.isCancelled else { return }
                self.tasks = await self.client.tasks
                self.tasksTracker = response.tracker
                self.tasksTotal = response.total
                self.hasLoadedTasks = true
            } catch is CancellationError {
                return
            } catch {
                guard !Task.isCancelled else { return }
                self.tasksError = AppErrorInfo.from(error)
            }
        }

        tasksLoadTask = task
        await task.value
    }

    func refreshAgents() async {
        agentsLoadTask?.cancel()

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            self.isLoadingAgents = true
            self.agentsError = nil
            defer { self.isLoadingAgents = false }

            do {
                let response = try await self.client.fetchAgents()
                guard !Task.isCancelled else { return }
                self.agentsResponse = response
                self.hasLoadedAgents = true
            } catch is CancellationError {
                return
            } catch {
                guard !Task.isCancelled else { return }
                self.agentsError = AppErrorInfo.from(error)
            }
        }

        agentsLoadTask = task
        await task.value
    }

    func cancelPendingLoads() {
        tasksLoadTask?.cancel()
        tasksLoadTask = nil
        agentsLoadTask?.cancel()
        agentsLoadTask = nil
    }

    func disconnect() async {
        guard !isDisconnecting else { return }
        isDisconnecting = true
        cancelPendingLoads()
        await client.disconnect()
        isDisconnecting = false
    }
}
