import Foundation

/// Errors raised while validating or persisting synced host/repo configuration and secrets.
public enum HostConfigSyncError: Error, Equatable, Sendable {
    case invalidHostName
    case invalidHostURL(String)
    case credentialsInURL
    case invalidGitHubRepo(String)
    case hostNotFound(String)
    case duplicateHostURL(String)
    case keychainError(Int32)
    case bookmarkUnavailable(String)

    public var userMessage: String {
        switch self {
        case .invalidHostName:
            return "Enter a name for this host."
        case .invalidHostURL(let raw):
            return "Host address \"\(Sanitize.line(raw))\" must be a valid Tailscale hostname or http(s) URL."
        case .credentialsInURL:
            return "Do not put passwords or tokens inside the host URL. Use the Bearer token field so secrets stay in Keychain."
        case .invalidGitHubRepo(let raw):
            return "GitHub repository \"\(Sanitize.line(raw))\" must use owner/repo format."
        case .hostNotFound(let id):
            return "Host \"\(Sanitize.line(id))\" was not found."
        case .duplicateHostURL(let url):
            return "Another host already uses \"\(Sanitize.line(url))\"."
        case .keychainError(let status):
            return "Keychain operation failed (OSStatus \(status))."
        case .bookmarkUnavailable(let path):
            return "Could not create a security-scoped bookmark for \(Sanitize.line(path))."
        }
    }
}

/// A remote Abacus / rex-probes host synchronized across devices via iCloud Key-Value Storage.
/// Never contains bearer tokens or credentials — secrets live strictly in Keychain.
public struct SyncedHost: Codable, Equatable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var url: String
    public var tailscaleHost: String?
    public var enabled: Bool
    /// When this URL was last explicitly added; a newer value than its deletion tombstone revives it.
    public var addedAt: Date?

    public init(
        id: String,
        name: String,
        url: String,
        tailscaleHost: String? = nil,
        enabled: Bool = true,
        addedAt: Date? = nil
    ) {
        self.id = id
        self.name = name
        self.url = url
        self.tailscaleHost = tailscaleHost
        self.enabled = enabled
        self.addedAt = addedAt
    }
}

/// A GitHub repository (`owner/repo`) synchronized across devices via iCloud Key-Value Storage.
public struct SyncedGitHubRepo: Codable, Equatable, Hashable, Identifiable, Sendable {
    public var id: String
    public var owner: String
    public var name: String
    public var enabled: Bool
    /// When this repo was last explicitly added; see `SyncedHost.addedAt`.
    public var addedAt: Date?

    public init(owner: String, name: String, enabled: Bool = true, addedAt: Date? = nil) {
        self.owner = owner
        self.name = name
        self.id = "\(owner)/\(name)"
        self.enabled = enabled
        self.addedAt = addedAt
    }
}

/// Lightweight, non-sensitive UI preferences synchronized via iCloud Key-Value Storage.
public struct SyncedUIPrefs: Codable, Equatable, Hashable, Sendable {
    public var defaultSection: String
    public var compactDensity: Bool
    public var showFactoryTicker: Bool
    /// Opt-in flag controlling whether bearer tokens and GitHub PATs use iCloud Keychain
    /// (`kSecAttrSynchronizable = true`). Defaults to `false` (local Keychain only).
    public var syncSecretsViaICloudKeychain: Bool

    public init(
        defaultSection: String = "tasks",
        compactDensity: Bool = false,
        showFactoryTicker: Bool = true,
        syncSecretsViaICloudKeychain: Bool = false
    ) {
        self.defaultSection = defaultSection
        self.compactDensity = compactDensity
        self.showFactoryTicker = showFactoryTicker
        self.syncSecretsViaICloudKeychain = syncSecretsViaICloudKeychain
    }
}

/// Non-secret payload persisted in `NSUbiquitousKeyValueStore`.
/// Tracks optional deletion tombstones (`deletedHostURLs`, `deletedRepoIDs`) so removing a host or repo
/// on one device propagates cleanly across iCloud instead of resurrecting during conflict merges.
public struct SyncedConfigPayload: Codable, Equatable, Sendable {
    public static let currentSchemaVersion = 1

    public var schemaVersion: Int
    public var updatedAt: Date
    public var hosts: [SyncedHost]
    public var githubRepos: [SyncedGitHubRepo]
    public var uiPrefs: SyncedUIPrefs
    public var deletedHostURLs: [String: Date]?
    public var deletedRepoIDs: [String: Date]?

    public init(
        schemaVersion: Int = Self.currentSchemaVersion,
        updatedAt: Date = Date(),
        hosts: [SyncedHost] = [],
        githubRepos: [SyncedGitHubRepo] = [],
        uiPrefs: SyncedUIPrefs = SyncedUIPrefs(),
        deletedHostURLs: [String: Date]? = nil,
        deletedRepoIDs: [String: Date]? = nil
    ) {
        self.schemaVersion = schemaVersion
        self.updatedAt = updatedAt
        self.hosts = hosts
        self.githubRepos = githubRepos
        self.uiPrefs = uiPrefs
        self.deletedHostURLs = deletedHostURLs
        self.deletedRepoIDs = deletedRepoIDs
    }
}

/// A local-only security-scoped folder bookmark created from `.fileImporter`.
/// Stored in local `UserDefaults` (never iCloud KVS, because bookmarks are machine-specific).
public struct LocalFolderBookmark: Codable, Equatable, Hashable, Identifiable, Sendable {
    public var id: String { path }
    public var displayName: String
    public var path: String
    public var bookmarkData: Data
    public var addedAt: Date

    public init(displayName: String, path: String, bookmarkData: Data, addedAt: Date = Date()) {
        self.displayName = displayName
        self.path = path
        self.bookmarkData = bookmarkData
        self.addedAt = addedAt
    }
}

/// Typed Keychain account identifier for sensitive credentials.
public enum SyncedSecretKey: Equatable, Hashable, Sendable {
    case hostBearerToken(hostID: String)
    case githubPAT

    public var account: String {
        switch self {
        case .hostBearerToken(let hostID):
            return "abacus.host.\(hostID).bearer"
        case .githubPAT:
            return "abacus.github.pat"
        }
    }
}

// MARK: - HostConfigSyncStore

/// Synchronizes non-secret multi-host Tailscale configuration, GitHub repositories, and UI
/// preferences via `NSUbiquitousKeyValueStore`, while storing bearer tokens and PATs strictly in
/// Keychain (with opt-in `kSecAttrSynchronizable` for iCloud Keychain sync).
public final class HostConfigSyncStore: @unchecked Sendable {
    public static let shared = HostConfigSyncStore()
    public static let kvsConfigKey = "abacus.sync.config.v1"
    public static let localBookmarksKey = "abacus.local.folderBookmarks.v1"

    private let kvs: any KeyValueBacking
    private let secrets: any SecretBacking
    private let bookmarks: any BookmarkStoreBacking
    private let now: @Sendable () -> Date
    private let lock = NSLock()
    private let encoder: JSONEncoder
    private let decoder: JSONDecoder

    private var cachedPayload: SyncedConfigPayload
    private var lastDecodedKVSData: Data?
    private var cachedBookmarks: [LocalFolderBookmark]?
    private var lastDecodedBookmarkData: Data?
    private var kvsDecodeCountStorage = 0

    public init(
        kvs: any KeyValueBacking = UbiquitousKeyValueBacking(),
        secrets: any SecretBacking = KeychainSecretBacking(),
        bookmarks: any BookmarkStoreBacking = UserDefaultsBookmarkBacking(),
        now: @escaping @Sendable () -> Date = Date.init
    ) {
        let enc = JSONEncoder()
        enc.outputFormatting = [.sortedKeys]
        enc.dateEncodingStrategy = .iso8601
        let dec = JSONDecoder()
        dec.dateDecodingStrategy = .iso8601

        self.kvs = kvs
        self.secrets = secrets
        self.bookmarks = bookmarks
        self.now = now
        self.encoder = enc
        self.decoder = dec

        if let rawData = kvs.data(forKey: Self.kvsConfigKey),
           let decoded = try? dec.decode(SyncedConfigPayload.self, from: rawData) {
            self.cachedPayload = decoded
            self.lastDecodedKVSData = rawData
            self.kvsDecodeCountStorage = 1
        } else {
            // An untouched default must never outrank a real payload that arrives later.
            self.cachedPayload = SyncedConfigPayload(updatedAt: .distantPast)
        }
    }

    /// Number of times KVS JSON bytes were decoded (used to verify O(1) raw-byte cache hits).
    var kvsDecodeCount: Int {
        lock.withLock { kvsDecodeCountStorage }
    }

    /// Folds any unseen KVS bytes into the cache. Every read and mutation goes through this so a
    /// local write never overwrites another device's additions or deletions.
    private func syncLocked() {
        guard let data = kvs.data(forKey: Self.kvsConfigKey),
              data != lastDecodedKVSData,
              let remote = try? decoder.decode(SyncedConfigPayload.self, from: data) else {
            return
        }
        lastDecodedKVSData = data
        kvsDecodeCountStorage += 1
        cachedPayload = Self.merge(local: cachedPayload, remote: remote)
    }

    /// Stamp for an explicit add, strictly after any tombstone even at ISO-8601 second precision.
    private func addStamp(after tombstone: Date?) -> Date {
        max(now(), tombstone?.addingTimeInterval(1) ?? .distantPast)
    }

    private func persistLocked(_ payload: SyncedConfigPayload) {
        var next = payload
        next.schemaVersion = SyncedConfigPayload.currentSchemaVersion
        next.updatedAt = now()
        if next.deletedHostURLs?.isEmpty == true { next.deletedHostURLs = nil }
        if next.deletedRepoIDs?.isEmpty == true { next.deletedRepoIDs = nil }
        cachedPayload = next
        if let data = try? encoder.encode(next) {
            lastDecodedKVSData = data
            kvs.set(data, forKey: Self.kvsConfigKey)
            kvs.synchronize()
        }
    }

    /// Current synchronized configuration snapshot (hosts, GitHub repos, and UI preferences).
    /// Skips JSON decoding when the underlying iCloud KVS payload bytes are unchanged.
    public func currentConfig() -> SyncedConfigPayload {
        lock.withLock {
            syncLocked()
            return cachedPayload
        }
    }

    /// Merges an external iCloud KVS change notification (`NSUbiquitousKeyValueStore.didChangeExternallyNotification`)
    /// into the local state while honoring deletion tombstones and preserving concurrent additions.
    @discardableResult
    public func mergeRemotePayload() -> SyncedConfigPayload {
        currentConfig()
    }

    static func merge(local: SyncedConfigPayload, remote: SyncedConfigPayload) -> SyncedConfigPayload {
        let preferRemote = remote.updatedAt >= local.updatedAt

        let mergedHostTombstones = mergeTombstones(local.deletedHostURLs, remote.deletedHostURLs)
        let mergedRepoTombstones = mergeTombstones(local.deletedRepoIDs, remote.deletedRepoIDs)

        let localHostMap = Dictionary(
            local.hosts.map { ($0.url.lowercased(), $0) },
            uniquingKeysWith: { first, _ in first }
        )
        let remoteHostMap = Dictionary(
            remote.hosts.map { ($0.url.lowercased(), $0) },
            uniquingKeysWith: { first, _ in first }
        )

        let primaryHosts = preferRemote ? remote.hosts : local.hosts
        let secondaryHosts = preferRemote ? local.hosts : remote.hosts
        var seenHostURLs = Set<String>()
        var mergedHosts: [SyncedHost] = []
        var activeHostTombstones = mergedHostTombstones

        for host in primaryHosts + secondaryHosts {
            let key = host.url.lowercased()
            guard seenHostURLs.insert(key).inserted else { continue }
            let addedAt = [localHostMap[key]?.addedAt, remoteHostMap[key]?.addedAt].compactMap { $0 }.max()
            if let deletedAt = activeHostTombstones[key] {
                guard let addedAt, addedAt > deletedAt else { continue }
                activeHostTombstones.removeValue(forKey: key)
            }
            var kept = host
            kept.addedAt = addedAt
            mergedHosts.append(kept)
        }

        let localRepoMap = Dictionary(
            local.githubRepos.map { ($0.id.lowercased(), $0) },
            uniquingKeysWith: { first, _ in first }
        )
        let remoteRepoMap = Dictionary(
            remote.githubRepos.map { ($0.id.lowercased(), $0) },
            uniquingKeysWith: { first, _ in first }
        )

        let primaryRepos = preferRemote ? remote.githubRepos : local.githubRepos
        let secondaryRepos = preferRemote ? local.githubRepos : remote.githubRepos
        var seenRepos = Set<String>()
        var mergedRepos: [SyncedGitHubRepo] = []
        var activeRepoTombstones = mergedRepoTombstones

        for repo in primaryRepos + secondaryRepos {
            let key = repo.id.lowercased()
            guard seenRepos.insert(key).inserted else { continue }
            let addedAt = [localRepoMap[key]?.addedAt, remoteRepoMap[key]?.addedAt].compactMap { $0 }.max()
            if let deletedAt = activeRepoTombstones[key] {
                guard let addedAt, addedAt > deletedAt else { continue }
                activeRepoTombstones.removeValue(forKey: key)
            }
            var kept = repo
            kept.addedAt = addedAt
            mergedRepos.append(kept)
        }

        return SyncedConfigPayload(
            schemaVersion: SyncedConfigPayload.currentSchemaVersion,
            updatedAt: max(local.updatedAt, remote.updatedAt),
            hosts: mergedHosts,
            githubRepos: mergedRepos,
            uiPrefs: preferRemote ? remote.uiPrefs : local.uiPrefs,
            deletedHostURLs: activeHostTombstones.isEmpty ? nil : activeHostTombstones,
            deletedRepoIDs: activeRepoTombstones.isEmpty ? nil : activeRepoTombstones
        )
    }

    private static func mergeTombstones(_ lhs: [String: Date]?, _ rhs: [String: Date]?) -> [String: Date] {
        var out: [String: Date] = [:]
        for (k, v) in lhs ?? [:] {
            let key = k.lowercased()
            out[key] = out[key].map { max($0, v) } ?? v
        }
        for (k, v) in rhs ?? [:] {
            let key = k.lowercased()
            out[key] = out[key].map { max($0, v) } ?? v
        }
        return out
    }

    // MARK: - Host Validation & CRUD

    /// Validates and normalizes a Tailscale hostname or `http(s)` host URL.
    /// Rejects URLs containing embedded credentials (`user:pass@host`) so secrets never enter KVS.
    public static func normalizeHostURL(_ raw: String) throws -> (url: String, tailscaleHost: String?) {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { throw HostConfigSyncError.invalidHostURL(raw) }

        let withScheme = trimmed.contains("://") ? trimmed : "https://\(trimmed)"

        guard let components = URLComponents(string: withScheme),
              let scheme = components.scheme?.lowercased(),
              (scheme == "http" || scheme == "https"),
              let host = components.host, !host.isEmpty else {
            throw HostConfigSyncError.invalidHostURL(raw)
        }

        if components.user != nil || components.password != nil {
            throw HostConfigSyncError.credentialsInURL
        }

        var normalized = components
        normalized.scheme = scheme
        normalized.host = host.lowercased()
        if normalized.path == "/" {
            normalized.path = ""
        }
        guard let urlString = normalized.string else {
            throw HostConfigSyncError.invalidHostURL(raw)
        }

        let tsHost = Self.isTailscaleAddress(host.lowercased()) ? host.lowercased() : nil
        return (urlString, tsHost)
    }

    /// Detects Tailscale MagicDNS (`.ts.net`) or CGNAT (`100.64.0.0/10`) hostnames.
    public static func isTailscaleAddress(_ host: String) -> Bool {
        if host.hasSuffix(".ts.net") { return true }
        let parts = host.split(separator: ".").compactMap { Int($0) }
        guard parts.count == 4 else { return false }
        return parts[0] == 100 && (64...127).contains(parts[1]) && (0...255).contains(parts[2]) && (0...255).contains(parts[3])
    }

    private static func slugify(_ name: String) -> String {
        let allowed = name.lowercased().map { ch -> Character in
            (ch.isASCII && (ch.isLetter || ch.isNumber)) ? ch : "-"
        }
        let collapsed = String(allowed).replacingOccurrences(of: #"-+"#, with: "-", options: .regularExpression)
        let trimmed = collapsed.trimmingCharacters(in: CharacterSet(charactersIn: "-"))
        return trimmed.isEmpty ? UUID().uuidString.lowercased() : trimmed
    }

    @discardableResult
    public func addHost(
        name: String,
        url rawURL: String,
        tailscaleHost explicitTailscale: String? = nil,
        bearerToken: String? = nil
    ) throws -> SyncedHost {
        let cleanName = Sanitize.line(name).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanName.isEmpty else { throw HostConfigSyncError.invalidHostName }

        let normalized = try Self.normalizeHostURL(rawURL)
        let ts = explicitTailscale?.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty ?? normalized.tailscaleHost

        let (host, syncSecrets): (SyncedHost, Bool) = lock.withLock {
            syncLocked()
            var payload = cachedPayload
            let tombstone = payload.deletedHostURLs?.removeValue(forKey: normalized.url.lowercased())
            if let idx = payload.hosts.firstIndex(where: { $0.url.caseInsensitiveCompare(normalized.url) == .orderedSame }) {
                var updated = payload.hosts[idx]
                updated.name = cleanName
                updated.url = normalized.url
                updated.tailscaleHost = ts
                updated.enabled = true
                updated.addedAt = addStamp(after: tombstone)
                payload.hosts[idx] = updated
                persistLocked(payload)
                return (updated, payload.uiPrefs.syncSecretsViaICloudKeychain)
            }
            var candidateID = Self.slugify(cleanName)
            let existingIDs = Set(payload.hosts.map(\.id))
            var suffix = 2
            while existingIDs.contains(candidateID) {
                candidateID = "\(Self.slugify(cleanName))-\(suffix)"
                suffix += 1
            }
            let created = SyncedHost(id: candidateID, name: cleanName, url: normalized.url, tailscaleHost: ts, enabled: true,
                                     addedAt: addStamp(after: tombstone))
            // A host deleted on another device can leave its token behind under a reused id.
            if !payload.uiPrefs.syncSecretsViaICloudKeychain {
                try? secrets.deleteSecret(for: .hostBearerToken(hostID: candidateID))
            }
            payload.hosts.append(created)
            persistLocked(payload)
            return (created, payload.uiPrefs.syncSecretsViaICloudKeychain)
        }

        if let token = bearerToken?.trimmingCharacters(in: .whitespacesAndNewlines), !token.isEmpty {
            try secrets.saveSecret(token, for: .hostBearerToken(hostID: host.id), synchronizable: syncSecrets)
        }
        return host
    }

    /// Updates an existing host's name, normalized URL, Tailscale hostname, enabled flag, and optional bearer token.
    @discardableResult
    public func updateHost(
        id: String,
        name: String,
        url rawURL: String,
        tailscaleHost explicitTailscale: String? = nil,
        enabled: Bool? = nil,
        bearerToken: String? = nil
    ) throws -> SyncedHost {
        let cleanName = Sanitize.line(name).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanName.isEmpty else { throw HostConfigSyncError.invalidHostName }

        let normalized = try Self.normalizeHostURL(rawURL)
        let ts = explicitTailscale?.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty ?? normalized.tailscaleHost

        let (updated, syncSecrets): (SyncedHost, Bool) = try lock.withLock {
            syncLocked()
            var payload = cachedPayload
            guard let idx = payload.hosts.firstIndex(where: { $0.id == id }) else {
                throw HostConfigSyncError.hostNotFound(id)
            }
            let previousURLKey = payload.hosts[idx].url.lowercased()
            let nextURLKey = normalized.url.lowercased()
            var next = payload.hosts[idx]
            if previousURLKey != nextURLKey {
                guard !payload.hosts.contains(where: { $0.id != id && $0.url.lowercased() == nextURLKey }) else {
                    throw HostConfigSyncError.duplicateHostURL(normalized.url)
                }
                var tombstones = payload.deletedHostURLs ?? [:]
                tombstones[previousURLKey] = now()
                next.addedAt = addStamp(after: tombstones.removeValue(forKey: nextURLKey))
                payload.deletedHostURLs = tombstones
            } else {
                payload.deletedHostURLs?.removeValue(forKey: nextURLKey)
            }

            next.name = cleanName
            next.url = normalized.url
            next.tailscaleHost = ts
            if let enabled {
                next.enabled = enabled
            }
            payload.hosts[idx] = next
            persistLocked(payload)
            return (next, payload.uiPrefs.syncSecretsViaICloudKeychain)
        }

        if let bearerToken {
            let trimmed = bearerToken.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmed.isEmpty {
                try secrets.deleteSecret(for: .hostBearerToken(hostID: updated.id))
            } else {
                try secrets.saveSecret(trimmed, for: .hostBearerToken(hostID: updated.id), synchronizable: syncSecrets)
            }
        }
        return updated
    }

    /// Toggles whether a configured host is polled during fleet refreshes.
    @discardableResult
    public func setHostEnabled(id: String, enabled: Bool) -> SyncedHost? {
        lock.withLock {
            syncLocked()
            var payload = cachedPayload
            guard let idx = payload.hosts.firstIndex(where: { $0.id == id }) else { return nil }
            payload.hosts[idx].enabled = enabled
            let updated = payload.hosts[idx]
            persistLocked(payload)
            return updated
        }
    }

    public func removeHost(id: String) {
        lock.withLock {
            syncLocked()
            var payload = cachedPayload
            let removedURLs = payload.hosts.filter { $0.id == id }.map { $0.url.lowercased() }
            guard !removedURLs.isEmpty else { return }
            let stamp = now()
            var tombstones = payload.deletedHostURLs ?? [:]
            for urlKey in removedURLs {
                tombstones[urlKey] = stamp
            }
            payload.deletedHostURLs = tombstones
            payload.hosts.removeAll { $0.id == id }
            persistLocked(payload)
        }
        try? secrets.deleteSecret(for: .hostBearerToken(hostID: id))
    }

    // MARK: - GitHub Repos CRUD

    @discardableResult
    public func addGitHubRepo(_ slug: String) throws -> SyncedGitHubRepo {
        let trimmed = slug.trimmingCharacters(in: .whitespacesAndNewlines)
        let parts = trimmed.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 2 else { throw HostConfigSyncError.invalidGitHubRepo(slug) }
        let owner = parts[0]
        let name = parts[1]
        let validPart = #"^[A-Za-z0-9][A-Za-z0-9._-]*$"#
        guard owner.range(of: validPart, options: .regularExpression) != nil,
              name.range(of: validPart, options: .regularExpression) != nil else {
            throw HostConfigSyncError.invalidGitHubRepo(slug)
        }

        var repo = SyncedGitHubRepo(owner: owner, name: name, enabled: true)
        return lock.withLock {
            syncLocked()
            var payload = cachedPayload
            repo.addedAt = addStamp(after: payload.deletedRepoIDs?.removeValue(forKey: repo.id.lowercased()))
            if let idx = payload.githubRepos.firstIndex(where: { $0.id.caseInsensitiveCompare(repo.id) == .orderedSame }) {
                payload.githubRepos[idx] = repo
            } else {
                payload.githubRepos.append(repo)
            }
            persistLocked(payload)
            return repo
        }
    }

    @discardableResult
    public func setGitHubRepoEnabled(id: String, enabled: Bool) -> SyncedGitHubRepo? {
        lock.withLock {
            syncLocked()
            var payload = cachedPayload
            guard let idx = payload.githubRepos.firstIndex(where: { $0.id.caseInsensitiveCompare(id) == .orderedSame }) else {
                return nil
            }
            payload.githubRepos[idx].enabled = enabled
            let updated = payload.githubRepos[idx]
            persistLocked(payload)
            return updated
        }
    }

    public func removeGitHubRepo(id: String) {
        lock.withLock {
            syncLocked()
            var payload = cachedPayload
            let removedKeys = payload.githubRepos
                .filter { $0.id.caseInsensitiveCompare(id) == .orderedSame }
                .map { $0.id.lowercased() }
            guard !removedKeys.isEmpty else { return }
            let stamp = now()
            var tombstones = payload.deletedRepoIDs ?? [:]
            for key in removedKeys {
                tombstones[key] = stamp
            }
            payload.deletedRepoIDs = tombstones
            payload.githubRepos.removeAll { $0.id.caseInsensitiveCompare(id) == .orderedSame }
            persistLocked(payload)
        }
    }

    // MARK: - UI Prefs & Keychain Sync

    @discardableResult
    public func updateUIPrefs(_ mutate: (inout SyncedUIPrefs) -> Void) -> SyncedUIPrefs {
        lock.withLock {
            syncLocked()
            var payload = cachedPayload
            mutate(&payload.uiPrefs)
            persistLocked(payload)
            return payload.uiPrefs
        }
    }

    /// Toggles opt-in iCloud Keychain sync (`kSecAttrSynchronizable`) and migrates existing
    /// stored secrets (host bearer tokens and GitHub PAT) to the requested synchronization mode.
    public func setICloudKeychainSyncEnabled(_ enabled: Bool) throws {
        let hostIDs: [String] = lock.withLock {
            syncLocked()
            var payload = cachedPayload
            payload.uiPrefs.syncSecretsViaICloudKeychain = enabled
            persistLocked(payload)
            return payload.hosts.map(\.id)
        }

        let keys: [SyncedSecretKey] = [.githubPAT] + hostIDs.map { .hostBearerToken(hostID: $0) }
        for key in keys {
            if let existing = try secrets.loadSecret(for: key, synchronizable: nil) {
                try secrets.saveSecret(existing, for: key, synchronizable: enabled)
            }
        }
    }

    public func setHostBearerToken(_ token: String?, forHostID hostID: String) throws {
        let trimmed = token?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if trimmed.isEmpty {
            try secrets.deleteSecret(for: .hostBearerToken(hostID: hostID))
            return
        }
        let syncEnabled = currentConfig().uiPrefs.syncSecretsViaICloudKeychain
        try secrets.saveSecret(trimmed, for: .hostBearerToken(hostID: hostID), synchronizable: syncEnabled)
    }

    public func hostBearerToken(forHostID hostID: String) throws -> String? {
        try secrets.loadSecret(for: .hostBearerToken(hostID: hostID), synchronizable: nil)
    }

    /// Checks whether a host has a Keychain bearer token saved without returning the secret string.
    public func hasHostBearerToken(forHostID hostID: String) -> Bool {
        guard let token = try? secrets.loadSecret(for: .hostBearerToken(hostID: hostID), synchronizable: nil) else {
            return false
        }
        return !token.isEmpty
    }

    public func setGitHubPAT(_ token: String?) throws {
        let trimmed = token?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if trimmed.isEmpty {
            try secrets.deleteSecret(for: .githubPAT)
            return
        }
        let syncEnabled = currentConfig().uiPrefs.syncSecretsViaICloudKeychain
        try secrets.saveSecret(trimmed, for: .githubPAT, synchronizable: syncEnabled)
    }

    public func gitHubPAT() throws -> String? {
        try secrets.loadSecret(for: .githubPAT, synchronizable: nil)
    }

    /// Checks whether a GitHub PAT is stored in Keychain without exposing the token value.
    public func hasGitHubPAT() -> Bool {
        guard let token = try? secrets.loadSecret(for: .githubPAT, synchronizable: nil) else {
            return false
        }
        return !token.isEmpty
    }

    /// Secret-free diagnostic summary suitable for Settings / Doctor copyable reports.
    public func exportRedactedSummary() -> String {
        let cfg = currentConfig()
        var lines: [String] = [
            "Synced hosts: \(cfg.hosts.count) (\(cfg.hosts.filter(\.enabled).count) enabled)",
            "GitHub repos: \(cfg.githubRepos.count) (PAT stored: \(hasGitHubPAT() ? "yes" : "no"))",
            "iCloud Keychain secret sync: \(cfg.uiPrefs.syncSecretsViaICloudKeychain ? "on" : "off")",
        ]
        for host in cfg.hosts {
            let tokenLabel = hasHostBearerToken(forHostID: host.id) ? "token:keychain" : "token:none"
            let stateLabel = host.enabled ? "enabled" : "paused"
            lines.append("- \(Sanitize.line(host.name)) (\(Sanitize.line(host.url))) [\(stateLabel), \(tokenLabel)]")
        }
        return lines.joined(separator: "\n")
    }

    // MARK: - Local Security-Scoped Folder Bookmarks (Never Synced to iCloud KVS)

    @discardableResult
    public func saveFolderBookmark(for url: URL, bookmarkData overrideData: Data? = nil) throws -> LocalFolderBookmark {
        let data: Data
        if let overrideData {
            data = overrideData
        } else {
            do {
                #if os(macOS)
                let bookmarkOptions: URL.BookmarkCreationOptions = .withSecurityScope
                #else
                let bookmarkOptions: URL.BookmarkCreationOptions = []
                #endif
                data = try url.bookmarkData(
                    options: bookmarkOptions,
                    includingResourceValuesForKeys: nil,
                    relativeTo: nil
                )
            } catch {
                throw HostConfigSyncError.bookmarkUnavailable(url.path)
            }
        }

        let entry = LocalFolderBookmark(
            displayName: url.lastPathComponent.isEmpty ? url.path : url.lastPathComponent,
            path: url.path,
            bookmarkData: data,
            addedAt: now()
        )

        lock.withLock {
            var current = decodeBookmarksLocked()
            current.removeAll { $0.path == entry.path }
            current.insert(entry, at: 0)
            persistBookmarksLocked(current)
        }
        return entry
    }

    public func savedFolderBookmarks() -> [LocalFolderBookmark] {
        lock.withLock { decodeBookmarksLocked() }
    }

    public func removeFolderBookmark(path: String) {
        lock.withLock {
            var current = decodeBookmarksLocked()
            current.removeAll { $0.path == path }
            persistBookmarksLocked(current)
        }
    }

    public func resolveFolderBookmark(_ bookmark: LocalFolderBookmark) -> URL? {
        var stale = false
        #if os(macOS)
        let resolveOptions: URL.BookmarkResolutionOptions = .withSecurityScope
        #else
        let resolveOptions: URL.BookmarkResolutionOptions = []
        #endif
        return try? URL(
            resolvingBookmarkData: bookmark.bookmarkData,
            options: resolveOptions,
            relativeTo: nil,
            bookmarkDataIsStale: &stale
        )
    }

    private func decodeBookmarksLocked() -> [LocalFolderBookmark] {
        guard let data = bookmarks.data(forKey: Self.localBookmarksKey) else {
            cachedBookmarks = []
            lastDecodedBookmarkData = nil
            return []
        }
        if data == lastDecodedBookmarkData, let cachedBookmarks {
            return cachedBookmarks
        }
        guard let list = try? decoder.decode([LocalFolderBookmark].self, from: data) else {
            return []
        }
        cachedBookmarks = list
        lastDecodedBookmarkData = data
        return list
    }

    private func persistBookmarksLocked(_ list: [LocalFolderBookmark]) {
        cachedBookmarks = list
        if let encoded = try? encoder.encode(list) {
            lastDecodedBookmarkData = encoded
            bookmarks.set(encoded, forKey: Self.localBookmarksKey)
        }
    }
}

private extension String {
    var nilIfEmpty: String? { isEmpty ? nil : self }
}
