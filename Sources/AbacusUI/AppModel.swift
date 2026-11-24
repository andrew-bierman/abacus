import AbacusKit
import Foundation
import Observation

public struct AppSettings: Equatable, Sendable {
    public var binaryPath: String
    public var trackerDir: String
    public init(binaryPath: String = "", trackerDir: String = "") {
        self.binaryPath = binaryPath
        self.trackerDir = trackerDir
    }
}

@MainActor @Observable
public final class AppModel {
    public var selection: AppSection = .tasks
    public var searchText = ""
    public var preset = "open"
    public var sort = ""
    public var reverse = false
    public var selectedTaskID: String?
    public var selectedAgentID: String?

    public private(set) var settings: AppSettings
    public let client: AbacusClient
    public let board: Loader<BoardReport>
    public let leases: Loader<LeasesReport>
    public let queues: Loader<QueuesReport>
    public let agents: Loader<AgentsReport>
    public let doctor: Loader<Report>
    public let tasks: Loader<TaskListReport>
    public let detail: Loader<TaskDetailReport>
    public private(set) var write: WriteFlow!

    public init(settings: AppSettings, client: AbacusClient) {
        self.settings = settings
        self.client = client
        board = Loader { try await client.board() }
        leases = Loader { try await client.leases() }
        queues = Loader { try await client.queues() }
        agents = Loader { try await client.agents() }
        doctor = Loader { try await client.doctor() }
        tasks = Loader { try await client.taskList(.init()) } // replaced by `refreshTasks`, which carries the query
        detail = Loader { throw AbacusError.malformedOutput("no task selected") }
        write = WriteFlow(client: client) { [weak self] in
            guard let self else { return }
            Task { await self.refreshTasks(); await self.refreshDetail() }
        }
    }

    public var taskQuery: TaskQuery {
        TaskQuery(query: searchText.trimmingCharacters(in: .whitespaces), sort: sort.isEmpty ? nil : sort, reverse: reverse, preset: preset)
    }

    public func refreshTasks() async {
        let q = taskQuery, c = client
        tasks.fetch = { try await c.taskList(q) }
        await tasks.refresh()
    }

    public func refreshDetail() async {
        guard let id = selectedTaskID else { detail.reset(); return }
        let c = client
        detail.fetch = { try await c.taskDetail(id: id) }
        await detail.refresh()
    }

    public func refresh(_ section: AppSection) async {
        switch section {
        case .board: await board.refresh()
        case .tasks: await refreshTasks(); await refreshDetail()
        case .leases: await leases.refresh()
        case .queues: await queues.refresh()
        case .agents: await agents.refresh()
        case .doctor: await doctor.refresh()
        }
    }

    public func refreshCurrent() async { await refresh(selection) }
}
