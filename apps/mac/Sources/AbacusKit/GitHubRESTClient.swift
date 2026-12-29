import Foundation

/// Configuration for `GitHubRESTClient`, supporting zero-auth public GitHub REST Issues
/// and token-authenticated private repositories or GitHub Projects v2 over HTTPS.
///
/// 100% App Store sandbox-safe: uses only `URLSession` over HTTPS (`com.apple.security.network.client`),
/// never invokes subprocesses or the `gh` CLI.
public struct GitHubSourceConfig: Codable, Sendable, Equatable {
    public static let defaultBaseURL = URL(string: "https://api.github.com")!
    public static let defaultState = "all"
    public static let defaultMaxPages = 5
    public static let maxAllowedPages = 20
    public static let defaultRequestTimeout: TimeInterval = 15

    /// GitHub user or organization login (required).
    public var owner: String
    /// Repository name. Required in REST Issues mode; optional in Projects v2 mode.
    public var repo: String?
    /// When set and `> 0`, selects GitHub Projects v2 GraphQL mode (requires `token`).
    public var projectNumber: Int?
    /// Optional PAT / fine-grained token. Public REST repos work with `nil`.
    public var token: String?
    /// GitHub API origin (defaults to `https://api.github.com`).
    public var baseURL: URL
    /// Permits plain `http://` against non-loopback hosts (only for controlled tests/proxies).
    public var allowInsecureHTTP: Bool
    /// REST issue state filter: `"open"`, `"closed"`, or `"all"`.
    public var state: String
    /// Maximum API pages fetched per request (`1...20`, default `5`).
    public var maxPages: Int
    /// Per-request network timeout in seconds (default `15`).
    public var requestTimeout: TimeInterval

    public init(
        owner: String,
        repo: String? = nil,
        projectNumber: Int? = nil,
        token: String? = nil,
        baseURL: URL = GitHubSourceConfig.defaultBaseURL,
        allowInsecureHTTP: Bool = false,
        state: String = GitHubSourceConfig.defaultState,
        maxPages: Int = GitHubSourceConfig.defaultMaxPages,
        requestTimeout: TimeInterval = GitHubSourceConfig.defaultRequestTimeout
    ) {
        self.owner = owner
        self.repo = repo
        self.projectNumber = projectNumber
        self.token = token
        self.baseURL = baseURL
        self.allowInsecureHTTP = allowInsecureHTTP
        self.state = state
        self.maxPages = maxPages
        self.requestTimeout = requestTimeout
    }

    /// Human-readable tracker label placed into `TaskListReport.tracker` and `KanbanReport.tracker`.
    public var trackerName: String {
        if let projectNumber, projectNumber > 0 {
            if let repo, !repo.isEmpty {
                return "\(owner)/\(repo) (project #\(projectNumber))"
            }
            return "\(owner)/#\(projectNumber)"
        }
        return "\(owner)/\(repo ?? "")"
    }

    /// Canonical stable source identifier.
    public var canonicalRoot: String {
        if let projectNumber, projectNumber > 0 {
            if let repo, !repo.isEmpty {
                return "github:\(owner)/\(repo)/project/\(projectNumber)"
            }
            return "github:\(owner)/project/\(projectNumber)"
        }
        return "github:\(owner)/\(repo ?? "")"
    }

    /// Parses `"owner/repo"`, `"https://github.com/owner/repo[.git]"`, or
    /// `"git@github.com:owner/repo[.git]"` into validated `(owner, repo)`.
    public static func parseRepoSlug(_ raw: String) throws -> (owner: String, repo: String) {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else {
            throw GitHubClientError.invalidConfig("empty GitHub repository slug")
        }

        if s.hasPrefix("git@github.com:") {
            s = String(s.dropFirst("git@github.com:".count))
        } else if s.hasPrefix("https://") || s.hasPrefix("http://") {
            guard let url = URL(string: s), let host = url.host else {
                throw GitHubClientError.invalidConfig("invalid GitHub URL \(Sanitize.line(raw))")
            }
            guard host.caseInsensitiveCompare("github.com") == .orderedSame else {
                throw GitHubClientError.invalidConfig("expected github.com URL, got host \(Sanitize.line(host))")
            }
            if url.query != nil || url.fragment != nil {
                throw GitHubClientError.invalidConfig("unexpected query or fragment in GitHub URL")
            }
            s = url.path
        }

        s = s.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        if s.hasSuffix(".git") {
            s = String(s.dropLast(4))
        }
        let parts = s.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 2 else {
            throw GitHubClientError.invalidConfig("expected owner/repo, got \(Sanitize.line(raw))")
        }
        let owner = parts[0]
        let repo = parts[1]
        try validateSegment(field: "owner", value: owner)
        try validateSegment(field: "repo", value: repo)
        return (owner, repo)
    }

    /// Validates and normalizes the configuration.
    public func validated() throws -> GitHubSourceConfig {
        let trimmedOwner = owner.trimmingCharacters(in: .whitespacesAndNewlines)
        try Self.validateSegment(field: "owner", value: trimmedOwner)

        let trimmedRepo = repo?.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedRepo: String? = (trimmedRepo?.isEmpty == false) ? trimmedRepo : nil
        if let normalizedRepo {
            try Self.validateSegment(field: "repo", value: normalizedRepo)
        }

        if let projectNumber, projectNumber < 0 {
            throw GitHubClientError.invalidConfig("invalid GitHub project number \(projectNumber)")
        }
        let activeProject: Int? = (projectNumber ?? 0) > 0 ? projectNumber : nil
        if normalizedRepo == nil && activeProject == nil {
            throw GitHubClientError.invalidConfig("GitHub source requires either repo or projectNumber > 0")
        }

        let trimmedToken = token?.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedToken: String? = (trimmedToken?.isEmpty == false) ? trimmedToken : nil
        if activeProject != nil && normalizedToken == nil {
            throw GitHubClientError.invalidConfig(
                "GitHub Projects v2 requires a token (GitHub GraphQL API does not allow unauthenticated requests)"
            )
        }

        let normalizedBase = try Self.validateBaseURL(baseURL, allowInsecureHTTP: allowInsecureHTTP)

        let normalizedState = state.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let finalState = normalizedState.isEmpty ? Self.defaultState : normalizedState
        guard finalState == "open" || finalState == "closed" || finalState == "all" else {
            throw GitHubClientError.invalidConfig(
                "invalid GitHub issue state \(Sanitize.line(state)) (expected open, closed, or all)"
            )
        }

        let clampedPages: Int
        if maxPages <= 0 {
            clampedPages = Self.defaultMaxPages
        } else {
            clampedPages = min(maxPages, Self.maxAllowedPages)
        }
        let timeout = requestTimeout > 0 ? requestTimeout : Self.defaultRequestTimeout

        return GitHubSourceConfig(
            owner: trimmedOwner,
            repo: normalizedRepo,
            projectNumber: activeProject,
            token: normalizedToken,
            baseURL: normalizedBase,
            allowInsecureHTTP: allowInsecureHTTP,
            state: finalState,
            maxPages: clampedPages,
            requestTimeout: timeout
        )
    }

    private static func validateSegment(field: String, value: String) throws {
        guard !value.isEmpty, value.count <= 100, value != ".", value != "..", !value.contains("..") else {
            throw GitHubClientError.invalidConfig("invalid GitHub \(field) \(Sanitize.line(value))")
        }
        let scalars = Array(value.unicodeScalars)
        guard let first = scalars.first, isASCIIAlphaNumeric(first) else {
            throw GitHubClientError.invalidConfig("invalid GitHub \(field) \(Sanitize.line(value))")
        }
        for scalar in scalars {
            guard isASCIIAlphaNumeric(scalar) || scalar == "_" || scalar == "." || scalar == "-" else {
                throw GitHubClientError.invalidConfig("invalid GitHub \(field) \(Sanitize.line(value))")
            }
        }
    }

    private static func isASCIIAlphaNumeric(_ u: UnicodeScalar) -> Bool {
        (u.value >= 0x30 && u.value <= 0x39)
            || (u.value >= 0x41 && u.value <= 0x5A)
            || (u.value >= 0x61 && u.value <= 0x7A)
    }

    private static func validateBaseURL(_ url: URL, allowInsecureHTTP: Bool) throws -> URL {
        guard let scheme = url.scheme?.lowercased(), let host = url.host, !host.isEmpty else {
            throw GitHubClientError.invalidConfig("invalid GitHub base URL: missing scheme or host")
        }
        switch scheme {
        case "https":
            break
        case "http":
            if !allowInsecureHTTP && !isLoopbackHost(host) {
                throw GitHubClientError.invalidConfig(
                    "GitHub base URL must use https for non-loopback host \(Sanitize.line(host))"
                )
            }
        default:
            throw GitHubClientError.invalidConfig("unsupported GitHub base URL scheme \(Sanitize.line(scheme))")
        }

        // Normalize trailing slash so path concatenation stays consistent.
        var str = url.absoluteString
        while str.hasSuffix("/") {
            str.removeLast()
        }
        guard let normalized = URL(string: str) else {
            throw GitHubClientError.invalidConfig("invalid GitHub base URL")
        }
        return normalized
    }

    private static func isLoopbackHost(_ host: String) -> Bool {
        let lower = host.lowercased()
        if lower == "localhost" || lower == "::1" || lower == "[::1]" {
            return true
        }
        return lower.hasPrefix("127.")
    }
}

/// Errors produced by `GitHubRESTClient`. Error messages never include the configured token.
public enum GitHubClientError: Error, Sendable, Equatable {
    case invalidConfig(String)
    case unauthorized(String)
    case rateLimited(statusCode: Int, resetAt: Date?, retryAfterSeconds: Int?, unauthenticated: Bool)
    case accessDenied(statusCode: Int, message: String)
    case notFound(target: String, unauthenticated: Bool)
    case httpError(statusCode: Int, message: String)
    case graphQLError(String)
    case responseTooLarge(limit: Int)
    case decodingFailed(String)
    case networkError(String)

    public var userMessage: String {
        switch self {
        case .invalidConfig(let msg):
            return Sanitize.line(msg)
        case .unauthorized(let msg):
            return msg.isEmpty
                ? "GitHub authentication failed (HTTP 401): check token."
                : "GitHub authentication failed (HTTP 401): \(Sanitize.line(msg))"
        case .rateLimited(let status, let resetAt, let retryAfter, let unauthenticated):
            var details: [String] = ["HTTP \(status)"]
            if let resetAt {
                details.append("resets at \(GitHubRESTClient.formatISO8601(resetAt))")
            }
            if let retryAfter {
                details.append("retry after \(retryAfter)s")
            }
            let suffix = unauthenticated ? "; configure a GitHub token for higher limits" : ""
            return "GitHub API rate limit exceeded (\(details.joined(separator: ", ")))\(suffix)"
        case .accessDenied(let status, let msg):
            return msg.isEmpty
                ? "GitHub API access denied (HTTP \(status))"
                : "GitHub API access denied (HTTP \(status)): \(Sanitize.line(msg))"
        case .notFound(let target, let unauthenticated):
            let hint = unauthenticated ? "; if private, configure a token" : ""
            return "GitHub \(Sanitize.line(target)) not found (HTTP 404\(hint))"
        case .httpError(let status, let msg):
            return msg.isEmpty
                ? "GitHub API error (HTTP \(status))"
                : "GitHub API error (HTTP \(status)): \(Sanitize.line(msg))"
        case .graphQLError(let msg):
            return "GitHub GraphQL error: \(Sanitize.line(msg))"
        case .responseTooLarge(let limit):
            return "GitHub API response exceeded \(limit / (1024 * 1024)) MiB limit."
        case .decodingFailed(let msg):
            return "GitHub API response could not be decoded: \(Sanitize.line(msg))"
        case .networkError(let msg):
            return "GitHub request failed: \(Sanitize.line(msg))"
        }
    }

    /// Maps into `AbacusError` so callers can surface GitHub failures through standard Abacus UI handling.
    public var abacusError: AbacusError {
        switch self {
        case .invalidConfig:
            return .tool(code: .needsSetup, message: userMessage, retryable: false)
        case .unauthorized:
            return .tool(code: .needsSetup, message: userMessage, retryable: false)
        case .rateLimited(_, _, let retryAfter, _):
            return .busy(retryAfterMs: retryAfter.map { $0 * 1000 })
        case .accessDenied:
            return .tool(code: .refused, message: userMessage, retryable: false)
        case .notFound:
            return .tool(code: .notFound, message: userMessage, retryable: false)
        case .httpError(let status, _):
            return .tool(code: .failed, message: userMessage, retryable: status >= 500)
        case .graphQLError:
            return .tool(code: .failed, message: userMessage, retryable: false)
        case .responseTooLarge(let limit):
            return .outputTooLarge(limit: limit)
        case .decodingFailed(let msg):
            return .malformedOutput("github: \(Sanitize.line(msg))")
        case .networkError:
            return .tool(code: .notConnected, message: userMessage, retryable: true)
        }
    }
}

/// Snapshot of GitHub HTTP rate-limit headers from the most recent response.
public struct GitHubRateLimit: Sendable, Equatable {
    public var limit: Int?
    public var remaining: Int?
    public var resetAt: Date?
    public var resource: String?

    public init(limit: Int? = nil, remaining: Int? = nil, resetAt: Date? = nil, resource: String? = nil) {
        self.limit = limit
        self.remaining = remaining
        self.resetAt = resetAt
        self.resource = resource
    }
}

/// Diagnostic counters for `GitHubRESTClient`'s in-memory ETag / `304 Not Modified` cache.
public struct GitHubCacheStats: Sendable, Equatable {
    public var hits304: Int
    public var misses200: Int
    public var entries: Int

    public init(hits304: Int = 0, misses200: Int = 0, entries: Int = 0) {
        self.hits304 = hits304
        self.misses200 = misses200
        self.entries = entries
    }
}

/// Provider-neutral task representation mapped from a GitHub REST Issue or Projects v2 item.
public struct GitHubTaskItem: Sendable, Equatable, Identifiable {
    public var id: String
    public var title: String
    public var body: String
    public var status: TaskStatus
    /// Raw Projects v2 `Status` single-select option (e.g. `"In Review"`), when available.
    public var projectStatusColumn: String?
    public var priority: Int
    public var type: String
    public var assignee: String?
    public var labels: [String]
    public var createdAt: String?
    public var updatedAt: String?
    public var closedAt: String?
    public var comments: Int
    public var dependsOn: [String]
    public var workspace: String?

    public init(
        id: String,
        title: String,
        body: String = "",
        status: TaskStatus,
        projectStatusColumn: String? = nil,
        priority: Int = 2,
        type: String = "task",
        assignee: String? = nil,
        labels: [String] = [],
        createdAt: String? = nil,
        updatedAt: String? = nil,
        closedAt: String? = nil,
        comments: Int = 0,
        dependsOn: [String] = [],
        workspace: String? = nil
    ) {
        self.id = id
        self.title = title
        self.body = body
        self.status = status
        self.projectStatusColumn = projectStatusColumn
        self.priority = priority
        self.type = type
        self.assignee = assignee
        self.labels = labels
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.closedAt = closedAt
        self.comments = comments
        self.dependsOn = dependsOn
        self.workspace = workspace
    }
}

/// Output of a live or ETag-revalidated fetch from GitHub.
public struct GitHubFetchResult: Sendable, Equatable {
    public var items: [GitHubTaskItem]
    public var tracker: String
    public var warnings: [String]
    public var readAt: Date

    public init(items: [GitHubTaskItem], tracker: String, warnings: [String] = [], readAt: Date) {
        self.items = items
        self.tracker = tracker
        self.warnings = warnings
        self.readAt = readAt
    }
}

/// Pure `URLSession` HTTPS client for GitHub REST Issues and GitHub Projects v2 (GraphQL),
/// designed for App Store sandboxed macOS and iOS builds.
///
/// Features:
/// - Zero subprocesses / zero `gh` CLI dependency (`Foundation` + `URLSession` only).
/// - Per-URL `ETag` / `If-None-Match` caching so `304 Not Modified` responses serve from memory
///   without consuming GitHub API rate-limit quota.
/// - Hardened `Link: rel="next"` and GraphQL cursor pagination (same-origin enforcement,
///   loop guards, max-page cap, and cross-page deduplication).
/// - Direct mapping into schema-v1 `TaskListReport` and `KanbanReport`.
public actor GitHubRESTClient {
    public static let apiVersionHeader = "2022-11-28"
    public static let userAgentHeader = "abacus-mac-github-client"
    public static let maxResponseBytes = 16 * 1024 * 1024 // 16 MiB
    public static let maxCachedETagEntries = 128

    private struct CachedETagEntry: Sendable {
        let etag: String
        let data: Data
        let linkHeader: String?
        let storedAt: Date
    }

    public let config: GitHubSourceConfig
    public private(set) var lastRateLimit: GitHubRateLimit?
    public private(set) var cacheStats = GitHubCacheStats()

    private let session: URLSession
    private let clock: @Sendable () -> Date
    private var etagCache: [String: CachedETagEntry] = [:]
    private var resolvedProjectOwnerKind: String?

    public init(
        config: GitHubSourceConfig,
        session: URLSession? = nil,
        clock: @escaping @Sendable () -> Date = { Date() }
    ) throws {
        let validated = try config.validated()
        self.config = validated
        self.session = session ?? Self.makeDefaultSession(timeout: validated.requestTimeout)
        self.clock = clock
    }

    /// Clears cached ETag responses and cached Projects v2 owner resolution.
    public func clearCache() {
        etagCache.removeAll()
        resolvedProjectOwnerKind = nil
        cacheStats.entries = 0
    }

    /// Fetches tasks using Projects v2 GraphQL when `config.projectNumber != nil`,
    /// otherwise GitHub REST repository issues.
    public func fetchTasks() async throws -> GitHubFetchResult {
        if config.projectNumber != nil {
            return try await fetchProjectItems()
        }
        return try await fetchIssues()
    }

    /// Fetches repository issues via the GitHub REST API with ETag/304 caching and hardened pagination.
    public func fetchIssues() async throws -> GitHubFetchResult {
        guard let repo = config.repo, !repo.isEmpty else {
            throw GitHubClientError.invalidConfig("GitHub REST issues mode requires config.repo")
        }

        let ownerEsc = Self.escapePathSegment(config.owner)
        let repoEsc = Self.escapePathSegment(repo)
        guard var components = URLComponents(string: "\(config.baseURL.absoluteString)/repos/\(ownerEsc)/\(repoEsc)/issues") else {
            throw GitHubClientError.invalidConfig("unable to construct GitHub issues URL")
        }
        components.queryItems = [
            URLQueryItem(name: "state", value: config.state),
            URLQueryItem(name: "per_page", value: "100"),
            URLQueryItem(name: "sort", value: "updated"),
            URLQueryItem(name: "direction", value: "desc"),
        ]
        guard let initialURL = components.url else {
            throw GitHubClientError.invalidConfig("unable to construct GitHub issues URL")
        }

        let workspace = "\(config.owner)/\(repo)"
        var nextURL: URL? = initialURL
        var visitedURLs: Set<String> = [initialURL.absoluteString]
        var seenNumbers: Set<Int> = []
        var items: [GitHubTaskItem] = []
        var warnings: [String] = []

        for page in 1...config.maxPages {
            guard let currentURL = nextURL else { break }
            let (data, linkHeader) = try await performCachedGET(url: currentURL)

            let rawIssues: [RESTIssue]
            do {
                rawIssues = try JSONDecoder().decode([RESTIssue].self, from: data)
            } catch {
                throw GitHubClientError.decodingFailed("issues page \(page): \(error.localizedDescription)")
            }

            for raw in rawIssues {
                if raw.pullRequest != nil {
                    continue // GitHub's /issues endpoint includes pull requests.
                }
                if seenNumbers.insert(raw.number).inserted {
                    items.append(Self.mapRESTIssue(raw, qualifyRepo: nil, workspace: workspace))
                }
            }

            if let linkHeader, let nextHref = Self.parseNextLink(linkHeader) {
                guard let resolved = URL(string: nextHref, relativeTo: config.baseURL)?.absoluteURL,
                      Self.sameOrigin(resolved, config.baseURL)
                else {
                    warnings.append("stopped pagination: Link header pointed outside GitHub API origin")
                    break
                }
                let nextKey = resolved.absoluteString
                if visitedURLs.contains(nextKey) {
                    warnings.append("stopped pagination: repeated next page URL")
                    break
                }
                if page == config.maxPages {
                    warnings.append("truncated after \(config.maxPages) pages (\(items.count) issues loaded)")
                    break
                }
                visitedURLs.insert(nextKey)
                nextURL = resolved
            } else {
                nextURL = nil
            }
        }

        return GitHubFetchResult(
            items: items,
            tracker: config.trackerName,
            warnings: warnings,
            readAt: clock()
        )
    }

    /// Fetches GitHub Projects v2 items via GraphQL with user→organization fallback and cursor loop guards.
    public func fetchProjectItems() async throws -> GitHubFetchResult {
        guard let projectNumber = config.projectNumber, projectNumber > 0 else {
            throw GitHubClientError.invalidConfig("GitHub Projects v2 requires config.projectNumber > 0")
        }
        guard config.token != nil else {
            throw GitHubClientError.invalidConfig("GitHub Projects v2 requires a token")
        }

        var ownerKind = resolvedProjectOwnerKind ?? "user"
        var projectTitle = ""
        var items: [GitHubTaskItem] = []
        var warnings: [String] = []
        var cursor: String? = nil
        var visitedCursors: Set<String> = []
        var seenIDs: Set<String> = []

        for page in 1...config.maxPages {
            let (project, resolvedKind) = try await fetchProjectPage(
                ownerKind: ownerKind,
                projectNumber: projectNumber,
                cursor: cursor
            )
            ownerKind = resolvedKind
            guard let project else {
                throw GitHubClientError.notFound(
                    target: "\(config.owner)/#\(projectNumber)",
                    unauthenticated: false
                )
            }
            resolvedProjectOwnerKind = resolvedKind
            if projectTitle.isEmpty, let title = project.title, !title.isEmpty {
                projectTitle = Sanitize.line(title)
            }

            for node in (project.items.nodes ?? []).compactMap({ $0 }) {
                if node.isArchived == true || node.content == nil {
                    continue
                }
                if let mapped = mapProjectNode(node), seenIDs.insert(mapped.id).inserted {
                    items.append(mapped)
                }
            }

            guard project.items.pageInfo.hasNextPage,
                  let endCursor = project.items.pageInfo.endCursor,
                  !endCursor.isEmpty
            else {
                break
            }
            if visitedCursors.contains(endCursor) {
                warnings.append("stopped pagination: repeated GraphQL cursor")
                break
            }
            if page == config.maxPages {
                warnings.append("truncated after \(config.maxPages) pages (\(items.count) project items loaded)")
                break
            }
            visitedCursors.insert(endCursor)
            cursor = endCursor
        }

        let tracker = projectTitle.isEmpty ? config.trackerName : "\(config.trackerName) (\(projectTitle))"
        return GitHubFetchResult(
            items: items,
            tracker: tracker,
            warnings: warnings,
            readAt: clock()
        )
    }

    /// Fetches tasks and maps them into a schema-v1 `TaskListReport`.
    public func taskList(_ query: TaskQuery = TaskQuery()) async throws -> TaskListReport {
        let fetched = try await fetchTasks()
        return buildTaskListReport(from: fetched, query: query)
    }

    /// Fetches tasks and maps them into a schema-v1 `KanbanReport`.
    public func taskBoard(_ query: KanbanQuery = KanbanQuery()) async throws -> KanbanReport {
        let fetched = try await fetchTasks()
        return buildKanbanReport(from: fetched, query: query)
    }

    // MARK: - HTTP & ETag Cache

    private static func makeDefaultSession(timeout: TimeInterval) -> URLSession {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.urlCache = nil
        cfg.requestCachePolicy = .reloadIgnoringLocalCacheData
        cfg.timeoutIntervalForRequest = timeout
        cfg.timeoutIntervalForResource = max(timeout * 2, 30)
        cfg.httpCookieAcceptPolicy = .never
        cfg.httpShouldSetCookies = false
        return URLSession(configuration: cfg)
    }

    private func buildRequest(url: URL, method: String) -> URLRequest {
        var req = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: config.requestTimeout)
        req.httpMethod = method
        req.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
        req.setValue(Self.apiVersionHeader, forHTTPHeaderField: "X-GitHub-Api-Version")
        req.setValue(Self.userAgentHeader, forHTTPHeaderField: "User-Agent")
        if let token = config.token, Self.sameOrigin(url, config.baseURL) {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        return req
    }

    private func performCachedGET(url: URL) async throws -> (Data, String?) {
        let cacheKey = url.absoluteString
        let cached = etagCache[cacheKey]

        var request = buildRequest(url: url, method: "GET")
        if let cached {
            request.setValue(cached.etag, forHTTPHeaderField: "If-None-Match")
        }

        let (data, http) = try await executeHTTP(request)
        recordRateLimit(from: http)

        if http.statusCode == 304 {
            if let cached {
                cacheStats.hits304 += 1
                let link = http.value(forHTTPHeaderField: "Link") ?? cached.linkHeader
                return (cached.data, link)
            }
            // Unexpected 304 without a local cache entry: retry once unconditionally.
            let freshReq = buildRequest(url: url, method: "GET")
            let (freshData, freshHTTP) = try await executeHTTP(freshReq)
            recordRateLimit(from: freshHTTP)
            return try handleGETResponse(cacheKey: cacheKey, data: freshData, http: freshHTTP)
        }

        return try handleGETResponse(cacheKey: cacheKey, data: data, http: http)
    }

    private func handleGETResponse(cacheKey: String, data: Data, http: HTTPURLResponse) throws -> (Data, String?) {
        guard (200...299).contains(http.statusCode) else {
            throw mapHTTPError(statusCode: http.statusCode, http: http, body: data)
        }
        guard data.count <= Self.maxResponseBytes else {
            throw GitHubClientError.responseTooLarge(limit: Self.maxResponseBytes)
        }

        cacheStats.misses200 += 1
        let linkHeader = http.value(forHTTPHeaderField: "Link")
        if let rawETag = http.value(forHTTPHeaderField: "ETag")?.trimmingCharacters(in: .whitespacesAndNewlines),
           !rawETag.isEmpty
        {
            storeETagEntry(
                key: cacheKey,
                entry: CachedETagEntry(etag: rawETag, data: data, linkHeader: linkHeader, storedAt: clock())
            )
        }
        return (data, linkHeader)
    }

    private func storeETagEntry(key: String, entry: CachedETagEntry) {
        if etagCache[key] == nil, etagCache.count >= Self.maxCachedETagEntries {
            if let oldest = etagCache.min(by: { $0.value.storedAt < $1.value.storedAt })?.key {
                etagCache.removeValue(forKey: oldest)
            }
        }
        etagCache[key] = entry
        cacheStats.entries = etagCache.count
    }

    private func executeHTTP(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            throw GitHubClientError.networkError(error.localizedDescription)
        }
        guard let http = response as? HTTPURLResponse else {
            throw GitHubClientError.networkError("non-HTTP response received")
        }
        if data.count > Self.maxResponseBytes {
            throw GitHubClientError.responseTooLarge(limit: Self.maxResponseBytes)
        }
        return (data, http)
    }

    private func recordRateLimit(from http: HTTPURLResponse) {
        let limit = http.value(forHTTPHeaderField: "X-RateLimit-Limit").flatMap { Int($0.trimmingCharacters(in: .whitespaces)) }
        let remaining = http.value(forHTTPHeaderField: "X-RateLimit-Remaining").flatMap { Int($0.trimmingCharacters(in: .whitespaces)) }
        let reset = http.value(forHTTPHeaderField: "X-RateLimit-Reset")
            .flatMap { TimeInterval($0.trimmingCharacters(in: .whitespaces)) }
            .flatMap { $0 > 0 ? Date(timeIntervalSince1970: $0) : nil }
        let resource = http.value(forHTTPHeaderField: "X-RateLimit-Resource")?.trimmingCharacters(in: .whitespaces)
        if limit != nil || remaining != nil || reset != nil || resource != nil {
            lastRateLimit = GitHubRateLimit(limit: limit, remaining: remaining, resetAt: reset, resource: resource)
        }
    }

    private func mapHTTPError(statusCode: Int, http: HTTPURLResponse, body: Data) -> GitHubClientError {
        let apiMessage = (try? JSONDecoder().decode(APIErrorBody.self, from: body))?.message?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let safeMessage = redactToken(Sanitize.line(apiMessage))
        let unauthenticated = config.token == nil

        switch statusCode {
        case 401:
            return .unauthorized(safeMessage)
        case 403, 429:
            let remaining = http.value(forHTTPHeaderField: "X-RateLimit-Remaining")?.trimmingCharacters(in: .whitespaces)
            let retryAfter = http.value(forHTTPHeaderField: "Retry-After")
                .flatMap { Int($0.trimmingCharacters(in: .whitespaces)) }
                .flatMap { $0 > 0 ? $0 : nil }
            let resetAt = http.value(forHTTPHeaderField: "X-RateLimit-Reset")
                .flatMap { TimeInterval($0.trimmingCharacters(in: .whitespaces)) }
                .flatMap { $0 > 0 ? Date(timeIntervalSince1970: $0) : nil }
            if remaining == "0" || statusCode == 429 || retryAfter != nil {
                return .rateLimited(
                    statusCode: statusCode,
                    resetAt: resetAt,
                    retryAfterSeconds: retryAfter,
                    unauthenticated: unauthenticated
                )
            }
            return .accessDenied(statusCode: statusCode, message: safeMessage)
        case 404:
            return .notFound(target: config.trackerName, unauthenticated: unauthenticated)
        default:
            return .httpError(statusCode: statusCode, message: safeMessage)
        }
    }

    private func redactToken(_ text: String) -> String {
        guard let token = config.token, !token.isEmpty else { return text }
        return text.replacingOccurrences(of: token, with: "[redacted]")
    }

    // MARK: - Projects v2 GraphQL

    private func fetchProjectPage(
        ownerKind: String,
        projectNumber: Int,
        cursor: String?
    ) async throws -> (GQLProjectV2?, String) {
        do {
            let (project, notFoundOwner) = try await queryProjectOwner(
                ownerKind: ownerKind,
                projectNumber: projectNumber,
                cursor: cursor
            )
            if let project {
                return (project, ownerKind)
            }
            if cursor == nil && notFoundOwner {
                let altKind = ownerKind == "organization" ? "user" : "organization"
                let (altProject, _) = try await queryProjectOwner(
                    ownerKind: altKind,
                    projectNumber: projectNumber,
                    cursor: cursor
                )
                return (altProject, altKind)
            }
            return (nil, ownerKind)
        } catch let primaryErr as GitHubClientError {
            // Fall back from user -> organization (or vice versa) on page 1 NOT_FOUND GraphQL error.
            if cursor == nil, case .graphQLError = primaryErr {
                let altKind = ownerKind == "organization" ? "user" : "organization"
                if let (altProject, _) = try? await queryProjectOwner(
                    ownerKind: altKind,
                    projectNumber: projectNumber,
                    cursor: cursor
                ), let altProject {
                    return (altProject, altKind)
                }
            }
            throw primaryErr
        }
    }

    private func queryProjectOwner(
        ownerKind: String,
        projectNumber: Int,
        cursor: String?
    ) async throws -> (GQLProjectV2?, Bool) {
        guard let endpoint = URL(string: "\(config.baseURL.absoluteString)/graphql") else {
            throw GitHubClientError.invalidConfig("unable to construct GitHub GraphQL URL")
        }

        let query = Self.projectV2Query(ownerKind: ownerKind)
        let payload = GQLRequestPayload(
            query: query,
            variables: GQLVariables(owner: config.owner, number: projectNumber, cursor: cursor)
        )
        let encoded: Data
        do {
            encoded = try JSONEncoder().encode(payload)
        } catch {
            throw GitHubClientError.decodingFailed("encode GraphQL request: \(error.localizedDescription)")
        }

        var request = buildRequest(url: endpoint, method: "POST")
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = encoded

        let (data, http) = try await executeHTTP(request)
        recordRateLimit(from: http)
        guard (200...299).contains(http.statusCode) else {
            throw mapHTTPError(statusCode: http.statusCode, http: http, body: data)
        }

        let decoded: GQLProjectResponse
        do {
            decoded = try JSONDecoder().decode(GQLProjectResponse.self, from: data)
        } catch {
            throw GitHubClientError.decodingFailed("GraphQL response: \(error.localizedDescription)")
        }

        var ownerBox: GQLProjectOwner? = nil
        if let dataMap = decoded.data, let entry = dataMap[ownerKind] {
            ownerBox = entry
        }
        let project = ownerBox?.projectV2
        if let errors = decoded.errors, !errors.isEmpty {
            if let project {
                return (project, false)
            }
            let allNotFound = errors.allSatisfy { $0.type == "NOT_FOUND" }
            if allNotFound {
                return (nil, true)
            }
            let joined = errors.compactMap(\.message).map { Sanitize.line($0) }.joined(separator: "; ")
            throw GitHubClientError.graphQLError(joined)
        }
        return (project, project == nil)
    }

    private static func projectV2Query(ownerKind: String) -> String {
        """
        query($owner: String!, $number: Int!, $cursor: String) {
          \(ownerKind)(login: $owner) {
            projectV2(number: $number) {
              title
              items(first: 100, after: $cursor) {
                pageInfo {
                  hasNextPage
                  endCursor
                }
                nodes {
                  id
                  isArchived
                  updatedAt
                  fieldValues(first: 20) {
                    nodes {
                      ... on ProjectV2ItemFieldSingleSelectValue {
                        name
                        field {
                          ... on ProjectV2SingleSelectField {
                            name
                          }
                        }
                      }
                    }
                  }
                  content {
                    __typename
                    ... on Issue {
                      number
                      title
                      body
                      state
                      stateReason
                      createdAt
                      updatedAt
                      closedAt
                      comments { totalCount }
                      repository { nameWithOwner }
                      assignees(first: 1) { nodes { login } }
                      labels(first: 20) { nodes { name } }
                      issueType { name }
                    }
                    ... on DraftIssue {
                      id
                      title
                      body
                      createdAt
                      updatedAt
                    }
                  }
                }
              }
            }
          }
        }
        """
    }

    private func mapProjectNode(_ node: GQLProjectItem) -> GitHubTaskItem? {
        guard let content = node.content else { return nil }

        var statusField: String?
        var priorityField: String?
        for fv in (node.fieldValues?.nodes ?? []).compactMap({ $0 }) {
            guard let fieldName = fv.field?.name?.trimmingCharacters(in: .whitespacesAndNewlines),
                  let val = fv.name?.trimmingCharacters(in: .whitespacesAndNewlines),
                  !val.isEmpty
            else { continue }
            if statusField == nil && fieldName.caseInsensitiveCompare("Status") == .orderedSame {
                statusField = Sanitize.line(val)
            } else if priorityField == nil && fieldName.caseInsensitiveCompare("Priority") == .orderedSame {
                priorityField = Sanitize.line(val)
            }
        }

        switch content.typeName {
        case "Issue":
            guard let number = content.number else { return nil }
            let repoName = Sanitize.line((content.repository?.nameWithOwner ?? "").trimmingCharacters(in: .whitespacesAndNewlines))
            let expectedRepo = config.repo.map { "\(config.owner)/\($0)" }
            if let expectedRepo, repoName.caseInsensitiveCompare(expectedRepo) != .orderedSame {
                return nil
            }
            let qualify: String?
            if let expectedRepo, repoName.caseInsensitiveCompare(expectedRepo) == .orderedSame {
                qualify = nil
            } else {
                qualify = repoName.isEmpty ? nil : repoName
            }

            let labels = Self.normalizeLabels((content.labels?.nodes ?? []).compactMap { $0?.name })
            let assignee = (content.assignees?.nodes ?? []).compactMap { $0?.login }.first
                .map { Sanitize.line($0) }
                .flatMap { $0.isEmpty ? nil : $0 }
            let id = qualify.map { "\($0)#\(number)" } ?? "#\(number)"
            let issueState = content.state ?? "OPEN"
            let status = Self.mapStatus(state: issueState, labels: labels, projectStatus: statusField)
            let priority = Self.mapPriority(labels: labels, projectPriority: priorityField)
            let type = Self.mapIssueType(issueTypeName: content.issueType?.name, labels: labels)
            let body = Sanitize.text(content.body ?? "", multiline: true)
            let updatedAt = Self.newerTimestamp(content.updatedAt, node.updatedAt)

            return GitHubTaskItem(
                id: id,
                title: Sanitize.line(content.title ?? ""),
                body: body,
                status: status,
                projectStatusColumn: statusField,
                priority: priority,
                type: type,
                assignee: assignee,
                labels: labels,
                createdAt: content.createdAt,
                updatedAt: updatedAt,
                closedAt: content.closedAt,
                comments: content.comments?.totalCount ?? 0,
                dependsOn: Self.parseDependsOn(body: body, defaultRepo: qualify),
                workspace: repoName.isEmpty ? nil : repoName
            )

        case "DraftIssue":
            if config.repo != nil {
                return nil // Draft issues are not bound to a specific repo filter.
            }
            let rawID = (content.id ?? node.id).trimmingCharacters(in: .whitespacesAndNewlines)
            let id = "draft:\(Sanitize.line(rawID))"
            let status = Self.mapStatus(state: "open", labels: [], projectStatus: statusField)
            let priority = Self.mapPriority(labels: [], projectPriority: priorityField)
            let updatedAt = Self.newerTimestamp(content.updatedAt, node.updatedAt)

            return GitHubTaskItem(
                id: id,
                title: Sanitize.line(content.title ?? ""),
                body: Sanitize.text(content.body ?? "", multiline: true),
                status: status,
                projectStatusColumn: statusField,
                priority: priority,
                type: "task",
                assignee: nil,
                labels: [],
                createdAt: content.createdAt,
                updatedAt: updatedAt,
                closedAt: nil,
                comments: 0,
                dependsOn: [],
                workspace: nil
            )

        default:
            return nil // Skip PullRequest and redacted items.
        }
    }

    // MARK: - Report Mapping (Schema v1)

    private func buildTaskListReport(from fetched: GitHubFetchResult, query: TaskQuery) -> TaskListReport {
        let graph = DependencyIndex(items: fetched.items)
        let now = fetched.readAt
        let readAtStr = Self.formatISO8601(now)

        let readyCount = fetched.items.filter { graph.isReady($0) }.count

        let filtered = fetched.items.filter { item in
            let effectiveStatus = graph.effectiveStatus(item)
            guard matchesPreset(query.preset, status: effectiveStatus, isReady: graph.isReady(item)) else {
                return false
            }
            return matchesSearchText(query.query, item: item)
        }

        let sortKey = (query.sort?.isEmpty == false) ? query.sort! : "priority"
        let sorted = sortItems(filtered, by: sortKey, reverse: query.reverse, graph: graph)
        let limited = query.limit > 0 ? Array(sorted.prefix(query.limit)) : sorted

        let rows = limited.map { item -> TaskRow in
            let effectiveStatus = graph.effectiveStatus(item)
            let blockedByCount = graph.openBlockerCount(for: item)
            let blocksCount = graph.blocksCount(for: item.id)
            return TaskRow(
                id: item.id,
                title: item.title,
                status: effectiveStatus,
                priority: item.priority,
                type: item.type,
                assignee: item.assignee,
                labels: item.labels.isEmpty ? nil : item.labels,
                createdAt: item.createdAt,
                updatedAt: item.updatedAt,
                deferUntil: nil,
                age: Self.formatAge(from: item.updatedAt ?? item.createdAt, now: now),
                blocks: blocksCount,
                blockedBy: blockedByCount,
                blocked: effectiveStatus == .blocked || blockedByCount > 0,
                ready: graph.isReady(item),
                parent: nil,
                childDone: nil,
                childTotal: nil,
                comments: item.comments,
                heldBy: nil,
                workspace: item.workspace
            )
        }

        return TaskListReport(
            domain: "tasks",
            title: "Tasks",
            state: .connected,
            source: "github",
            summary: "\(filtered.count) of \(fetched.items.count) tasks (\(fetched.tracker))",
            reason: fetched.warnings.isEmpty ? nil : fetched.warnings.joined(separator: "; "),
            howToConnect: nil,
            setup: nil,
            demo: false,
            schemaVersion: Contract.supportedSchemaVersion,
            depsUnknown: false,
            descending: query.reverse,
            matched: filtered.count,
            offset: 0,
            limit: query.limit > 0 ? query.limit : nil,
            preset: query.preset,
            query: query.query.isEmpty ? nil : query.query,
            readAt: readAtStr,
            ready: readyCount,
            rows: rows,
            sort: sortKey,
            total: fetched.items.count,
            tracker: fetched.tracker,
            warnings: fetched.warnings.isEmpty ? nil : fetched.warnings,
            progress: nil
        )
    }

    private func buildKanbanReport(from fetched: GitHubFetchResult, query: KanbanQuery) -> KanbanReport {
        let graph = DependencyIndex(items: fetched.items)
        let now = fetched.readAt
        let readAtStr = Self.formatISO8601(now)

        let searchMatched = fetched.items.filter { matchesSearchText(query.query, item: $0) }
        let closedHidden = query.closed ? 0 : searchMatched.filter { $0.status == .closed }.count
        let visible = query.closed ? searchMatched : searchMatched.filter { $0.status != .closed }

        let group = query.group.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let columns: [KanbanColumn]
        switch group {
        case "project_status", "column", "project":
            columns = buildProjectStatusColumns(items: visible, graph: graph, now: now)
        case "priority":
            columns = buildPriorityColumns(items: visible, graph: graph, now: now)
        case "type":
            columns = buildTypeColumns(items: visible, graph: graph, now: now)
        default:
            columns = buildStatusColumns(items: visible, includeClosed: query.closed, graph: graph, now: now)
        }

        let shown = columns.reduce(0) { $0 + $1.count }
        return KanbanReport(
            domain: "tasks",
            title: "Task Board",
            state: .connected,
            source: "github",
            summary: "\(shown) cards across \(columns.count) columns (\(fetched.tracker))",
            reason: fetched.warnings.isEmpty ? nil : fetched.warnings.joined(separator: "; "),
            howToConnect: nil,
            setup: nil,
            demo: false,
            schemaVersion: Contract.supportedSchemaVersion,
            columns: columns,
            group: query.group,
            shown: shown,
            total: fetched.items.count,
            closedHidden: closedHidden,
            depsUnknown: false,
            query: query.query.isEmpty ? nil : query.query,
            readAt: readAtStr,
            tracker: fetched.tracker,
            warnings: fetched.warnings.isEmpty ? nil : fetched.warnings
        )
    }

    private func buildStatusColumns(
        items: [GitHubTaskItem],
        includeClosed: Bool,
        graph: DependencyIndex,
        now: Date
    ) -> [KanbanColumn] {
        var specs: [(TaskStatus, String)] = [
            (.open, "Open"),
            (.inProgress, "In Progress"),
            (.blocked, "Blocked"),
            (.deferred, "Deferred"),
        ]
        if includeClosed {
            specs.append((.closed, "Closed"))
        }
        return specs.map { status, title in
            let colItems = sortItems(
                items.filter { graph.effectiveStatus($0) == status },
                by: "priority",
                reverse: false,
                graph: graph
            )
            return makeColumn(key: status.raw, title: title, items: colItems, graph: graph, now: now)
        }
    }

    private func buildProjectStatusColumns(
        items: [GitHubTaskItem],
        graph: DependencyIndex,
        now: Date
    ) -> [KanbanColumn] {
        var order: [String] = []
        var grouped: [String: (title: String, items: [GitHubTaskItem])] = [:]
        for item in items {
            let title = item.projectStatusColumn ?? Self.defaultStatusTitle(graph.effectiveStatus(item))
            let key = Self.normalizeToken(title)
            if grouped[key] == nil {
                order.append(key)
                grouped[key] = (title: title, items: [])
            }
            grouped[key]?.items.append(item)
        }
        return order.compactMap { key in
            guard let bucket = grouped[key] else { return nil }
            let sorted = sortItems(bucket.items, by: "priority", reverse: false, graph: graph)
            return makeColumn(key: key, title: bucket.title, items: sorted, graph: graph, now: now)
        }
    }

    private func buildPriorityColumns(
        items: [GitHubTaskItem],
        graph: DependencyIndex,
        now: Date
    ) -> [KanbanColumn] {
        (0...4).map { prio in
            let colItems = items.filter { $0.priority == prio }
            return makeColumn(key: "p\(prio)", title: "P\(prio)", items: colItems, graph: graph, now: now)
        }
    }

    private func buildTypeColumns(
        items: [GitHubTaskItem],
        graph: DependencyIndex,
        now: Date
    ) -> [KanbanColumn] {
        let canonical = ["bug", "feature", "epic", "task", "chore"]
        var extras: [String] = []
        for item in items where !canonical.contains(item.type) && !extras.contains(item.type) {
            extras.append(item.type)
        }
        return (canonical + extras).compactMap { kind in
            let colItems = sortItems(items.filter { $0.type == kind }, by: "priority", reverse: false, graph: graph)
            guard !colItems.isEmpty else { return nil }
            return makeColumn(key: kind, title: kind.capitalized, items: colItems, graph: graph, now: now)
        }
    }

    private func makeColumn(
        key: String,
        title: String,
        items: [GitHubTaskItem],
        graph: DependencyIndex,
        now: Date
    ) -> KanbanColumn {
        let cards = items.map { item -> KanbanCard in
            let effectiveStatus = graph.effectiveStatus(item)
            let blockedByCount = graph.openBlockerCount(for: item)
            let blocksCount = graph.blocksCount(for: item.id)
            return KanbanCard(
                id: item.id,
                title: item.title,
                status: effectiveStatus,
                priority: item.priority,
                type: item.type,
                assignee: item.assignee,
                age: Self.formatAge(from: item.updatedAt ?? item.createdAt, now: now),
                blocked: effectiveStatus == .blocked || blockedByCount > 0,
                blockedBy: blockedByCount,
                blocks: blocksCount,
                ready: graph.isReady(item),
                workspace: item.workspace
            )
        }
        return KanbanColumn(
            key: key,
            title: title,
            count: cards.count,
            cards: cards,
            blocked: cards.filter { $0.blocked == true }.count,
            p0p1: cards.filter { $0.priority <= 1 }.count,
            folded: false
        )
    }

    private func matchesPreset(_ preset: String, status: TaskStatus, isReady: Bool) -> Bool {
        switch preset.lowercased() {
        case "", "all":
            return true
        case "open":
            return status != .closed
        case "ready":
            return isReady
        case "in_progress", "in-progress", "active":
            return status == .inProgress
        case "blocked":
            return status == .blocked
        case "deferred":
            return status == .deferred
        case "closed":
            return status == .closed
        default:
            return true
        }
    }

    private func matchesSearchText(_ query: String, item: GitHubTaskItem) -> Bool {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !needle.isEmpty else { return true }
        if item.id.lowercased().contains(needle) || item.title.lowercased().contains(needle) {
            return true
        }
        if let assignee = item.assignee, assignee.lowercased().contains(needle) {
            return true
        }
        if let workspace = item.workspace, workspace.lowercased().contains(needle) {
            return true
        }
        if item.labels.contains(where: { $0.lowercased().contains(needle) }) {
            return true
        }
        return false
    }

    private func sortItems(
        _ items: [GitHubTaskItem],
        by key: String,
        reverse: Bool,
        graph: DependencyIndex
    ) -> [GitHubTaskItem] {
        let sorted = items.sorted { a, b in
            let asc: Bool
            switch key.lowercased() {
            case "updated":
                let da = a.updatedAt ?? ""
                let db = b.updatedAt ?? ""
                asc = da != db ? da > db : a.id < b.id
            case "created":
                let da = a.createdAt ?? ""
                let db = b.createdAt ?? ""
                asc = da != db ? da > db : a.id < b.id
            case "title":
                let cmp = a.title.localizedCaseInsensitiveCompare(b.title)
                asc = cmp != .orderedSame ? (cmp == .orderedAscending) : a.id < b.id
            case "id":
                asc = a.id < b.id
            case "status":
                let sa = Self.statusSortOrder(graph.effectiveStatus(a))
                let sb = Self.statusSortOrder(graph.effectiveStatus(b))
                asc = sa != sb ? sa < sb : (a.priority != b.priority ? a.priority < b.priority : a.id < b.id)
            default: // "priority"
                if a.priority != b.priority {
                    asc = a.priority < b.priority
                } else {
                    let da = a.updatedAt ?? ""
                    let db = b.updatedAt ?? ""
                    asc = da != db ? da > db : a.id < b.id
                }
            }
            return reverse ? !asc : asc
        }
        return sorted
    }

    // MARK: - Pure Mapping & Parsing Helpers

    private static func mapRESTIssue(_ raw: RESTIssue, qualifyRepo: String?, workspace: String) -> GitHubTaskItem {
        let id = qualifyRepo.map { "\($0)#\(raw.number)" } ?? "#\(raw.number)"
        let labels = normalizeLabels((raw.labels ?? []).map(\.name))
        let assigneeLogin = raw.assignee?.login ?? raw.assignees?.first?.login
        let assignee = assigneeLogin.map { Sanitize.line($0) }.flatMap { $0.isEmpty ? nil : $0 }
        let body = Sanitize.text(raw.body ?? "", multiline: true)
        return GitHubTaskItem(
            id: id,
            title: Sanitize.line(raw.title),
            body: body,
            status: mapStatus(state: raw.state, labels: labels, projectStatus: nil),
            projectStatusColumn: nil,
            priority: mapPriority(labels: labels, projectPriority: nil),
            type: mapIssueType(issueTypeName: raw.type?.name, labels: labels),
            assignee: assignee,
            labels: labels,
            createdAt: raw.createdAt,
            updatedAt: raw.updatedAt,
            closedAt: raw.closedAt,
            comments: raw.comments ?? 0,
            dependsOn: parseDependsOn(body: body, defaultRepo: qualifyRepo),
            workspace: workspace
        )
    }

    /// Extracts the `rel="next"` target URI from an RFC 8288 `Link` header,
    /// handling commas inside `<...>` URIs, quoted parameters, multi-rel lists, and case variations.
    public static func parseNextLink(_ linkHeader: String) -> String? {
        for part in splitLinkEntries(linkHeader) {
            let trimmed = part.trimmingCharacters(in: .whitespacesAndNewlines)
            guard trimmed.hasPrefix("<"), let closeIdx = trimmed.firstIndex(of: ">") else { continue }
            let startIdx = trimmed.index(after: trimmed.startIndex)
            guard startIdx < closeIdx else { continue }
            let href = trimmed[startIdx..<closeIdx].trimmingCharacters(in: .whitespacesAndNewlines)
            guard !href.isEmpty else { continue }
            let params = String(trimmed[trimmed.index(after: closeIdx)...])
            if hasNextRelParameter(params) {
                return href
            }
        }
        return nil
    }

    private static func splitLinkEntries(_ header: String) -> [String] {
        var parts: [String] = []
        var current = ""
        var inAngles = false
        var inQuotes = false
        var prevWasEscape = false

        for ch in header {
            if ch == "<" && !inQuotes {
                inAngles = true
                current.append(ch)
            } else if ch == ">" && !inQuotes {
                inAngles = false
                current.append(ch)
            } else if ch == "\"" && !inAngles && !prevWasEscape {
                inQuotes.toggle()
                current.append(ch)
            } else if ch == "," && !inAngles && !inQuotes {
                parts.append(current)
                current = ""
            } else {
                current.append(ch)
            }
            prevWasEscape = (ch == "\\" && !prevWasEscape)
        }
        parts.append(current)
        return parts
    }

    private static func hasNextRelParameter(_ params: String) -> Bool {
        for rawParam in params.split(separator: ";") {
            let param = rawParam.trimmingCharacters(in: .whitespacesAndNewlines)
            guard let eq = param.firstIndex(of: "=") else { continue }
            let key = param[..<eq].trimmingCharacters(in: .whitespacesAndNewlines)
            guard key.caseInsensitiveCompare("rel") == .orderedSame else { continue }
            var val = param[param.index(after: eq)...].trimmingCharacters(in: .whitespacesAndNewlines)
            if val.count >= 2 && val.hasPrefix("\"") && val.hasSuffix("\"") {
                val = String(val.dropFirst().dropLast())
            }
            for token in val.split(whereSeparator: { $0.isWhitespace }) {
                if token.caseInsensitiveCompare("next") == .orderedSame {
                    return true
                }
            }
        }
        return false
    }

    /// Maps GitHub issue state, labels, and optional Projects v2 `Status` single-select value into `TaskStatus`.
    public static func mapStatus(state: String, labels: [String], projectStatus: String? = nil) -> TaskStatus {
        if state.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "closed" {
            return .closed
        }
        if let projectStatus, !projectStatus.isEmpty {
            switch normalizeToken(projectStatus) {
            case "done", "closed", "completed", "shipped", "merged":
                return .closed
            case "blocked", "needs-human", "needs_human", "needshuman", "stuck", "waiting":
                return .blocked
            case "in-progress", "in_progress", "inprogress", "in-review", "in_review", "active", "doing", "wip":
                return .inProgress
            case "deferred", "backlog", "icebox", "someday", "later", "on-hold", "on_hold":
                return .deferred
            case "todo", "to-do", "to_do", "ready", "open", "triage":
                return .open
            default:
                break
            }
        }
        for label in labels {
            switch normalizeToken(label) {
            case "blocked", "status:blocked", "needs-human", "needs_human", "needshuman", "waiting":
                return .blocked
            default:
                break
            }
        }
        for label in labels {
            switch normalizeToken(label) {
            case "in-progress", "in_progress", "inprogress", "status:in-progress", "status:in_progress", "wip", "in-review", "in_review":
                return .inProgress
            default:
                break
            }
        }
        for label in labels {
            switch normalizeToken(label) {
            case "deferred", "status:deferred", "backlog", "icebox", "someday", "on-hold", "on_hold":
                return .deferred
            default:
                break
            }
        }
        return .open
    }

    /// Maps priority (`0...4`, default `2`) from Projects v2 `Priority` field or issue labels.
    public static func mapPriority(labels: [String], projectPriority: String? = nil) -> Int {
        if let projectPriority, let p = mapPriorityToken(projectPriority) {
            return p
        }
        var best = 2
        var found = false
        for label in labels {
            if let p = mapPriorityToken(label), (!found || p < best) {
                best = p
                found = true
            }
        }
        return best
    }

    private static func mapPriorityToken(_ raw: String) -> Int? {
        switch normalizeToken(raw) {
        case "p0", "priority:0", "priority:p0", "priority/p0", "priority:critical", "critical", "urgent", "sev0":
            return 0
        case "p1", "priority:1", "priority:p1", "priority/p1", "priority:high", "high", "sev1":
            return 1
        case "p2", "priority:2", "priority:p2", "priority/p2", "priority:medium", "medium", "normal", "sev2":
            return 2
        case "p3", "priority:3", "priority:p3", "priority/p3", "priority:low", "low", "sev3":
            return 3
        case "p4", "priority:4", "priority:p4", "priority/p4", "trivial", "minor":
            return 4
        default:
            return nil
        }
    }

    /// Maps GitHub native `issue_type` or labels into an Abacus task type (`bug`, `feature`, `epic`, `chore`, `task`).
    public static func mapIssueType(issueTypeName: String?, labels: [String]) -> String {
        if let issueTypeName, let mapped = normalizeIssueType(issueTypeName) {
            return mapped
        }
        for label in labels {
            if let mapped = normalizeIssueType(label) {
                return mapped
            }
        }
        return "task"
    }

    private static func normalizeIssueType(_ raw: String) -> String? {
        switch normalizeToken(raw) {
        case "bug", "defect", "regression", "type:bug":
            return "bug"
        case "feature", "enhancement", "type:feature":
            return "feature"
        case "epic", "initiative", "type:epic":
            return "epic"
        case "chore", "maintenance", "tech-debt", "docs", "documentation", "ci", "type:chore":
            return "chore"
        case "task", "type:task":
            return "task"
        default:
            return nil
        }
    }

    /// Parses lightweight blocking references (`Blocked by #42`, `Depends on owner/repo#7`, `requires #12`).
    public static func parseDependsOn(body: String, defaultRepo: String? = nil) -> [String] {
        guard !body.isEmpty else { return [] }
        let pattern = #"(?im)\b(?:blocked\s+by|depends\s+on|requires)\s+(?:([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+))?#([1-9][0-9]*)\b"#
        guard let regex = try? NSRegularExpression(pattern: pattern) else { return [] }
        let nsBody = body as NSString
        let matches = regex.matches(in: body, range: NSRange(location: 0, length: nsBody.length))
        var seen: Set<String> = []
        var deps: [String] = []
        for match in matches {
            let numRange = match.range(at: 2)
            guard numRange.location != NSNotFound else { continue }
            let num = nsBody.substring(with: numRange)
            let repoPrefix: String?
            let prefixRange = match.range(at: 1)
            if prefixRange.location != NSNotFound {
                repoPrefix = nsBody.substring(with: prefixRange)
            } else {
                repoPrefix = defaultRepo
            }
            let ref = repoPrefix.map { "\($0)#\(num)" } ?? "#\(num)"
            if seen.insert(ref).inserted {
                deps.append(ref)
            }
        }
        return deps
    }

    static func sameOrigin(_ a: URL, _ b: URL) -> Bool {
        guard let sa = a.scheme?.lowercased(), let sb = b.scheme?.lowercased(), sa == sb,
              let ha = a.host?.lowercased(), let hb = b.host?.lowercased(), ha == hb
        else {
            return false
        }
        let defaultPort = (sa == "https") ? 443 : (sa == "http" ? 80 : nil)
        let pa = a.port ?? defaultPort
        let pb = b.port ?? defaultPort
        return pa == pb
    }

    static func formatISO8601(_ date: Date) -> String {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime]
        return formatter.string(from: date)
    }

    private static func parseISO8601(_ raw: String?) -> Date? {
        guard let raw, !raw.isEmpty else { return nil }
        let frac = ISO8601DateFormatter()
        frac.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = frac.date(from: raw) { return d }
        let basic = ISO8601DateFormatter()
        basic.formatOptions = [.withInternetDateTime]
        return basic.date(from: raw)
    }

    private static func newerTimestamp(_ a: String?, _ b: String?) -> String? {
        guard let a, !a.isEmpty else { return b }
        guard let b, !b.isEmpty else { return a }
        if let da = parseISO8601(a), let db = parseISO8601(b) {
            return db > da ? b : a
        }
        return a
    }

    private static func formatAge(from raw: String?, now: Date) -> String? {
        guard let date = parseISO8601(raw) else { return nil }
        let seconds = max(0, Int(now.timeIntervalSince(date)))
        if seconds < 60 { return "\(seconds)s" }
        let minutes = seconds / 60
        if minutes < 60 { return "\(minutes)m" }
        let hours = minutes / 60
        if hours < 48 { return "\(hours)h" }
        return "\(hours / 24)d"
    }

    private static func normalizeLabels(_ raw: [String]) -> [String] {
        var seen: Set<String> = []
        var out: [String] = []
        for label in raw {
            let clean = Sanitize.line(label.trimmingCharacters(in: .whitespacesAndNewlines))
            if !clean.isEmpty && seen.insert(clean).inserted {
                out.append(clean)
            }
        }
        return out.sorted()
    }

    private static func normalizeToken(_ s: String) -> String {
        s.trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
            .replacingOccurrences(of: " ", with: "-")
    }

    private static func escapePathSegment(_ segment: String) -> String {
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove(charactersIn: "/?#")
        return segment.addingPercentEncoding(withAllowedCharacters: allowed) ?? segment
    }

    private static func statusSortOrder(_ status: TaskStatus) -> Int {
        switch status {
        case .inProgress: 0
        case .open: 1
        case .blocked: 2
        case .deferred: 3
        case .closed: 4
        case .unknown: 5
        }
    }

    private static func defaultStatusTitle(_ status: TaskStatus) -> String {
        switch status {
        case .open: "Open"
        case .inProgress: "In Progress"
        case .blocked: "Blocked"
        case .deferred: "Deferred"
        case .closed: "Closed"
        case .unknown(let raw): raw
        }
    }
}

// MARK: - Dependency Index

private struct DependencyIndex: Sendable {
    private let statusByID: [String: TaskStatus]
    private let reverseBlocks: [String: Int]

    init(items: [GitHubTaskItem]) {
        var statuses: [String: TaskStatus] = [:]
        var reverse: [String: Int] = [:]
        for item in items {
            statuses[item.id] = item.status
        }
        for item in items where item.status != .closed {
            for dep in item.dependsOn {
                reverse[dep, default: 0] += 1
            }
        }
        self.statusByID = statuses
        self.reverseBlocks = reverse
    }

    func openBlockerCount(for item: GitHubTaskItem) -> Int {
        item.dependsOn.reduce(0) { count, dep in
            guard let depStatus = statusByID[dep], depStatus != .closed else { return count }
            return count + 1
        }
    }

    func blocksCount(for id: String) -> Int {
        reverseBlocks[id] ?? 0
    }

    func effectiveStatus(_ item: GitHubTaskItem) -> TaskStatus {
        if item.status == .open && openBlockerCount(for: item) > 0 {
            return .blocked
        }
        return item.status
    }

    func isReady(_ item: GitHubTaskItem) -> Bool {
        item.status == .open && openBlockerCount(for: item) == 0
    }
}

// MARK: - Wire DTOs

private struct APIErrorBody: Decodable {
    let message: String?
}

private struct RESTLabel: Decodable {
    let name: String
}

private struct RESTUser: Decodable {
    let login: String
}

private struct RESTIssueType: Decodable {
    let name: String
}

private struct RESTPullRequestStub: Decodable {}

private struct RESTIssue: Decodable {
    let number: Int
    let title: String
    let body: String?
    let state: String
    let stateReason: String?
    let assignee: RESTUser?
    let assignees: [RESTUser]?
    let labels: [RESTLabel]?
    let type: RESTIssueType?
    let comments: Int?
    let createdAt: String?
    let updatedAt: String?
    let closedAt: String?
    let pullRequest: RESTPullRequestStub?

    enum CodingKeys: String, CodingKey {
        case number, title, body, state, assignee, assignees, labels, type, comments
        case stateReason = "state_reason"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case closedAt = "closed_at"
        case pullRequest = "pull_request"
    }
}

private struct GQLVariables: Encodable {
    let owner: String
    let number: Int
    let cursor: String?

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(owner, forKey: .owner)
        try container.encode(number, forKey: .number)
        if let cursor {
            try container.encode(cursor, forKey: .cursor)
        } else {
            try container.encodeNil(forKey: .cursor)
        }
    }

    enum CodingKeys: String, CodingKey {
        case owner, number, cursor
    }
}

private struct GQLRequestPayload: Encodable {
    let query: String
    let variables: GQLVariables
}

private struct GQLProjectResponse: Decodable {
    let data: [String: GQLProjectOwner?]?
    let errors: [GQLError]?
}

private struct GQLError: Decodable {
    let type: String?
    let message: String?
}

private struct GQLProjectOwner: Decodable {
    let projectV2: GQLProjectV2?
}

private struct GQLProjectV2: Decodable {
    let title: String?
    let items: GQLProjectItems
}

private struct GQLProjectItems: Decodable {
    let pageInfo: GQLPageInfo
    let nodes: [GQLProjectItem?]?
}

private struct GQLPageInfo: Decodable {
    let hasNextPage: Bool
    let endCursor: String?
}

private struct GQLProjectItem: Decodable {
    let id: String
    let isArchived: Bool?
    let updatedAt: String?
    let fieldValues: GQLFieldValueConnection?
    let content: GQLItemContent?
}

private struct GQLFieldValueConnection: Decodable {
    let nodes: [GQLFieldValueNode?]?
}

private struct GQLFieldValueNode: Decodable {
    let name: String?
    let field: GQLFieldRef?
}

private struct GQLFieldRef: Decodable {
    let name: String?
}

private struct GQLItemContent: Decodable {
    let typeName: String?
    let id: String?
    let number: Int?
    let title: String?
    let body: String?
    let state: String?
    let stateReason: String?
    let createdAt: String?
    let updatedAt: String?
    let closedAt: String?
    let comments: GQLCommentCount?
    let repository: GQLRepositoryRef?
    let assignees: GQLAssigneeConnection?
    let labels: GQLLabelConnection?
    let issueType: GQLIssueTypeRef?

    enum CodingKeys: String, CodingKey {
        case typeName = "__typename"
        case id, number, title, body, state, stateReason, createdAt, updatedAt, closedAt
        case comments, repository, assignees, labels, issueType
    }
}

private struct GQLCommentCount: Decodable {
    let totalCount: Int
}

private struct GQLRepositoryRef: Decodable {
    let nameWithOwner: String?
}

private struct GQLAssigneeConnection: Decodable {
    let nodes: [GQLUserNode?]?
}

private struct GQLUserNode: Decodable {
    let login: String?
}

private struct GQLLabelConnection: Decodable {
    let nodes: [GQLLabelNode?]?
}

private struct GQLLabelNode: Decodable {
    let name: String?
}

private struct GQLIssueTypeRef: Decodable {
    let name: String?
}
