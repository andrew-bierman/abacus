@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct ProbeCardDeckFilterTests {
    private func makeCard(id: String, title: String, subtitle: String? = nil, host: String? = nil) -> ProbeCardPayload {
        ProbeCardPayload(
            schema: ProbeCardLimits.schemaCardV1,
            id: id,
            title: title,
            subtitle: subtitle,
            host: host,
            collectedAt: "2026-12-28T23:55:00Z",
            blocks: [ProbeCardBlock(type: .badge, label: "ok", tone: "ok")]
        )
    }

    @Test func filterMatchesTitleHostSubtitleAndEmptyQuery() {
        let cards = [
            makeCard(id: "docker-fleet", title: "Docker Fleet", subtitle: "containers", host: "nucbox"),
            makeCard(id: "nvme-health", title: "NVMe Health", subtitle: "disk smart", host: "macmini"),
        ]

        #expect(ProbeCardDeckView.filter(cards: cards, query: "").count == 2)
        #expect(ProbeCardDeckView.filter(cards: cards, query: "   ").count == 2)
        #expect(ProbeCardDeckView.filter(cards: cards, query: "macmini").map(\.id) == ["nvme-health"])
        #expect(ProbeCardDeckView.filter(cards: cards, query: "CONTAINERS").map(\.id) == ["docker-fleet"])
        #expect(ProbeCardDeckView.filter(cards: cards, query: "nonexistent").isEmpty)
        #expect(ProbeCardDeckView.hosts(in: cards) == ["macmini", "nucbox"])
        #expect(ProbeCardDeckView.filter(cards: cards, query: "", host: "nucbox").map(\.id) == ["docker-fleet"])
        #expect(ProbeCardDeckView.filter(cards: cards, query: "disk", host: "nucbox").isEmpty)
    }
}
