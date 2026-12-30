import Foundation
import Security

// MARK: - Key-Value Storage Backings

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

// MARK: - Keychain Secret Backings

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

// MARK: - Local Security-Scoped Bookmark Backings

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
