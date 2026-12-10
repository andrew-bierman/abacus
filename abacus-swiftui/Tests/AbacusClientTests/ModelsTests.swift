import Foundation
import Testing
@testable import AbacusClient

@Suite("Schema v1 Models Decoding")
struct ModelsTests {
    private let decoder = JSONDecoder()

    @Test("Decodes serve-initialize payload with contract, limits, and additive fields")
    func decodesServeInitialize() throws {
        let json = Data("""
        {
          "abacus_version": "0.9.1",
          "protocol_version": 1,
          "schema_version": 1,
          "demo": true,
          "future_banner": "ignored",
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
              "plan_ttl_seconds": 600,
              "extra_limit": true
            }
          },
          "contract": {
            "capabilities": ["bulk", "demo", "serve"],
            "error_codes": 2,
            "plan_digest": true,
            "schema_version": 1,
            "serve": true,
            "extra_contract_field": 123
          }
        }
        """.utf8)

        let response = try decoder.decode(ServeInitializeResponse.self, from: json)
        #expect(response.abacusVersion == "0.9.1")
        #expect(response.protocolVersion == 1)
        #expect(response.schemaVersion == 1)
        #expect(response.demo == true)
        #expect(response.capabilities.methods == ["initialize", "tasks.since", "agents", "shutdown"])
        #expect(response.capabilities.limits.maxInFlight == 8)
        #expect(response.contract?.serve == true)
        #expect(response.contract?.planDigest == true)
    }

    @Test("Decodes serve-tasks-since full and delta payloads with optional and additive fields")
    func decodesServeTasksSinceFullAndDelta() throws {
        let fullJSON = Data("""
        {
          "schema_version": 1,
          "kind": "full",
          "fingerprint": "fp-full-1",
          "total": 2,
          "demo": true,
          "tracker": "beads",
          "read_at": "2026-12-10T04:00:00Z",
          "rows": [
            {
              "id": "ab-1",
              "title": "First task",
              "status": "open",
              "priority": 1,
              "type": "task",
              "assignee": "worker-1",
              "labels": ["swiftui", "mac"],
              "ready": true,
              "blocked": false,
              "child_done": 1,
              "child_total": 3,
              "additive_row_field": "ignored"
            },
            {
              "id": "ab-2",
              "title": "Second task",
              "status": "in_progress",
              "priority": 2
            }
          ],
          "additive_top": 42
        }
        """.utf8)

        let full = try decoder.decode(ServeTasksSinceResponse.self, from: fullJSON)
        #expect(full.kind == .full)
        #expect(full.fingerprint == "fp-full-1")
        #expect(full.total == 2)
        #expect(full.tracker == "beads")
        #expect(full.rows?.count == 2)
        #expect(full.rows?[0].labels == ["swiftui", "mac"])
        #expect(full.rows?[0].childDone == 1)
        #expect(full.rows?[1].assignee == nil)

        let deltaJSON = Data("""
        {
          "schema_version": 1,
          "kind": "delta",
          "fingerprint": "fp-delta-2",
          "total": 2,
          "removed": ["ab-1"],
          "rows": [
            {
              "id": "ab-3",
              "title": "Third task",
              "status": "open",
              "priority": 0,
              "held_by": "gc.worker",
              "future_flag": false
            }
          ]
        }
        """.utf8)

        let delta = try decoder.decode(ServeTasksSinceResponse.self, from: deltaJSON)
        #expect(delta.kind == .delta)
        #expect(delta.fingerprint == "fp-delta-2")
        #expect(delta.removed == ["ab-1"])
        #expect(delta.rows?.map(\.id) == ["ab-3"])
        #expect(delta.rows?.first?.heldBy == "gc.worker")
    }

    @Test("Decodes agents connected and not-connected payloads")
    func decodesAgentsConnectedAndNotConnected() throws {
        let connectedJSON = Data("""
        {
          "schema_version": 1,
          "domain": "agents",
          "state": "connected",
          "title": "Agents",
          "demo": true,
          "source": "tmux",
          "summary": "1 active agent",
          "token_rate": 120.5,
          "host": {
            "cpu_percent": 34.2,
            "load": [1.5, 1.2, 1.0],
            "mem_total": 16384,
            "mem_used": 8192
          },
          "rate_limits": [
            {
              "harness": "claude-code",
              "five_hour_pct": 12.5,
              "seven_day_pct": 4.0,
              "stale": false
            }
          ],
          "agents": [
            {
              "id": "ag-1",
              "harness": "claude-code",
              "source": "tmux",
              "state": "working",
              "model": "sonnet",
              "pid": 4242,
              "context_pct": 45.0,
              "git": { "added": 2, "modified": 3 },
              "ports": [{ "port": 8080, "pid": 4242, "command": "node" }],
              "subagents": [{ "name": "research", "state": "done", "tokens": 500 }],
              "term": { "kind": "tmux", "ref": "%1", "command": "claude" },
              "extra_agent_field": "ignored"
            }
          ]
        }
        """.utf8)

        let connected = try decoder.decode(AgentsResponse.self, from: connectedJSON)
        #expect(connected.state == "connected")
        #expect(connected.host?.cpuPercent == 34.2)
        #expect(connected.rateLimits?.first?.harness == "claude-code")
        #expect(connected.agents?.first?.git?.modified == 3)
        #expect(connected.agents?.first?.term?.ref == "%1")

        let notConnectedJSON = Data("""
        {
          "schema_version": 1,
          "domain": "agents",
          "state": "not-connected",
          "title": "Agents",
          "reason": "No local agent runtime detected",
          "how_to_connect": "Run abacus setup",
          "notes": ["Install tmux or start a supported agent"],
          "setup": {
            "action": "abacus setup",
            "domain": "agents",
            "message": "Configure agent discovery",
            "step": "connect-runtime",
            "detail": "Optional detail"
          },
          "agents": []
        }
        """.utf8)

        let notConnected = try decoder.decode(AgentsResponse.self, from: notConnectedJSON)
        #expect(notConnected.state == "not-connected")
        #expect(notConnected.reason == "No local agent runtime detected")
        #expect(notConnected.howToConnect == "Run abacus setup")
        #expect(notConnected.setup?.action == "abacus setup")
        #expect(notConnected.agents?.isEmpty == true)
    }

    @Test("Decodes serve-error payload directly and through JSONRPCError")
    func decodesServeErrorPayload() throws {
        let rpcErrorJSON = Data("""
        {
          "jsonrpc": "2.0",
          "id": 9,
          "error": {
            "code": -32001,
            "message": "Usage error",
            "data": {
              "schema_version": 1,
              "code": "INVALID_FINGERPRINT",
              "message": "Unknown fingerprint",
              "retryable": true,
              "retry_after_ms": 250,
              "demo": false,
              "unknown_outcome": false,
              "additive_error_field": "ignored"
            }
          }
        }
        """.utf8)

        let response = try decoder.decode(JSONRPCResponse<JSONValue>.self, from: rpcErrorJSON)
        #expect(response.id == .int(9))
        let serveError = response.error?.decodeServeErrorData()
        #expect(serveError?.code == "INVALID_FINGERPRINT")
        #expect(serveError?.retryable == true)
        #expect(serveError?.retryAfterMs == 250)
        #expect(serveError?.schemaVersion == 1)
    }
}
