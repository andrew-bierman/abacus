import Foundation
import Testing
@testable import AbacusKit

private final class MockRemoteTransport: RemoteHostHTTPTransport, @unchecked Sendable {
    typealias Handler = @Sendable (URLRequest) async throws -> RemoteHostHTTPResponse

    private let lock = NSLock()
    private var recorded: [URLRequest] = []
    private let handler: Handler

    init(handler: @escaping Handler) {
        self.handler = handler
    }

    func send(_ request: URLRequest) async throws -> RemoteHostHTTPResponse {
        lock.withLock { recorded.append(request) }
        return try await handler(request)
    }

    var requests: [URLRequest] {
        lock.withLock { recorded }
    }
}

@Suite struct RemoteHostProbeClientTests {
    private static let sampleCardJSON = """
    {
      "schema": "abacus.card.v1",
      "id": "docker-fleet",
      "title": "Docker Fleet",
      "collected_at": "2026-12-29T18:00:00Z",
      "blocks": [
        { "type": "badge", "label": "Healthy", "tone": "ok" }
      ]
    }
    """

    private static let sampleDeckJSON = """
    [
      {
        "schema": "abacus.card.v1",
        "id": "card-1",
        "title": "Card One",
        "collected_at": "2026-12-29T18:00:00Z",
        "blocks": [{ "type": "stat", "label": "CPU", "value": "12%" }]
      },
      {
        "schema": "abacus.card.v1",
        "id": "card-2",
        "title": "Card Two",
        "host": "explicit-host",
        "collected_at": "2026-12-29T18:00:00Z",
        "blocks": [{ "type": "badge", "label": "Online", "tone": "ok" }]
      }
    ]
    """

    private static let sampleQuotaJSON = """
    {
      "schema": "abacus.quota.v1",
      "collected_at": "2026-12-29T18:00:00Z",
      "host": "macmini",
      "entries": [
        {
          "provider": "claude",
          "active": true,
          "windows": [
            { "name": "5h", "used_pct": 96.4 },
            { "name": "7d", "remaining_pct": 62.0 }
          ]
        }
      ]
    }
    """

    private static let sampleSpendJSON = """
    {
      "schema": "abacus.spend.v1",
      "collected_at": "2026-12-29T18:00:00Z",
      "host": "macmini",
      "totals": {
        "period": "today",
        "cost_usd": 18.75,
        "burn_rate_usd_per_hour": 2.5
      },
      "entries": [
        {
          "provider": "claude",
          "period": "today",
          "cost_usd": 18.75
        }
      ]
    }
    """

    private static let sampleTasksJSON = """
    {
      "schema": "abacus.tasks.v1",
      "collected_at": "2026-12-29T18:00:00Z",
      "host": "macmini",
      "entries": [
        { "id": "ab-101", "title": "Wire remote probe client", "status": "in_progress", "assignee": "claude" },
        { "id": "ab-102", "title": "Waiting for secret rotation", "status": "blocked" },
        { "id": "ab-103", "title": "Already shipped", "status": "closed" }
      ]
    }
    """

    @Test func attachesBearerTokenAndCachesETagOn304NotModified() async throws {
        let host = SyncedHost(id: "macmini", name: "macmini", url: "https://macmini.demo.ts.net:7337")
        let transport = MockRemoteTransport { req in
            let auth = req.value(forHTTPHeaderField: "Authorization")
            guard auth == "Bearer secret-token-123" else {
                return RemoteHostHTTPResponse(statusCode: 401, body: Data(#"{"error":"unauthorized"}"#.utf8))
            }
            if req.value(forHTTPHeaderField: "If-None-Match") == "\"etag-v1\"" {
                return RemoteHostHTTPResponse(statusCode: 304, headers: ["ETag": "\"etag-v1\""], body: Data())
            }
            return RemoteHostHTTPResponse(
                statusCode: 200,
                headers: ["ETag": "\"etag-v1\""],
                body: Data(Self.sampleCardJSON.utf8)
            )
        }

        let client = RemoteHostProbeClient(transport: transport)
        let first = try await client.fetchCards(host: host, bearerToken: "secret-token-123")
        #expect(first.count == 1)
        #expect(first[0].id == "docker-fleet")
        #expect(first[0].host == "macmini") // defaulted from host.name when omitted

        let second = try await client.fetchCards(host: host, bearerToken: "secret-token-123")
        #expect(second == first)

        let stats = await client.cacheStats()
        #expect(stats.misses == 1)
        #expect(stats.hits == 1)
        #expect(stats.entryCount == 1)

        #expect(transport.requests.count == 2)
        #expect(transport.requests[0].value(forHTTPHeaderField: "If-None-Match") == nil)
        #expect(transport.requests[1].value(forHTTPHeaderField: "If-None-Match") == "\"etag-v1\"")

        // Rejects unauthorized requests cleanly.
        await #expect(throws: RemoteHostProbeError.unauthorized(host: "macmini")) {
            _ = try await client.fetchCards(host: host, bearerToken: "wrong-token")
        }
    }

    @Test func decodesSingleCardAndDeckArrayPayloadsAndEnforcesCacheLRU() async throws {
        let single = try ProbeCardsDecoder.decodeDeck(from: Data(Self.sampleCardJSON.utf8))
        #expect(single.count == 1)

        let deck = try ProbeCardsDecoder.decodeDeck(from: Data(Self.sampleDeckJSON.utf8))
        #expect(deck.map(\.id) == ["card-1", "card-2"])

        let transport = MockRemoteTransport { req in
            let path = req.url?.path ?? ""
            return RemoteHostHTTPResponse(
                statusCode: 200,
                headers: ["ETag": "\"\(path)\""],
                body: Data(Self.sampleCardJSON.utf8)
            )
        }
        let client = RemoteHostProbeClient(transport: transport, maxCacheEntries: 2)
        for idx in 1...3 {
            let h = SyncedHost(id: "h\(idx)", name: "host-\(idx)", url: "https://h\(idx).ts.net")
            _ = try await client.fetchCards(host: h)
        }
        let stats = await client.cacheStats()
        #expect(stats.entryCount == 2)
        #expect(stats.misses == 3)

        await client.invalidateCache(hostID: "h2")
        let afterInvalidate = await client.cacheStats()
        #expect(afterInvalidate.entryCount == 1)
    }

    @Test func rejectsUnsafeHostURLsAndOversizedResponses() async {
        let transport = MockRemoteTransport { _ in
            RemoteHostHTTPResponse(
                statusCode: 200,
                body: Data(repeating: UInt8(ascii: "a"), count: ProbeCardLimits.maxPayloadBytes + 1)
            )
        }
        let client = RemoteHostProbeClient(transport: transport)

        let credsHost = SyncedHost(id: "bad", name: "bad", url: "https://user:pass@evil.example.com")
        await #expect(throws: RemoteHostProbeError.unsafeURL("https://user:pass@evil.example.com")) {
            _ = try await client.checkHealth(host: credsHost)
        }

        let fileHost = SyncedHost(id: "file", name: "file", url: "file:///etc/passwd")
        await #expect(throws: RemoteHostProbeError.unsafeURL("file:///etc/passwd")) {
            _ = try await client.checkHealth(host: fileHost)
        }

        let hugeHost = SyncedHost(id: "huge", name: "huge", url: "https://huge.ts.net")
        await #expect(throws: RemoteHostProbeError.responseTooLarge(
            host: "huge",
            bytes: ProbeCardLimits.maxPayloadBytes + 1,
            limit: ProbeCardLimits.maxPayloadBytes
        )) {
            _ = try await client.fetchCards(host: hugeHost)
        }
    }

    @Test func pollsFleetConcurrentlyWithHostConfigSyncStoreAndMergesFactorySnapshot() async throws {
        let kvs = InMemoryKeyValueBacking()
        let secrets = InMemorySecretBacking()
        let bookmarks = InMemoryBookmarkBacking()
        let syncStore = HostConfigSyncStore(kvs: kvs, secrets: secrets, bookmarks: bookmarks)

        try syncStore.addHost(name: "macmini", url: "https://macmini.demo.ts.net:7337", bearerToken: "tok-mac")
        try syncStore.addHost(name: "nucbox", url: "https://nucbox.demo.ts.net:7337", bearerToken: "tok-nuc")

        let transport = MockRemoteTransport { req in
            let host = req.url?.host ?? ""
            let path = req.url?.path ?? ""
            if host.hasPrefix("nucbox") {
                throw URLError(.cannotConnectToHost)
            }
            guard req.value(forHTTPHeaderField: "Authorization") == "Bearer tok-mac" else {
                return RemoteHostHTTPResponse(statusCode: 401)
            }
            switch path {
            case "/healthz":
                return RemoteHostHTTPResponse(statusCode: 200, body: Data(#"{"ok":true}"#.utf8))
            case "/v1/cards":
                return RemoteHostHTTPResponse(statusCode: 200, headers: ["ETag": "\"c1\""], body: Data(Self.sampleDeckJSON.utf8))
            case "/v1/quota":
                return RemoteHostHTTPResponse(statusCode: 200, headers: ["ETag": "\"q1\""], body: Data(Self.sampleQuotaJSON.utf8))
            case "/v1/spend":
                return RemoteHostHTTPResponse(statusCode: 200, headers: ["ETag": "\"s1\""], body: Data(Self.sampleSpendJSON.utf8))
            case "/v1/tasks":
                return RemoteHostHTTPResponse(statusCode: 200, headers: ["ETag": "\"t1\""], body: Data(Self.sampleTasksJSON.utf8))
            default:
                return RemoteHostHTTPResponse(statusCode: 404)
            }
        }

        let fixedNow = Date(timeIntervalSince1970: 1_798_567_200) // 2026-12-29T18:00:00Z
        let client = RemoteHostProbeClient(transport: transport, now: { fixedNow })

        let macHost = try #require(syncStore.currentConfig().hosts.first { $0.name == "macmini" })
        #expect(try await client.checkHealth(host: macHost, bearerToken: "tok-mac") == true)

        let fleet = await client.pollFleet(using: syncStore)
        #expect(fleet.hosts.count == 2)
        #expect(fleet.offlineHosts == ["nucbox"])
        #expect(fleet.cards.count == 2)
        #expect(fleet.cards[0].host == "macmini")
        #expect(fleet.cards[1].host == "explicit-host")

        let macResult = try #require(fleet.hosts.first { $0.host.name == "macmini" })
        #expect(macResult.reachable == true)
        #expect(macResult.quota?.compactSummary() == "5h 96% 7d 38%")
        #expect(macResult.spend?.compactSummary() == "$18.75 ($2.50/h)")
        #expect(macResult.tasks?.entries.count == 3)

        let merged = FactorySnapshot.mergeRemote(local: FactorySnapshot.build(queues: nil, agents: nil), fleet: fleet)
        #expect(merged.hostCount == 2)
        #expect(merged.offlineHosts == ["nucbox"])
        #expect(merged.lanes.first?.host == "nucbox")
        #expect(merged.lanes.first?.offline == true)

        let macLane = try #require(merged.lanes.first { $0.host == "macmini" })
        #expect(macLane.offline == false)
        #expect(macLane.quotaSummary == "5h 96% 7d 38%")
        #expect(macLane.spendSummary == "$18.75 ($2.50/h)")
        #expect(macLane.activeCount == 1)
        #expect(macLane.blockedCount == 1)
        #expect(macLane.items.map(\.id) == ["ab-101", "ab-102"])

        // Attention includes unreachable host, blocked remote task, and 95%+ remote quota.
        #expect(merged.attention.map(\.kind) == ["unreachable", "blocked", "quota"])
        #expect(merged.needsYouCount == 3)
    }

    @Test func rfc3339ParserHandlesWholeFractionalAndOffsetTimestamps() {
        #expect(ProbeRFC3339.parse("2026-12-29T18:00:00Z") != nil)
        #expect(ProbeRFC3339.parse("2026-12-29T18:00:00.123456Z") != nil)
        #expect(ProbeRFC3339.parse("2026-12-29T13:00:00-05:00") != nil)
        #expect(ProbeRFC3339.parse("2026-12-29t18:00:00z") != nil)
        #expect(ProbeRFC3339.parse("not-a-timestamp") == nil)
    }
}
