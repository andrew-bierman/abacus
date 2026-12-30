@testable import AbacusKit
@testable import AbacusUI
import Testing

@Suite("ProbeCardBlocksParity")
struct ProbeCardBlocksParityTests {
    @Test func badgeHeadlineRendersLabelAndOptionalValue() {
        #expect(ProbeCardStyle.badgeHeadline(label: "Tailnet", value: "5/5 online") == "Tailnet: 5/5 online")
        #expect(ProbeCardStyle.badgeHeadline(label: "Healthy", value: nil) == "Healthy")
        #expect(ProbeCardStyle.badgeHeadline(label: "Healthy", value: "   ") == "Healthy")
        #expect(ProbeCardStyle.badgeHeadline(label: nil, value: "online") == "online")
        #expect(ProbeCardStyle.badgeHeadline(label: "Status\nInjected", value: "ok\t1") == "Status Injected: ok 1")
    }

    @Test func sparklineReadoutClampingAndRangeSummary() {
        let values = [10.0, 22.5, 14.0, 38.0]

        #expect(ProbeCardStyle.clampedSparklineIndex(nil, count: values.count) == nil)
        #expect(ProbeCardStyle.clampedSparklineIndex(1, count: 0) == nil)
        #expect(ProbeCardStyle.clampedSparklineIndex(-4, count: values.count) == 0)
        #expect(ProbeCardStyle.clampedSparklineIndex(99, count: values.count) == 3)

        #expect(ProbeCardStyle.sparklineReadout(values: values, selectedIndex: nil, unit: "ms") == "38 ms")
        #expect(ProbeCardStyle.sparklineReadout(values: values, selectedIndex: 1, unit: "ms") == "22.5 ms (#2/4)")
        #expect(ProbeCardStyle.sparklineReadout(values: values, selectedIndex: 99, unit: nil) == "38 (#4/4)")

        #expect(ProbeCardStyle.sparklineRangeText(values: values, unit: "ms") == "10–38 ms")
        #expect(ProbeCardStyle.sparklineRangeText(values: [12.0], unit: "ms") == "")
        #expect(ProbeCardStyle.sparklineRangeText(values: [], unit: "ms") == "")
    }

    @Test func sortedTableRowsHandlesNumericCurrencyPercentAndNaturalText() {
        let rows = [
            ["postgres", "$120.50", "82%"],
            ["redis", "$9.25", "9%"],
            ["api-2", "$1,050.00", "45%"],
            ["api-10", "$45.00", "100%"],
        ]

        // Nil column returns original order.
        #expect(ProbeCardStyle.sortedTableRows(rows, column: nil, ascending: true) == rows)

        // Natural text sort puts api-2 before api-10.
        let byNameAsc = ProbeCardStyle.sortedTableRows(rows, column: 0, ascending: true)
        #expect(byNameAsc.map { $0[0] } == ["api-2", "api-10", "postgres", "redis"])

        // Currency numeric sort handles commas and decimals properly.
        let byCostDesc = ProbeCardStyle.sortedTableRows(rows, column: 1, ascending: false)
        #expect(byCostDesc.map { $0[0] } == ["api-2", "postgres", "api-10", "redis"])

        // Percent numeric sort puts 9% < 45% < 82% < 100%.
        let byPctAsc = ProbeCardStyle.sortedTableRows(rows, column: 2, ascending: true)
        #expect(byPctAsc.map { $0[0] } == ["redis", "api-2", "postgres", "api-10"])
    }

    @Test func needsAttentionDetectsWarnAndDangerKVListItems() {
        let healthy = ProbeCardPayload(
            id: "disk-ok",
            title: "Disk",
            tone: "ok",
            collectedAt: "2026-12-29T23:00:00Z",
            blocks: [
                ProbeCardBlock(
                    type: .kvList,
                    title: "Volumes",
                    items: [ProbeCardKVItem(key: "/data", value: "42%", tone: "ok")]
                ),
            ]
        )
        let criticalKV = ProbeCardPayload(
            id: "disk-hot",
            title: "Disk",
            tone: "ok",
            collectedAt: "2026-12-29T23:00:00Z",
            blocks: [
                ProbeCardBlock(
                    type: .kvList,
                    title: "Volumes",
                    items: [ProbeCardKVItem(key: "/data", value: "98%", tone: "danger")]
                ),
            ]
        )

        #expect(!ProbeCardStyle.needsAttention(healthy))
        #expect(ProbeCardStyle.needsAttention(criticalKV))
    }
}
