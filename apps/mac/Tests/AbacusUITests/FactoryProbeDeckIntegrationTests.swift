@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct FactoryProbeDeckIntegrationTests {
    @Test func demoBackendConformsToProbeCardProvidingAndStreamsUpdatedCards() async throws {
        let fixed = Date(timeIntervalSince1970: 1_798_567_200)
        let api: any AbacusAPI = DemoBackend(tickInterval: nil, clock: { fixed })
        let provider = try #require(api as? any ProbeCardProviding)

        let cards0 = await provider.probeCards()
        #expect(cards0.count == 3)
        for card in cards0 {
            try card.validate()
        }

        if let demo = api as? DemoBackend {
            await demo.step()
        }
        let cards1 = await provider.probeCards()
        #expect(cards1.count == 3)
        #expect(cards1 != cards0)
    }

    @Test func factoryHostsMergeLaneAndProbeCardHostsCaseInsensitively() {
        let snap = FactorySnapshot(
            lanes: [
                FactoryHostLane(host: "macmini", activeCount: 1),
                FactoryHostLane(host: "nucbox", activeCount: 1),
            ]
        )
        let cards = [
            ProbeCardPayload(
                id: "c1",
                title: "Quota",
                host: "MACMINI",
                collectedAt: "2026-12-29T18:00:00Z",
                blocks: [ProbeCardBlock(type: .badge, label: "OK", tone: "ok")]
            ),
            ProbeCardPayload(
                id: "c2",
                title: "CI Pulse",
                host: "hetzner-1",
                collectedAt: "2026-12-29T18:00:00Z",
                blocks: [ProbeCardBlock(type: .badge, label: "OK", tone: "ok")]
            ),
            ProbeCardPayload(
                id: "c3",
                title: "Local",
                host: "   ",
                collectedAt: "2026-12-29T18:00:00Z",
                blocks: [ProbeCardBlock(type: .badge, label: "OK", tone: "ok")]
            ),
        ]

        #expect(FactoryView.hosts(in: snap, probeCards: cards) == ["macmini", "nucbox", "hetzner-1"])
    }

    @Test func safeActionURLAllowsOnlyCleanHTTPAndHTTPS() {
        #expect(FactoryView.safeActionURL("https://github.com/andrew-bierman/abacus")?.host == "github.com")
        #expect(FactoryView.safeActionURL("http://macmini.tail1234.ts.net:7337/healthz")?.port == 7337)
        #expect(FactoryView.safeActionURL("javascript:alert(1)") == nil)
        #expect(FactoryView.safeActionURL("file:///etc/passwd") == nil)
        #expect(FactoryView.safeActionURL("https://user:pass@example.com") == nil)
        #expect(FactoryView.safeActionURL("https://") == nil)
        #expect(FactoryView.safeActionURL("https://example.com/\nfoo") == nil)
        #expect(FactoryView.safeActionURL(nil) == nil)
    }

    @Test func sandboxFleetBackendConformsToProbeCardProviding() async throws {
        let syncStore = HostConfigSyncStore(
            kvs: InMemoryKeyValueBacking(),
            secrets: InMemorySecretBacking(),
            bookmarks: InMemoryBookmarkBacking()
        )
        let api: any AbacusAPI = SandboxFleetBackend(syncStore: syncStore, appVersion: "1.0.0")
        let provider = try #require(api as? any ProbeCardProviding)
        let cards = await provider.probeCards()
        #expect(cards.isEmpty)
    }

    @Test func iosAppEntryHandlesForegroundSyncSandboxBackendAndDemoEnv() throws {
        let source = try String(
            contentsOf: ViewSource.root.appendingPathComponent("Sources/AbacusIOS/AbacusIOSApp.swift"),
            encoding: .utf8
        )
        #expect(source.contains("@Environment(\\.scenePhase)"))
        #expect(source.contains("HostConfigSyncStore.shared.mergeRemotePayload()"))
        #expect(source.contains("SandboxFleetBackend(appVersion: version)"))
        #expect(source.contains("ABACUS_IOS_DEMO"))
    }
}
