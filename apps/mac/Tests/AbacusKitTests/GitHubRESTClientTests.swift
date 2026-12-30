import Foundation
import Testing
@testable import AbacusKit

// MARK: - URLProtocol Test Harness

private final class StubURLProtocolRegistry: @unchecked Sendable {
    typealias Handler = @Sendable (URLRequest) throws -> (HTTPURLResponse, Data)

    static let shared = StubURLProtocolRegistry()

    private let lock = NSLock()
    private var handlers: [String: Handler] = [:]

    func register(id: String, handler: @escaping Handler) {
        lock.withLock { handlers[id] = handler }
    }

    func unregister(id: String) {
        lock.withLock { _ = handlers.removeValue(forKey: id) }
    }

    func handler(for id: String) -> Handler? {
        lock.withLock { handlers[id] }
    }
}

private final class GitHubStubURLProtocol: URLProtocol {
    static let sessionHeader = "X-Abacus-GitHub-Stub"

    override class func canInit(with request: URLRequest) -> Bool {
        true // only stub sessions list this class; nothing may fall through to the network
    }

    override class func canonicalRequest(for request: URLRequest) -> URLRequest {
        request
    }

    override func startLoading() {
        guard let sessionID = request.value(forHTTPHeaderField: Self.sessionHeader),
              let handler = StubURLProtocolRegistry.shared.handler(for: sessionID) else {
            client?.urlProtocol(self, didFailWithError: URLError(.unsupportedURL))
            return
        }

        var captured = request
        if captured.httpBody == nil, let stream = captured.httpBodyStream {
            captured.httpBody = Self.drain(stream)
        }

        do {
            let (response, data) = try handler(captured)
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            if !data.isEmpty {
                client?.urlProtocol(self, didLoad: data)
            }
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}

    private static func drain(_ stream: InputStream) -> Data {
        stream.open()
        defer { stream.close() }
        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 4096)
        while stream.hasBytesAvailable {
            let read = stream.read(&buffer, maxLength: buffer.count)
            if read <= 0 { break }
            data.append(buffer, count: read)
        }
        return data
    }
}

private final class LockedCounter: @unchecked Sendable {
    private let lock = NSLock()
    private var storage = 0
    func increment() -> Int {
        lock.withLock {
            storage += 1
            return storage
        }
    }
    var value: Int { lock.withLock { storage } }
}

private final class LockedBox<Value>: @unchecked Sendable {
    private let lock = NSLock()
    private var storage: Value
    init(_ value: Value) { self.storage = value }
    func get() -> Value { lock.withLock { storage } }
    func set(_ next: Value) { lock.withLock { storage = next } }
}

@Suite struct GitHubRESTClientTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_798_545_600) // 2026-12-29T12:00:00Z

    private func makeStubClient(
        baseURL: URL = GitHubRESTClient.defaultBaseURL,
        allowInsecureHTTP: Bool = false,
        maxPages: Int = 5,
        maxCacheEntries: Int = 64,
        handler: @escaping StubURLProtocolRegistry.Handler
    ) -> (client: GitHubRESTClient, cleanup: () -> Void) {
        let id = UUID().uuidString
        StubURLProtocolRegistry.shared.register(id: id, handler: handler)
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [GitHubStubURLProtocol.self]
        config.httpAdditionalHeaders = [GitHubStubURLProtocol.sessionHeader: id]
        config.urlCache = nil
        config.httpCookieAcceptPolicy = .never
        let session = URLSession(configuration: config)
        let client = GitHubRESTClient(
            session: session,
            baseURL: baseURL,
            allowInsecureHTTP: allowInsecureHTTP,
            maxPages: maxPages,
            maxCacheEntries: maxCacheEntries,
            now: { Self.fixedNow }
        )
        return (client, {
            session.invalidateAndCancel()
            StubURLProtocolRegistry.shared.unregister(id: id)
        })
    }

    private static func response(url: URL, status: Int, headers: [String: String] = [:]) -> HTTPURLResponse {
        HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: headers)!
    }

    // MARK: - 304 ETag Reuse & Link Preservation

    @Test func reusesCachedResponseOn304AndPreservesLinkAcrossPages() async throws {
        let page2Version = LockedBox(1)
        let p1Hits = LockedCounter()
        let p2Hits = LockedCounter()

        let (client, cleanup) = makeStubClient { req in
            let url = try #require(req.url)
            let page = URLComponents(url: url, resolvingAgainstBaseURL: false)?
                .queryItems?.first(where: { $0.name == "page" })?.value

            if page == nil || page == "1" {
                _ = p1Hits.increment()
                if req.value(forHTTPHeaderField: "If-None-Match") == #""etag-p1""# {
                    // Omit Link header on 304 to verify client preserves cached Link header.
                    return (Self.response(url: url, status: 304), Data())
                }
                let body = """
                [{"number":1,"title":"Root issue","state":"open","updated_at":"2026-12-29T10:00:00Z"}]
                """
                return (
                    Self.response(url: url, status: 200, headers: [
                        "ETag": #""etag-p1""#,
                        "Link": #"<https://api.github.com/repos/octo/demo/issues?page=2>; rel="next""#,
                    ]),
                    Data(body.utf8)
                )
            }

            _ = p2Hits.increment()
            let v = page2Version.get()
            let etag = v == 1 ? #""etag-p2-v1""# : #""etag-p2-v2""#
            if req.value(forHTTPHeaderField: "If-None-Match") == etag {
                return (Self.response(url: url, status: 304), Data())
            }
            let title = v == 1 ? "Second v1" : "Second v2"
            let body = """
            [{"number":2,"title":"\(title)","state":"open","updated_at":"2026-12-29T11:00:00Z"}]
            """
            return (Self.response(url: url, status: 200, headers: ["ETag": etag]), Data(body.utf8))
        }
        defer { cleanup() }

        let first = try await client.fetchTaskList(owner: "octo", repo: "demo", query: TaskQuery(preset: "all"))
        #expect(first.rows.map(\.id) == ["#1", "#2"])
        #expect(first.rows[1].title == "Second v1")
        #expect(first.schemaVersion == 1)

        // Second call serves both pages via 304 Not Modified without burning rate limit.
        let second = try await client.fetchTaskList(owner: "octo", repo: "demo", query: TaskQuery(preset: "all"))
        #expect(second.rows.map(\.id) == ["#1", "#2"])
        #expect(second.rows[1].title == "Second v1")

        // Change only page 2: page 1 stays 304, page 2 refreshes with 200.
        page2Version.set(2)
        let third = try await client.fetchTaskList(owner: "octo", repo: "demo", query: TaskQuery(preset: "all"))
        #expect(third.rows[1].title == "Second v2")

        let stats = await client.cacheStats()
        #expect(stats.hits == 3)
        #expect(stats.misses == 3)
        #expect(stats.entryCount == 2)
        #expect(p1Hits.value == 3 && p2Hits.value == 3)
    }

    // MARK: - PR Filtering, Status Mapping, Deps, and Schema v1 Round-Trip

    @Test func filtersPullRequestsMapsStatusesLabelsDepsAndRoundTripsSchemaV1() async throws {
        let (client, cleanup) = makeStubClient { req in
            let url = try #require(req.url)
            #expect(req.value(forHTTPHeaderField: "Authorization") == nil)
            #expect(req.value(forHTTPHeaderField: "Accept") == "application/vnd.github+json")
            let body = """
            [
              {
                "number": 1,
                "title": "Root blocker \\u001b[31mred\\u001b[0m",
                "body": "Core work",
                "state": "open",
                "assignee": {"login": "alice"},
                "labels": [{"name": "P1"}, {"name": "bug"}],
                "comments": 4,
                "created_at": "2026-12-28T12:00:00Z",
                "updated_at": "2026-12-29T10:00:00Z"
              },
              {
                "number": 2,
                "title": "Blocked downstream",
                "body": "Blocked by #1\\nMore details",
                "state": "open",
                "labels": [{"name": "enhancement"}],
                "created_at": "2026-12-28T13:00:00Z",
                "updated_at": "2026-12-29T11:00:00Z"
              },
              {
                "number": 3,
                "title": "Active feature",
                "state": "open",
                "labels": [{"name": "in progress"}, {"name": "P0"}],
                "type": {"name": "Feature"},
                "created_at": "2026-12-28T14:00:00Z",
                "updated_at": "2026-12-29T11:30:00Z"
              },
              {
                "number": 4,
                "title": "Waiting on human",
                "state": "open",
                "labels": [{"name": "needs-human"}],
                "updated_at": "2026-12-29T11:15:00Z"
              },
              {
                "number": 5,
                "title": "Deferred backlog",
                "state": "open",
                "labels": [{"name": "backlog"}, {"name": "low"}],
                "updated_at": "2026-12-29T09:00:00Z"
              },
              {
                "number": 6,
                "title": "Shipped item",
                "state": "closed",
                "state_reason": "completed",
                "closed_at": "2026-12-29T08:00:00Z",
                "updated_at": "2026-12-29T08:00:00Z"
              },
              {
                "number": 7,
                "title": "Pull request must be filtered out",
                "state": "open",
                "pull_request": {"url": "https://api.github.com/repos/octo/demo/pulls/7"},
                "updated_at": "2026-12-29T11:55:00Z"
              }
            ]
            """
            return (Self.response(url: url, status: 200), Data(body.utf8))
        }
        defer { cleanup() }

        let report = try await client.fetchTaskList(repoSlug: "https://github.com/octo/demo.git", query: TaskQuery(preset: "all"))
        #expect(report.total == 6)
        #expect(report.matched == 6)
        #expect(!report.rows.contains(where: { $0.id == "#7" }))
        #expect(report.ready == 1) // Only #1 is open & unblocked (#2 is blocked by #1)
        #expect(report.tracker == "octo/demo")

        let byID = Dictionary(uniqueKeysWithValues: report.rows.map { ($0.id, $0) })
        let i1 = try #require(byID["#1"])
        #expect(!i1.title.contains("\u{1B}"))
        #expect(i1.status == .open && i1.priority == 1 && i1.type == "bug" && i1.assignee == "alice" && i1.ready == true && i1.blocks == 1 && i1.comments == 4)

        let i2 = try #require(byID["#2"])
        #expect(i2.status == .open && i2.type == "feature" && i2.blocked == true && i2.blockedBy == 1 && i2.ready == nil)

        let i3 = try #require(byID["#3"])
        #expect(i3.status == .inProgress && i3.priority == 0 && i3.type == "feature")

        #expect(byID["#4"]?.status == .blocked)
        #expect(byID["#5"]?.status == .deferred && byID["#5"]?.priority == 3)
        #expect(byID["#6"]?.status == .closed)

        // Schema v1 encode/decode round-trip check.
        let encoded = try Contract.encoder.encode(report)
        let decoded = try Contract.decoder.decode(TaskListReport.self, from: encoded)
        #expect(decoded == report)

        // Open preset hides closed #6; ready preset keeps only #1.
        let openOnly = try await client.fetchTaskList(owner: "octo", repo: "demo", query: TaskQuery(preset: "open"))
        #expect(openOnly.matched == 5)
        let readyOnly = try await client.fetchTaskList(owner: "octo", repo: "demo", query: TaskQuery(preset: "ready"))
        #expect(readyOnly.rows.map(\.id) == ["#1"])
    }

    // MARK: - Pagination Loop Guard, Cross-Origin Guard & Deduplication

    @Test func guardsPaginationLoopsCrossOriginLinksAndDedupesShiftedIssues() async throws {
        let calls = LockedCounter()
        let (client, cleanup) = makeStubClient(maxPages: 5) { req in
            let url = try #require(req.url)
            _ = calls.increment()
            let page = URLComponents(url: url, resolvingAgainstBaseURL: false)?
                .queryItems?.first(where: { $0.name == "page" })?.value
            if page == nil || page == "1" {
                let body = """
                [
                  {"number":10,"title":"Shifted older","state":"open","updated_at":"2026-12-29T10:00:00Z"},
                  {"number":9,"title":"Nine","state":"open","updated_at":"2026-12-29T09:00:00Z"}
                ]
                """
                return (
                    Self.response(url: url, status: 200, headers: [
                        "Link": #"<https://api.github.com/repos/octo/demo/issues?page=2>; rel="next""#,
                    ]),
                    Data(body.utf8)
                )
            }
            // Page 2 repeats Link to page 2 and duplicates #9 and #10 (with fresher #10).
            let body = """
            [
              {"number":9,"title":"Nine","state":"open","updated_at":"2026-12-29T09:00:00Z"},
              {"number":10,"title":"Shifted fresher","state":"open","updated_at":"2026-12-29T11:30:00Z"},
              {"number":8,"title":"Eight","state":"open","updated_at":"2026-12-29T08:00:00Z"}
            ]
            """
            return (
                Self.response(url: url, status: 200, headers: [
                    "Link": #"<https://api.github.com/repos/octo/demo/issues?page=2>; rel="next""#,
                ]),
                Data(body.utf8)
            )
        }
        defer { cleanup() }

        let snap = try await client.fetchIssueSnapshot(owner: "octo", repo: "demo")
        #expect(calls.value == 2)
        #expect(snap.items.map(\.id) == ["#10", "#9", "#8"])
        #expect(snap.items[0].title == "Shifted fresher")
        #expect(snap.warnings.count == 1)
        #expect(snap.warnings[0].contains("repeated Link"))

        // Cross-origin Link header is rejected with warning.
        let (crossClient, crossCleanup) = makeStubClient { req in
            let url = try #require(req.url)
            return (
                Self.response(url: url, status: 200, headers: [
                    "Link": #"<https://evil.example.com/steal?page=2>; rel="next""#,
                ]),
                Data(#"[{"number":1,"title":"Safe","state":"open"}]"#.utf8)
            )
        }
        defer { crossCleanup() }

        let crossSnap = try await crossClient.fetchIssueSnapshot(owner: "octo", repo: "demo")
        #expect(crossSnap.items.count == 1)
        #expect(crossSnap.warnings.first?.contains("outside GitHub API origin") == true)
    }

    // MARK: - Projects v2 GraphQL -> Kanban Columns

    @Test func mapsProjectsV2StatusFieldToKanbanColumnsWithCursorPaginationAndOrgFallback() async throws {
        let (client, cleanup) = makeStubClient { req in
            let url = try #require(req.url)
            #expect(url.path == "/graphql")
            #expect(req.httpMethod == "POST")
            #expect(req.value(forHTTPHeaderField: "Authorization") == "Bearer tok_projects")

            let body = try #require(req.httpBody)
            let json = try #require(try JSONSerialization.jsonObject(with: body) as? [String: Any])
            let query = try #require(json["query"] as? String)
            let vars = try #require(json["variables"] as? [String: Any])

            if query.contains("user(login:") {
                let errBody = """
                {"data":{"user":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve to a User"}]}
                """
                return (Self.response(url: url, status: 200), Data(errBody.utf8))
            }

            let cursor = vars["cursor"] as? String
            if cursor == nil {
                let page1 = """
                {
                  "data": {
                    "organization": {
                      "projectV2": {
                        "title": "HQ Roadmap",
                        "field": {
                          "options": [
                            {"id": "opt1", "name": "Todo"},
                            {"id": "opt2", "name": "In Progress"},
                            {"id": "opt3", "name": "Needs Human"},
                            {"id": "opt4", "name": "Backlog"},
                            {"id": "opt5", "name": "Done"}
                          ]
                        },
                        "items": {
                          "pageInfo": {"hasNextPage": true, "endCursor": "c1"},
                          "nodes": [
                            {
                              "id": "PVTI_1",
                              "isArchived": false,
                              "updatedAt": "2026-12-29T11:00:00Z",
                              "fieldValues": {"nodes": [{"name": "In Progress", "field": {"name": "Status"}}]},
                              "content": {
                                "__typename": "Issue",
                                "number": 491,
                                "title": "GitHub REST client",
                                "body": "",
                                "state": "OPEN",
                                "createdAt": "2026-12-28T10:00:00Z",
                                "updatedAt": "2026-12-29T10:00:00Z",
                                "comments": {"totalCount": 1},
                                "repository": {"nameWithOwner": "acme/abacus"},
                                "assignees": {"nodes": [{"login": "andrew"}]},
                                "labels": {"nodes": [{"name": "p1"}, {"name": "feature"}]}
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
                            },
                            {
                              "id": "PVTI_PR",
                              "isArchived": false,
                              "content": {"__typename": "PullRequest"}
                            }
                          ]
                        }
                      }
                    }
                  }
                }
                """
                return (Self.response(url: url, status: 200), Data(page1.utf8))
            }

            let page2 = """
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
                          "updatedAt": "2026-12-29T11:10:00Z",
                          "fieldValues": {"nodes": [{"name": "Needs Human", "field": {"name": "Status"}}]},
                          "content": {
                            "__typename": "DraftIssue",
                            "id": "DI_9",
                            "title": "Approve App Store metadata",
                            "body": "Final check",
                            "createdAt": "2026-12-29T09:00:00Z",
                            "updatedAt": "2026-12-29T11:10:00Z"
                          }
                        },
                        {
                          "id": "PVTI_3",
                          "isArchived": false,
                          "updatedAt": "2026-12-29T11:20:00Z",
                          "fieldValues": {"nodes": [{"name": "Backlog", "field": {"name": "Status"}}]},
                          "content": {
                            "__typename": "Issue",
                            "number": 495,
                            "title": "Future polish",
                            "state": "OPEN",
                            "repository": {"nameWithOwner": "acme/abacus"}
                          }
                        },
                        {
                          "id": "PVTI_4",
                          "isArchived": false,
                          "updatedAt": "2026-12-29T11:30:00Z",
                          "fieldValues": {"nodes": [{"name": "Done", "field": {"name": "Status"}}]},
                          "content": {
                            "__typename": "Issue",
                            "number": 480,
                            "title": "Already landed",
                            "state": "OPEN",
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
            return (Self.response(url: url, status: 200), Data(page2.utf8))
        }
        defer { cleanup() }

        // Default status grouping folds closed/Done and places each item in its mapped column.
        let board = try await client.fetchProjectKanbanBoard(
            owner: "acme",
            projectNumber: 5,
            query: KanbanQuery(group: "status", closed: false),
            token: "tok_projects"
        )
        #expect(board.schemaVersion == 1)
        #expect(board.tracker == "acme/#5 (HQ Roadmap)")
        #expect(board.total == 4)
        #expect(board.shown == 3)
        #expect(board.closedHidden == 1)
        let cols = try #require(board.columns)
        #expect(cols.map(\.key) == ["open", "in_progress", "blocked", "deferred", "closed"])
        #expect(cols[1].cards?.map(\.id) == ["acme/abacus#491"])
        #expect(cols[1].p0p1 == 1)
        #expect(cols[2].cards?.map(\.id) == ["draft:DI_9"])
        #expect(cols[3].cards?.map(\.id) == ["acme/abacus#495"])
        #expect(cols[4].count == 1 && cols[4].folded == true && (cols[4].cards ?? []).isEmpty)

        // With closed=true, Done item is visible.
        let expanded = try await client.fetchProjectKanbanBoard(
            owner: "acme",
            projectNumber: 5,
            query: KanbanQuery(group: "status", closed: true),
            token: "tok_projects"
        )
        #expect(expanded.shown == 4)
        #expect(expanded.closedHidden == nil)
        #expect(expanded.columns?.last?.cards?.map(\.id) == ["acme/abacus#480"])

        // project_status grouping preserves exact Project Status field options & order.
        let customBoard = try await client.fetchProjectKanbanBoard(
            owner: "acme",
            projectNumber: 5,
            query: KanbanQuery(group: "project_status", closed: true),
            token: "tok_projects"
        )
        #expect(customBoard.columns?.map(\.title) == ["Todo", "In Progress", "Needs Human", "Backlog", "Done"])

        // Schema v1 encode/decode round-trip check.
        let encoded = try Contract.encoder.encode(board)
        let decoded = try Contract.decoder.decode(KanbanReport.self, from: encoded)
        #expect(decoded == board)
    }

    // MARK: - Error Mapping & Security Guards

    @Test func mapsAuthRateLimitsSecondaryRetryAfterNotFoundAndGuardsUnsafeURLs() async {
        let secret = "ghp_never_leak_this_token"
        let (client, cleanup) = makeStubClient { req in
            let url = try #require(req.url)
            switch url.path {
            case "/repos/octo/unauth/issues":
                return (Self.response(url: url, status: 401), Data(#"{"message":"Bad credentials"}"#.utf8))
            case "/repos/octo/primary-rl/issues":
                return (
                    Self.response(url: url, status: 403, headers: [
                        "X-RateLimit-Remaining": "0",
                        "X-RateLimit-Reset": "1798550000",
                    ]),
                    Data(#"{"message":"API rate limit exceeded"}"#.utf8)
                )
            case "/repos/octo/secondary-rl/issues":
                return (
                    Self.response(url: url, status: 403, headers: ["Retry-After": "45"]),
                    Data(#"{"message":"You have exceeded a secondary rate limit"}"#.utf8)
                )
            case "/repos/octo/http429/issues":
                return (
                    Self.response(url: url, status: 429, headers: ["Retry-After": "Tue, 29 Dec 2026 12:01:30 GMT"]),
                    Data(#"{"message":"Too many requests"}"#.utf8)
                )
            case "/repos/octo/forbidden/issues":
                return (Self.response(url: url, status: 403), Data(#"{"message":"Resource not accessible"}"#.utf8))
            case "/repos/octo/missing/issues":
                return (Self.response(url: url, status: 404), Data(#"{"message":"Not Found"}"#.utf8))
            case "/repos/octo/badjson/issues":
                return (Self.response(url: url, status: 200), Data("<html>not json</html>".utf8))
            default:
                return (Self.response(url: url, status: 500), Data(#"{"message":"Internal error"}"#.utf8))
            }
        }
        defer { cleanup() }

        // 401 Unauthorized never leaks token.
        do {
            _ = try await client.fetchIssueSnapshot(owner: "octo", repo: "unauth", token: secret)
            Issue.record("expected unauthorized error")
        } catch let err as GitHubClientError {
            #expect(err == .unauthorized(message: "Bad credentials"))
            #expect(!err.userMessage.contains(secret))
            if case .tool(let code, _, _) = err.asAbacusError {
                #expect(code == .refused)
            } else {
                Issue.record("expected .tool(.refused)")
            }
        } catch {
            Issue.record("unexpected error \(error)")
        }

        // 403 primary rate limit.
        do {
            _ = try await client.fetchIssueSnapshot(owner: "octo", repo: "primary-rl")
            Issue.record("expected rate limit")
        } catch let err as GitHubClientError {
            if case .rateLimited(let status, let resetAt, let retryAfter, let isSecondary, _) = err {
                #expect(status == 403 && resetAt == Date(timeIntervalSince1970: 1_798_550_000) && retryAfter == nil && !isSecondary)
            } else {
                Issue.record("unexpected error \(err)")
            }
        } catch {
            Issue.record("unexpected error \(error)")
        }

        // 403 secondary rate limit with Retry-After seconds.
        do {
            _ = try await client.fetchIssueSnapshot(owner: "octo", repo: "secondary-rl")
            Issue.record("expected secondary rate limit")
        } catch let err as GitHubClientError {
            if case .rateLimited(let status, _, let retryAfter, let isSecondary, _) = err {
                #expect(status == 403 && retryAfter == 45 && isSecondary)
                #expect(err.userMessage.contains("retry after 45s"))
                #expect(err.asAbacusError == .busy(retryAfterMs: 45_000))
            } else {
                Issue.record("unexpected error \(err)")
            }
        } catch {
            Issue.record("unexpected error \(error)")
        }

        // 429 with HTTP-date Retry-After.
        do {
            _ = try await client.fetchIssueSnapshot(owner: "octo", repo: "http429")
            Issue.record("expected 429 rate limit")
        } catch let err as GitHubClientError {
            if case .rateLimited(let status, _, let retryAfter, _, _) = err {
                #expect(status == 429 && retryAfter == 90)
            } else {
                Issue.record("unexpected error \(err)")
            }
        } catch {
            Issue.record("unexpected error \(error)")
        }

        // 403 forbidden without rate limit.
        await #expect(throws: GitHubClientError.forbidden(message: "Resource not accessible")) {
            _ = try await client.fetchIssueSnapshot(owner: "octo", repo: "forbidden")
        }

        // 404 hints about private repos when no token is provided.
        do {
            _ = try await client.fetchIssueSnapshot(owner: "octo", repo: "missing")
            Issue.record("expected 404")
        } catch let err as GitHubClientError {
            #expect(err == .notFound(target: "octo/missing", hasToken: false))
            #expect(err.userMessage.contains("configure a token"))
        } catch {
            Issue.record("unexpected error \(error)")
        }

        // Malformed JSON maps to malformedResponse / AbacusError.malformedOutput.
        do {
            _ = try await client.fetchIssueSnapshot(owner: "octo", repo: "badjson")
            Issue.record("expected malformedResponse")
        } catch let err as GitHubClientError {
            guard case .malformedResponse = err, case .malformedOutput = err.asAbacusError else {
                Issue.record("unexpected error mapping: \(err) -> \(err.asAbacusError)")
                return
            }
        } catch {
            Issue.record("unexpected error \(error)")
        }

        // Projects v2 requires non-empty token.
        do {
            _ = try await client.fetchProjectSnapshot(owner: "octo", projectNumber: 1, token: "   ")
            Issue.record("expected authenticationRequired")
        } catch let err as GitHubClientError {
            guard case .authenticationRequired = err else {
                Issue.record("unexpected error \(err)")
                return
            }
        } catch {
            Issue.record("unexpected error \(error)")
        }

        // Rejects non-loopback plain HTTP baseURL.
        let insecureClient = GitHubRESTClient(baseURL: URL(string: "http://api.example.com")!)
        await #expect(throws: GitHubClientError.unsafeURL("http://api.example.com")) {
            _ = try await insecureClient.fetchIssueSnapshot(owner: "octo", repo: "demo")
        }

        // Rejects invalid repository slugs.
        #expect(throws: GitHubClientError.invalidRepository("../secret")) {
            _ = try GitHubRepoRef.parse("../secret")
        }
        #expect(throws: GitHubClientError.invalidRepository("https://gitlab.com/octo/demo")) {
            _ = try GitHubRepoRef.parse("https://gitlab.com/octo/demo")
        }
    }
}
