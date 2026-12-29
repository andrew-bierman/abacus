@testable import AbacusKit
import Foundation
import Testing

@Suite struct FactoryEventStreamTests {
    @Test func stageNormalizationCanonicalAndOffTrack() {
        let cases: [(raw: String?, want: FactoryCardStage, offTrack: Bool, needsYou: Bool)] = [
            // Canonical lifecycle: Backlog -> In progress -> PR -> Merged/Done.
            (nil, .backlog, false, false),
            ("", .backlog, false, false),
            ("Backlog", .backlog, false, false),
            ("Queued", .backlog, false, false),
            ("ready", .backlog, false, false),
            ("pending", .backlog, false, false),
            ("to-do", .backlog, false, false),
            ("unknown-custom", .backlog, false, false),

            ("In progress", .inProgress, false, false),
            ("in_progress", .inProgress, false, false),
            ("running", .inProgress, false, false),
            ("implementing", .inProgress, false, false),
            ("building", .inProgress, false, false),

            ("PR", .pr, false, false),
            ("PR/Review", .pr, false, false),
            ("pr-review", .pr, false, false),
            ("Pull Request", .pr, false, false),
            ("in review", .pr, false, false),
            ("gating", .pr, false, false),

            ("Merged/Done", .mergedDone, false, false),
            ("Done", .mergedDone, false, false),
            ("merged", .mergedDone, false, false),
            ("completed", .mergedDone, false, false),
            ("closed", .mergedDone, false, false),
            ("PR merged", .mergedDone, false, false),

            // Off-track stages.
            ("Needs input", .needsInput, true, true),
            ("needs-input", .needsInput, true, true),
            ("needs_human", .needsInput, true, true),
            ("Waiting for input", .needsInput, true, true),
            ("approval required", .needsInput, true, true),

            ("Blocked", .blocked, true, true),
            ("deferred", .blocked, true, true),
            ("on-hold", .blocked, true, true),
            ("PR blocked", .blocked, true, true),

            ("Stalled", .stalled, true, true),
            ("timed out", .stalled, true, true),
            ("stuck", .stalled, true, true),

            ("Failed", .failed, true, true),
            ("gate_failed", .failed, true, true),
            ("error", .failed, true, true),
            ("PR failed", .failed, true, true),

            ("Canceled", .canceled, true, false),
            ("cancelled", .canceled, true, false),
            ("aborted", .canceled, true, false),
            ("interrupted", .canceled, true, false),

            // Hostile control & bidi chars stripped before classification.
            ("In\u{202E} progress\u{1B}", .inProgress, false, false),
            ("Needs\u{0} input\u{200B}", .needsInput, true, true),
        ]

        for tc in cases {
            let got = FactoryCardStage.normalize(tc.raw)
            #expect(got == tc.want, "normalize(\(String(describing: tc.raw))) = \(got), want \(tc.want)")
            #expect(got.isOffTrack == tc.offTrack)
            #expect(got.isNeedsYou == tc.needsYou)
        }

        for (idx, stage) in FactoryCardStage.canonicalLifecycle.enumerated() {
            #expect(stage.canonicalIndex == idx)
        }
        for stage in FactoryCardStage.offTrackStages {
            #expect(stage.canonicalIndex == nil)
        }
    }

    @Test func relativeTimeFormattingAndSanitizedPassthrough() throws {
        let now = try #require(FactoryEventStream.parseISO8601("2026-12-28T23:00:00Z"))
        let cases: [(raw: String?, want: String?)] = [
            (nil, nil),
            ("", nil),
            ("   ", nil),
            ("2026-12-28T23:00:00Z", "just now"),
            ("2026-12-28T22:59:51Z", "just now"),
            ("2026-12-28T23:00:03Z", "just now"),
            ("2026-12-28T22:59:50Z", "10s ago"),
            ("2026-12-28T22:55:00Z", "5m ago"),
            ("2026-12-28T22:54:59.750Z", "5m ago"),
            ("2026-12-28T21:48:00Z", "1h 12m ago"),
            ("2026-12-28T21:00:00Z", "2h ago"),
            ("2026-12-26T23:00:00Z", "2d ago"),
            ("2026-12-28T23:05:00Z", "in 5m"),
            ("2026-12-29T00:55:00+02:00", "5m ago"),
            // Non-dates pass through sanitized.
            ("4m", "4m"),
            ("yesterday", "yesterday"),
            ("  5m\u{0} ago\u{202E}\n", "5m ago"),
        ]

        for tc in cases {
            let got = FactoryEventStream.formatRelativeTime(tc.raw, now: now)
            #expect(got == tc.want, "formatRelativeTime(\(String(describing: tc.raw))) = \(String(describing: got)), want \(String(describing: tc.want))")
        }
    }

    @Test func needsYouOrderingAndTonePromotion() throws {
        let now = try #require(FactoryEventStream.parseISO8601("2026-12-28T23:00:00Z"))
        let snap = FactorySnapshot(
            lanes: [
                FactoryHostLane(host: "nucbox"),
                FactoryHostLane(host: "macmini"),
            ],
            events: [
                FactoryEvent(id: "card-done-old", fromStage: "PR", toStage: "Merged/Done", host: "nucbox", at: "2026-12-28T22:30:00Z", tone: .ok),
                FactoryEvent(id: "card-canceled", fromStage: "In progress", toStage: "Cancelled", host: "nucbox", at: "2026-12-28T22:59:00Z", tone: .muted),
                FactoryEvent(id: "card-blocked", fromStage: "Backlog", toStage: "Blocked", host: "macmini", at: "2026-12-28T22:40:00Z", tone: .info),
                FactoryEvent(id: "card-failed", fromStage: "In progress", toStage: "Failed", host: "nucbox", at: "2026-12-28T22:50:00Z", tone: .ok),
                FactoryEvent(id: "card-stalled-old", fromStage: "In progress", toStage: "Stalled", host: "macmini", at: "2026-12-28T22:20:00Z", tone: .fail),
                FactoryEvent(id: "card-stalled-new", fromStage: "In progress", toStage: "Stalled", host: "macmini", at: "2026-12-28T22:55:00Z", tone: .fail),
                FactoryEvent(id: "card-needs-input", fromStage: "PR", toStage: "Needs input", host: "nucbox", at: "2026-12-28T22:45:00Z", tone: .info),
                FactoryEvent(id: "card-pr-new", fromStage: "In progress", toStage: "PR/Review", host: "nucbox", at: "2026-12-28T22:58:00Z", tone: .info),
                FactoryEvent(id: "card-queued", fromStage: "Backlog", toStage: "Queued", host: "macmini", tone: .info),
            ]
        )

        let stream = FactoryEventStream.build(snapshot: snap, now: now)
        #expect(stream.totalCount == 9)
        #expect(stream.needsYouCount == 5)
        #expect(stream.totalNeedsYouCount == 5)
        #expect(stream.items.map(\.cardID) == [
            "card-needs-input",
            "card-stalled-new",
            "card-stalled-old",
            "card-failed",
            "card-blocked",
            "card-canceled",
            "card-pr-new",
            "card-done-old",
            "card-queued",
        ])

        #expect(stream.items[0].tone == .fail)
        #expect(stream.items[3].tone == .fail)
        #expect(stream.items[4].tone == .warn)
        #expect(stream.items[5].isOffTrack == true)
        #expect(stream.items[5].needsYou == false)
        #expect(stream.items[8].transitionLabel == "Backlog")
        #expect(stream.items[6].transitionLabel == "In progress → PR")
        #expect(stream.needsYouItems.count == 5)
        #expect(stream.lifecycleItems.count == 4)
    }

    @Test func hostTextAndNeedsOnlyFilters() throws {
        let now = try #require(FactoryEventStream.parseISO8601("2026-12-28T23:00:00Z"))
        let snap = FactorySnapshot(
            lanes: [
                FactoryHostLane(host: "nucbox"),
                FactoryHostLane(host: "hetzner-5"),
            ],
            events: [
                FactoryEvent(id: "ac-1", title: "Fix parser", fromStage: "In progress", toStage: "Needs input", host: "nucbox", detail: "approval", at: "2026-12-28T22:55:00Z", tone: .fail),
                FactoryEvent(id: "ac-2", title: "Ship PR", fromStage: "In progress", toStage: "PR/Review", host: "nucbox", detail: "ci green", at: "2026-12-28T22:50:00Z", tone: .ok),
                FactoryEvent(id: "ac-3", title: "Deploy box", fromStage: "Backlog", toStage: "Blocked", host: "macmini", detail: "missing secret", tone: .warn),
                FactoryEvent(id: "ac-4", title: "Unassigned queue item", fromStage: "Backlog", toStage: "Queued", tone: .info),
            ]
        )

        let all = FactoryEventStream.build(snapshot: snap, now: now)
        #expect(all.hosts == ["hetzner-5", "macmini", "nucbox"])

        let byHost = FactoryEventStream.build(
            snapshot: snap,
            filter: FactoryEventStreamFilter(host: "  NUCBOX "),
            now: now
        )
        #expect(byHost.items.map(\.cardID) == ["ac-1", "ac-2"])
        #expect(byHost.needsYouCount == 1)
        #expect(byHost.totalNeedsYouCount == 2)

        let emptyHost = FactoryEventStream.build(
            snapshot: snap,
            filter: FactoryEventStreamFilter(host: "hetzner-5"),
            now: now
        )
        #expect(emptyHost.items.isEmpty)
        #expect(emptyHost.totalCount == 4)
        #expect(emptyHost.hosts.count == 3)

        let byQuery = FactoryEventStream.build(
            snapshot: snap,
            filter: FactoryEventStreamFilter(query: "nucbox 5m ago"),
            now: now
        )
        #expect(byQuery.items.map(\.cardID) == ["ac-1"])

        let byNeedsPhrase = FactoryEventStream.build(
            snapshot: snap,
            filter: FactoryEventStreamFilter(query: "needs you macmini"),
            now: now
        )
        #expect(byNeedsPhrase.items.map(\.cardID) == ["ac-3"])

        let byRawStage = FactoryEventStream.build(
            snapshot: snap,
            filter: FactoryEventStreamFilter(query: "queued"),
            now: now
        )
        #expect(byRawStage.items.map(\.cardID) == ["ac-4"])

        let needsOnNucbox = FactoryEventStream.build(
            snapshot: snap,
            filter: FactoryEventStreamFilter(host: "nucbox", needsYouOnly: true),
            now: now
        )
        #expect(needsOnNucbox.items.map(\.cardID) == ["ac-1"])
    }

    /// Verifies exact parity with `TestFactoryEventStreamGoldenParity` in Go on the shared contract golden.
    @Test func goldenSnapshotParity() throws {
        let data = try Fixtures.data("contract/factory.golden.json")
        let snap = try Contract.decoder.decode(FactorySnapshot.self, from: data)
        let now = try #require(FactoryEventStream.parseISO8601("2026-11-19T12:05:00Z"))

        let stream = FactoryEventStream.build(snapshot: snap, now: now)
        #expect(stream.totalCount == 23)
        #expect(stream.needsYouCount == 5)
        #expect(stream.totalNeedsYouCount == 5)
        #expect(stream.hosts == ["local", "operators-mac"])

        #expect(stream.items.map(\.cardID) == [
            "T-2", "T-3", "Q-2", "ac-25", "ac-27",
            "H-2", "H-1", "H-3",
            "T-1", "T-2", "Q-1",
            "ac-01", "ac-03", "ac-04", "ac-09", "ac-12", "ac-15", "ac-16",
            "ac-20", "ac-21", "ac-30", "ac-33", "ac-36",
        ])

        #expect(stream.count(for: .backlog) == 8)
        #expect(stream.count(for: .inProgress) == 5)
        #expect(stream.count(for: .pr) == 0)
        #expect(stream.count(for: .mergedDone) == 5)
        #expect(stream.count(for: .needsInput) == 1)
        #expect(stream.count(for: .stalled) == 1)
        #expect(stream.count(for: .failed) == 0)
        #expect(stream.count(for: .blocked) == 3)
        #expect(stream.count(for: .canceled) == 0)

        #expect(stream.items[5].cardID == "H-2")
        #expect(stream.items[5].relativeAt == "5m ago")
        #expect(stream.items[6].cardID == "H-1")
        #expect(stream.items[6].relativeAt == "1h 5m ago")
        #expect(stream.items[7].cardID == "H-3")
        #expect(stream.items[7].relativeAt == "2h 5m ago")

        let opsMac = FactoryEventStream.build(
            snapshot: snap,
            filter: FactoryEventStreamFilter(host: "operators-mac"),
            now: now
        )
        #expect(opsMac.items.count == 4)
        #expect(opsMac.needsYouCount == 2)
        #expect(opsMac.items[0].cardID == "T-2")
        #expect(opsMac.items[0].toStage == .needsInput)
        #expect(opsMac.items[1].cardID == "T-3")
        #expect(opsMac.items[1].toStage == .stalled)

        let localBlocked = FactoryEventStream.build(
            snapshot: snap,
            filter: FactoryEventStreamFilter(host: "local", query: "blocked"),
            now: now
        )
        #expect(localBlocked.items.map(\.cardID) == ["ac-25", "ac-27"])
    }
}
