import Foundation
import Testing
@testable import AbacusKit

// MARK: - URLProtocol Stubbing Infrastructure

private struct StubHTTPResponse: Sendable {
    let statusCode: Int
    let headers: [String: String]
    let body: Data

    init(statusCode: Int = 200, headers: [String: String] = [:], body: Data = Data()) {
        self.statusCode = statusCode
        self.headers = headers
        self.body = body
    }

    init(statusCode: Int = 200, headers: [String: String] = [:], json: String) {
        self.init(statusCode: statusCode, headers: headers, body: Data(json.utf8))
    }
}

private struct CapturedRequest: Sendable {
    let url: URL
    let method: String
    let headers: [String: String]
    let body: Data?
}

private final class StubRegistry: @unchecked Sendable {
    static let shared = StubRegistry()
    private let lock = NSLock()
    private var handlers: [String: @Sendable (CapturedRequest) throws -> StubHTTPResponse] = [:]

    func register(host: String, handler: @escaping @Sendable (CapturedRequest) throws -> StubHTTPResponse) {
        lock.withLock {
            handlers[host.lowercased()] = handler
        }
    }

    func unregister(host: String) {
        lock.withLock {
            handlers.removeValue(forKey: host.lowercased())
        }
    }

    func handler(for host: String) -> (@Sendable (CapturedRequest) throws -> StubHTTPResponse)? {
        lock.withLock {
            handlers[host.lowercased()]
        }
    }
}

private final class StubURLProtocol: URLProtocol, @unchecked Sendable {
    override class func canInit(with request: URLRequest) -> Bool {
        true
    }

    override class func canonicalRequest(for request: URLRequest) -> URLRequest {
        request
    }

    override func startLoading() {
        guard let url = request.url, let host = url.host else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL))
            return
        }
        guard let handler = StubRegistry.shared.handler(for: host) else {
            client?.urlProtocol(self, didFailWithError: URLError(.cannotFindHost))
            return
        }

        let captured = CapturedRequest(
            url: url,
            method: request.httpMethod ?? "GET",
            headers: request.allHTTPHeaderFields ?? [:],
            body: Self.readBody(from: request)
        )

        do {
            let stub = try handler(captured)
            guard let response = HTTPURLResponse(
                url: url,
                statusCode: stub.statusCode,
                httpVersion: "HTTP/1.1",
                headerFields: stub.headers
            ) else {
                client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
                return
            }
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            if !stub.body.isEmpty {
                client?.urlProtocol(self, didLoad: stub.body)
            }
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}

    /// `URLSession` converts `httpBody` to `httpBodyStream` inside `URLProtocol` for POST requests.
    private static func readBody(from request: URLRequest) -> Data? {
        if let body = request.httpBody {
            return body
        }
        guard let stream = request.httpBodyStream else { return nil }
        stream.open()
        defer { stream.close() }
        var data = Data()
        let bufferSize = 4096
        let buffer = UnsafeMutablePointer<UInt8>.allocate(capacity: bufferSize)
        defer { buffer.deallocate() }
        while stream.hasBytesAvailable {
            let read = stream.read(buffer, maxLength: bufferSize)
            if read < 0 { break }
            if read == 0 { break }
            data.append(buffer, count: read)
        }
        return data
    }
}

private final class AtomicCounter: @unchecked Sendable {
    private let lock = NSLock()
    private var value: Int
    init(_ initial: Int = 0) { self.value = initial }
    func get() -> Int { lock.withLock { value } }
    func set(_ next: Int) { lock.withLock { value = next } }
    @discardableResult
    func increment() -> Int { lock.withLock { value += 1; return value } }
}

private func makeStubSession(
    handler: @escaping @Sendable (CapturedRequest) throws -> StubHTTPResponse
) -> (session: URLSession, baseURL: URL, cleanup: @Sendable () -> Void) {
    let host = "stub-\(UUID().uuidString.lowercased()).github.test"
    StubRegistry.shared.register(host: host, handler: handler)
    let cfg = URLSessionConfiguration.ephemeral
    cfg.urlCache = nil
    cfg.requestCachePolicy = .reloadIgnoringLocalCacheData
    cfg.protocolClasses = [StubURLProtocol.self]
    let session = URLSession(configuration: cfg)
    let url = URL(string: "https://\(host)")!
    return (session, url, { StubRegistry.shared.unregister(host: host) })
}

// MARK: - Tests

@Suite struct GitHubRESTClientTests {
    @Test func parseRepoSlugAndConfigValidation() throws {
        let slug1 = try GitHubSourceConfig.parseRepoSlug("andrew-bierman/abacus")
        #expect(slug1.owner == "andrew-bierman" && slug1.repo == "abacus")

        let slug2 = try GitHubSourceConfig.parseRepoSlug("https://github.com/andrew-bierman/abacus.git")
        #expect(slug2.owner == "andrew-bierman" && slug2.repo == "abacus")

        let slug3 = try GitHubSourceConfig.parseRepoSlug("git@github.com:org_1/repo.2.git")
        #expect(slug3.owner == "org_1" && slug3.repo == "repo.2")

        for bad in ["", "onlyowner", "a/b/c", "../secret", "https://gitlab.com/o/r", "owner/repo?x=1"] {
            #expect(throws: GitHubClientError.self) {
                _ = try GitHubSourceConfig.parseRepoSlug(bad)
            }
        }

        // Projects v2 requires a token.
        #expect(throws: GitHubClientError.self) {
            _ = try GitHubSourceConfig(owner: "andrew-bierman", projectNumber: 5).validated()
        }

        // Non-loopback plain HTTP must be rejected by default.
        #expect(throws: GitHubClientError.self) {
            _ = try GitHubSourceConfig(
                owner: "andrew-bierman",
                repo: "abacus",
                baseURL: URL(string: "http://api.example.com")!
            ).validated()
        }

        // Loopback HTTP is allowed for local proxies/tests.
        let loopback = try GitHubSourceConfig(
            owner: "andrew-bierman",
            repo: "abacus",
            baseURL: URL(string: "http://127.0.0.1:8080/")!,
            maxPages: 99
        ).validated()
        #expect(loopback.baseURL.absoluteString == "http://127.0.0.1:8080")
        #expect(loopback.maxPages == GitHubSourceConfig.maxAllowedPages)
    }

    @Test func restIssuesETag304CachingPaginationPRFilterAndTaskListMapping() async throws {
        let version = AtomicCounter(1)
        let page1Hits304 = AtomicCounter(0)
        let page2Hits304 = AtomicCounter(0)
        let baseURLHolder = Box<String>("")

        let stub = makeStubSession { req in
            #expect(req.method == "GET")
            #expect(req.headers["Accept"] == "application/vnd.github+json")
            #expect(req.headers["X-GitHub-Api-Version"] == GitHubRESTClient.apiVersionHeader)
            #expect(req.headers["Authorization"] == nil) // public zero-auth repo

            let v = version.get()
            let comps = URLComponents(url: req.url, resolvingAgainstBaseURL: false)
            let page = comps?.queryItems?.first(where: { $0.name == "page" })?.value ?? "1"

            if page == "2" {
                let etag = #"W/"p2-v\#(v)""#
                if req.headers["If-None-Match"] == etag {
                    page2Hits304.increment()
                    return StubHTTPResponse(statusCode: 304, headers: ["ETag": etag])
                }
                return StubHTTPResponse(
                    statusCode: 200,
                    headers: [
                        "ETag": etag,
                        "X-RateLimit-Limit": "60",
                        "X-RateLimit-Remaining": "58",
                    ],
                    json: """
                    [
                      {
                        "number": 2,
                        "title": "Blocked follow-up v\(v)",
                        "body": "Blocked by #1",
                        "state": "open",
                        "labels": [{"name": "p2"}, {"name": "feature"}],
                        "comments": 1,
                        "created_at": "2026-12-28T10:00:00Z",
                        "updated_at": "2026-12-28T12:00:00Z"
                      },
                      {
                        "number": 1,
                        "title": "Duplicate shifted across pages",
                        "state": "open",
                        "labels": []
                      }
                    ]
                    """
                )
            }

            let etag = #"W/"p1-v\#(v)""#
            if req.headers["If-None-Match"] == etag {
                page1Hits304.increment()
                return StubHTTPResponse(statusCode: 304, headers: ["ETag": etag])
            }
            let base = baseURLHolder.get()
            return StubHTTPResponse(
                statusCode: 200,
                headers: [
                    "ETag": etag,
                    "Link": "<\(base)/repos/octo/demo/issues?page=2>; rel=\"next\"",
                    "X-RateLimit-Limit": "60",
                    "X-RateLimit-Remaining": "59",
                ],
                json: """
                [
                  {
                    "number": 1,
                    "title": "Primary bug v\(v)",
                    "body": "Fix crash on launch",
                    "state": "open",
                    "assignee": {"login": "andrew"},
                    "labels": [{"name": "p0"}, {"name": "bug"}],
                    "comments": 3,
                    "created_at": "2026-12-28T09:00:00Z",
                    "updated_at": "2026-12-28T13:00:00Z"
                  },
                  {
                    "number": 99,
                    "title": "Pull request should be ignored",
                    "state": "open",
                    "labels": [],
                    "pull_request": {}
                  },
                  {
                    "number": 3,
                    "title": "Shipped item",
                    "state": "closed",
                    "labels": [{"name": "chore"}],
                    "updated_at": "2026-12-27T08:00:00Z"
                  }
                ]
                """
            )
        }
        defer { stub.cleanup() }
        baseURLHolder.set(stub.baseURL.absoluteString)

        let fixedNow = Date(timeIntervalSince1970: 1_798_500_000)
        let client = try GitHubRESTClient(
            config: GitHubSourceConfig(owner: "octo", repo: "demo", baseURL: stub.baseURL),
            session: stub.session,
            clock: { fixedNow }
        )

        // First fetch: 200 OK across 2 pages; PR #99 filtered and duplicate #1 deduplicated.
        let list1 = try await client.taskList(TaskQuery(preset: "all"))
        #expect(list1.state == .connected)
        #expect(list1.schemaVersion == Contract.supportedSchemaVersion)
        #expect(list1.source == "github")
        #expect(list1.demo == false)
        #expect(list1.tracker == "octo/demo")
        #expect(list1.total == 3)
        #expect(list1.ready == 1) // #1 is ready; #2 is blocked by #1; #3 is closed
        #expect(list1.rows.map(\.id) == ["#1", "#2", "#3"])

        let row1 = try #require(list1.rows.first(where: { $0.id == "#1" }))
        #expect(row1.priority == 0)
        #expect(row1.type == "bug")
        #expect(row1.assignee == "andrew")
        #expect(row1.ready == true)
        #expect(row1.blocks == 1)

        let row2 = try #require(list1.rows.first(where: { $0.id == "#2" }))
        #expect(row2.status == .blocked)
        #expect(row2.blocked == true)
        #expect(row2.blockedBy == 1)
        #expect(row2.ready == false)

        let rl = await client.lastRateLimit
        #expect(rl?.limit == 60 && rl?.remaining == 58)

        // Second fetch: both pages return 304 Not Modified and reuse cached payload + Link header.
        let board = try await client.taskBoard(KanbanQuery(group: "status", closed: false))
        #expect(page1Hits304.get() == 1)
        #expect(page2Hits304.get() == 1)
        let statsAfter304 = await client.cacheStats
        #expect(statsAfter304.hits304 == 2)
        #expect(statsAfter304.misses200 == 2)
        #expect(statsAfter304.entries == 2)

        #expect(board.state == .connected)
        #expect(board.closedHidden == 1)
        #expect(board.shown == 2)
        let openCol = try #require(board.columns?.first(where: { $0.key == "open" }))
        #expect(openCol.count == 1 && openCol.p0p1 == 1)
        let blockedCol = try #require(board.columns?.first(where: { $0.key == "blocked" }))
        #expect(blockedCol.count == 1 && blockedCol.blocked == 1)

        // Mutating ETag refreshes cached pages.
        version.set(2)
        let list2 = try await client.taskList(TaskQuery(preset: "open"))
        #expect(list2.rows.first?.title == "Primary bug v2")
        #expect(list2.rows.last?.title == "Blocked follow-up v2")
    }

    @Test func restPaginationCrossOriginAndLoopGuards() async throws {
        let stub = makeStubSession { req in
            let comps = URLComponents(url: req.url, resolvingAgainstBaseURL: false)
            let page = comps?.queryItems?.first(where: { $0.name == "page" })?.value ?? "1"
            if page == "1" {
                return StubHTTPResponse(
                    statusCode: 200,
                    headers: ["Link": "<https://evil.example/steal?page=2>; rel=\"next\""],
                    json: #"[{"number":10,"title":"Only page","state":"open","labels":[]}]"#
                )
            }
            return StubHTTPResponse(statusCode: 500, json: #"{"message":"should not be called"}"#)
        }
        defer { stub.cleanup() }

        let client = try GitHubRESTClient(
            config: GitHubSourceConfig(owner: "octo", repo: "demo", token: "ghp_secret", baseURL: stub.baseURL),
            session: stub.session
        )
        let res = try await client.fetchIssues()
        #expect(res.items.count == 1)
        #expect(res.warnings.contains(where: { $0.contains("outside GitHub API origin") }))

        // Loop guard: page 2 points back to page 2.
        let loopCalls = AtomicCounter(0)
        let loopBase = Box<String>("")
        let loopStub = makeStubSession { req in
            loopCalls.increment()
            let comps = URLComponents(url: req.url, resolvingAgainstBaseURL: false)
            let page = comps?.queryItems?.first(where: { $0.name == "page" })?.value ?? "1"
            let base = loopBase.get()
            if page == "1" {
                return StubHTTPResponse(
                    statusCode: 200,
                    headers: ["Link": "<\(base)/repos/octo/demo/issues?page=2>; rel=\"next\""],
                    json: #"[{"number":1,"title":"One","state":"open","labels":[]}]"#
                )
            }
            return StubHTTPResponse(
                statusCode: 200,
                headers: ["Link": "<\(base)/repos/octo/demo/issues?page=2>; rel=\"next\""],
                json: #"[{"number":2,"title":"Two","state":"open","labels":[]}]"#
            )
        }
        defer { loopStub.cleanup() }
        loopBase.set(loopStub.baseURL.absoluteString)

        let loopClient = try GitHubRESTClient(
            config: GitHubSourceConfig(owner: "octo", repo: "demo", baseURL: loopStub.baseURL, maxPages: 5),
            session: loopStub.session
        )
        let loopRes = try await loopClient.fetchIssues()
        #expect(loopCalls.get() == 2)
        #expect(loopRes.items.count == 2)
        #expect(loopRes.warnings.contains(where: { $0.contains("repeated next page URL") }))
    }

    @Test func projectsV2GraphQLOrgFallbackPaginationAndKanbanMapping() async throws {
        let userQueries = AtomicCounter(0)
        let orgQueries = AtomicCounter(0)

        let stub = makeStubSession { req in
            #expect(req.method == "POST")
            #expect(req.url.path == "/graphql")
            #expect(req.headers["Authorization"] == "Bearer tok_projects_v2")

            let bodyText = String(data: req.body ?? Data(), encoding: .utf8) ?? ""
            if bodyText.contains("user(login:") {
                userQueries.increment()
                return StubHTTPResponse(
                    statusCode: 200,
                    json: #"{"data":{"user":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve to a User"}]}"#
                )
            }

            orgQueries.increment()
            if !bodyText.contains(#""cursor":"c1""#) {
                return StubHTTPResponse(
                    statusCode: 200,
                    json: """
                    {
                      "data": {
                        "organization": {
                          "projectV2": {
                            "title": "HQ Roadmap",
                            "items": {
                              "pageInfo": {"hasNextPage": true, "endCursor": "c1"},
                              "nodes": [
                                {
                                  "id": "PVTI_1",
                                  "isArchived": false,
                                  "updatedAt": "2026-12-28T22:00:00Z",
                                  "fieldValues": {
                                    "nodes": [
                                      {"name": "In Review", "field": {"name": "Status"}},
                                      {"name": "P0", "field": {"name": "Priority"}}
                                    ]
                                  },
                                  "content": {
                                    "__typename": "Issue",
                                    "number": 402,
                                    "title": "Vanilla Abacus",
                                    "body": "Depends on #401",
                                    "state": "OPEN",
                                    "createdAt": "2026-12-28T20:00:00Z",
                                    "updatedAt": "2026-12-28T21:00:00Z",
                                    "comments": {"totalCount": 2},
                                    "repository": {"nameWithOwner": "acme/abacus"},
                                    "assignees": {"nodes": [{"login": "andrew"}]},
                                    "labels": {"nodes": [{"name": "feature"}]}
                                  }
                                },
                                {
                                  "id": "PVTI_ARCH",
                                  "isArchived": true,
                                  "content": {
                                    "__typename": "Issue",
                                    "number": 1,
                                    "title": "Archived",
                                    "state": "CLOSED",
                                    "repository": {"nameWithOwner": "acme/abacus"}
                                  }
                                }
                              ]
                            }
                          }
                        }
                      }
                    }
                    """
                )
            }

            return StubHTTPResponse(
                statusCode: 200,
                json: """
                {
                  "data": {
                    "organization": {
                      "projectV2": {
                        "title": "HQ Roadmap",
                        "items": {
                          "pageInfo": {"hasNextPage": false, "endCursor": ""},
                          "nodes": [
                            {
                              "id": "PVTI_2",
                              "isArchived": false,
                              "updatedAt": "2026-12-28T23:00:00Z",
                              "fieldValues": {
                                "nodes": [
                                  {"name": "Needs Human", "field": {"name": "Status"}},
                                  {"name": "High", "field": {"name": "Priority"}}
                                ]
                              },
                              "content": {
                                "__typename": "DraftIssue",
                                "id": "DI_7",
                                "title": "Draft App Store checklist",
                                "body": "Verify sandbox entitlements",
                                "createdAt": "2026-12-28T19:00:00Z",
                                "updatedAt": "2026-12-28T23:00:00Z"
                              }
                            }
                          ]
                        }
                      }
                    }
                  }
                }
                """
            )
        }
        defer { stub.cleanup() }

        let client = try GitHubRESTClient(
            config: GitHubSourceConfig(
                owner: "acme",
                projectNumber: 5,
                token: "tok_projects_v2",
                baseURL: stub.baseURL
            ),
            session: stub.session
        )

        let board = try await client.taskBoard(KanbanQuery(group: "project_status", closed: false))
        #expect(board.state == .connected)
        #expect(board.tracker?.contains("HQ Roadmap") == true)
        #expect(board.shown == 2)

        let cols = try #require(board.columns)
        #expect(cols.map(\.title) == ["In Review", "Needs Human"])
        #expect(cols[0].cards?.first?.id == "acme/abacus#402")
        #expect(cols[0].cards?.first?.status == .inProgress)
        #expect(cols[0].cards?.first?.priority == 0)
        #expect(cols[1].cards?.first?.id == "draft:DI_7")
        #expect(cols[1].cards?.first?.status == .blocked)
        #expect(cols[1].cards?.first?.priority == 1)

        // Second fetch must reuse cached "organization" owner kind (no second "user" query).
        let list = try await client.taskList(TaskQuery(preset: "all"))
        #expect(list.total == 2)
        #expect(userQueries.get() == 1)
        #expect(orgQueries.get() == 4)
    }

    @Test func httpErrorMappingNeverLeaksToken() async throws {
        let secret = "ghp_super_secret_token_never_leak"

        let stub = makeStubSession { req in
            switch req.url.path {
            case "/repos/octo/authfail/issues":
                return StubHTTPResponse(
                    statusCode: 401,
                    json: #"{"message":"Bad credentials for \#(secret)"}"#
                )
            case "/repos/octo/ratelimit/issues":
                return StubHTTPResponse(
                    statusCode: 429,
                    headers: ["Retry-After": "30", "X-RateLimit-Remaining": "0"],
                    json: #"{"message":"Secondary rate limit"}"#
                )
            default:
                return StubHTTPResponse(statusCode: 404, json: #"{"message":"Not Found"}"#)
            }
        }
        defer { stub.cleanup() }

        let authClient = try GitHubRESTClient(
            config: GitHubSourceConfig(owner: "octo", repo: "authfail", token: secret, baseURL: stub.baseURL),
            session: stub.session
        )
        do {
            _ = try await authClient.fetchIssues()
            Issue.record("expected unauthorized error")
        } catch let err as GitHubClientError {
            #expect(!err.userMessage.contains(secret))
            #expect(err.userMessage.contains("401"))
            if case .tool(let code, _, _) = err.abacusError {
                #expect(code == .needsSetup)
            } else {
                Issue.record("expected .tool(.needsSetup), got \(err.abacusError)")
            }
        }

        let rateClient = try GitHubRESTClient(
            config: GitHubSourceConfig(owner: "octo", repo: "ratelimit", baseURL: stub.baseURL),
            session: stub.session
        )
        do {
            _ = try await rateClient.fetchIssues()
            Issue.record("expected rateLimited error")
        } catch let err as GitHubClientError {
            #expect(err.userMessage.contains("retry after 30s"))
            #expect(err.userMessage.contains("configure a GitHub token"))
            #expect(err.abacusError == .busy(retryAfterMs: 30_000))
        }
    }

    @Test func parseNextLinkHandlesCommasInURLAndMultiRel() {
        let withComma = #"<https://api.github.com/repos/o/r/issues?labels=bug,p1&page=2>; rel="next", <https://api.github.com/repos/o/r/issues?labels=bug,p1&page=4>; rel="last""#
        #expect(GitHubRESTClient.parseNextLink(withComma) == "https://api.github.com/repos/o/r/issues?labels=bug,p1&page=2")

        let multiRel = #"<https://api.github.com/repos/o/r/issues?page=3>; REL="alternate NEXT""#
        #expect(GitHubRESTClient.parseNextLink(multiRel) == "https://api.github.com/repos/o/r/issues?page=3")

        let noNext = #"<https://api.github.com/repos/o/r/issues?page=1>; rel="prev""#
        #expect(GitHubRESTClient.parseNextLink(noNext) == nil)
    }
}

private final class Box<T: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var value: T
    init(_ value: T) { self.value = value }
    func get() -> T { lock.withLock { value } }
    func set(_ value: T) { lock.withLock { self.value = value } }
}
