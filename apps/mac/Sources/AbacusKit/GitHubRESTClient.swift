import Foundation

/// Filter for GitHub REST repository issue state.
public enum GitHubIssueState: String, Codable, Sendable, Equatable, CaseIterable {
    case open
    case closed
    case all
}

/// Validated `owner/repo` reference for GitHub REST Issues.
public struct GitHubRepoRef: Sendable, Equatable, Hashable {
    public let owner: String
    public let repo: String

    public var slug: String { "\(owner)/\(repo)" }

    public init(owner: String, repo: String) throws {
        let cleanOwner = owner.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanRepo = repo.trimmingCharacters(in: .whitespacesAndNewlines)
        guard Self.isValidSegment(cleanOwner), Self.isValidSegment(cleanRepo) else {
            throw GitHubClientError.invalidRepository("\(owner)/\(repo)")
        }
        self.owner = cleanOwner
        self.repo = cleanRepo
    }

    /// Parses `"owner/repo"`, `"https://github.com/owner/repo[.git]"`, or `"git@github.com:owner/repo[.git]"`.
    public static func parse(_ raw: String) throws -> GitHubRepoRef {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else {
            throw GitHubClientError.invalidRepository(raw)
        }
        if s.hasPrefix("git@github.com:") {
            s = String(s.dropFirst("git@github.com:".count))
        } else if s.hasPrefix("https://") || s.hasPrefix("http://") {
            guard let components = URLComponents(string: s),
                  let host = components.host,
                  host.caseInsensitiveCompare("github.com") == .orderedSame,
                  components.query == nil,
                  components.fragment == nil else {
                throw GitHubClientError.invalidRepository(raw)
            }
            s = components.path
            while s.hasPrefix("/") { s.removeFirst() }
        }
        while s.hasPrefix("/") { s.removeFirst() }
        while s.hasSuffix("/") { s.removeLast() }
        if s.hasSuffix(".git") {
            s = String(s.dropLast(4))
        }
        let parts = s.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 2 else {
            throw GitHubClientError.invalidRepository(raw)
        }
        return try GitHubRepoRef(owner: parts[0], repo: parts[1])
    }

    static func isValidSegment(_ value: String) -> Bool {
        let bytes = value.utf8
        guard !bytes.isEmpty, bytes.count <= 100 else { return false }
        if value == "." || value == ".." || value.contains("..") {
            return false
        }
        return bytes.allSatisfy { b in
            (b >= 0x30 && b <= 0x39)
                || (b >= 0x41 && b <= 0x5A)
                || (b >= 0x61 && b <= 0x7A)
                || b == 0x5F || b == 0x2E || b == 0x2D
        }
    }
}

/// Errors raised by `GitHubRESTClient`, sanitized and safe to display without leaking tokens.
public enum GitHubClientError: Error, Equatable, Sendable {
    case invalidRepository(String)
    case invalidProjectNumber(Int)
    case invalidURL(String)
    case unsafeURL(String)
    case authenticationRequired(String)
    case unauthorized(message: String?)
    case forbidden(message: String?)
    case rateLimited(statusCode: Int, resetAt: Date?, retryAfterSeconds: Int?, isSecondary: Bool, message: String?)
    case notFound(target: String, hasToken: Bool)
    case httpStatus(statusCode: Int, message: String?)
    case graphQLError(type: String?, message: String)
    case responseTooLarge(bytes: Int, limit: Int)
    case malformedResponse(String)
    case transportError(String)

    public var userMessage: String {
        switch self {
        case .invalidRepository(let raw):
            "Invalid GitHub repository \"\(Sanitize.line(raw))\" (expected owner/repo)."
        case .invalidProjectNumber(let n):
            "Invalid GitHub project number \(n)."
        case .invalidURL(let raw):
            "Invalid GitHub API URL \"\(Sanitize.line(raw))\"."
        case .unsafeURL(let raw):
            "GitHub API URL \"\(Sanitize.line(raw))\" must use HTTPS without embedded credentials."
        case .authenticationRequired(let detail):
            Sanitize.line(detail)
        case .unauthorized(let message):
            if let message, !message.isEmpty {
                "GitHub authentication failed (HTTP 401): \(Sanitize.line(message))"
            } else {
                "GitHub authentication failed (HTTP 401): check your personal access token."
            }
        case .forbidden(let message):
            if let message, !message.isEmpty {
                "GitHub access denied (HTTP 403): \(Sanitize.line(message))"
            } else {
                "GitHub access denied (HTTP 403)."
            }
        case .rateLimited(let statusCode, let resetAt, let retryAfterSeconds, let isSecondary, _):
            Self.formatRateLimitMessage(
                statusCode: statusCode,
                resetAt: resetAt,
                retryAfterSeconds: retryAfterSeconds,
                isSecondary: isSecondary
            )
        case .notFound(let target, let hasToken):
            if hasToken {
                "GitHub \(Sanitize.line(target)) not found (HTTP 404)."
            } else {
                "GitHub \(Sanitize.line(target)) not found (HTTP 404; if private, configure a token)."
            }
        case .httpStatus(let statusCode, let message):
            if let message, !message.isEmpty {
                "GitHub API error (HTTP \(statusCode)): \(Sanitize.line(message))"
            } else {
                "GitHub API error (HTTP \(statusCode))."
            }
        case .graphQLError(_, let message):
            "GitHub GraphQL error: \(Sanitize.line(message))"
        case .responseTooLarge(let bytes, let limit):
            "GitHub response exceeded \(limit) bytes (\(bytes) bytes)."
        case .malformedResponse(let detail):
            "GitHub response could not be read: \(Sanitize.line(detail))"
        case .transportError(let detail):
            "Could not reach GitHub: \(Sanitize.line(detail))"
        }
    }

    /// Maps into `AbacusError` so callers wired to `AbacusAPI` surfaces can reuse standard error UI.
    public var asAbacusError: AbacusError {
        switch self {
        case .invalidRepository, .invalidProjectNumber, .invalidURL, .unsafeURL:
            .tool(code: .usage, message: userMessage, retryable: false)
        case .authenticationRequired, .unauthorized, .forbidden:
            .tool(code: .refused, message: userMessage, retryable: false)
        case .rateLimited(_, _, let retryAfterSeconds, _, _):
            .busy(retryAfterMs: retryAfterSeconds.map { max(0, $0) * 1000 })
        case .notFound:
            .tool(code: .notFound, message: userMessage, retryable: false)
        case .httpStatus(let statusCode, _):
            .tool(code: .failed, message: userMessage, retryable: statusCode >= 500)
        case .graphQLError(let type, _):
            if type == "NOT_FOUND" {
                .tool(code: .notFound, message: userMessage, retryable: false)
            } else {
                .tool(code: .failed, message: userMessage, retryable: false)
            }
        case .responseTooLarge(_, let limit):
            .outputTooLarge(limit: limit)
        case .malformedResponse(let detail):
            .malformedOutput(detail)
        case .transportError:
            .tool(code: .notConnected, message: userMessage, retryable: true)
        }
    }

    private static func formatRateLimitMessage(
        statusCode: Int,
        resetAt: Date?,
        retryAfterSeconds: Int?,
        isSecondary: Bool
    ) -> String {
        let kind = isSecondary ? "secondary rate limit exceeded" : "rate limit exceeded"
        var hints: [String] = []
        if let resetAt {
            hints.append("resets at \(TaskSourceSnapshot.isoTimestamp(resetAt))")
        }
        if let retryAfterSeconds {
            hints.append("retry after \(max(0, retryAfterSeconds))s")
        }
        let suffix = hints.isEmpty ? "" : ", \(hints.joined(separator: ", "))"
        return "GitHub API \(kind) (HTTP \(statusCode)\(suffix))."
    }
}

/// Diagnostics for `GitHubRESTClient`'s per-URL `ETag` / `If-None-Match` cache.
public struct GitHubCacheStats: Sendable, Equatable {
    public let hits: Int
    public let misses: Int
    public let entryCount: Int

    public init(hits: Int, misses: Int, entryCount: Int) {
        self.hits = hits
        self.misses = misses
        self.entryCount = entryCount
    }
}

/// Strips `Authorization` on cross-origin redirects and refuses HTTPS->HTTP downgrades.
private final class GitHubRedirectGuardDelegate: NSObject, URLSessionTaskDelegate, Sendable {
    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void
    ) {
        guard let nextURL = request.url else {
            completionHandler(nil)
            return
        }
        guard let originalURL = task.originalRequest?.url else {
            var stripped = request
            stripped.setValue(nil, forHTTPHeaderField: "Authorization")
            completionHandler(stripped)
            return
        }
        if GitHubRESTClient.sameOrigin(originalURL, nextURL) {
            completionHandler(request)
            return
        }
        if originalURL.scheme?.lowercased() == "https",
           nextURL.scheme?.lowercased() != "https" {
            completionHandler(nil)
            return
        }
        var sanitized = request
        sanitized.setValue(nil, forHTTPHeaderField: "Authorization")
        completionHandler(sanitized)
    }
}

/// Pure `URLSession` HTTPS client for GitHub Issues (REST) and GitHub Projects v2 (GraphQL).
///
/// Designed for App Store sandboxed macOS, iOS, and iPadOS builds:
/// - Zero subprocesses, zero `gh` binary, zero AppKit/UIKit imports — requires only
///   `com.apple.security.network.client`.
/// - Public repositories work out of the box with zero auth; supplying a token enables
///   private repos, higher rate limits, and Projects v2 GraphQL boards.
/// - Per-URL bounded LRU `ETag` / `If-None-Match` cache serves HTTP `304 Not Modified`
///   directly from memory without burning GitHub API rate-limit quota.
public actor GitHubRESTClient {
    public static let defaultBaseURL = URL(string: "https://api.github.com")!
    public static let defaultMaxPages = 5
    public static let maxAllowedPages = 20
    public static let defaultPerPage = 100
    public static let maxResponseBytes = 16 << 20 // 16 MiB
    public static let apiVersion = "2022-11-28"
    public static let userAgent = "abacus-github-client"

    private struct CachedGET {
        var etag: String
        var body: Data
        var decodedItems: [SourceTaskItem]?
        var linkHeader: String?
        var lastUsedSeq: UInt64
    }

    private let session: URLSession
    private let ownsSession: Bool
    private let baseURL: URL
    private let allowInsecureHTTP: Bool
    private let maxPages: Int
    private let maxCacheEntries: Int
    private let now: @Sendable () -> Date
    private let decoder = JSONDecoder()
    private let encoder = JSONEncoder()

    private var cache: [String: CachedGET] = [:]
    private var ownerKindCache: [String: String] = [:]
    private var cacheSeq: UInt64 = 0
    private var cacheHits = 0
    private var cacheMisses = 0

    /// Creates an ephemeral `URLSession` that never persists cookies or responses to disk
    /// and guards cross-origin redirects against leaking `Authorization` headers.
    public static func makeEphemeralSession(
        requestTimeout: TimeInterval = 15,
        resourceTimeout: TimeInterval = 30
    ) -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = requestTimeout
        config.timeoutIntervalForResource = resourceTimeout
        config.waitsForConnectivity = false
        config.httpCookieAcceptPolicy = .never
        config.httpShouldSetCookies = false
        config.urlCache = nil
        return URLSession(configuration: config, delegate: GitHubRedirectGuardDelegate(), delegateQueue: nil)
    }

    public init(
        session: URLSession? = nil,
        baseURL: URL = GitHubRESTClient.defaultBaseURL,
        allowInsecureHTTP: Bool = false,
        maxPages: Int = GitHubRESTClient.defaultMaxPages,
        maxCacheEntries: Int = 256,
        now: @escaping @Sendable () -> Date = Date.init
    ) {
        if let session {
            self.session = session
            self.ownsSession = false
        } else {
            self.session = Self.makeEphemeralSession()
            self.ownsSession = true
        }
        self.baseURL = baseURL
        self.allowInsecureHTTP = allowInsecureHTTP
        self.maxPages = min(Self.maxAllowedPages, max(1, maxPages))
        self.maxCacheEntries = max(1, maxCacheEntries)
        self.now = now
    }

    deinit {
        if ownsSession {
            session.finishTasksAndInvalidate()
        }
    }

    // MARK: - Cache Diagnostics

    public func cacheStats() -> GitHubCacheStats {
        GitHubCacheStats(hits: cacheHits, misses: cacheMisses, entryCount: cache.count)
    }

    public func invalidateCache() {
        cache.removeAll()
        ownerKindCache.removeAll()
    }

    // MARK: - REST Repository Issues

    /// Lists repository issues via `GET /repos/{owner}/{repo}/issues` with `Link` pagination,
    /// PR filtering, ETag reuse, pagination loop guard, and cross-page deduplication.
    public func fetchIssueSnapshot(
        owner: String,
        repo: String,
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> TaskSourceSnapshot {
        let ref = try GitHubRepoRef(owner: owner, repo: repo)
        return try await fetchIssueSnapshot(ref: ref, state: state, token: token)
    }

    public func fetchIssueSnapshot(
        repoSlug: String,
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> TaskSourceSnapshot {
        let ref = try GitHubRepoRef.parse(repoSlug)
        return try await fetchIssueSnapshot(ref: ref, state: state, token: token)
    }

    /// Fetches repository issues and maps them into a schema-v1 `TaskListReport`.
    public func fetchTaskList(
        owner: String,
        repo: String,
        query: TaskQuery = TaskQuery(),
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> TaskListReport {
        let snap = try await fetchIssueSnapshot(owner: owner, repo: repo, state: state, token: token)
        return snap.toTaskListReport(query: query)
    }

    public func fetchTaskList(
        repoSlug: String,
        query: TaskQuery = TaskQuery(),
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> TaskListReport {
        let snap = try await fetchIssueSnapshot(repoSlug: repoSlug, state: state, token: token)
        return snap.toTaskListReport(query: query)
    }

    /// Fetches repository issues and maps them into a schema-v1 `KanbanReport`.
    public func fetchKanbanBoard(
        owner: String,
        repo: String,
        query: KanbanQuery = KanbanQuery(),
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> KanbanReport {
        let snap = try await fetchIssueSnapshot(owner: owner, repo: repo, state: state, token: token)
        return snap.toKanbanReport(query: query)
    }

    public func fetchKanbanBoard(
        repoSlug: String,
        query: KanbanQuery = KanbanQuery(),
        state: GitHubIssueState = .all,
        token: String? = nil
    ) async throws -> KanbanReport {
        let snap = try await fetchIssueSnapshot(repoSlug: repoSlug, state: state, token: token)
        return snap.toKanbanReport(query: query)
    }

    private func fetchIssueSnapshot(
        ref: GitHubRepoRef,
        state: GitHubIssueState,
        token: String?
    ) async throws -> TaskSourceSnapshot {
        let validatedBase = try Self.validateBaseURL(baseURL, allowInsecureHTTP: allowInsecureHTTP)
        let cleanToken = token?.trimmingCharacters(in: .whitespacesAndNewlines)
        let activeToken = (cleanToken?.isEmpty == false) ? cleanToken : nil

        var nextURL: URL? = try Self.buildIssuesURL(baseURL: validatedBase, ref: ref, state: state)
        var items: [SourceTaskItem] = []
        var idxByID: [String: Int] = [:]
        var warnings: [String] = []
        var visited: Set<String> = []

        for page in 1...maxPages {
            guard let currentURL = nextURL else { break }
            visited.insert(currentURL.absoluteString)

            let fetched = try await performCachedGET(
                url: currentURL,
                token: activeToken,
                targetDescription: ref.slug
            )

            let pageItems: [SourceTaskItem]
            if let preDecoded = fetched.decodedItems {
                pageItems = preDecoded
            } else {
                let rawIssues: [RESTIssue]
                do {
                    rawIssues = try decoder.decode([RESTIssue].self, from: fetched.data)
                } catch {
                    throw GitHubClientError.malformedResponse("decode issues page \(page): \(error.localizedDescription)")
                }
                var mapped: [SourceTaskItem] = []
                mapped.reserveCapacity(rawIssues.count)
                for raw in rawIssues where raw.pullRequest == nil {
                    mapped.append(Self.mapRESTIssue(raw, qualifyRepo: nil))
                }
                pageItems = mapped
                if cache[fetched.cacheKey] != nil {
                    cache[fetched.cacheKey]?.decodedItems = pageItems
                }
            }

            for item in pageItems {
                Self.appendOrUpdate(&items, idxByID: &idxByID, item: item)
            }

            if let nextHref = Self.parseNextLink(fetched.linkHeader) {
                guard let resolved = URL(string: nextHref, relativeTo: validatedBase)?.absoluteURL,
                      Self.sameOrigin(resolved, validatedBase) else {
                    warnings.append("stopped pagination: Link header pointed outside GitHub API origin")
                    break
                }
                if visited.contains(resolved.absoluteString) {
                    warnings.append(#"stopped pagination: repeated Link rel="next" URL"#)
                    break
                }
                if page == maxPages {
                    warnings.append("truncated after \(maxPages) pages (\(items.count) issues loaded)")
                    break
                }
                nextURL = resolved
            } else {
                nextURL = nil
            }
        }

        return TaskSourceSnapshot(
            tracker: ref.slug,
            root: "github:\(ref.slug)",
            readAt: now(),
            items: items,
            warnings: warnings
        )
    }

    // MARK: - GitHub Projects v2 (GraphQL)

    /// Lists GitHub Projects v2 items via GraphQL with cursor pagination, automatic
    /// `user` -> `organization` owner fallback, repeated-cursor loop guard, and deduplication.
    public func fetchProjectSnapshot(
        owner: String,
        projectNumber: Int,
        repo: String? = nil,
        token: String
    ) async throws -> TaskSourceSnapshot {
        let cleanOwner = owner.trimmingCharacters(in: .whitespacesAndNewlines)
        guard GitHubRepoRef.isValidSegment(cleanOwner) else {
            throw GitHubClientError.invalidRepository(owner)
        }
        let cleanRepo = repo?.trimmingCharacters(in: .whitespacesAndNewlines)
        let repoFilter: String?
        if let cleanRepo, !cleanRepo.isEmpty {
            guard GitHubRepoRef.isValidSegment(cleanRepo) else {
                throw GitHubClientError.invalidRepository("\(cleanOwner)/\(cleanRepo)")
            }
            repoFilter = cleanRepo
        } else {
            repoFilter = nil
        }
        guard projectNumber > 0 else {
            throw GitHubClientError.invalidProjectNumber(projectNumber)
        }
        let cleanToken = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanToken.isEmpty else {
            throw GitHubClientError.authenticationRequired(
                "GitHub Projects v2 requires a personal access token (GraphQL API does not allow unauthenticated requests)."
            )
        }

        let validatedBase = try Self.validateBaseURL(baseURL, allowInsecureHTTP: allowInsecureHTTP)
        let targetBase = repoFilter.map { "\(cleanOwner)/\($0) (project #\(projectNumber))" } ?? "\(cleanOwner)/#\(projectNumber)"
        let root = repoFilter.map { "github:\(cleanOwner)/\($0)/project/\(projectNumber)" } ?? "github:\(cleanOwner)/project/\(projectNumber)"

        let ownerKey = cleanOwner.lowercased()
        var ownerKind = ownerKindCache[ownerKey] ?? "user"
        var projectTitle = ""
        var statusOptions: [String] = []
        var items: [SourceTaskItem] = []
        var idxByID: [String: Int] = [:]
        var warnings: [String] = []
        var seenCursors: Set<String> = [""]
        var cursor: String? = nil

        for page in 1...maxPages {
            let (project, resolvedKind) = try await fetchProjectPage(
                baseURL: validatedBase,
                owner: cleanOwner,
                projectNumber: projectNumber,
                ownerKind: ownerKind,
                cursor: cursor,
                token: cleanToken,
                targetDescription: targetBase
            )
            ownerKind = resolvedKind
            if ownerKindCache.count >= 128 && ownerKindCache[ownerKey] == nil {
                ownerKindCache.removeAll(keepingCapacity: true)
            }
            ownerKindCache[ownerKey] = resolvedKind

            if projectTitle.isEmpty, let title = project.title, !title.isEmpty {
                projectTitle = Sanitize.line(title)
            }
            if statusOptions.isEmpty, let opts = project.field?.options, !opts.isEmpty {
                statusOptions = opts.compactMap { opt in
                    let clean = Sanitize.line(opt.name).trimmingCharacters(in: .whitespacesAndNewlines)
                    return clean.isEmpty ? nil : clean
                }
            }

            for node in project.items.nodes {
                if node.isArchived == true { continue }
                if let mapped = Self.mapProjectItem(node, owner: cleanOwner, repoFilter: repoFilter) {
                    Self.appendOrUpdate(&items, idxByID: &idxByID, item: mapped)
                }
            }

            let hasNext = project.items.pageInfo.hasNextPage
            let endCursor = project.items.pageInfo.endCursor ?? ""
            if !hasNext || endCursor.isEmpty {
                break
            }
            if seenCursors.contains(endCursor) {
                warnings.append("stopped pagination: repeated GraphQL cursor")
                break
            }
            if page == maxPages {
                warnings.append("truncated after \(maxPages) pages (\(items.count) project items loaded)")
                break
            }
            seenCursors.insert(endCursor)
            cursor = endCursor
        }

        let tracker = projectTitle.isEmpty ? targetBase : "\(targetBase) (\(projectTitle))"
        return TaskSourceSnapshot(
            tracker: tracker,
            root: root,
            readAt: now(),
            items: items,
            projectStatusOptions: statusOptions,
            warnings: warnings
        )
    }

    /// Fetches Projects v2 items and maps them into a schema-v1 `TaskListReport`.
    public func fetchProjectTaskList(
        owner: String,
        projectNumber: Int,
        repo: String? = nil,
        query: TaskQuery = TaskQuery(),
        token: String
    ) async throws -> TaskListReport {
        let snap = try await fetchProjectSnapshot(owner: owner, projectNumber: projectNumber, repo: repo, token: token)
        return snap.toTaskListReport(query: query)
    }

    /// Fetches Projects v2 items and maps them into a schema-v1 `KanbanReport`.
    public func fetchProjectKanbanBoard(
        owner: String,
        projectNumber: Int,
        repo: String? = nil,
        query: KanbanQuery = KanbanQuery(),
        token: String
    ) async throws -> KanbanReport {
        let snap = try await fetchProjectSnapshot(owner: owner, projectNumber: projectNumber, repo: repo, token: token)
        return snap.toKanbanReport(query: query)
    }

    // MARK: - HTTP Execution & ETag Cache

    private struct CachedGETResult {
        let data: Data
        let decodedItems: [SourceTaskItem]?
        let linkHeader: String?
        let cacheKey: String
    }

    private func performCachedGET(
        url: URL,
        token: String?,
        targetDescription: String
    ) async throws -> CachedGETResult {
        let cacheKey = url.absoluteString
        let cached = cache[cacheKey]

        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        applyHeaders(&request, token: token)
        if let cached {
            request.setValue(cached.etag, forHTTPHeaderField: "If-None-Match")
        }

        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            if Task.isCancelled { throw CancellationError() }
            throw GitHubClientError.transportError(error.localizedDescription)
        }

        guard let http = response as? HTTPURLResponse else {
            throw GitHubClientError.malformedResponse("non-HTTP response")
        }

        if http.statusCode == 304 {
            guard var entry = cached else {
                throw GitHubClientError.malformedResponse("HTTP 304 Not Modified without cached entry")
            }
            cacheHits += 1
            cacheSeq &+= 1
            if let freshETag = http.value(forHTTPHeaderField: "ETag")?.trimmingCharacters(in: .whitespacesAndNewlines),
               !freshETag.isEmpty {
                entry.etag = freshETag
            }
            if let freshLink = http.value(forHTTPHeaderField: "Link"), !freshLink.isEmpty {
                entry.linkHeader = freshLink
            }
            entry.lastUsedSeq = cacheSeq
            cache[cacheKey] = entry
            return CachedGETResult(
                data: entry.body,
                decodedItems: entry.decodedItems,
                linkHeader: entry.linkHeader,
                cacheKey: cacheKey
            )
        }

        if data.count > Self.maxResponseBytes {
            throw GitHubClientError.responseTooLarge(bytes: data.count, limit: Self.maxResponseBytes)
        }

        guard (200..<300).contains(http.statusCode) else {
            throw mapHTTPError(
                statusCode: http.statusCode,
                response: http,
                body: data,
                targetDescription: targetDescription,
                hasToken: token != nil
            )
        }

        cacheMisses += 1
        let linkHeader = http.value(forHTTPHeaderField: "Link")
        if let etag = http.value(forHTTPHeaderField: "ETag")?.trimmingCharacters(in: .whitespacesAndNewlines),
           !etag.isEmpty {
            storeCacheEntry(key: cacheKey, etag: etag, body: data, linkHeader: linkHeader)
        } else {
            cache.removeValue(forKey: cacheKey)
        }

        return CachedGETResult(
            data: data,
            decodedItems: nil,
            linkHeader: linkHeader,
            cacheKey: cacheKey
        )
    }

    private func storeCacheEntry(key: String, etag: String, body: Data, linkHeader: String?) {
        cacheSeq &+= 1
        cache[key] = CachedGET(etag: etag, body: body, decodedItems: nil, linkHeader: linkHeader, lastUsedSeq: cacheSeq)
        while cache.count > maxCacheEntries {
            if let oldestKey = cache.min(by: { $0.value.lastUsedSeq < $1.value.lastUsedSeq })?.key {
                cache.removeValue(forKey: oldestKey)
            } else {
                break
            }
        }
    }

    private func fetchProjectPage(
        baseURL: URL,
        owner: String,
        projectNumber: Int,
        ownerKind: String,
        cursor: String?,
        token: String,
        targetDescription: String
    ) async throws -> (GQLProjectV2, String) {
        let first = try await queryProjectOwner(
            baseURL: baseURL,
            owner: owner,
            projectNumber: projectNumber,
            ownerKind: ownerKind,
            cursor: cursor,
            token: token,
            targetDescription: targetDescription
        )
        if let proj = first.project {
            return (proj, ownerKind)
        }

        if cursor == nil, first.notFoundOwner {
            let fallbackKind = ownerKind == "user" ? "organization" : "user"
            let fallbackAttempt = try await queryProjectOwner(
                baseURL: baseURL,
                owner: owner,
                projectNumber: projectNumber,
                ownerKind: fallbackKind,
                cursor: cursor,
                token: token,
                targetDescription: targetDescription
            )
            if let fallbackProj = fallbackAttempt.project {
                return (fallbackProj, fallbackKind)
            }
            if let fallbackErr = fallbackAttempt.error {
                throw fallbackErr
            }
        }

        if let firstErr = first.error {
            throw firstErr
        }
        throw GitHubClientError.notFound(target: targetDescription, hasToken: true)
    }

    private struct GQLQueryOutcome {
        let project: GQLProjectV2?
        let notFoundOwner: Bool
        let error: GitHubClientError?
    }

    private func queryProjectOwner(
        baseURL: URL,
        owner: String,
        projectNumber: Int,
        ownerKind: String,
        cursor: String?,
        token: String,
        targetDescription: String
    ) async throws -> GQLQueryOutcome {
        let endpoint = baseURL.appendingPathComponent("graphql")
        let payload = GQLProjectRequest(
            query: Self.projectV2Query(ownerKind: ownerKind),
            variables: GQLProjectVariables(owner: owner, number: projectNumber, cursor: cursor)
        )
        let encoded: Data
        do {
            encoded = try encoder.encode(payload)
        } catch {
            throw GitHubClientError.malformedResponse("encode GraphQL request: \(error.localizedDescription)")
        }

        var request = URLRequest(url: endpoint)
        request.httpMethod = "POST"
        request.httpBody = encoded
        applyHeaders(&request, token: token)
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")

        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            if Task.isCancelled { throw CancellationError() }
            throw GitHubClientError.transportError(error.localizedDescription)
        }

        guard let http = response as? HTTPURLResponse else {
            throw GitHubClientError.malformedResponse("non-HTTP GraphQL response")
        }
        if data.count > Self.maxResponseBytes {
            throw GitHubClientError.responseTooLarge(bytes: data.count, limit: Self.maxResponseBytes)
        }
        guard (200..<300).contains(http.statusCode) else {
            throw mapHTTPError(
                statusCode: http.statusCode,
                response: http,
                body: data,
                targetDescription: targetDescription,
                hasToken: true
            )
        }

        let decoded: GQLProjectResponse
        do {
            decoded = try decoder.decode(GQLProjectResponse.self, from: data)
        } catch {
            throw GitHubClientError.malformedResponse("decode GraphQL response: \(error.localizedDescription)")
        }

        let ownerObj = ownerKind == "organization" ? decoded.data?.organization : decoded.data?.user
        if let project = ownerObj?.projectV2 {
            return GQLQueryOutcome(project: project, notFoundOwner: false, error: nil)
        }

        if let errors = decoded.errors, !errors.isEmpty {
            let allNotFound = errors.allSatisfy { $0.type == "NOT_FOUND" }
            let joined = errors.compactMap { e -> String? in
                let msg = Sanitize.line(e.message ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                return msg.isEmpty ? nil : msg
            }.joined(separator: "; ")
            let err = GitHubClientError.graphQLError(
                type: errors.first?.type,
                message: joined.isEmpty ? "unknown GraphQL error" : joined
            )
            return GQLQueryOutcome(project: nil, notFoundOwner: allNotFound, error: err)
        }

        return GQLQueryOutcome(project: nil, notFoundOwner: true, error: nil)
    }

    private func applyHeaders(_ request: inout URLRequest, token: String?) {
        request.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
        request.setValue(Self.apiVersion, forHTTPHeaderField: "X-GitHub-Api-Version")
        request.setValue(Self.userAgent, forHTTPHeaderField: "User-Agent")
        if let token, !token.isEmpty {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
    }

    private func mapHTTPError(
        statusCode: Int,
        response: HTTPURLResponse,
        body: Data,
        targetDescription: String,
        hasToken: Bool
    ) -> GitHubClientError {
        let rawMsg = (try? decoder.decode(APIErrorBody.self, from: body))?.message
        let cleanMsg = rawMsg.map { Sanitize.line($0).trimmingCharacters(in: .whitespacesAndNewlines) }
        let msg = (cleanMsg?.isEmpty == false) ? cleanMsg : nil

        switch statusCode {
        case 401:
            return .unauthorized(message: msg)
        case 403, 429:
            let remaining = response.value(forHTTPHeaderField: "X-RateLimit-Remaining")?.trimmingCharacters(in: .whitespacesAndNewlines)
            let isPrimary = remaining == "0"
            let resetAt = response.value(forHTTPHeaderField: "X-RateLimit-Reset")
                .flatMap { TimeInterval($0.trimmingCharacters(in: .whitespacesAndNewlines)) }
                .flatMap { $0 > 0 ? Date(timeIntervalSince1970: $0) : nil }
            let retryAfterSeconds = Self.parseRetryAfterSeconds(
                response.value(forHTTPHeaderField: "Retry-After"),
                now: now()
            )
            let lowerMsg = (msg ?? "").lowercased()
            let isSecondary = retryAfterSeconds != nil || lowerMsg.contains("secondary rate limit")
            if isPrimary || isSecondary || statusCode == 429 || lowerMsg.contains("rate limit") {
                return .rateLimited(
                    statusCode: statusCode,
                    resetAt: resetAt,
                    retryAfterSeconds: retryAfterSeconds,
                    isSecondary: isSecondary && !isPrimary,
                    message: msg
                )
            }
            return .forbidden(message: msg)
        case 404:
            return .notFound(target: targetDescription, hasToken: hasToken)
        default:
            return .httpStatus(statusCode: statusCode, message: msg)
        }
    }

    // MARK: - URL, Link, and Parsing Helpers

    static func validateBaseURL(_ url: URL, allowInsecureHTTP: Bool) throws -> URL {
        guard let components = URLComponents(url: url, resolvingAgainstBaseURL: true),
              let scheme = components.scheme?.lowercased(),
              let host = components.host, !host.isEmpty else {
            throw GitHubClientError.invalidURL(url.absoluteString)
        }
        guard components.user == nil && components.password == nil else {
            throw GitHubClientError.unsafeURL(url.absoluteString)
        }
        switch scheme {
        case "https":
            break
        case "http":
            if !allowInsecureHTTP && !isLoopbackHost(host) {
                throw GitHubClientError.unsafeURL(url.absoluteString)
            }
        default:
            throw GitHubClientError.unsafeURL(url.absoluteString)
        }

        var normalized = components
        normalized.scheme = scheme
        normalized.host = host.lowercased()
        normalized.query = nil
        normalized.fragment = nil
        while normalized.path.hasSuffix("/") {
            normalized.path.removeLast()
        }
        guard let cleanURL = normalized.url else {
            throw GitHubClientError.invalidURL(url.absoluteString)
        }
        return cleanURL
    }

    static func isLoopbackHost(_ host: String) -> Bool {
        let lower = host.lowercased()
        return lower == "localhost" || lower == "127.0.0.1" || lower == "::1" || lower == "[::1]"
    }

    static func sameOrigin(_ a: URL, _ b: URL) -> Bool {
        guard let ca = URLComponents(url: a, resolvingAgainstBaseURL: true),
              let cb = URLComponents(url: b, resolvingAgainstBaseURL: true),
              let sa = ca.scheme?.lowercased(),
              let sb = cb.scheme?.lowercased(),
              let ha = ca.host?.lowercased(),
              let hb = cb.host?.lowercased() else {
            return false
        }
        return sa == sb && ha == hb && effectivePort(scheme: sa, port: ca.port) == effectivePort(scheme: sb, port: cb.port)
    }

    private static func effectivePort(scheme: String, port: Int?) -> Int? {
        if let port { return port }
        switch scheme {
        case "https": return 443
        case "http": return 80
        default: return nil
        }
    }

    private static func buildIssuesURL(baseURL: URL, ref: GitHubRepoRef, state: GitHubIssueState) throws -> URL {
        guard var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: true) else {
            throw GitHubClientError.invalidURL(baseURL.absoluteString)
        }
        let basePath = components.path
        components.path = "\(basePath)/repos/\(ref.owner)/\(ref.repo)/issues"
        components.queryItems = [
            URLQueryItem(name: "direction", value: "desc"),
            URLQueryItem(name: "per_page", value: String(Self.defaultPerPage)),
            URLQueryItem(name: "sort", value: "updated"),
            URLQueryItem(name: "state", value: state.rawValue),
        ]
        guard let url = components.url else {
            throw GitHubClientError.invalidURL(baseURL.absoluteString)
        }
        return url
    }

    /// Parses RFC 8288 `Link` header and extracts the `rel="next"` target URL.
    static func parseNextLink(_ header: String?) -> String? {
        guard let header, !header.isEmpty else { return nil }
        var idx = header.startIndex
        while idx < header.endIndex {
            guard let open = header[idx...].firstIndex(of: "<") else { break }
            let afterOpen = header.index(after: open)
            guard let close = header[afterOpen...].firstIndex(of: ">") else { break }
            let href = String(header[afterOpen..<close])
            let afterClose = header.index(after: close)

            let nextComma = header[afterClose...].firstIndex(of: ",") ?? header.endIndex
            let paramsSlice = header[afterClose..<nextComma]
            for rawParam in paramsSlice.split(separator: ";") {
                let param = rawParam.trimmingCharacters(in: .whitespacesAndNewlines)
                if param == #"rel="next""# || param == "rel=next" {
                    return href.isEmpty ? nil : href
                }
            }
            idx = nextComma < header.endIndex ? header.index(after: nextComma) : header.endIndex
        }
        return nil
    }

    static func parseRetryAfterSeconds(_ raw: String?, now: Date) -> Int? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        if let secs = Int(trimmed) {
            return max(0, secs)
        }
        let formats = [
            "EEE, dd MMM yyyy HH:mm:ss zzz",
            "EEEE, dd-MMM-yy HH:mm:ss zzz",
            "EEE MMM d HH:mm:ss yyyy",
        ]
        for fmt in formats {
            let df = DateFormatter()
            df.locale = Locale(identifier: "en_US_POSIX")
            df.timeZone = TimeZone(secondsFromGMT: 0)
            df.dateFormat = fmt
            if let date = df.date(from: trimmed) {
                return max(0, Int(date.timeIntervalSince(now).rounded()))
            }
        }
        return nil
    }
}
