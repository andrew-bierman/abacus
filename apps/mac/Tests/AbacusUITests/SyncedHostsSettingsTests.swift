import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct SyncedHostsSettingsTests {
    @Test func syncedHostsSettingsSectionReadsIsolatedStoreAndBookmarks() throws {
        let kvs = InMemoryKeyValueBacking()
        let secrets = InMemorySecretBacking()
        let bookmarks = InMemoryBookmarkBacking()
        let syncStore = HostConfigSyncStore(kvs: kvs, secrets: secrets, bookmarks: bookmarks)

        try syncStore.addHost(name: "Studio", url: "https://studio.tail1.ts.net:7337", bearerToken: "tok-1")
        try syncStore.addGitHubRepo("andrew-bierman/abacus")
        try syncStore.saveFolderBookmark(for: URL(fileURLWithPath: "/Users/example/Code/abacus"), bookmarkData: Data("bm".utf8))

        let section = SyncedHostsSettingsSection(syncStore: syncStore, versions: (app: "1.0.0", engine: nil))
        #expect(section.syncStore.currentConfig().hosts.count == 1)
        #expect(section.syncStore.currentConfig().githubRepos.map(\.id) == ["andrew-bierman/abacus"])
        #expect(section.syncStore.savedFolderBookmarks().count == 1)

        let api = DemoBackend(tickInterval: nil)
        let model = AppModel(settings: AppSettings(demo: true), api: api, pollInterval: nil)
        let settingsView = EngineSettingsView(model: model, syncStore: syncStore)
        #expect(settingsView.syncStore.currentConfig().hosts.first?.name == "Studio")
    }
}
