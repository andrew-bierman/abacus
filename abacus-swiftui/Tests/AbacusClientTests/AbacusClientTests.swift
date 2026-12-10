import Foundation
import Testing
@testable import AbacusClient

private actor MockAbacusTransport: AbacusTransport {
    struct RecordedCall: Sendable {
        let method: String
        let paramsJSON: JSONValue?
    }

    private(set) var calls: [RecordedCall] = []
    private(set) var shutdownCount = 0
    private var handlers: [String: @Sendable (JSONValue?) async throws -> Data] = [:]

    func register<T: Encodable & Sendable>(
        method: String,
        handler: @escaping @Sendable (JSONValue?) async throws -> T
    ) {
        handlers[method] = { params in
            let value = try await handler(params)
            return try JSONEncoder().encode(value)
        }
    }

    func registerRaw(
        method: String,
        handler: @escaping @Sendable (JSONValue?) async throws -> Data
    ) {
        handlers[method] = handler
    }

    func send<Params: Encodable & Sendable, Result: Decodable & Sendable>(
        method: String,
        params: Params?
    ) async throws -> Result {
        let paramsJSON: JSONValue?
        if let params {
            let encoded = try JSONEncoder().encode(params)
            paramsJSON = try JSONDecoder().decode(JSONValue.self, from: encoded)
        } else {
            paramsJSON = nil
        }
        calls.append(RecordedCall(method: method, paramsJSON: paramsJSON))

        guard let handler = handlers[method] else {
            throw TransportError.rpcError(JSONRPCError(code: -32601, message: "Method not found: \(method)"))
        }
        let data = try await handler(paramsJSON)
        return try JSONDecoder().decode(Result.self, from: data)
    }

    func shutdown() async {
        shutdownCount += 1
    }
}

private enum TestFixtures {
    static let initializeJSON = Data("""
    {
      "abacus_version": "0.9.1",
      "protocol_version": 1,
      "schema_version": 1,
      "demo": true,
      "capabilities": {
        "methods": ["initialize", "tasks.since", "agents", "shutdown"],
        "notifications": ["tasks.changed", "agents.changed"],
        "topics": ["tasks", "agents"],
        "limits": {
          "default_deadline_ms": 30000,
          "max_deadline_ms": 600000,
          "max_depth": 32,
          "max_in_flight": 8,
          "max_plans": 64,
          "max_queued": 32,
          "max_request_bytes": 1048576,
          "max_response_bytes": 16777216,
          "plan_ttl_seconds": 600
        }
      }
    }
    """.utf8)

    static let agentsJSON = Data("""
    {
      "schema_version": 1,
      "domain": "agents",
      "state": "connected",
      "title": "Agents",
      "agents": [
        {
          "id": "ag-1",
          "harness": "claude-code",
          "source": "tmux",
          "state": "working"
        }
      ]
    }
    """.utf8)
}

@Suite("AbacusConfiguration, Transport, and AbacusClient")
struct AbacusClientTests {
    @Test("Default binary path is explicit and absolute")
    func defaultBinaryPathIsAbsolute() {
        let config = AbacusConfiguration()
        #expect(!config.binaryPath.isEmpty)
        #expect((config.binaryPath as NSString).isAbsolutePath)
    }

    @Test("Configuration rejects empty, relative, missing, and non-executable paths")
    func configurationValidationErrors() throws {
        #expect(throws: ConfigurationError.emptyPath) {
            try AbacusConfiguration(binaryPath: "").validate()
        }

        #expect(throws: ConfigurationError.relativePath("bin/abacus")) {
            try AbacusConfiguration(binaryPath: "bin/abacus").validate()
        }

        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("abacus-config-test-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let missingPath = tempDir.appendingPathComponent("missing-abacus").path
        #expect(throws: ConfigurationError.binaryNotFound(missingPath)) {
            try AbacusConfiguration(binaryPath: missingPath).validate()
        }

        let nonExecURL = tempDir.appendingPathComponent("nonexec-abacus")
        try Data("#!/bin/sh\nexit 0\n".utf8).write(to: nonExecURL)
        try FileManager.default.setAttributes([.posixPermissions: 0o644], ofItemAtPath: nonExecURL.path)
        #expect(throws: ConfigurationError.binaryNotExecutable(nonExecURL.path)) {
            try AbacusConfiguration(binaryPath: nonExecURL.path).validate()
        }

        let execURL = tempDir.appendingPathComponent("exec-abacus")
        try Data("#!/bin/sh\nexit 0\n".utf8).write(to: execURL)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: execURL.path)
        let valid = try AbacusConfiguration.validated(binaryPath: execURL.path)
        #expect(valid.binaryPath == execURL.path)
    }

    @Test("Encodes JSON-RPC request framing with initialize and tasks.since params")
    func jsonRPCRequestFraming() throws {
        let initReq = JSONRPCRequest(
            id: .int(1),
            method: "initialize",
            params: InitializeParams()
        )
        let initData = try JSONEncoder().encode(initReq)
        let initObj = try JSONDecoder().decode([String: JSONValue].self, from: initData)
        #expect(initObj["jsonrpc"] == .string("2.0"))
        #expect(initObj["id"] == .int(1))
        #expect(initObj["method"] == .string("initialize"))
        #expect(initObj["params"] == .object([
            "protocol_version": .int(1),
            "client": .object([
                "name": .string("AbacusApp"),
                "version": .string("0.1.0")
            ])
        ]))

        let sinceReq = JSONRPCRequest(
            id: .int(2),
            method: "tasks.since",
            params: TasksSinceParams(fingerprint: "fp-42")
        )
        let sinceData = try JSONEncoder().encode(sinceReq)
        let sinceObj = try JSONDecoder().decode([String: JSONValue].self, from: sinceData)
        #expect(sinceObj["method"] == .string("tasks.since"))
        #expect(sinceObj["params"] == .object(["fingerprint": .string("fp-42")]))
    }

    @Test("AbacusClient enforces initialize before any read method")
    func initializePrecedesReads() async throws {
        let transport = MockAbacusTransport()
        await transport.registerRaw(method: "initialize") { _ in
            TestFixtures.initializeJSON
        }
        await transport.registerRaw(method: "agents") { _ in
            TestFixtures.agentsJSON
        }
        await transport.registerRaw(method: "tasks.since") { _ in
            Data("""
            {
              "schema_version": 1,
              "kind": "full",
              "fingerprint": "fp-1",
              "total": 0,
              "rows": []
            }
            """.utf8)
        }

        let client = AbacusClient(transport: transport)
        let agents = try await client.fetchAgents()
        #expect(agents.state == "connected")
        _ = try await client.fetchTasksSince()

        let calls = await transport.calls
        #expect(calls.map(\.method) == ["initialize", "agents", "tasks.since"])
        #expect(calls[0].paramsJSON == .object([
            "protocol_version": .int(1),
            "client": .object([
                "name": .string("AbacusApp"),
                "version": .string("0.1.0")
            ])
        ]))
    }

    @Test("AbacusClient does not send read methods when initialize fails")
    func failedInitializeBlocksReads() async {
        let transport = MockAbacusTransport()
        await transport.registerRaw(method: "initialize") { _ in
            throw TransportError.rpcError(JSONRPCError(code: -32600, message: "Bad initialize"))
        }
        await transport.registerRaw(method: "agents") { _ in
            TestFixtures.agentsJSON
        }

        let client = AbacusClient(transport: transport)
        await #expect(throws: TransportError.self) {
            _ = try await client.fetchAgents()
        }

        let calls = await transport.calls
        #expect(calls.map(\.method) == ["initialize"])
        #expect(await client.isInitialized == false)
    }

    @Test("AbacusClient tracks fingerprint and applies full replacement and delta upsert/removal")
    func tasksSinceFullAndDeltaMerge() async throws {
        let transport = MockAbacusTransport()
        await transport.registerRaw(method: "initialize") { _ in
            TestFixtures.initializeJSON
        }

        actor SequenceState {
            var step = 0
            func nextStep() -> Int {
                step += 1
                return step
            }
        }
        let seq = SequenceState()

        await transport.registerRaw(method: "tasks.since") { params in
            let current = await seq.nextStep()
            switch current {
            case 1:
                #expect(params == nil)
                return Data("""
                {
                  "schema_version": 1,
                  "kind": "full",
                  "fingerprint": "fp-1",
                  "total": 2,
                  "rows": [
                    { "id": "t-1", "title": "One", "status": "open", "priority": 1 },
                    { "id": "t-2", "title": "Two", "status": "open", "priority": 2 }
                  ]
                }
                """.utf8)
            case 2:
                #expect(params == .object(["fingerprint": .string("fp-1")]))
                return Data("""
                {
                  "schema_version": 1,
                  "kind": "delta",
                  "fingerprint": "fp-2",
                  "total": 2,
                  "removed": ["t-1"],
                  "rows": [
                    { "id": "t-2", "title": "Two Updated", "status": "in_progress", "priority": 1 },
                    { "id": "t-3", "title": "Three", "status": "open", "priority": 0 }
                  ]
                }
                """.utf8)
            default:
                #expect(params == .object(["fingerprint": .string("fp-2")]))
                return Data("""
                {
                  "schema_version": 1,
                  "kind": "full",
                  "fingerprint": "fp-3",
                  "total": 1,
                  "rows": [
                    { "id": "t-4", "title": "Reset", "status": "open", "priority": 2 }
                  ]
                }
                """.utf8)
            }
        }

        let client = AbacusClient(transport: transport)

        _ = try await client.fetchTasksSince()
        #expect(await client.lastFingerprint == "fp-1")
        #expect(await client.tasks.map(\.id) == ["t-1", "t-2"])

        _ = try await client.fetchTasksSince()
        #expect(await client.lastFingerprint == "fp-2")
        let merged = await client.tasks
        #expect(merged.map(\.id) == ["t-2", "t-3"])
        #expect(merged.first?.title == "Two Updated")
        #expect(merged.first?.status == "in_progress")

        _ = try await client.fetchTasksSince()
        #expect(await client.lastFingerprint == "fp-3")
        #expect(await client.tasks.map(\.id) == ["t-4"])

        await client.disconnect()
        #expect(await transport.shutdownCount == 1)
        #expect(await client.isInitialized == false)
        #expect(await client.lastFingerprint == nil)
    }

    @Test("ProcessStdioTransport reports missing or non-executable binary clearly")
    func missingBinaryReportsConfigurationError() async {
        let missingPath = "/tmp/definitely-missing-abacus-\(UUID().uuidString)"
        let transport = ProcessStdioTransport(configuration: AbacusConfiguration(binaryPath: missingPath))

        await #expect(throws: TransportError.configuration(.binaryNotFound(missingPath))) {
            let _: ServeInitializeResponse = try await transport.send(
                method: "initialize",
                params: InitializeParams()
            )
        }
    }

    @Test("ProcessStdioTransport correlates out-of-order responses, ignores notifications/blanks, and shuts down cleanly")
    func processStdioTransportEndToEnd() async throws {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("abacus-stdio-test-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let markerURL = tempDir.appendingPathComponent("shutdown-seen.txt")
        let argsURL = tempDir.appendingPathComponent("args.txt")
        let scriptURL = tempDir.appendingPathComponent("mock-abacus")

        let script = """
        #!/usr/bin/env python3
        import json, sys, pathlib

        pathlib.Path(\(String(reflecting: argsURL.path))).write_text(" ".join(sys.argv[1:]))

        pending = []
        for raw in sys.stdin:
            line = raw.strip()
            if not line:
                continue
            req = json.loads(line)
            method = req.get("method")
            req_id = req.get("id")
            if method == "initialize":
                sys.stdout.write("\\n")
                sys.stdout.write(json.dumps({"jsonrpc": "2.0", "method": "tasks.changed", "params": {"topic": "tasks"}}) + "\\n")
                resp = {
                    "jsonrpc": "2.0",
                    "id": req_id,
                    "result": {
                        "abacus_version": "0.9.1",
                        "protocol_version": 1,
                        "schema_version": 1,
                        "capabilities": {
                            "limits": {
                                "default_deadline_ms": 30000,
                                "max_deadline_ms": 600000,
                                "max_depth": 32,
                                "max_in_flight": 8,
                                "max_plans": 64,
                                "max_queued": 32,
                                "max_request_bytes": 1048576,
                                "max_response_bytes": 16777216,
                                "plan_ttl_seconds": 600
                            }
                        }
                    }
                }
                sys.stdout.write(json.dumps(resp) + "\\n")
                sys.stdout.flush()
            elif method == "agents":
                pending.append(("agents", req_id))
            elif method == "tasks.since":
                resp_tasks = {
                    "jsonrpc": "2.0",
                    "id": req_id,
                    "result": {
                        "schema_version": 1,
                        "kind": "full",
                        "fingerprint": "fp-stdio",
                        "total": 0,
                        "rows": []
                    }
                }
                sys.stdout.write(json.dumps(resp_tasks) + "\\n")
                for _, held_id in pending:
                    resp_agents = {
                        "jsonrpc": "2.0",
                        "id": held_id,
                        "result": {
                            "schema_version": 1,
                            "domain": "agents",
                            "state": "not-connected",
                            "title": "Agents",
                            "agents": []
                        }
                    }
                    sys.stdout.write(json.dumps(resp_agents) + "\\n")
                pending.clear()
                sys.stdout.flush()
            elif method == "shutdown":
                pathlib.Path(\(String(reflecting: markerURL.path))).write_text("ok")
                sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req_id, "result": {}}) + "\\n")
                sys.stdout.flush()
                break
        """
        try Data(script.utf8).write(to: scriptURL)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: scriptURL.path)

        let transport = ProcessStdioTransport(configuration: AbacusConfiguration(binaryPath: scriptURL.path))
        let client = AbacusClient(transport: transport)

        let initResp = try await client.initialize()
        #expect(initResp.abacusVersion == "0.9.1")

        // Issue agents first (held by mock) and tasks.since second (replied first) to verify out-of-order id correlation.
        async let agentsCall = client.fetchAgents()
        try await Task.sleep(nanoseconds: 50_000_000)
        async let tasksCall = client.fetchTasksSince()

        let (agentsResp, tasksResp) = try await (agentsCall, tasksCall)
        #expect(agentsResp.state == "not-connected")
        #expect(tasksResp.fingerprint == "fp-stdio")

        let recordedArgs = try String(contentsOf: argsURL, encoding: .utf8)
        #expect(recordedArgs == "serve --stdio --demo")

        await client.disconnect()
        let shutdownMarker = try String(contentsOf: markerURL, encoding: .utf8)
        #expect(shutdownMarker == "ok")
    }

    @Test("ProcessStdioTransport surfaces stderr when child exits with EOF")
    func processStdioTransportSurfacesStderrOnEOF() async throws {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("abacus-eof-test-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let scriptURL = tempDir.appendingPathComponent("failing-abacus")
        let script = """
        #!/bin/sh
        echo "fatal: demo database locked" >&2
        exit 2
        """
        try Data(script.utf8).write(to: scriptURL)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: scriptURL.path)

        let transport = ProcessStdioTransport(configuration: AbacusConfiguration(binaryPath: scriptURL.path))
        do {
            let _: ServeInitializeResponse = try await transport.send(
                method: "initialize",
                params: InitializeParams()
            )
            Issue.record("Expected TransportError.eof")
        } catch let error as TransportError {
            guard case .eof(_, let stderr) = error else {
                Issue.record("Expected TransportError.eof, got \(error)")
                return
            }
            #expect(stderr.contains("demo database locked"))
        }
    }

    @Test("Live abacus serve --stdio --demo handshake, tasks.since full/delta, agents, and shutdown")
    func liveDemoHandshakeEndToEnd() async throws {
        let configuration = try AbacusConfiguration.validated()
        let client = AbacusClient(configuration: configuration)

        let initResp = try await client.initialize()
        #expect(initResp.protocolVersion == 1)
        #expect(initResp.schemaVersion == 1)
        #expect(initResp.demo == true)

        let fullTasks = try await client.fetchTasksSince()
        #expect(fullTasks.kind == .full)
        #expect(fullTasks.schemaVersion == 1)
        #expect(!fullTasks.fingerprint.isEmpty)
        #expect(fullTasks.total == (fullTasks.rows?.count ?? 0))
        #expect(await client.lastFingerprint == fullTasks.fingerprint)

        let deltaTasks = try await client.fetchTasksSince()
        #expect(deltaTasks.kind == .delta)
        #expect(deltaTasks.schemaVersion == 1)
        #expect(!deltaTasks.fingerprint.isEmpty)
        #expect(await client.lastFingerprint == deltaTasks.fingerprint)

        let agentsResp = try await client.fetchAgents()
        #expect(agentsResp.schemaVersion == 1)
        #expect(agentsResp.domain == "agents")
        #expect(!agentsResp.state.isEmpty)

        await client.disconnect()
        #expect(await client.isInitialized == false)
        #expect(await client.initializeResponse == nil)
        #expect(await client.lastFingerprint == nil)
    }
}
