import Foundation

/// Client metadata sent in the JSON-RPC `initialize` request.
public struct InitializeClientInfo: Encodable, Sendable, Equatable {
    public let name: String
    public let version: String

    public init(name: String = "AbacusApp", version: String = "0.1.0") {
        self.name = name
        self.version = version
    }
}

/// Parameters for the JSON-RPC `initialize` request.
public struct InitializeParams: Encodable, Sendable, Equatable {
    public let protocolVersion: Int
    public let client: InitializeClientInfo

    enum CodingKeys: String, CodingKey {
        case protocolVersion = "protocol_version"
        case client
    }

    public init(
        protocolVersion: Int = 1,
        client: InitializeClientInfo = InitializeClientInfo()
    ) {
        self.protocolVersion = protocolVersion
        self.client = client
    }
}

/// Parameters for the JSON-RPC `tasks.since` request.
public struct TasksSinceParams: Encodable, Sendable, Equatable {
    public let fingerprint: String

    public init(fingerprint: String) {
        self.fingerprint = fingerprint
    }
}

/// Actor coordinator wrapping an `AbacusTransport`, enforcing `initialize` before reads
/// and maintaining `tasks.since` incremental snapshot state.
public actor AbacusClient {
    private let transport: any AbacusTransport
    private let clientInfo: InitializeClientInfo
    private var initializeTask: Task<ServeInitializeResponse, Error>?

    public private(set) var isInitialized = false
    public private(set) var initializeResponse: ServeInitializeResponse?
    public private(set) var tasks: [TaskRow] = []
    public private(set) var lastFingerprint: String?
    public private(set) var lastTasksResponse: ServeTasksSinceResponse?
    public private(set) var lastAgentsResponse: AgentsResponse?

    public init(
        transport: any AbacusTransport,
        clientInfo: InitializeClientInfo = InitializeClientInfo()
    ) {
        self.transport = transport
        self.clientInfo = clientInfo
    }

    public init(
        configuration: AbacusConfiguration = AbacusConfiguration(),
        clientInfo: InitializeClientInfo = InitializeClientInfo()
    ) {
        self.transport = ProcessStdioTransport(configuration: configuration)
        self.clientInfo = clientInfo
    }

    /// Sends `initialize` if not already initialized, coalescing concurrent callers.
    @discardableResult
    public func initialize() async throws -> ServeInitializeResponse {
        if isInitialized, let initializeResponse {
            return initializeResponse
        }

        if let initializeTask {
            return try await initializeTask.value
        }

        let params = InitializeParams(protocolVersion: 1, client: clientInfo)
        let transport = self.transport
        let task = Task<ServeInitializeResponse, Error> {
            try await transport.send(method: "initialize", params: params)
        }
        self.initializeTask = task

        do {
            let response = try await task.value
            self.initializeTask = nil
            self.initializeResponse = response
            self.isInitialized = true
            return response
        } catch {
            self.initializeTask = nil
            throw error
        }
    }

    /// Fetches tasks since `lastFingerprint`, initializing the session first if needed.
    @discardableResult
    public func fetchTasksSince() async throws -> ServeTasksSinceResponse {
        _ = try await initialize()

        let response: ServeTasksSinceResponse
        if let fingerprint = lastFingerprint {
            response = try await transport.send(
                method: "tasks.since",
                params: TasksSinceParams(fingerprint: fingerprint)
            )
        } else {
            response = try await transport.send(method: "tasks.since")
        }

        applyTasksResponse(response)
        return response
    }

    /// Fetches agent status, initializing the session first if needed.
    @discardableResult
    public func fetchAgents() async throws -> AgentsResponse {
        _ = try await initialize()
        let response: AgentsResponse = try await transport.send(method: "agents")
        lastAgentsResponse = response
        return response
    }

    /// Gracefully shuts down the underlying transport and resets session state.
    public func disconnect() async {
        initializeTask?.cancel()
        initializeTask = nil
        await transport.shutdown()
        isInitialized = false
        initializeResponse = nil
        lastFingerprint = nil
    }

    private func applyTasksResponse(_ response: ServeTasksSinceResponse) {
        lastFingerprint = response.fingerprint
        lastTasksResponse = response

        switch response.kind {
        case .full:
            tasks = response.rows ?? []
        case .delta:
            var updated = tasks
            if let removed = response.removed, !removed.isEmpty {
                let removedSet = Set(removed)
                updated.removeAll { removedSet.contains($0.id) }
            }
            if let rows = response.rows {
                var indexByID: [String: Int] = Dictionary(
                    uniqueKeysWithValues: updated.enumerated().map { ($1.id, $0) }
                )
                for row in rows {
                    if let existingIndex = indexByID[row.id] {
                        updated[existingIndex] = row
                    } else {
                        indexByID[row.id] = updated.count
                        updated.append(row)
                    }
                }
            }
            tasks = updated
        }
    }
}
