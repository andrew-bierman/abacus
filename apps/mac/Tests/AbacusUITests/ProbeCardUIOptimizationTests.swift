@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct ProbeCardUIOptimizationTests {
    @Test func deckFilterFastPathAndHostMatchingStayExact() {
        let cards = [
            ProbeCardPayload(
                id: "card-mac",
                title: "Quota",
                host: "  macmini ",
                collectedAt: "2026-12-29T18:00:00Z",
                blocks: [ProbeCardBlock(type: .badge, label: "OK", tone: "ok")]
            ),
            ProbeCardPayload(
                id: "card-nohost",
                title: "Local",
                host: "   ",
                collectedAt: "2026-12-29T18:00:00Z",
                stale: true,
                blocks: [ProbeCardBlock(type: .badge, label: "Stale", tone: "warn")]
            ),
        ]

        // Empty query/host and attentionOnly == false returns original cards untouched.
        #expect(ProbeCardDeckView.filter(cards: cards, query: "  ", host: " \t ", attentionOnly: false) == cards)
        // Host matching skips blank-host cards and matches trimmed case-insensitively.
        #expect(ProbeCardDeckView.filter(cards: cards, query: "", host: "MACMINI", attentionOnly: false).map(\.id) == ["card-mac"])
        // Attention-only returns stale card even with empty query.
        #expect(ProbeCardDeckView.filter(cards: cards, query: "", host: nil, attentionOnly: true).map(\.id) == ["card-nohost"])
    }

    @Test func updateModelVersionCompareMatchesZeroAllocDottedSemantics() {
        #expect(UpdateModel.isNewer("0.20.10", than: "0.20.9"))
        #expect(!UpdateModel.isNewer("0.20.9", than: "0.20.10"))
        #expect(!UpdateModel.isNewer("1.2.0", than: "1.2"))
        #expect(UpdateModel.isNewer("1.2.1", than: "1.2"))
        #expect(UpdateModel.isNewer("2.0", than: "1.9.99"))
        #expect(!UpdateModel.isNewer("1.0", than: "1.0"))
        #expect(!UpdateModel.isNewer("dev", than: "0.0.0"))
        #expect(UpdateModel.isNewer("0.1", than: "dev"))
        // Consecutive dots behave identically to split(separator: ".") omittingEmptySubsequences.
        #expect(UpdateModel.isNewer("1..2", than: "1.1"))
        #expect(!UpdateModel.isNewer("1..2", than: "1.2"))
    }
}
