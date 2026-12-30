import Foundation
import Testing
@testable import AbacusKit

private final class MutableTestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var current: Date

    init(_ initial: Date) {
        self.current = initial
    }

    func now() -> Date {
        lock.withLock { current }
    }

    func set(_ next: Date) {
        lock.withLock { current = next }
    }
}

@Suite struct HostConfigSyncStoreTests {
    private func makeStore(
        kvs: InMemoryKeyValueBacking = InMemoryKeyValueBacking(),
        secrets: InMemorySecretBacking = InMemorySecretBacking(),
        bookmarks: InMemoryBookmarkBacking = InMemoryBookmarkBacking(),
        now: @escaping @Sendable () -> Date = { Date(timeIntervalSince1970: 1_750_000_000) }
    ) -> (HostConfigSyncStore, InMemoryKeyValueBacking, InMemorySecretBacking, InMemoryBookmarkBacking) {
        let store = HostConfigSyncStore(kvs: kvs, secrets: secrets, bookmarks: bookmarks, now: now)
        return (store, kvs, secrets, bookmarks)
    }

    @Test func syncsHostsReposAndUIPrefsToKVSWithoutEverStoringSecrets() throws {
        let (store, kvs, secrets, _) = makeStore()

        let tsHost = try store.addHost(
            name: "Mac Studio",
            url: "mac-studio.tail12345.ts.net:7337",
            bearerToken: "tok_live_super_secret_123"
        )
        #expect(tsHost.url == "https://mac-studio.tail12345.ts.net:7337")
        #expect(tsHost.tailscaleHost == "mac-studio.tail12345.ts.net")

        let cgnatHost = try store.addHost(
            name: "Nucbox",
            url: "http://100.100.1.5:7337/"
        )
        #expect(cgnatHost.url == "http://100.100.1.5:7337")
        #expect(cgnatHost.tailscaleHost == "100.100.1.5")

        let repo = try store.addGitHubRepo("andrew-bierman/abacus")
        #expect(repo.id == "andrew-bierman/abacus")

        try store.setGitHubPAT("ghp_super_secret_pat_456")

        let prefs = store.updateUIPrefs {
            $0.defaultSection = "queues"
            $0.compactDensity = true
            $0.showFactoryTicker = false
        }
        #expect(prefs.defaultSection == "queues")
        #expect(prefs.compactDensity)
        #expect(!prefs.showFactoryTicker)
        #expect(!prefs.syncSecretsViaICloudKeychain)
        #expect(kvs.syncCount >= 4)

        // Verify a second device reading the same iCloud KVS gets all non-secret config cleanly.
        let secondDevice = HostConfigSyncStore(kvs: kvs, secrets: InMemorySecretBacking(), bookmarks: InMemoryBookmarkBacking())
        let synced = secondDevice.currentConfig()
        #expect(synced.hosts.count == 2)
        #expect(synced.githubRepos.map(\.id) == ["andrew-bierman/abacus"])
        #expect(synced.uiPrefs == prefs)

        // Critical security invariant: KVS bytes MUST NEVER contain any secret or token value.
        let rawKVS = kvs.allDataSnapshot().values.compactMap { String(data: $0, encoding: .utf8) }.joined(separator: "\n")
        #expect(!rawKVS.isEmpty)
        #expect(!rawKVS.contains("tok_live_super_secret_123"))
        #expect(!rawKVS.contains("ghp_super_secret_pat_456"))

        // Secrets live strictly in Keychain backing with local-only synchronizable=false by default.
        #expect(try store.hostBearerToken(forHostID: tsHost.id) == "tok_live_super_secret_123")
        #expect(try store.gitHubPAT() == "ghp_super_secret_pat_456")
        #expect(secrets.entry(for: .hostBearerToken(hostID: tsHost.id))?.synchronizable == false)
        #expect(secrets.entry(for: .githubPAT)?.synchronizable == false)
    }

    @Test func rejectsCredentialsInHostURLAndMalformedInputs() throws {
        let (store, kvs, _, _) = makeStore()

        #expect(throws: HostConfigSyncError.invalidHostName) {
            try store.addHost(name: "   ", url: "https://host.ts.net:7337")
        }
        #expect(throws: HostConfigSyncError.credentialsInURL) {
            try store.addHost(name: "Bad", url: "https://user:secret@host.ts.net:7337")
        }
        #expect(throws: HostConfigSyncError.invalidHostURL("ftp://host.ts.net:7337")) {
            try store.addHost(name: "BadScheme", url: "ftp://host.ts.net:7337")
        }
        #expect(throws: HostConfigSyncError.invalidGitHubRepo("not-a-repo")) {
            try store.addGitHubRepo("not-a-repo")
        }
        #expect(throws: HostConfigSyncError.invalidGitHubRepo("owner/repo/extra")) {
            try store.addGitHubRepo("owner/repo/extra")
        }

        // Rejected inputs must never leak into KVS.
        let rawKVS = kvs.allDataSnapshot().values.compactMap { String(data: $0, encoding: .utf8) }.joined(separator: "\n")
        #expect(!rawKVS.contains("secret"))
    }

    @Test func optInICloudKeychainSyncTogglesAndMigratesExistingSecrets() throws {
        let (store, _, secrets, _) = makeStore()

        let host = try store.addHost(name: "Mini", url: "https://macmini.tail99.ts.net:7337", bearerToken: "bearer-local-first")
        try store.setGitHubPAT("ghp-local-first")

        #expect(secrets.entry(for: .hostBearerToken(hostID: host.id)) == .init(value: "bearer-local-first", synchronizable: false))
        #expect(secrets.entry(for: .githubPAT) == .init(value: "ghp-local-first", synchronizable: false))

        // Opt into iCloud Keychain sync: existing secrets migrate to kSecAttrSynchronizable = true.
        try store.setICloudKeychainSyncEnabled(true)
        #expect(store.currentConfig().uiPrefs.syncSecretsViaICloudKeychain == true)
        #expect(secrets.entry(for: .hostBearerToken(hostID: host.id)) == .init(value: "bearer-local-first", synchronizable: true))
        #expect(secrets.entry(for: .githubPAT) == .init(value: "ghp-local-first", synchronizable: true))

        // New secrets added while enabled are saved as synchronizable.
        let second = try store.addHost(name: "Nuc", url: "https://nucbox.tail99.ts.net:7337", bearerToken: "bearer-synced")
        #expect(secrets.entry(for: .hostBearerToken(hostID: second.id)) == .init(value: "bearer-synced", synchronizable: true))

        // Opting back out migrates secrets back to local-only Keychain.
        try store.setICloudKeychainSyncEnabled(false)
        #expect(store.currentConfig().uiPrefs.syncSecretsViaICloudKeychain == false)
        #expect(secrets.entry(for: .hostBearerToken(hostID: host.id))?.synchronizable == false)
        #expect(secrets.entry(for: .hostBearerToken(hostID: second.id))?.synchronizable == false)
        #expect(secrets.entry(for: .githubPAT)?.synchronizable == false)
    }

    @Test func mergesRemoteKVSUpdatesWithoutDroppingLocalHostsOrRepos() throws {
        let kvs = InMemoryKeyValueBacking()
        let t1 = Date(timeIntervalSince1970: 1_750_000_100)
        let t2 = Date(timeIntervalSince1970: 1_750_000_200)

        let macA = HostConfigSyncStore(kvs: kvs, secrets: InMemorySecretBacking(), bookmarks: InMemoryBookmarkBacking(), now: { t1 })
        try macA.addHost(name: "Studio", url: "https://studio.tail1.ts.net:7337")
        try macA.addGitHubRepo("andrew-bierman/abacus")

        // Simulate Mac B writing a newer remote snapshot with a different host and repo.
        let remotePayload = SyncedConfigPayload(
            schemaVersion: 1,
            updatedAt: t2,
            hosts: [SyncedHost(id: "mini", name: "Mini", url: "https://mini.tail1.ts.net:7337", tailscaleHost: "mini.tail1.ts.net")],
            githubRepos: [SyncedGitHubRepo(owner: "andrew-bierman", name: "hare")],
            uiPrefs: SyncedUIPrefs(defaultSection: "agents", compactDensity: true, showFactoryTicker: true, syncSecretsViaICloudKeychain: false)
        )
        let enc = JSONEncoder()
        enc.dateEncodingStrategy = .iso8601
        kvs.set(try enc.encode(remotePayload), forKey: HostConfigSyncStore.kvsConfigKey)

        let merged = macA.mergeRemotePayload()
        #expect(Set(merged.hosts.map(\.url)) == Set(["https://studio.tail1.ts.net:7337", "https://mini.tail1.ts.net:7337"]))
        #expect(Set(merged.githubRepos.map(\.id)) == Set(["andrew-bierman/abacus", "andrew-bierman/hare"]))
        #expect(merged.uiPrefs.defaultSection == "agents")
        #expect(merged.uiPrefs.compactDensity == true)
    }

    @Test func removingHostAlsoDeletesItsKeychainToken() throws {
        let (store, _, secrets, _) = makeStore()
        let host = try store.addHost(name: "Temp", url: "https://temp.tail1.ts.net:7337", bearerToken: "ephemeral-secret")
        #expect(secrets.entry(for: .hostBearerToken(hostID: host.id)) != nil)

        store.removeHost(id: host.id)
        #expect(store.currentConfig().hosts.isEmpty)
        #expect(secrets.entry(for: .hostBearerToken(hostID: host.id)) == nil)
    }

    @Test func localFolderBookmarksStayLocalAndNeverEnterKVS() throws {
        let (store, kvs, _, _) = makeStore()
        let folder = URL(fileURLWithPath: "/Users/example/Code/abacus")
        let entry = try store.saveFolderBookmark(for: folder, bookmarkData: Data("bookmark-bytes".utf8))

        #expect(entry.displayName == "abacus")
        #expect(entry.path == "/Users/example/Code/abacus")
        #expect(store.savedFolderBookmarks().count == 1)
        #expect(kvs.allDataSnapshot().isEmpty)

        store.removeFolderBookmark(path: folder.path)
        #expect(store.savedFolderBookmarks().isEmpty)
    }

    @Test func appStoreBackendSetupRequestsOnboardingWorkspaceStep() async throws {
        let backend = AppStoreBackend(appVersion: "1.0.0", demo: false)
        let setup = try await backend.setupState()
        #expect(setup.schemaVersion == 1)
        #expect((setup.steps ?? []).contains { $0.step == "workspace" && $0.state == "needed" })
    }

    @Test func tombstoneMergePropagatesDeletesAndAllowsLaterReAdd() throws {
        let kvs = InMemoryKeyValueBacking()
        let t1 = Date(timeIntervalSince1970: 1_750_000_100)
        let t2 = Date(timeIntervalSince1970: 1_750_000_200)
        let t3 = Date(timeIntervalSince1970: 1_750_000_300)

        let clock = MutableTestClock(t1)

        let macA = HostConfigSyncStore(kvs: kvs, secrets: InMemorySecretBacking(), bookmarks: InMemoryBookmarkBacking(), now: { clock.now() })
        try macA.addHost(name: "Studio", url: "https://studio.tail1.ts.net:7337")
        try macA.addGitHubRepo("andrew-bierman/abacus")

        // Device B starts with the same synced config and deletes both at t2.
        let macB = HostConfigSyncStore(kvs: kvs, secrets: InMemorySecretBacking(), bookmarks: InMemoryBookmarkBacking(), now: { clock.now() })
        #expect(macB.currentConfig().hosts.count == 1)

        clock.set(t2)
        macB.removeHost(id: "studio")
        macB.removeGitHubRepo(id: "andrew-bierman/abacus")

        // Device A merges the remote deletion instead of resurrecting the removed items.
        let afterDelete = macA.mergeRemotePayload()
        #expect(afterDelete.hosts.isEmpty)
        #expect(afterDelete.githubRepos.isEmpty)

        // Re-adding at t3 clears the older tombstone cleanly.
        clock.set(t3)
        try macA.addHost(name: "Studio", url: "https://studio.tail1.ts.net:7337")
        let afterReAdd = macB.mergeRemotePayload()
        #expect(afterReAdd.hosts.map(\.name) == ["Studio"])
    }

    @Test func skipsRedundantKVSDecodingWhenBytesAreUnchanged() throws {
        let (store, _, _, _) = makeStore()
        try store.addHost(name: "Mini", url: "https://mini.tail1.ts.net:7337")
        let before = store.kvsDecodeCount

        _ = store.currentConfig()
        _ = store.currentConfig()
        _ = store.mergeRemotePayload()
        #expect(store.kvsDecodeCount == before)
    }

    @Test func supportsHostUpdateToggleKeychainPresenceAndRedactedSummary() throws {
        let (store, _, _, _) = makeStore()
        let host = try store.addHost(name: "Mini", url: "https://mini.tail1.ts.net:7337", bearerToken: "super-secret-value")
        #expect(store.hasHostBearerToken(forHostID: host.id) == true)
        #expect(store.hasGitHubPAT() == false)

        let paused = store.setHostEnabled(id: host.id, enabled: false)
        #expect(paused?.enabled == false)

        let updated = try store.updateHost(
            id: host.id,
            name: "Mac Mini M4",
            url: "https://mini-m4.tail1.ts.net:7337",
            enabled: true,
            bearerToken: "rotated-secret-value"
        )
        #expect(updated.name == "Mac Mini M4")
        #expect(updated.url == "https://mini-m4.tail1.ts.net:7337")
        #expect(updated.enabled == true)
        #expect(try store.hostBearerToken(forHostID: host.id) == "rotated-secret-value")

        let repo = try store.addGitHubRepo("andrew-bierman/abacus")
        let pausedRepo = store.setGitHubRepoEnabled(id: repo.id, enabled: false)
        #expect(pausedRepo?.enabled == false)

        let summary = store.exportRedactedSummary()
        #expect(summary.contains("Mac Mini M4"))
        #expect(summary.contains("token:keychain"))
        #expect(!summary.contains("rotated-secret-value"))
        #expect(!summary.contains("super-secret-value"))

        #expect(throws: HostConfigSyncError.hostNotFound("missing")) {
            try store.updateHost(id: "missing", name: "X", url: "https://x.ts.net")
        }
    }

    @Test func unmergedRemoteDeletionSurvivesLocalWrites() throws {
        let kvs = InMemoryKeyValueBacking()
        let clock = MutableTestClock(Date(timeIntervalSince1970: 1_750_000_100))
        func device() -> HostConfigSyncStore {
            HostConfigSyncStore(kvs: kvs, secrets: InMemorySecretBacking(), bookmarks: InMemoryBookmarkBacking(), now: { clock.now() })
        }
        let macA = device()
        try macA.addHost(name: "Studio", url: "https://studio.tail1.ts.net:7337")
        let macB = device()

        clock.set(Date(timeIntervalSince1970: 1_750_000_200))
        macB.removeHost(id: "studio")

        // A has not seen the deletion yet and writes something unrelated.
        clock.set(Date(timeIntervalSince1970: 1_750_000_300))
        try macA.addHost(name: "Mini", url: "https://mini.tail1.ts.net:7337")
        #expect(macA.currentConfig().hosts.map(\.name) == ["Mini"])
        #expect(macB.currentConfig().hosts.map(\.name) == ["Mini"])

        // Re-adding within the same second as the delete still sticks on the other device.
        macA.removeHost(id: "mini")
        _ = macB.currentConfig()
        try macA.addHost(name: "Mini", url: "https://mini.tail1.ts.net:7337")
        #expect(macB.currentConfig().hosts.map(\.name) == ["Mini"])
    }

    @Test func updateHostRejectsAnotherHostsURL() throws {
        let (store, _, _, _) = makeStore()
        try store.addHost(name: "Mini", url: "https://mini.tail1.ts.net")
        let other = try store.addHost(name: "Studio", url: "https://studio.tail1.ts.net")
        #expect(throws: HostConfigSyncError.duplicateHostURL("https://mini.tail1.ts.net")) {
            try store.updateHost(id: other.id, name: "Studio", url: "https://mini.tail1.ts.net")
        }
    }
}
