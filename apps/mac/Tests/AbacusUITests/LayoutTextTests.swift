import Foundation
import Testing
@testable import AbacusUI

struct LayoutTextTests {
    private let now = ISO8601DateFormatter().date(from: "2026-12-07T12:00:00Z")!

    @Test func resetTimesAreRelativeNotRawISO() {
        #expect(TimeText.resets("2026-12-07T13:12:00Z", now: now) == "resets in 1h 12m")
        #expect(TimeText.resets("2026-12-10T12:00:00Z", now: now) == "resets in 3d")
        #expect(TimeText.resets("2026-12-07T11:00:00Z", now: now) == "reset")
        #expect(TimeText.resets("soon", now: now) == "resets soon")
    }

    @Test func lastActivityIsRelative() {
        #expect(TimeText.relative("2026-12-07T11:55:00Z", now: now) == "5m ago")
        #expect(TimeText.relative("2026-12-07T12:00:03Z", now: now) == "just now")
        #expect(TimeText.relative("2026-12-07T11:54:59.750Z", now: now) == "5m ago")
        #expect(TimeText.relative("not a date", now: now) == "not a date")
    }

    @Test func kanbanColumnsShareTheWidthWithinBounds() {
        #expect(abs(KanbanLayout.columnWidth(available: 1000, count: 3) - 952.0 / 3) < 0.001)
        #expect(KanbanLayout.columnWidth(available: 1500, count: 2) == KanbanLayout.maxColumn)
        #expect(KanbanLayout.columnWidth(available: 600, count: 4) == KanbanLayout.minColumn) // too narrow: scrolls sideways
    }

    @Test func doctorShowsARepeatedLineOnce() {
        let attention = ["Queues: demo data: fixtures, no live daemon"]
        #expect(DoctorLines.distinct(["demo data: fixtures, no live daemon", "Tasks need setup"], besides: attention) == ["Tasks need setup"])
    }
}
