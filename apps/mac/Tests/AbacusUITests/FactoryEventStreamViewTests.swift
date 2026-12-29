@testable import AbacusKit
import Foundation
import SwiftUI
import Testing
@testable import AbacusUI

@MainActor @Suite struct FactoryEventStreamViewTests {
    @Test func everyCardStageMapsToSymbolAndTone() {
        for stage in FactoryCardStage.allCases {
            #expect(!stage.symbol.isEmpty, "stage \(stage) missing SF Symbol")
            #expect(!stage.label.isEmpty, "stage \(stage) missing label")
        }
        #expect(FactoryTone.ok.streamUITone == .success)
        #expect(FactoryTone.info.streamUITone == .accent)
        #expect(FactoryTone.warn.streamUITone == .warning)
        #expect(FactoryTone.fail.streamUITone == .danger)
        #expect(FactoryTone.muted.streamUITone == .neutral)
    }

    @Test func filterStateTracksActivityAndResetsCleanly() {
        var filter = FactoryEventStreamFilter()
        #expect(!filter.isActive)

        filter.host = "nucbox"
        #expect(filter.isActive)

        filter.query = "stalled"
        filter.needsYouOnly = true
        filter.reset()
        #expect(!filter.isActive)
        #expect(filter.host == nil)
        #expect(filter.query.isEmpty)
        #expect(!filter.needsYouOnly)
    }

    @Test func viewInitializesWithSnapshotAndFilterBinding() throws {
        let now = try #require(FactoryEventStream.parseISO8601("2026-12-28T23:00:00Z"))
        let snap = FactorySnapshot(
            lanes: [FactoryHostLane(host: "nucbox")],
            events: [
                FactoryEvent(
                    id: "ac-19",
                    title: "Needs signoff",
                    fromStage: "In progress",
                    toStage: "Needs input",
                    host: "nucbox",
                    at: "2026-12-28T22:55:00Z",
                    tone: .fail
                ),
            ]
        )
        let view = FactoryEventStreamView(
            snapshot: snap,
            filter: .constant(FactoryEventStreamFilter(host: "nucbox")),
            now: now,
            showsSearchField: true
        )
        #expect(view.snapshot.events.count == 1)
        #expect(view.showsSearchField == true)
    }
}
