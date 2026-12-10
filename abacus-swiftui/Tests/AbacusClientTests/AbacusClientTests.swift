import Foundation
import Testing
@testable import AbacusClient

@Suite("AbacusConfiguration and Schema v1 Models")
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

    @Test("Decodes serve-initialize, serve-tasks-since, agents, and serve-error with additive fields ignored")
    func decodesSchemaV1ModelsWithAdditiveFields() throws {
        let decoder = JSONDecoder()

        let initJSON = Data("""
        {
          "abacus_version": "1.2.3",
          "protocol_version": 1,
          "schema_version": 1,
          "future_top_level": "ignored",
          "capabilities": {
            "methods": ["tasks/since"],
            "notifications": ["tasks/changed"],
            "topics": ["tasks"],
            "limits": {
              "default_deadline_ms": 5000,
              "max_deadline_ms": 30000,
              "max_depth": 8,
              "max_in_flight": 4,
              "max_plans": 16,
              "max_queued": 32,
              "max_request_bytes": 65536,
              "max_response_bytes": 1048576,
              "plan_ttl_seconds": 300,
              "additive_limit": 99
            }
          }
        }
        """.utf8)
        let initResp = try decoder.decode(ServeInitializeResponse.self, from: initJSON)
        #expect(initResp.abacusVersion == "1.2.3")
        #expect(initResp.capabilities.limits.maxPlans == 16)

        let tasksJSON = Data("""
        {
          "schema_version": 1,
          "kind": "full",
          "fingerprint": "fp-1",
          "total": 1,
          "removed": [],
          "rows": [
            {
              "id": "ab-1",
              "title": "Sample task",
              "status": "open",
              "priority": 1,
              "unknown_row_field": true
            }
          ]
        }
        """.utf8)
        let tasksResp = try decoder.decode(ServeTasksSinceResponse.self, from: tasksJSON)
        #expect(tasksResp.kind == .full)
        #expect(tasksResp.rows?.first?.id == "ab-1")

        let agentsJSON = Data("""
        {
          "schema_version": 1,
          "domain": "local",
          "state": "ready",
          "title": "Agents",
          "agents": [
            {
              "id": "agent-1",
              "harness": "claude",
              "source": "tmux",
              "state": "working",
              "unknown_agent_field": 42
            }
          ]
        }
        """.utf8)
        let agentsResp = try decoder.decode(AgentsResponse.self, from: agentsJSON)
        #expect(agentsResp.agents?.first?.id == "agent-1")

        let errorJSON = Data("""
        {
          "schema_version": 1,
          "code": "PLAN_EXPIRED",
          "message": "Plan expired",
          "retryable": false,
          "extra_field": "ignored"
        }
        """.utf8)
        let errData = try decoder.decode(ServeErrorData.self, from: errorJSON)
        #expect(errData.code == "PLAN_EXPIRED")
        #expect(errData.retryable == false)
    }

    @Test("Encodes JSONRPCRequest and decodes JSONRPCResponse")
    func jsonRPCRoundTrip() throws {
        let req = JSONRPCRequest(
            id: .int(1),
            method: "initialize",
            params: ["client": "AbacusSwiftUI"]
        )
        let encoded = try JSONEncoder().encode(req)
        let encodedObject = try JSONDecoder().decode([String: JSONValue].self, from: encoded)
        #expect(encodedObject["jsonrpc"] == .string("2.0"))
        #expect(encodedObject["method"] == .string("initialize"))

        let respJSON = Data("""
        {
          "jsonrpc": "2.0",
          "id": "req-1",
          "error": {
            "code": -32000,
            "message": "Server error",
            "data": {
              "schema_version": 1,
              "code": "UNAVAILABLE",
              "message": "Unavailable"
            }
          }
        }
        """.utf8)
        let resp = try JSONDecoder().decode(JSONRPCResponse<JSONValue>.self, from: respJSON)
        #expect(resp.id == .string("req-1"))
        #expect(resp.error?.decodeServeErrorData()?.code == "UNAVAILABLE")
    }
}
