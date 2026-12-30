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

    @Test func addHostSheetParsesPairingURLAndFormatsDiscoverySummary() throws {
        let parsed = try #require(
            AddHostSheet.applyPairingInput(
                "https://nucbox.tailnet.ts.net:8443/?host=nucbox&token_env=ABACUS_HOST_TOKEN",
                currentHostName: ""
            )
        )
        #expect(parsed.hostName == "nucbox")
        #expect(parsed.baseURL == "https://nucbox.tailnet.ts.net:8443")
        #expect(parsed.tokenEnvHint == "ABACUS_HOST_TOKEN")

        let preserveName = try #require(
            AddHostSheet.applyPairingInput(
                "https://nucbox.tailnet.ts.net:8443/?host=nucbox",
                currentHostName: "Primary Box"
            )
        )
        #expect(preserveName.hostName == "Primary Box")

        #expect(AddHostSheet.applyPairingInput("https://nucbox.tailnet.ts.net:8443", currentHostName: "") == nil)

        let authInfo = RemoteHostPairInfo(host: "nucbox", authRequired: true, ttlSeconds: 60, endpoints: ["/healthz", "/factory"])
        let warnSummary = AddHostSheet.discoverySummary(info: authInfo, bearerTokenEmpty: true)
        #expect(warnSummary.tone == .warning)
        #expect(warnSummary.text.contains("nucbox"))

        let okSummary = AddHostSheet.discoverySummary(info: authInfo, bearerTokenEmpty: false)
        #expect(okSummary.tone == .success)
        #expect(okSummary.text.contains("/factory"))
    }
}
