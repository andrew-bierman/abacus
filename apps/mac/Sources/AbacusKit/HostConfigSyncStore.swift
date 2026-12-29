import Foundation
import Security

/// Errors raised while validating or persisting synced host/repo configuration and secrets.
public enum HostConfigSyncError: Error, Equatable, Sendable {
    case invalidHostName
    case invalidHostURL(String)
    case credentialsInURL
    case invalidGitHubRepo(String)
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

    public init(
        id: String,
        name: String,
        url: String,
        tailscaleHost: String? = nil,
        enabled: Bool = true
    ) {
        self.id = id
        self.name = name
        self.url = url
        self.tailscaleHost = tailscaleHost
        self.enabled = enabled
    }
}

/// A GitHub repository (`owner/repo`) synchronized across devices via iCloud Key-Value Storage.
public struct SyncedGitHubRepo: Codable, Equatable, Hashable, Identifiable, Sendable {
    public var id: String
    public var owner: String
    public var name: String
    public var enabled: Bool

    public init(owner: String, name: String, enabled: Bool = true) {
        self.owner = owner
        self.name = name
        self.id = "\(owner)/\(name)"
        self.enabled = enabled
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
public struct SyncedConfigPayload: Codable, Equatable, Sendable {
    public static let currentSchemaVersion = 1

    public var schemaVersion: Int
    public var updatedAt: Date
    public var hosts: [SyncedHost]
    public var githubRepos: [SyncedGitHubRepo]
    public var uiPrefs: SyncedUIPrefs

    public init(
        schemaVersion: Int = Self.currentSchemaVersion,
        updatedAt: Date = Date(),
        hosts: [SyncedHost] = [],
        githubRepos: [SyncedGitHubRepo] = [],
        uiPrefs: SyncedUIPrefs = SyncedUIPrefs()
    ) {
        self.schemaVersion = schemaVersion
        self.updatedAt = updatedAt
        self.hosts = hosts
        self.githubRepos = githubRepos
        self.uiPrefs = uiPrefs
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

// MARK: - Storage Backings

/// Abstraction over `NSUbiquitousKeyValueStore` for deterministic testing.
public protocol KeyValueBacking: Sendable {
    func data(forKey key: String) -> Data?
    func set(_ data: Data?, forKey key: String)
    func removeObject(forKey key: String)
    @discardableResult func synchronize() -> Bool
}

/// Live `NSUbiquitousKeyValueStore` backing for multi-device iCloud KVS sync.
public final class UbiquitousKeyValueBacking: KeyValueBacking, @unchecked Sendable {
    private let store: NSUbiquitousKeyValueStore

    public init(store: NSUbiquitousKeyValueStore = .default) {
        self.store = store
    }

    public func data(forKey key: String) -> Data? {
        store.data(forKey: key)
    }

    public func set(_ data: Data?, forKey key: String) {
        store.set(data, forKey: key)
    }

    public func removeObject(forKey key: String) {
        store.removeObject(forKey: key)
    }

    @discardableResult
    public func synchronize() -> Bool {
        store.synchronize()
    }
}

/// Thread-safe in-memory KVS test double.
public final class InMemoryKeyValueBacking: KeyValueBacking, @unchecked Sendable {
    private let lock = NSLock()
    private var values: [String: Data] = [:]
    private var syncCountStorage = 0

    public init() {}

    public func data(forKey key: String) -> Data? {
        lock.withLock { values[key] }
    }

    public func set(_ data: Data?, forKey key: String) {
        lock.withLock {
            if let data {
                values[key] = data
            } else {
                values.removeValue(forKey: key)
            }
        }
    }

    public func removeObject(forKey key: String) {
        lock.withLock { _ = values.removeValue(forKey: key) }
    }

    @discardableResult
    public func synchronize() -> Bool {
        lock.withLock {
            syncCountStorage += 1
            return true
        }
    }

    public var syncCount: Int {
        lock.withLock { syncCountStorage }
    }

    public func allDataSnapshot() -> [String: Data] {
        lock.withLock { values }
    }
}

/// Abstraction over Keychain storage supporting opt-in `kSecAttrSynchronizable`.
public protocol SecretBacking: Sendable {
    func saveSecret(_ secret: String, for key: SyncedSecretKey, synchronizable: Bool) throws
    func loadSecret(for key: SyncedSecretKey, synchronizable: Bool?) throws -> String?
    func deleteSecret(for key: SyncedSecretKey) throws
}

/// Live Keychain backing using `kSecClassGenericPassword` and opt-in `kSecAttrSynchronizable`.
/// Secrets never touch `NSUbiquitousKeyValueStore` or `UserDefaults`.
public struct KeychainSecretBacking: SecretBacking, Sendable {
    public let service: String

    public init(service: String = "com.andrewbierman.abacus.sync") {
        self.service = service
    }

    public func saveSecret(_ secret: String, for key: SyncedSecretKey, synchronizable: Bool) throws {
        // Delete any prior entry across local and iCloud buckets so toggling synchronizable never leaves duplicates.
        try deleteSecret(for: key)

        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key.account,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlock,
            kSecAttrSynchronizable as String: synchronizable ? (kCFBooleanTrue as Any) : (kCFBooleanFalse as Any),
            kSecValueData as String: Data(secret.utf8),
        ]
        let status = SecItemAdd(query as CFDictionary, nil)
        guard status == errSecSuccess else {
            throw HostConfigSyncError.keychainError(status)
        }
    }

    public func loadSecret(for key: SyncedSecretKey, synchronizable: Bool?) throws -> String? {
        var query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key.account,
            kSecMatchLimit as String: kSecMatchLimitOne,
            kSecReturnData as String: kCFBooleanTrue as Any,
        ]
        if let synchronizable {
            query[kSecAttrSynchronizable as String] = synchronizable ? (kCFBooleanTrue as Any) : (kCFBooleanFalse as Any)
        } else {
            query[kSecAttrSynchronizable as String] = kSecAttrSynchronizableAny
        }

        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        if status == errSecItemNotFound {
            return nil
        }
        guard status == errSecSuccess else {
            throw HostConfigSyncError.keychainError(status)
        }
        guard let data = item as? Data else { return nil }
        return String(data: data, encoding: .utf8)
    }

    public func deleteSecret(for key: SyncedSecretKey) throws {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: key.account,
            kSecAttrSynchronizable as String: kSecAttrSynchronizableAny,
        ]
        let status = SecItemDelete(query as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else {
            throw HostConfigSyncError.keychainError(status)
        }
    }
}

/// Thread-safe in-memory Keychain test double that explicitly records the `synchronizable` bit.
public final class InMemorySecretBacking: SecretBacking, @unchecked Sendable {
    public struct StoredEntry: Equatable, Sendable {
        public var value: String
        public var synchronizable: Bool
    }

    private let lock = NSLock()
    private var entries: [SyncedSecretKey: StoredEntry] = [:]

    public init() {}

    public func saveSecret(_ secret: String, for key: SyncedSecretKey, synchronizable: Bool) throws {
        lock.withLock {
            entries[key] = StoredEntry(value: secret, synchronizable: synchronizable)
        }
    }

    public func loadSecret(for key: SyncedSecretKey, synchronizable: Bool?) throws -> String? {
        lock.withLock {
            guard let entry = entries[key] else { return nil }
            if let synchronizable, entry.synchronizable != synchronizable {
                return nil
            }
            return entry.value
        }
    }

    public func deleteSecret(for key: SyncedSecretKey) throws {
        lock.withLock {
            _ = entries.removeValue(forKey: key)
        }
    }

    public func entry(for key: SyncedSecretKey) -> StoredEntry? {
        lock.withLock { entries[key] }
    }
}

/// Local-only persistence backing for per-Mac security-scoped folder bookmarks.
public protocol BookmarkStoreBacking: Sendable {
    func data(forKey key: String) -> Data?
    func set(_ data: Data?, forKey key: String)
}

public final class UserDefaultsBookmarkBacking: BookmarkStoreBacking, @unchecked Sendable {
    private let defaults: UserDefaults

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    public func data(forKey key: String) -> Data? {
        defaults.data(forKey: key)
    }

    public func set(_ data: Data?, forKey key: String) {
        if let data {
            defaults.set(data, forKey: key)
        } else {
            defaults.removeObject(forKey: key)
        }
    }
}

public final class InMemoryBookmarkBacking: BookmarkStoreBacking, @unchecked Sendable {
    private let lock = NSLock()
    private var values: [String: Data] = [:]

    public init() {}

    public func data(forKey key: String) -> Data? {
        lock.withLock { values[key] }
    }

    public func set(_ data: Data?, forKey key: String) {
        lock.withLock {
            if let data {
                values[key] = data
            } else {
                values.removeValue(forKey: key)
            }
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
    private var cachedPayload: SyncedConfigPayload

    private static var encoder: JSONEncoder {
        let e = JSONEncoder()
        e.outputFormatting = [.sortedKeys]
        e.dateEncodingStrategy = .iso8601
        return e
    }

    private static var decoder: JSONDecoder {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .iso8601
        return d
    }

    public init(
        kvs: any KeyValueBacking = UbiquitousKeyValueBacking(),
        secrets: any SecretBacking = KeychainSecretBacking(),
        bookmarks: any BookmarkStoreBacking = UserDefaultsBookmarkBacking(),
        now: @escaping @Sendable () -> Date = Date.init
    ) {
        self.kvs = kvs
        self.secrets = secrets
        self.bookmarks = bookmarks
        self.now = now
        self.cachedPayload = Self.decodePayload(from: kvs) ?? SyncedConfigPayload(updatedAt: now())
    }

    private static func decodePayload(from kvs: any KeyValueBacking) -> SyncedConfigPayload? {
        guard let data = kvs.data(forKey: kvsConfigKey) else { return nil }
        return try? decoder.decode(SyncedConfigPayload.self, from: data)
    }

    private func persistLocked(_ payload: SyncedConfigPayload) {
        var next = payload
        next.schemaVersion = SyncedConfigPayload.currentSchemaVersion
        next.updatedAt = now()
        cachedPayload = next
        if let data = try? Self.encoder.encode(next) {
            kvs.set(data, forKey: Self.kvsConfigKey)
            kvs.synchronize()
        }
    }

    /// Current synchronized configuration snapshot (hosts, GitHub repos, and UI preferences).
    public func currentConfig() -> SyncedConfigPayload {
        lock.withLock {
            if let remote = Self.decodePayload(from: kvs), remote.updatedAt > cachedPayload.updatedAt {
                cachedPayload = Self.merge(local: cachedPayload, remote: remote)
            }
            return cachedPayload
        }
    }

    /// Merges an external iCloud KVS change notification (`NSUbiquitousKeyValueStore.didChangeExternallyNotification`)
    /// into the local state without dropping newly added local hosts or repositories.
    @discardableResult
    public func mergeRemotePayload() -> SyncedConfigPayload {
        lock.withLock {
            guard let remote = Self.decodePayload(from: kvs) else { return cachedPayload }
            let merged = Self.merge(local: cachedPayload, remote: remote)
            cachedPayload = merged
            return merged
        }
    }

    static func merge(local: SyncedConfigPayload, remote: SyncedConfigPayload) -> SyncedConfigPayload {
        let preferRemote = remote.updatedAt >= local.updatedAt
        let primaryHosts = preferRemote ? remote.hosts : local.hosts
        let secondaryHosts = preferRemote ? local.hosts : remote.hosts
        var seenHostURLs = Set(primaryHosts.map { $0.url.lowercased() })
        var mergedHosts = primaryHosts
        for h in secondaryHosts where !seenHostURLs.contains(h.url.lowercased()) {
            seenHostURLs.insert(h.url.lowercased())
            mergedHosts.append(h)
        }

        let primaryRepos = preferRemote ? remote.githubRepos : local.githubRepos
        let secondaryRepos = preferRemote ? local.githubRepos : remote.githubRepos
        var seenRepos = Set(primaryRepos.map { $0.id.lowercased() })
        var mergedRepos = primaryRepos
        for r in secondaryRepos where !seenRepos.contains(r.id.lowercased()) {
            seenRepos.insert(r.id.lowercased())
            mergedRepos.append(r)
        }

        return SyncedConfigPayload(
            schemaVersion: SyncedConfigPayload.currentSchemaVersion,
            updatedAt: max(local.updatedAt, remote.updatedAt),
            hosts: mergedHosts,
            githubRepos: mergedRepos,
            uiPrefs: preferRemote ? remote.uiPrefs : local.uiPrefs
        )
    }

    // MARK: - Host Validation & CRUD

    /// Validates and normalizes a Tailscale hostname or `http(s)` host URL.
    /// Rejects URLs containing embedded credentials (`user:pass@host`) so secrets never enter KVS.
    public static func normalizeHostURL(_ raw: String) throws -> (url: String, tailscaleHost: String?) {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { throw HostConfigSyncError.invalidHostURL(raw) }

        let withScheme: String
        if trimmed.contains("://") {
            withScheme = trimmed
        } else {
            withScheme = "https://\(trimmed)"
        }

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
            var payload = cachedPayload
            if let idx = payload.hosts.firstIndex(where: { $0.url.caseInsensitiveCompare(normalized.url) == .orderedSame }) {
                var updated = payload.hosts[idx]
                updated.name = cleanName
                updated.url = normalized.url
                updated.tailscaleHost = ts
                updated.enabled = true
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
            let created = SyncedHost(id: candidateID, name: cleanName, url: normalized.url, tailscaleHost: ts, enabled: true)
            payload.hosts.append(created)
            persistLocked(payload)
            return (created, payload.uiPrefs.syncSecretsViaICloudKeychain)
        }

        if let token = bearerToken?.trimmingCharacters(in: .whitespacesAndNewlines), !token.isEmpty {
            try secrets.saveSecret(token, for: .hostBearerToken(hostID: host.id), synchronizable: syncSecrets)
        }
        return host
    }

    public func removeHost(id: String) {
        lock.withLock {
            var payload = cachedPayload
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

        let repo = SyncedGitHubRepo(owner: owner, name: name, enabled: true)
        return lock.withLock {
            var payload = cachedPayload
            if let idx = payload.githubRepos.firstIndex(where: { $0.id.caseInsensitiveCompare(repo.id) == .orderedSame }) {
                payload.githubRepos[idx] = repo
            } else {
                payload.githubRepos.append(repo)
            }
            persistLocked(payload)
            return repo
        }
    }

    public func removeGitHubRepo(id: String) {
        lock.withLock {
            var payload = cachedPayload
            payload.githubRepos.removeAll { $0.id.caseInsensitiveCompare(id) == .orderedSame }
            persistLocked(payload)
        }
    }

    // MARK: - UI Prefs & Keychain Sync

    @discardableResult
    public func updateUIPrefs(_ mutate: (inout SyncedUIPrefs) -> Void) -> SyncedUIPrefs {
        lock.withLock {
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
            if let encoded = try? Self.encoder.encode(current) {
                bookmarks.set(encoded, forKey: Self.localBookmarksKey)
            }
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
            if let encoded = try? Self.encoder.encode(current) {
                bookmarks.set(encoded, forKey: Self.localBookmarksKey)
            }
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
        guard let data = bookmarks.data(forKey: Self.localBookmarksKey),
              let list = try? Self.decoder.decode([LocalFolderBookmark].self, from: data) else {
            return []
        }
        return list
    }
}

private extension String {
    var nilIfEmpty: String? { isEmpty ? nil : self }
}
