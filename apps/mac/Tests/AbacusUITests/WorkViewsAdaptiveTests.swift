@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct WorkViewsAdaptiveTests {
    @Test func insightsCountCellsPreserveCanonicalOrderAndValues() {
        let counts = TasksCounts(blocked: 2, closed: 14, deferred: 1, inProgress: 3, open: 5, ready: 4, total: 25)
        let cells = InsightsView.countCells(counts)
        #expect(cells.map(\.0) == ["Total", "Open", "In progress", "Blocked", "Deferred", "Closed", "Ready"])
        #expect(cells.map(\.1) == [25, 5, 3, 2, 1, 14, 4])
    }

    @Test func historySymbolsAndTitlesMapKnownAndUnknownKinds() {
        #expect(HistoryView.symbol("created") == "plus.circle")
        #expect(HistoryView.symbol("status_changed") == "arrow.left.arrow.right")
        #expect(HistoryView.symbol("closed") == "checkmark.circle")
        #expect(HistoryView.symbol("custom_event") == "circle.dotted")
        #expect(HistoryView.title("assignee_changed") == "Assignee Changed")
    }

    @Test func taskMenuOffersMarkToggleAndSingleTaskActions() {
        let unmarked = TaskMenu.entries(ids: ["ab-1"], marks: [])
        #expect(unmarked.first == .item(.mark))
        #expect(unmarked.contains(.item(.history)))
        #expect(unmarked.contains(.item(.newWindow)))

        let markedMulti = TaskMenu.entries(ids: ["ab-1", "ab-2"], marks: ["ab-1", "ab-2"])
        #expect(markedMulti == [.item(.unmark)])
    }
}
