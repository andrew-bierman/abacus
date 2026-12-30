@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct ProbeCardDeckFilterTests {
    private func makeCard(
        id: String,
        title: String,
        subtitle: String? = nil,
        host: String? = nil,
        tone: String? = "ok",
        stale: Bool? = nil,
        error: String? = nil,
        blocks: [ProbeCardBlock] = [ProbeCardBlock(type: .badge, label: "ok", tone: "ok")]
    ) -> ProbeCardPayload {
        ProbeCardPayload(
            schema: ProbeCardLimits.schemaCardV1,
            id: id,
            title: title,
            subtitle: subtitle,
            tone: tone,
            host: host,
            collectedAt: "2026-12-28T23:55:00Z",
            stale: stale,
            error: error,
            blocks: blocks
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

    @Test func filterSearchesNestedBlockContentAndAttentionOnlyFlag() {
        let healthy = makeCard(
            id: "quota",
            title: "Quota",
            host: "macmini",
            tone: "ok",
            blocks: [
                ProbeCardBlock(type: .stat, label: "Daily Spend", value: "$18.40", tone: "ok"),
                ProbeCardBlock(
                    type: .section,
                    title: "Runtime",
                    blocks: [
                        ProbeCardBlock(
                            type: .kvList,
                            items: [ProbeCardKVItem(key: "Endpoint", value: "macmini.demo.ts.net")]
                        ),
                    ]
                ),
            ]
        )
        let degraded = makeCard(
            id: "docker",
            title: "Docker",
            host: "nucbox",
            tone: "ok",
            blocks: [
                ProbeCardBlock(
                    type: .table,
                    columns: [ProbeCardTableColumn(label: "Service"), ProbeCardTableColumn(label: "State")],
                    rows: [["postgres", "restarting"]]
                ),
                ProbeCardBlock(type: .badge, label: "Degraded", tone: "warn"),
            ]
        )
        let staleCard = makeCard(
            id: "ci",
            title: "CI Pulse",
            host: "hetzner",
            tone: "ok",
            stale: true
        )

        let cards = [healthy, degraded, staleCard]

        // Deep search matches nested kv_list values and table cells.
        #expect(ProbeCardDeckView.filter(cards: cards, query: "macmini.demo.ts.net").map(\.id) == ["quota"])
        #expect(ProbeCardDeckView.filter(cards: cards, query: "restarting").map(\.id) == ["docker"])
        #expect(ProbeCardDeckView.filter(cards: cards, query: "$18.40").map(\.id) == ["quota"])

        // attentionOnly keeps cards with warn/danger block tones or stale flags.
        #expect(ProbeCardDeckView.filter(cards: cards, query: "", host: nil, attentionOnly: true).map(\.id) == ["docker", "ci"])
        #expect(ProbeCardDeckView.filter(cards: cards, query: "postgres", host: "nucbox", attentionOnly: true).map(\.id) == ["docker"])
    }

    @Test func probeCardStyleSymbolValidationAndSparklineHelpers() {
        #expect(ProbeCardStyle.symbol("shippingbox.fill") == "shippingbox.fill")
        #expect(ProbeCardStyle.symbol("gauge.with.dots.needle.67percent") == "gauge.with.dots.needle.67percent")
        #expect(ProbeCardStyle.symbol("  bolt.fill ") == "bolt.fill")
        #expect(ProbeCardStyle.symbol("BadSymbol") == nil)
        #expect(ProbeCardStyle.symbol(".leading.dot") == nil)
        #expect(ProbeCardStyle.symbol("space in name") == nil)
        #expect(ProbeCardStyle.symbol("") == nil)

        #expect(ProbeCardStyle.sparklineDomain(min: 0, max: 100, values: [20, 40]) == 0...100)
        #expect(ProbeCardStyle.sparklineDomain(min: 50, max: 10, values: [20, 40]) == nil)
        #expect(ProbeCardStyle.latestSparklineText(values: [12, 18.5], unit: "k/min") == "18.5 k/min")
    }

    @Test func attentionCountAndSeverityOrderingPrioritizeErrorsWarnAndStale() {
        let okA = makeCard(id: "ok-a", title: "Alpha", host: "macmini", tone: "ok")
        let stale = makeCard(id: "stale", title: "Stale", host: "nucbox", tone: "ok", stale: true)
        let kvDanger = makeCard(
            id: "kv-danger",
            title: "Disk",
            host: "nucbox",
            tone: "ok",
            blocks: [
                ProbeCardBlock(
                    type: .kvList,
                    items: [ProbeCardKVItem(key: "/data", value: "98%", tone: "danger")]
                ),
            ]
        )
        let warn = makeCard(
            id: "warn",
            title: "Warn",
            host: "nucbox",
            tone: "ok",
            blocks: [ProbeCardBlock(type: .badge, label: "High load", tone: "warn")]
        )
        let failed = makeCard(id: "err", title: "Error", host: "hetzner", tone: "ok", error: "timeout")
        let okB = makeCard(id: "ok-b", title: "Beta", host: "macmini", tone: "ok")

        let cards = [okA, stale, kvDanger, warn, failed, okB]
        #expect(ProbeCardDeckView.attentionCount(in: cards) == 4)
        #expect(ProbeCardDeckView.ordered(cards: cards).map(\.id) == ["kv-danger", "err", "warn", "stale", "ok-a", "ok-b"])
    }

    @Test func headerMetadataPrettyJSONAndSummaryTextIncludeCardDetails() throws {
        let card = ProbeCardPayload(
            id: "tailnet",
            title: "Tailnet",
            subtitle: "Peer mesh",
            tone: "ok",
            probe: "tailscale",
            host: "macmini",
            collectedAt: "2026-12-28T23:55:00Z",
            stale: true,
            blocks: [
                ProbeCardBlock(type: .stat, label: "Online", value: "5/5", unit: "peers"),
                ProbeCardBlock(type: .badge, label: "Relay", value: "direct", text: "low latency"),
                ProbeCardBlock(type: .kvList, items: [
                    ProbeCardKVItem(key: "DNS", value: "macmini.ts.net"),
                    ProbeCardKVItem(key: "URL", value: "https://macmini.ts.net/path"),
                ]),
                ProbeCardBlock(
                    type: .section,
                    title: "Services",
                    subtitle: "Local daemons",
                    blocks: [ProbeCardBlock(type: .badge, label: "Status", value: "up")]
                ),
                ProbeCardBlock(
                    type: .table,
                    title: "Ports",
                    columns: [ProbeCardTableColumn(label: "Service"), ProbeCardTableColumn(label: "State")],
                    rows: [["postgres", "restarting"]]
                ),
                ProbeCardBlock(
                    type: .action,
                    action: ProbeCardAction(kind: .copy, label: "Copy endpoint", value: "macmini.ts.net")
                ),
            ],
            actions: [
                ProbeCardAction(kind: .openURL, label: "Open dashboard", url: "https://macmini.ts.net/dashboard"),
            ]
        )
        let now = try #require(TimeText.parse("2026-12-29T00:00:00Z"))
        let meta = ProbeCardView.headerMetadata(for: card, now: now)
        #expect(meta == "macmini · tailscale · 5m ago")

        let summary = ProbeCardView.summaryText(for: card)
        #expect(summary.contains("Tailnet — Peer mesh"))
        #expect(summary.contains("status: out of date"))
        #expect(summary.contains("- Online: 5/5 peers"))
        #expect(summary.contains("- Relay: direct (low latency)"))
        #expect(summary.contains("- DNS: macmini.ts.net"))
        #expect(summary.contains("[Services — Local daemons]"))
        #expect(summary.contains("[Ports]"))
        #expect(summary.contains("- Service | State"))
        #expect(summary.contains("- postgres | restarting"))
        #expect(summary.contains("- action: Copy endpoint"))
        #expect(summary.contains("- action: Open dashboard"))

        let unknown = ProbeCardPayload(
            id: "future",
            title: "Future",
            collectedAt: "2026-12-29T00:00:00Z",
            blocks: [ProbeCardBlock(type: .unknown("gauge"), title: "Gauge", text: "42")]
        )
        #expect(ProbeCardView.summaryText(for: unknown).contains("- Gauge: 42"))

        let json = try #require(ProbeCardView.prettyJSON(for: card))
        let decoded = try ProbeCardPayload.decode(from: Data(json.utf8))
        #expect(decoded == card)
        #expect(json.contains("\n"))
        #expect(json.contains("\n  \""))
        #expect(json.contains("https://macmini.ts.net/path"))
        #expect(!json.contains("https:\\/\\/"))
        let actionsIndex = try #require(json.range(of: "\"actions\""))
        let blocksIndex = try #require(json.range(of: "\"blocks\""))
        let idIndex = try #require(json.range(of: "\"id\""))
        #expect(actionsIndex.lowerBound < blocksIndex.lowerBound)
        #expect(blocksIndex.lowerBound < idIndex.lowerBound)
    }

    @Test func prettyJSONReturnsNilForNonFiniteNumbers() {
        let card = ProbeCardPayload(
            id: "non-finite",
            title: "Non-finite",
            collectedAt: "2026-12-29T00:00:00Z",
            blocks: [],
            meta: ["latency": .double(.infinity)]
        )
        #expect(ProbeCardView.prettyJSON(for: card) == nil)
    }
}
