import Foundation
import Testing
@testable import AbacusKit

private final class GitHubPerfStubRegistry: @unchecked Sendable {
    typealias Handler = @Sendable (URLRequest) throws -> (HTTPURLResponse, Data)

    static let shared = GitHubPerfStubRegistry()
    private let lock = NSLock()
    private var handlers: [String: Handler] = [:]

    func register(id: String, handler: @escaping Handler) { lock.withLock { handlers[id] = handler } }
    func unregister(id: String) { lock.withLock { _ = handlers.removeValue(forKey: id) } }
    func handler(for id: String) -> Handler? { lock.withLock { handlers[id] } }
}

private final class GitHubPerfStubURLProtocol: URLProtocol {
    static let sessionHeader = "X-Abacus-GitHub-Perf-Stub"

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let sessionID = request.value(forHTTPHeaderField: Self.sessionHeader),
              let handler = GitHubPerfStubRegistry.shared.handler(for: sessionID) else {
            client?.urlProtocol(self, didFailWithError: URLError(.unsupportedURL))
            return
        }
        var captured = request
        if captured.httpBody == nil, let stream = captured.httpBodyStream {
            stream.open()
            defer { stream.close() }
            var data = Data()
            var buf = [UInt8](repeating: 0, count: 4096)
            while stream.hasBytesAvailable {
                let n = stream.read(&buf, maxLength: buf.count)
                if n <= 0 { break }
                data.append(buf, count: n)
            }
            captured.httpBody = data
        }
        do {
            let (resp, data) = try handler(captured)
            client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
            if !data.isEmpty { client?.urlProtocol(self, didLoad: data) }
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}
}

private final class LockedCallCount: @unchecked Sendable {
    private let lock = NSLock()
    private var value = 0
    @discardableResult func increment() -> Int { lock.withLock { value += 1; return value } }
    var count: Int { lock.withLock { value } }
}

@Suite struct GitHubRESTClientPerfTests {
    private func makeStubClient(
        handler: @escaping GitHubPerfStubRegistry.Handler
    ) -> (client: GitHubRESTClient, cleanup: () -> Void) {
        let id = UUID().uuidString
        GitHubPerfStubRegistry.shared.register(id: id, handler: handler)
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [GitHubPerfStubURLProtocol.self]
        config.httpAdditionalHeaders = [GitHubPerfStubURLProtocol.sessionHeader: id]
        let session = URLSession(configuration: config)
        let client = GitHubRESTClient(
            session: session,
            baseURL: URL(string: "https://api.github.test")!,
            now: { Date(timeIntervalSince1970: 1_798_610_400) }
        )
        return (client, {
            session.invalidateAndCancel()
            GitHubPerfStubRegistry.shared.unregister(id: id)
        })
    }

    @Test func decoded304CacheReusesMappedItemsWithoutRedecoding() async throws {
        let calls = LockedCallCount()
        let issueJSON = Data("""
        [{"number":42,"title":"Ship iOS cache","body":"blocked by #10","state":"open","labels":[{"name":"p1"},{"name":"wip"}]}]
        """.utf8)
        let (client, cleanup) = makeStubClient { req in
            let n = calls.increment()
            let url = req.url!
            if n == 1 {
                let resp = HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: ["ETag": "\"v1\""])!
                return (resp, issueJSON)
            }
            #expect(req.value(forHTTPHeaderField: "If-None-Match") == "\"v1\"")
            let resp = HTTPURLResponse(url: url, statusCode: 304, httpVersion: "HTTP/1.1", headerFields: ["ETag": "\"v1\""])!
            return (resp, Data())
        }
        defer { cleanup() }

        let first = try await client.fetchIssueSnapshot(owner: "octo", repo: "demo")
        let second = try await client.fetchIssueSnapshot(owner: "octo", repo: "demo")
        #expect(first.items == second.items)
        #expect(second.items.first?.id == "#42")
        #expect(second.items.first?.status == .inProgress)
        #expect(second.items.first?.dependsOn == ["#10"])
        let stats = await client.cacheStats()
        #expect(stats.misses == 1 && stats.hits == 1)
    }

    @Test func organizationOwnerKindIsCachedAcrossProjectFetches() async throws {
        let gqlCalls = LockedCallCount()
        let orgPayload = Data("""
        {"data":{"organization":{"projectV2":{"title":"Roadmap","field":{"options":[{"id":"1","name":"Todo"}]},"items":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[{"id":"PVTI_1","isArchived":false,"updatedAt":"2026-12-30T05:00:00Z","fieldValues":{"nodes":[{"name":"Todo","field":{"name":"Status"}}]},"content":{"__typename":"Issue","number":7,"title":"Org item","body":"","state":"OPEN","createdAt":"2026-12-30T04:00:00Z","updatedAt":"2026-12-30T05:00:00Z","comments":{"totalCount":0},"repository":{"nameWithOwner":"acme/app"},"assignees":{"nodes":[]},"labels":{"nodes":[]}}}]}}}}}
        """.utf8)
        let notFoundUser = Data("""
        {"data":{"user":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve to a User"}]}
        """.utf8)

        let (client, cleanup) = makeStubClient { req in
            gqlCalls.increment()
            let bodyStr = String(decoding: req.httpBody ?? Data(), as: UTF8.self)
            let url = req.url!
            let resp = HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: nil)!
            if bodyStr.contains("organization(login:") {
                return (resp, orgPayload)
            }
            return (resp, notFoundUser)
        }
        defer { cleanup() }

        // First fetch tries user -> NOT_FOUND -> organization (2 GraphQL requests).
        let snap1 = try await client.fetchProjectSnapshot(owner: "acme", projectNumber: 1, token: "ghp_test")
        #expect(snap1.items.count == 1)
        #expect(gqlCalls.count == 2)

        // Second fetch hits cached `organization` ownerKind directly (only 1 GraphQL request!).
        let snap2 = try await client.fetchProjectSnapshot(owner: "acme", projectNumber: 1, token: "ghp_test")
        #expect(snap2.items.count == 1)
        #expect(gqlCalls.count == 3)

        // invalidateCache clears ownerKindCache too (next fetch probes user -> org again: +2 requests).
        await client.invalidateCache()
        _ = try await client.fetchProjectSnapshot(owner: "acme", projectNumber: 1, token: "ghp_test")
        #expect(gqlCalls.count == 5)
    }

    @Test func singlePassStatusMappingDepsPrefilterAndSegmentValidationMatchExactly() {
        // Status precedence: closed > blocked > inProgress > deferred > open.
        #expect(GitHubRESTClient.mapStatusFromREST(state: "closed", labels: ["blocked", "wip"]) == .closed)
        #expect(GitHubRESTClient.mapStatusFromREST(state: "open", labels: ["backlog", "wip", "blocked"]) == .blocked)
        #expect(GitHubRESTClient.mapStatusFromREST(state: "open", labels: ["backlog", "wip"]) == .inProgress)
        #expect(GitHubRESTClient.mapStatusFromREST(state: "open", labels: ["backlog"]) == .deferred)
        #expect(GitHubRESTClient.mapStatusFromREST(state: "open", labels: ["enhancement"]) == .open)

        // Fast-path skips bodies without `#`; regex parses and deduplicates valid refs.
        #expect(GitHubRESTClient.parseDepsFromBody("No hash symbol here, blocked by nothing", defaultRepo: "o/r").isEmpty)
        #expect(GitHubRESTClient.parseDepsFromBody("Depends on #12, blocked by acme/lib#9 and requires #12", defaultRepo: "o/r") == ["o/r#12", "acme/lib#9"])

        // Zero-regex segment validation boundaries.
        #expect(GitHubRepoRef.isValidSegment(String(repeating: "a", count: 100)))
        #expect(!GitHubRepoRef.isValidSegment(String(repeating: "a", count: 101)))
        #expect(!GitHubRepoRef.isValidSegment(""))
        #expect(!GitHubRepoRef.isValidSegment(".."))
        #expect(!GitHubRepoRef.isValidSegment("a..b"))
        #expect(!GitHubRepoRef.isValidSegment("repo\n"))
        #expect(!GitHubRepoRef.isValidSegment("café"))
    }
}
