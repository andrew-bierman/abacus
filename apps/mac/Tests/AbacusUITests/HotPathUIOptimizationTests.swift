@testable import AbacusKit
import CoreGraphics
import Foundation
import SwiftUI
import Testing
@testable import AbacusUI

@Suite struct HotPathTimeAndGraphTests {
    // MARK: - TimeText zero-formatter RFC 3339 parser

    @Test func timeTextParseMatchesISO8601DateFormatterAcrossValidTimestamps() throws {
        let plain = ISO8601DateFormatter()
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]

        let rfc3339Samples = [
            "1970-01-01T00:00:00Z",
            "1969-12-31T23:59:59Z",
            "2000-02-29T00:00:00Z",
            "2024-02-29T23:59:59Z",
            "2026-12-07T12:00:00Z",
            "2026-12-07T11:54:59.5Z",
            "2026-12-07T11:54:59.750Z",
            "2026-12-07T11:54:59.123456Z",
            "2026-12-07T12:00:00+00:00",
            "2026-12-07T07:00:00-05:00",
            "2026-12-07T17:30:00+05:30",
        ]
        for sample in rfc3339Samples {
            let parsed = try #require(TimeText.parse(sample), "expected valid timestamp: \(sample)")
            let expected = try #require(plain.date(from: sample) ?? fractional.date(from: sample), "reference formatter failed: \(sample)")
            #expect(abs(parsed.timeIntervalSince1970 - expected.timeIntervalSince1970) < 0.001, "mismatch for \(sample)")
        }

        // Exact epoch checks plus lowercase RFC 3339 and compact ISO 8601 offsets.
        let epoch = try #require(TimeText.parse("1970-01-01T00:00:00Z"))
        #expect(epoch.timeIntervalSince1970 == 0)
        let preEpoch = try #require(TimeText.parse("1969-12-31T23:59:59Z"))
        #expect(preEpoch.timeIntervalSince1970 == -1)

        let noonUTC = try #require(TimeText.parse("2026-12-07T12:00:00Z"))
        for variant in ["2026-12-07t12:00:00z", "2026-12-07T07:00:00-0500", "2026-12-07T14:00:00+02"] {
            let parsed = try #require(TimeText.parse(variant), "expected valid ISO 8601 variant: \(variant)")
            #expect(parsed.timeIntervalSince1970 == noonUTC.timeIntervalSince1970, "mismatch for \(variant)")
        }

        // Sub-millisecond fractional digits parse cleanly and truncate past nanoseconds without failing.
        let nano = try #require(TimeText.parse("2026-12-07T12:00:00.123456789999Z"))
        #expect(abs(nano.timeIntervalSince(noonUTC) - 0.123456789) < 1e-6)
    }

    @Test func timeTextParseRejectsMalformedAndImpossibleDates() {
        let invalid = [
            "",
            "soon",
            "not a date",
            "2026-02-29T00:00:00Z", // non-leap year
            "1900-02-29T00:00:00Z", // century non-leap year
            "2026-13-01T00:00:00Z",
            "2026-00-10T00:00:00Z",
            "2026-04-31T00:00:00Z",
            "2026-12-07T24:00:00Z",
            "2026-12-07T12:60:00Z",
            "2026-12-07T12:00:60Z",
            "2026-12-07T12:00:00",      // missing timezone
            "2026-12-07T12:00:00.Z",    // empty fraction
            "2026-12-07T12:00:00+05:",  // truncated offset
            "2026-12-07T12:00:00+25:00",
            "2026-12-07T12:00:00Zextra",
            "2026-12-07 12:00:00Z",     // space separator not internet T
        ]
        for bad in invalid {
            #expect(TimeText.parse(bad) == nil, "expected nil for \(bad)")
        }
    }

    // MARK: - DoctorLines O(N + M) deduplication

    @Test func doctorLinesDistinctHandlesExactAndMultiColonSuffixMatches() {
        let attention = [
            "Queues: demo data: fixtures, no live daemon",
            "Board: not connected",
        ]
        let lines = [
            "Queues: demo data: fixtures, no live daemon",
            "demo data: fixtures, no live daemon",
            "fixtures, no live daemon",
            "not connected",
            "connected",
            "Tasks need setup",
        ]
        #expect(DoctorLines.distinct(lines, besides: attention) == ["connected", "Tasks need setup"])
        #expect(DoctorLines.distinct(lines, besides: []) == lines)
        #expect(DoctorLines.distinct([], besides: attention).isEmpty)
    }

    // MARK: - GraphLayout O(1) hit testing and AABB-pruned edge routing

    private func decodeEdge(_ from: String, _ to: String, drawn: Bool = true) -> GraphEdge {
        try! Contract.decoder.decode(
            GraphEdge.self,
            from: Data(#"{"from":"\#(from)","to":"\#(to)","drawn":\#(drawn ? "true" : "false")}"#.utf8)
        )
    }

    @Test func graphLayoutGridHitTestMatchesLinearScanAcrossSparseAndNegativeLayers() throws {
        let nodes = [
            GraphNode(id: "neg", title: "neg", status: .open, priority: 1, layer: -2, order: 0),
            GraphNode(id: "mid-0", title: "mid-0", status: .open, priority: 1, layer: 0, order: 0),
            GraphNode(id: "mid-1", title: "mid-1", status: .open, priority: 1, layer: 0, order: 1),
            GraphNode(id: "far", title: "far", status: .open, priority: 1, layer: 3, order: 0),
        ]
        let layout = GraphLayout(nodes: nodes)

        for n in nodes {
            let rect = try #require(layout.rects[n.id])
            // Interior and top-left corner hit the node.
            #expect(layout.node(at: CGPoint(x: rect.midX, y: rect.midY))?.id == n.id)
            #expect(layout.node(at: CGPoint(x: rect.minX, y: rect.minY))?.id == n.id)
            // CGRect.contains excludes maxX / maxY and gap points.
            #expect(layout.node(at: CGPoint(x: rect.maxX, y: rect.midY)) == nil)
            #expect(layout.node(at: CGPoint(x: rect.midX, y: rect.maxY)) == nil)
            #expect(layout.node(at: CGPoint(x: rect.maxX + GraphLayout.gap.width / 2, y: rect.midY)) == nil)
        }

        // Empty sparse layer gap, margins, out-of-bounds, and non-finite coordinates never crash.
        let sparseGapX = GraphLayout.margin + (GraphLayout.nodeSize.width + GraphLayout.gap.width) + 10
        #expect(layout.node(at: CGPoint(x: sparseGapX, y: GraphLayout.margin + 10)) == nil)
        #expect(layout.node(at: CGPoint(x: 0, y: 0)) == nil)
        #expect(layout.node(at: CGPoint(x: -50, y: -50)) == nil)
        #expect(layout.node(at: CGPoint(x: CGFloat.infinity, y: 10)) == nil)
        #expect(layout.node(at: CGPoint(x: CGFloat.nan, y: 10)) == nil)
    }

    @Test func graphLayoutRoutesForwardBlockedAndBackEdgesWithoutCrossingObstacles() throws {
        let nodes = [
            GraphNode(id: "a", title: "a", status: .open, priority: 1, layer: 0, order: 0),
            GraphNode(id: "b", title: "b", status: .open, priority: 1, layer: 1, order: 0),
            GraphNode(id: "c", title: "c", status: .open, priority: 1, layer: 2, order: 0),
        ]
        let layout = GraphLayout(nodes: nodes)

        // Adjacent forward edge uses smooth curve.
        let forward = try #require(layout.route(decodeEdge("a", "b"), lane: 0))
        #expect(forward.count == GraphMetrics.curveSteps + 1)

        // Long forward edge obstructed by `b` takes a 6-point lane route and avoids `b`.
        let obstructed = try #require(layout.route(decodeEdge("a", "c"), lane: 0))
        #expect(obstructed.count == GraphMetrics.laneRoutePoints)
        #expect(!GraphLayout.crosses(obstructed, try #require(layout.rects["b"])))

        // Back edge and self-loop fast-path directly into 6-point lane routes.
        let back = try #require(layout.route(decodeEdge("c", "a"), lane: 1))
        #expect(back.count == GraphMetrics.laneRoutePoints)
        let selfLoop = try #require(layout.route(decodeEdge("b", "b"), lane: 2))
        #expect(selfLoop.count == GraphMetrics.laneRoutePoints)

        // Crosses edge cases.
        #expect(!GraphLayout.crosses([], CGRect(x: 0, y: 0, width: 10, height: 10)))
        #expect(!GraphLayout.crosses([CGPoint(x: 5, y: 5)], CGRect(x: 0, y: 0, width: 10, height: 10)))
        #expect(!GraphLayout.crosses([CGPoint(x: 0, y: 0), CGPoint(x: 10, y: 10)], .zero))
        #expect(GraphLayout.crosses([CGPoint(x: 0, y: 5), CGPoint(x: 20, y: 5)], CGRect(x: 8, y: 0, width: 4, height: 10)))
    }
}

@MainActor @Suite struct AppModelAndComponentHotPathTests {
    @Test func filterableMatchesSingleWordProjectNamesWithoutRegex() {
        for valid in ["a", "0", "api-server", "abacus.ios_v2", "Z9-._"] {
            #expect(AppModel.filterable(valid), "expected filterable: \(valid)")
        }
        for invalid in ["", "-lead", ".hidden", "_under", "has space", "proj\n", "café", "a/b"] {
            #expect(!AppModel.filterable(invalid), "expected non-filterable: \(invalid)")
        }
    }

    @Test func toggleMarksPreservesOrderAndHandlesBulkSetsInLinearTime() {
        let model = AppModel(settings: .init(), api: AppStoreBackend(), pollInterval: nil)
        let batch = (0..<500).map { "ac-\($0)" }

        // Empty toggle is a no-op.
        model.toggleMarks([])
        #expect(model.marks.isEmpty)

        // Initial bulk mark with duplicates preserves first-seen order without duplicates.
        model.toggleMarks(["ac-0", "ac-1", "ac-0"])
        #expect(model.marks == ["ac-0", "ac-1"])

        // Partial overlap marks only the missing items, preserving existing prefix order.
        model.toggleMarks(batch)
        #expect(model.marks == batch)

        // Unmarking a subset removes only those ids and keeps remaining order.
        let even = batch.enumerated().compactMap { $0.offset.isMultiple(of: 2) ? $0.element : nil }
        let odd = batch.enumerated().compactMap { $0.offset.isMultiple(of: 2) ? nil : $0.element }
        model.toggleMarks(even)
        #expect(model.marks == odd)
    }

    @Test func safeAndStatusLabelConformToEquatable() {
        #expect(Safe("hello") == Safe("hello"))
        #expect(Safe("hello") != Safe("world"))
        #expect(Safe("a\u{202E}b") == Safe("ab"))
        #expect(Safe("hello", selectable: true) != Safe("hello", selectable: false))
        #expect(StatusLabel(status: .open) == StatusLabel(status: .open))
        #expect(StatusLabel(status: .open) != StatusLabel(status: .closed))
    }
}
