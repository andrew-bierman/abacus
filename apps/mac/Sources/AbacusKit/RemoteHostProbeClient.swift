import Foundation

/// Errors raised while polling remote Abacus `HostServer` endpoints over Tailscale or HTTPS.
public enum RemoteHostProbeError: Error, Equatable, Sendable {
    case invalidURL(String)
    case unsafeURL(String)
    case unauthorized(host: String)
    case httpStatus(host: String, statusCode: Int, message: String?)
    case responseTooLarge(host: String, bytes: Int, limit: Int)
    case transportError(host: String, detail: String)
    case invalidPayload(host: String, detail: String)

    public var userMessage: String {
        switch self {
        case .invalidURL(let raw):
            "Invalid host URL \"\(Sanitize.line(raw))\"."
        case .unsafeURL(let raw):
            "Blocked unsafe host URL \"\(Sanitize.line(raw))\"."
        case .unauthorized(let host):
            "Authentication rejected by \(Sanitize.line(host)). Check the host bearer token."
        case .httpStatus(let host, let statusCode, let message):
            if let message, !message.isEmpty {
                "\(Sanitize.line(host)) returned HTTP \(statusCode): \(Sanitize.line(message))"
            } else {
                "\(Sanitize.line(host)) returned HTTP \(statusCode)."
            }
        case .responseTooLarge(let host, let bytes, let limit):
            "\(Sanitize.line(host)) response exceeded \(limit) bytes (\(bytes) bytes)."
        case .transportError(let host, let detail):
            "Could not reach \(Sanitize.line(host)): \(Sanitize.line(detail))"
        case .invalidPayload(let host, let detail):
            "Invalid probe payload from \(Sanitize.line(host)): \(Sanitize.line(detail))"
        }
    }
}

/// Raw HTTP response returned by a `RemoteHostHTTPTransport`.
public struct RemoteHostHTTPResponse: Sendable, Equatable {
    public let statusCode: Int
    public let headers: [String: String]
    public let body: Data

    public init(statusCode: Int, headers: [String: String] = [:], body: Data = Data()) {
        self.statusCode = statusCode
        self.headers = headers
        self.body = body
    }

    /// Case-insensitive HTTP response header lookup.
    public func header(_ name: String) -> String? {
        if let direct = headers[name] { return direct }
        let target = name.lowercased()
        return headers.first { $0.key.lowercased() == target }?.value
    }
}

/// Minimal async HTTP transport abstraction so `RemoteHostProbeClient` is deterministically testable
/// without opening local sockets or spawning child processes.
public protocol RemoteHostHTTPTransport: Sendable {
    func send(_ request: URLRequest) async throws -> RemoteHostHTTPResponse
}

/// Ephemeral `URLSession` transport safe for App Store sandboxed macOS, iOS, and iPadOS targets.
/// Disables disk/cookie caches so bearer tokens and private Tailscale responses never persist to disk.
public final class URLSessionRemoteHostTransport: RemoteHostHTTPTransport, @unchecked Sendable {
    private let session: URLSession

    public init(requestTimeout: TimeInterval = 10, resourceTimeout: TimeInterval = 15) {
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = requestTimeout
        config.timeoutIntervalForResource = resourceTimeout
        config.waitsForConnectivity = false
        config.httpCookieAcceptPolicy = .never
        config.httpShouldSetCookies = false
        config.urlCache = nil
        self.session = URLSession(configuration: config)
    }

    public init(session: URLSession) {
        self.session = session
    }

    public func send(_ request: URLRequest) async throws -> RemoteHostHTTPResponse {
        // A redirect is not followed: it could carry the bearer token to another server.
        let (data, response) = try await session.data(for: request, delegate: NoRedirects())
        guard let http = response as? HTTPURLResponse else {
            throw URLError(.badServerResponse)
        }
        var headers: [String: String] = [:]
        headers.reserveCapacity(http.allHeaderFields.count)
        for (rawKey, rawValue) in http.allHeaderFields {
            if let key = rawKey as? String, let value = rawValue as? String {
                headers[key] = value
            }
        }
        return RemoteHostHTTPResponse(statusCode: http.statusCode, headers: headers, body: data)
    }
}

private final class NoRedirects: NSObject, URLSessionTaskDelegate, Sendable {
    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest
    ) async -> URLRequest? {
        nil
    }
}

/// Aggregated probe result for one configured remote host.
public struct RemoteHostPollResult: Sendable, Equatable, Identifiable {
    public var id: String { host.id }
    public let host: SyncedHost
    public let reachable: Bool
    public let latencyMS: Int?
    public let cards: [ProbeCardPayload]
    public let quota: ProbeQuotaPayload?
    public let spend: ProbeSpendPayload?
    public let tasks: ProbeTasksPayload?
    public let error: RemoteHostProbeError?
    public let fetchedAt: Date

    public init(
        host: SyncedHost,
        reachable: Bool,
        latencyMS: Int? = nil,
        cards: [ProbeCardPayload] = [],
        quota: ProbeQuotaPayload? = nil,
        spend: ProbeSpendPayload? = nil,
        tasks: ProbeTasksPayload? = nil,
        error: RemoteHostProbeError? = nil,
        fetchedAt: Date = Date()
    ) {
        self.host = host
        self.reachable = reachable
        self.latencyMS = latencyMS
        self.cards = cards
        self.quota = quota
        self.spend = spend
        self.tasks = tasks
        self.error = error
        self.fetchedAt = fetchedAt
    }
}

/// Fleet-wide snapshot produced by concurrently polling every enabled host in `HostConfigSyncStore`.
public struct RemoteFleetSnapshot: Sendable, Equatable {
    public let hosts: [RemoteHostPollResult]
    public let cards: [ProbeCardPayload]
    public let offlineHosts: [String]
    public let collectedAt: Date

    public init(
        hosts: [RemoteHostPollResult],
        cards: [ProbeCardPayload],
        offlineHosts: [String],
        collectedAt: Date = Date()
    ) {
        self.hosts = hosts
        self.cards = cards
        self.offlineHosts = offlineHosts
        self.collectedAt = collectedAt
    }
}

/// Diagnostics for `RemoteHostProbeClient`'s bounded LRU `ETag` / `If-None-Match` cache.
public struct RemoteProbeCacheStats: Sendable, Equatable {
    public let hits: Int
    public let misses: Int
    public let entryCount: Int

    public init(hits: Int, misses: Int, entryCount: Int) {
        self.hits = hits
        self.misses = misses
        self.entryCount = entryCount
    }
}

/// Network-only multi-host probe client for Abacus `HostServer` endpoints (`/healthz`, `/v1/cards`,
/// `/v1/quota`, `/v1/spend`, `/v1/tasks`).
///
/// Designed for iOS, iPadOS, and App Store sandboxed macOS builds (zero subprocesses, zero AppKit/UIKit):
/// - Attaches `Authorization: Bearer <token>` from Keychain without embedding credentials in URLs.
/// - Sends `If-None-Match` and serves HTTP `304 Not Modified` from a bounded LRU ETag cache.
/// - Polls all endpoints per host and all hosts per fleet concurrently via structured concurrency.
public actor RemoteHostProbeClient {
    private enum Endpoint: String, Sendable {
        case healthz = "/healthz"
        case pair = "/v1/pair"
        case cards = "/v1/cards"
        case quota = "/v1/quota"
        case spend = "/v1/spend"
        case tasks = "/v1/tasks"
    }

    private struct CachedEntry {
        var etag: String
        var body: Data
        var lastUsedSeq: UInt64
    }

    private struct JSONErrorBody: Decodable {
        let error: String?
    }

    private let transport: any RemoteHostHTTPTransport
    private let maxCacheEntries: Int
    private let now: @Sendable () -> Date
    private let decoder = JSONDecoder()

    private var cache: [String: CachedEntry] = [:]
    private var accessSeq: UInt64 = 0
    private var cacheHits = 0
    private var cacheMisses = 0

    public init(
        transport: any RemoteHostHTTPTransport = URLSessionRemoteHostTransport(),
        maxCacheEntries: Int = 128,
        now: @escaping @Sendable () -> Date = Date.init
    ) {
        self.transport = transport
        self.maxCacheEntries = max(1, maxCacheEntries)
        self.now = now
    }

    // MARK: - Single Endpoint Requests

    /// Verifies connectivity against `GET /healthz`.
    public func checkHealth(host: SyncedHost, bearerToken: String? = nil) async throws -> Bool {
        let body = try await fetchBytes(host: host, endpoint: .healthz, bearerToken: bearerToken, useETagCache: false)
        do {
            let response = try decoder.decode(ProbeHealthResponse.self, from: body)
            return response.ok
        } catch {
            throw RemoteHostProbeError.invalidPayload(host: host.name, detail: error.localizedDescription)
        }
    }

    /// Fetches and validates `abacus.card.v1` cards from `GET /v1/cards` (supports single object or deck array).
    public func fetchCards(host: SyncedHost, bearerToken: String? = nil) async throws -> [ProbeCardPayload] {
        let body = try await fetchBytes(host: host, endpoint: .cards, bearerToken: bearerToken, useETagCache: true)
        do {
            var cards = try ProbeCardsDecoder.decodeDeck(from: body, using: decoder)
            for idx in cards.indices {
                let rawHost = cards[idx].host?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                if rawHost.isEmpty {
                    cards[idx].host = host.name
                }
            }
            return cards
        } catch {
            throw RemoteHostProbeError.invalidPayload(host: host.name, detail: error.localizedDescription)
        }
    }

    /// Fetches and validates `abacus.quota.v1` from `GET /v1/quota`.
    public func fetchQuota(host: SyncedHost, bearerToken: String? = nil) async throws -> ProbeQuotaPayload {
        let body = try await fetchBytes(host: host, endpoint: .quota, bearerToken: bearerToken, useETagCache: true)
        do {
            return try ProbeQuotaPayload.decode(from: body, using: decoder)
        } catch {
            throw RemoteHostProbeError.invalidPayload(host: host.name, detail: error.localizedDescription)
        }
    }

    /// Fetches and validates `abacus.spend.v1` from `GET /v1/spend`.
    public func fetchSpend(host: SyncedHost, bearerToken: String? = nil) async throws -> ProbeSpendPayload {
        let body = try await fetchBytes(host: host, endpoint: .spend, bearerToken: bearerToken, useETagCache: true)
        do {
            return try ProbeSpendPayload.decode(from: body, using: decoder)
        } catch {
            throw RemoteHostProbeError.invalidPayload(host: host.name, detail: error.localizedDescription)
        }
    }

    /// Fetches and validates `abacus.tasks.v1` from `GET /v1/tasks`.
    public func fetchTasks(host: SyncedHost, bearerToken: String? = nil) async throws -> ProbeTasksPayload {
        let body = try await fetchBytes(host: host, endpoint: .tasks, bearerToken: bearerToken, useETagCache: true)
        do {
            return try ProbeTasksPayload.decode(from: body, using: decoder)
        } catch {
            throw RemoteHostProbeError.invalidPayload(host: host.name, detail: error.localizedDescription)
        }
    }

    /// Fetches public host capability and auth discovery metadata from `GET /v1/pair` (unauthenticated).
    public func fetchPairInfo(host: SyncedHost) async throws -> RemoteHostPairInfo {
        let body = try await fetchBytes(host: host, endpoint: .pair, bearerToken: nil, useETagCache: false)
        do {
            return try decoder.decode(RemoteHostPairInfo.self, from: body)
        } catch {
            throw RemoteHostProbeError.invalidPayload(host: host.name, detail: error.localizedDescription)
        }
    }

    /// Parses an `abacus up` QR/join pairing URL and probes `GET /v1/pair` (falling back to `GET /healthz`
    /// on older hosts) to verify host reachability and whether a bearer token is required.
    public func discoverPairingTarget(
        _ rawPairingURL: String,
        bearerToken: String? = nil
    ) async throws -> (link: RemoteHostPairingLink, info: RemoteHostPairInfo) {
        let link = try RemoteHostPairingLink.parse(rawPairingURL)
        let host = link.toSyncedHost()
        do {
            let info = try await fetchPairInfo(host: host)
            return (link, info)
        } catch let RemoteHostProbeError.httpStatus(_, statusCode, _) where statusCode == 404 {
            let ok = try await checkHealth(host: host, bearerToken: bearerToken)
            guard ok else {
                throw RemoteHostProbeError.httpStatus(host: host.name, statusCode: 503, message: "healthz returned ok=false")
            }
            return (
                link,
                RemoteHostPairInfo(
                    host: link.hostName,
                    authRequired: link.tokenEnvHint != nil,
                    ttlSeconds: 60,
                    endpoints: ["/healthz"]
                )
            )
        }
    }

    // MARK: - Concurrent Host & Fleet Polling

    /// Polls `/v1/cards`, `/v1/quota`, `/v1/spend`, and `/v1/tasks` concurrently in one round-trip for a single host.
    /// Optional endpoints returning `404 Not Found` are treated as absent rather than marking the host offline.
    public func pollHost(_ host: SyncedHost, bearerToken: String? = nil) async -> RemoteHostPollResult {
        let started = now()

        async let cardsResult = capture { try await self.fetchCards(host: host, bearerToken: bearerToken) }
        async let quotaResult = capture { try await self.fetchQuota(host: host, bearerToken: bearerToken) }
        async let spendResult = capture { try await self.fetchSpend(host: host, bearerToken: bearerToken) }
        async let tasksResult = capture { try await self.fetchTasks(host: host, bearerToken: bearerToken) }

        let (cRes, qRes, sRes, tRes) = await (cardsResult, quotaResult, spendResult, tasksResult)
        let finished = now()
        let latency = max(0, Int((finished.timeIntervalSince(started) * 1000.0).rounded()))

        var succeededCount = 0
        var firstFatalError: RemoteHostProbeError?

        func unwrap<T>(_ result: Result<T, RemoteHostProbeError>) -> T? {
            switch result {
            case .success(let value):
                succeededCount += 1
                return value
            case .failure(let err):
                if case .httpStatus(_, let code, _) = err, code == 404 {
                    return nil
                }
                if firstFatalError == nil {
                    firstFatalError = err
                }
                return nil
            }
        }

        let cards = unwrap(cRes) ?? []
        let quota = unwrap(qRes)
        let spend = unwrap(sRes)
        let tasks = unwrap(tRes)

        if succeededCount > 0 {
            return RemoteHostPollResult(
                host: host,
                reachable: true,
                latencyMS: latency,
                cards: cards,
                quota: quota,
                spend: spend,
                tasks: tasks,
                error: firstFatalError,
                fetchedAt: finished
            )
        }

        return RemoteHostPollResult(
            host: host,
            reachable: false,
            latencyMS: latency,
            cards: [],
            quota: nil,
            spend: nil,
            tasks: nil,
            error: firstFatalError ?? .transportError(host: host.name, detail: "No probe endpoints responded."),
            fetchedAt: finished
        )
    }

    /// Polls every enabled host concurrently and aggregates cards and offline host diagnostics.
    public func pollFleet(
        hosts: [SyncedHost],
        tokenProvider: @escaping @Sendable (String) -> String? = { _ in nil }
    ) async -> RemoteFleetSnapshot {
        let enabled = hosts.filter(\.enabled)
        guard !enabled.isEmpty else {
            return RemoteFleetSnapshot(hosts: [], cards: [], offlineHosts: [], collectedAt: now())
        }

        let results: [RemoteHostPollResult] = await withTaskGroup(of: RemoteHostPollResult.self) { group in
            for host in enabled {
                let token = tokenProvider(host.id)
                group.addTask { [self] in
                    await self.pollHost(host, bearerToken: token)
                }
            }
            var collected: [RemoteHostPollResult] = []
            collected.reserveCapacity(enabled.count)
            for await result in group {
                collected.append(result)
            }
            return collected.sorted {
                $0.host.name.localizedCaseInsensitiveCompare($1.host.name) == .orderedAscending
            }
        }

        var allCards: [ProbeCardPayload] = []
        var offline: [String] = []
        for result in results {
            if result.reachable {
                allCards.append(contentsOf: result.cards)
            } else {
                offline.append(Sanitize.line(result.host.name))
            }
        }
        offline.sort { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending }

        return RemoteFleetSnapshot(
            hosts: results,
            cards: allCards,
            offlineHosts: offline,
            collectedAt: now()
        )
    }

    /// Convenience fleet poll wired directly to `HostConfigSyncStore` (iCloud KVS hosts + Keychain tokens).
    public func pollFleet(using syncStore: HostConfigSyncStore) async -> RemoteFleetSnapshot {
        let hosts = syncStore.currentConfig().hosts
        return await pollFleet(hosts: hosts) { hostID in
            try? syncStore.hostBearerToken(forHostID: hostID)
        }
    }

    // MARK: - Cache Management

    public func cacheStats() -> RemoteProbeCacheStats {
        RemoteProbeCacheStats(hits: cacheHits, misses: cacheMisses, entryCount: cache.count)
    }

    public func invalidateCache(hostID: String? = nil) {
        if let hostID {
            let prefix = "\(hostID)|"
            cache = cache.filter { !$0.key.hasPrefix(prefix) }
        } else {
            cache.removeAll()
        }
    }

    // MARK: - Request Execution & Bounded LRU ETag Cache

    private func fetchBytes(
        host: SyncedHost,
        endpoint: Endpoint,
        bearerToken: String?,
        useETagCache: Bool
    ) async throws -> Data {
        let url = try Self.buildEndpointURL(base: host.url, path: endpoint.rawValue)
        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let token = bearerToken?.trimmingCharacters(in: .whitespacesAndNewlines), !token.isEmpty {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }

        let cacheKey = "\(host.id)|\(endpoint.rawValue)"
        let cachedEntry = useETagCache ? cache[cacheKey] : nil
        if let cachedEntry {
            request.setValue(cachedEntry.etag, forHTTPHeaderField: "If-None-Match")
        }

        let response: RemoteHostHTTPResponse
        do {
            response = try await transport.send(request)
        } catch let err as RemoteHostProbeError {
            throw err
        } catch {
            throw RemoteHostProbeError.transportError(host: host.name, detail: error.localizedDescription)
        }

        if response.statusCode == 304, let cachedEntry {
            accessSeq &+= 1
            cache[cacheKey]?.lastUsedSeq = accessSeq
            cacheHits += 1
            return cachedEntry.body
        }

        if response.statusCode == 401 || response.statusCode == 403 {
            throw RemoteHostProbeError.unauthorized(host: host.name)
        }

        guard (200..<300).contains(response.statusCode) else {
            let errorMessage = (try? decoder.decode(JSONErrorBody.self, from: response.body))?.error
            throw RemoteHostProbeError.httpStatus(
                host: host.name,
                statusCode: response.statusCode,
                message: errorMessage
            )
        }

        if response.body.count > ProbeCardLimits.maxPayloadBytes {
            throw RemoteHostProbeError.responseTooLarge(
                host: host.name,
                bytes: response.body.count,
                limit: ProbeCardLimits.maxPayloadBytes
            )
        }

        if useETagCache {
            cacheMisses += 1
            if let etag = response.header("ETag")?.trimmingCharacters(in: .whitespacesAndNewlines), !etag.isEmpty {
                storeCacheEntry(key: cacheKey, etag: etag, body: response.body)
            }
        }
        return response.body
    }

    private func storeCacheEntry(key: String, etag: String, body: Data) {
        accessSeq &+= 1
        cache[key] = CachedEntry(etag: etag, body: body, lastUsedSeq: accessSeq)
        while cache.count > maxCacheEntries {
            if let oldestKey = cache.min(by: { $0.value.lastUsedSeq < $1.value.lastUsedSeq })?.key {
                cache.removeValue(forKey: oldestKey)
            } else {
                break
            }
        }
    }

    private nonisolated func capture<T: Sendable>(_ work: @Sendable () async throws -> T) async -> Result<T, RemoteHostProbeError> {
        do {
            return .success(try await work())
        } catch let err as RemoteHostProbeError {
            return .failure(err)
        } catch {
            return .failure(.transportError(host: "remote", detail: error.localizedDescription))
        }
    }

    static func buildEndpointURL(base rawBase: String, path: String) throws -> URL {
        let trimmed = rawBase.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, var components = URLComponents(string: trimmed) else {
            throw RemoteHostProbeError.invalidURL(rawBase)
        }
        guard let scheme = components.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let host = components.host, !host.isEmpty else {
            throw RemoteHostProbeError.unsafeURL(rawBase)
        }
        guard components.user == nil && components.password == nil else {
            throw RemoteHostProbeError.unsafeURL(rawBase)
        }

        let basePath = components.path == "/" ? "" : components.path.replacingOccurrences(of: #"/+$"#, with: "", options: .regularExpression)
        components.path = basePath + path
        components.query = nil
        components.fragment = nil

        guard let url = components.url else {
            throw RemoteHostProbeError.invalidURL(rawBase)
        }
        return url
    }
}
