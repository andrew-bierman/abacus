@testable import AbacusKit
import Foundation
import Testing

@Suite struct FactoryEventStreamTests {
    private static let referenceNow = ISO8601DateFormatter().date(from: "2026-12-28T23:00:00Z")!

    @Test func normalizesCanonicalPipelineAndOffTrackStages() {
        #expect(FactoryEventStage.normalize("Backlog") == .backlog)
        #expect(FactoryEventStage.normalize("queued") == .backlog)
        #expect(FactoryEventStage.normalize("pending") == .backlog)
        #expect(FactoryEventStage.backlog.pipelineIndex == 0)
        #expect(FactoryEventStage.backlog.isPipeline)
        #expect(!FactoryEventStage.backlog.isNeedsYou)

        #expect(FactoryEventStage.normalize("In progress") == .inProgress)
        #expect(FactoryEventStage.normalize("in_progress") == .inProgress)
        #expect(FactoryEventStage.normalize("running") == .inProgress)
        #expect(FactoryEventStage.inProgress.pipelineIndex == 1)

        #expect(FactoryEventStage.normalize("PR") == .pr)
        #expect(FactoryEventStage.normalize("pr-review") == .pr)
        #expect(FactoryEventStage.normalize("in review") == .pr)
        #expect(FactoryEventStage.pr.pipelineIndex == 2)

        #expect(FactoryEventStage.normalize("Merged/Done") == .mergedDone)
        #expect(FactoryEventStage.normalize("completed") == .mergedDone)
        #expect(FactoryEventStage.normalize("closed") == .mergedDone)
        #expect(FactoryEventStage.mergedDone.pipelineIndex == 3)
        #expect(FactoryEventStage.mergedDone.defaultTone == .ok)

        #expect(FactoryEventStage.normalize("Needs input") == .needsInput)
        #expect(FactoryEventStage.normalize("needs-you") == .needsInput)
        #expect(FactoryEventStage.normalize("waiting") == .needsInput)
        #expect(FactoryEventStage.needsInput.isNeedsYou)
        #expect(FactoryEventStage.needsInput.pipelineIndex == nil)

        #expect(FactoryEventStage.normalize("Blocked") == .blocked)
        #expect(FactoryEventStage.normalize("deferred") == .blocked)
        #expect(FactoryEventStage.blocked.isNeedsYou)

        #expect(FactoryEventStage.normalize("Stalled") == .stalled)
        #expect(FactoryEventStage.stalled.isNeedsYou)

        #expect(FactoryEventStage.normalize("Failed") == .failed)
        #expect(FactoryEventStage.normalize("error") == .failed)
        #expect(FactoryEventStage.failed.isNeedsYou)

        #expect(FactoryEventStage.normalize("Canceled") == .canceled)
        #expect(FactoryEventStage.normalize("cancelled") == .canceled)
        #expect(!FactoryEventStage.canceled.isNeedsYou)

        let custom = FactoryEventStage.normalize("  canary\u{0007}  ")
        #expect(custom == .other("canary"))
        #expect(custom.label == "canary")
        #expect(!custom.isPipeline)
    }

    @Test func formatsRelativeTimestampsAndCompactAges() {
        let now = Self.referenceNow

        #expect(FactoryEventStream.formatRelativeTimestamp(nil, now: now) == nil)
        #expect(FactoryEventStream.formatRelativeTimestamp("   ", now: now) == nil)

        let justNow = FactoryEventStream.formatRelativeTimestamp("2026-12-28T22:59:55Z", now: now)
        #expect(justNow?.display == "just now")
        #expect(justNow?.ageSeconds == 5)

        let thirtySec = FactoryEventStream.formatRelativeTimestamp("2026-12-28T22:59:30Z", now: now)
        #expect(thirtySec?.display == "30s ago")
        #expect(thirtySec?.ageSeconds == 30)

        let tenMin = FactoryEventStream.formatRelativeTimestamp("2026-12-28T22:50:00Z", now: now)
        #expect(tenMin?.display == "10m ago")
        #expect(tenMin?.ageSeconds == 600)

        let fractional = FactoryEventStream.formatRelativeTimestamp("2026-12-28T22:49:55.250Z", now: now)
        #expect(fractional?.display == "10m ago")

        let hourMin = FactoryEventStream.formatRelativeTimestamp("2026-12-28T21:48:00Z", now: now)
        #expect(hourMin?.display == "1h 12m ago")
        #expect(hourMin?.ageSeconds == 4320)

        let days = FactoryEventStream.formatRelativeTimestamp("2026-12-25T23:00:00Z", now: now)
        #expect(days?.display == "3d ago")
        #expect(days?.ageSeconds == 259_200)

        let future = FactoryEventStream.formatRelativeTimestamp("2026-12-28T23:05:00Z", now: now)
        #expect(future?.display == "in 5m")
        #expect(future?.ageSeconds == -300)

        // Compact durations from run ages / attention since.
        let compactMin = FactoryEventStream.formatRelativeTimestamp("4m", now: now)
        #expect(compactMin?.display == "4m ago")
        #expect(compactMin?.ageSeconds == 240)

        let compactAlreadyAgo = FactoryEventStream.formatRelativeTimestamp("18m ago", now: now)
        #expect(compactAlreadyAgo?.display == "18m ago")
        #expect(compactAlreadyAgo?.ageSeconds == 1080)

        let compactCompound = FactoryEventStream.formatRelativeTimestamp("1h12m", now: now)
        #expect(compactCompound?.display == "1h 12m ago")
        #expect(compactCompound?.ageSeconds == 4320)

        let compactZero = FactoryEventStream.formatRelativeTimestamp("0s", now: now)
        #expect(compactZero?.display == "just now")
        #expect(compactZero?.ageSeconds == 0)

        // Non-date passthrough is sanitized without age.
        let passthrough = FactoryEventStream.formatRelativeTimestamp("yesterday\u{202E}", now: now)
        #expect(passthrough?.display == "yesterday")
        #expect(passthrough?.ageSeconds == nil)
    }

    @Test func pinsNeedsYouByUrgencyAndLinksAttentionMetadata() {
        let now = Self.referenceNow
        let snapshot = FactorySnapshot(
            attention: [
                FactoryAttentionItem(
                    kind: "needs-input",
                    id: "ac-20",
                    host: "macmini",
                    reason: "approval required",
                    since: "2026-12-28T22:45:00Z",
                    tone: .fail
                ),
            ],
            lanes: [
                FactoryHostLane(host: "nucbox"),
                FactoryHostLane(host: "macmini"),
                FactoryHostLane(host: "local"),
            ],
            events: [
                FactoryEvent(id: "ac-10", title: "Shipped PR", fromStage: "PR", toStage: "Merged/Done", host: "nucbox", at: "2026-12-28T22:55:00Z", tone: .ok),
                FactoryEvent(id: "ac-30", title: "Queued worker", fromStage: "Backlog", toStage: "Blocked", host: "nucbox", at: "20m", tone: .warn),
                FactoryEvent(id: "ac-12", title: "Review PR", fromStage: "In progress", toStage: "PR", host: "nucbox", at: "4m", tone: .info),
                FactoryEvent(id: "ac-19", title: "Stalled build", fromStage: "In progress", toStage: "Stalled", host: "macmini", at: "18m", tone: .fail),
                FactoryEvent(id: "ac-20", title: "Deploy release", fromStage: "In progress", toStage: "Needs input", tone: .fail),
            ]
        )

        let stream = FactoryEventStream.build(snapshot: snapshot, now: now)
        #expect(stream.entries.map(\.cardID) == ["ac-20", "ac-19", "ac-30", "ac-12", "ac-10"])
        #expect(stream.needsYouEntries.map(\.cardID) == ["ac-20", "ac-19", "ac-30"])
        #expect(stream.routineEntries.map(\.cardID) == ["ac-12", "ac-10"])
        #expect(stream.hosts == ["local", "macmini", "nucbox"])

        // Linked attention fills missing host, relative timestamp, and attention reason.
        let top = stream.entries[0]
        #expect(top.host == "macmini")
        #expect(top.attentionReason == "approval required")
        #expect(top.relativeTime == "15m ago")
        #expect(top.transitionSummary == "In progress → Needs input")

        // Counts reflect full snapshot distribution.
        #expect(stream.counts.total == 5)
        #expect(stream.counts.filtered == 5)
        #expect(stream.counts.needsYou == 3)
        #expect(stream.counts.pr == 1)
        #expect(stream.counts.mergedDone == 1)
        #expect(stream.counts.offTrack == 3)
        #expect(stream.counts.count(for: .pr) == 1)

        // Disabling Needs You pinning sorts purely by recency (4m, 5m, 15m, 18m, 20m).
        let unpinned = FactoryEventStream.build(
            snapshot: snapshot,
            filter: FactoryEventStreamFilter(pinNeedsYou: false),
            now: now
        )
        #expect(unpinned.entries.map(\.cardID) == ["ac-12", "ac-10", "ac-20", "ac-19", "ac-30"])
    }

    @Test func filtersByHostStageNeedsYouAndQuery() {
        let now = Self.referenceNow
        let events = [
            FactoryEvent(id: "ac-1", title: "Backlog card", fromStage: "Backlog", toStage: "Queued", host: "nucbox", tone: .info),
            FactoryEvent(id: "ac-2", title: "Implement stream", fromStage: "Backlog", toStage: "In progress", host: "nucbox", at: "2m", tone: .ok),
            FactoryEvent(id: "ac-3", title: "Open PR", fromStage: "In progress", toStage: "PR", host: "macmini", detail: "reviewing", at: "6m", tone: .info),
            FactoryEvent(id: "ac-4", title: "Merge PR", fromStage: "PR", toStage: "Merged/Done", host: "macmini", at: "2026-12-28T22:40:00Z", tone: .ok),
            FactoryEvent(id: "ac-5", title: "Signoff gate", fromStage: "In progress", toStage: "Needs input", host: "macmini", detail: "needs approval", at: "1m", tone: .fail),
        ]

        // Host filter (case-insensitive).
        let byHost = FactoryEventStream.build(
            events: events,
            filter: FactoryEventStreamFilter(host: "NUCBOX"),
            now: now
        )
        #expect(byHost.entries.map(\.cardID) == ["ac-2", "ac-1"])
        #expect(byHost.counts.total == 5)
        #expect(byHost.counts.filtered == 2)

        // Stage filter.
        let byStage = FactoryEventStream.build(
            events: events,
            filter: FactoryEventStreamFilter(stage: .mergedDone),
            now: now
        )
        #expect(byStage.entries.map(\.cardID) == ["ac-4"])
        #expect(byStage.entries.first?.relativeTime == "20m ago")

        // Needs You only.
        let needsYou = FactoryEventStream.build(
            events: events,
            filter: FactoryEventStreamFilter(needsYouOnly: true),
            now: now
        )
        #expect(needsYou.entries.map(\.cardID) == ["ac-5"])
        #expect(needsYou.entries.first?.displayDetail == "needs approval")

        // Combined host + query.
        let combined = FactoryEventStream.build(
            events: events,
            filter: FactoryEventStreamFilter(host: "macmini", query: "reviewing"),
            now: now
        )
        #expect(combined.entries.map(\.cardID) == ["ac-3"])
        #expect(combined.filter.isActive)

        // Unmatched query yields empty entries while preserving total counts.
        let none = FactoryEventStream.build(
            events: events,
            filter: FactoryEventStreamFilter(query: "nonexistent"),
            now: now
        )
        #expect(none.entries.isEmpty)
        #expect(none.counts.total == 5)
        #expect(none.counts.filtered == 0)
    }

    @Test func integratesWithFactorySnapshotBuildAndSanitizesControlCharacters() {
        let now = Self.referenceNow
        let queues = QueuesReport(
            domain: "queues",
            title: "Queues",
            state: .connected,
            attention: [
                QueueAttention(issue: "ac-19", reason: "approval\nrequired", detail: "signoff"),
            ],
            history: [
                QueueHistory(issue: "ac-10", title: "Ship\tstream", outcome: "completed", updatedAt: "2026-12-28T22:50:00Z"),
            ],
            queue: [
                QueueItem(id: "ac-30", title: "Waiting job", blocked: true),
            ],
            runs: [
                QueueRun(issue: "ac-12", state: "running", phase: "pr-review", machine: "nucbox", workflow: "ship"),
                QueueRun(issue: "ac-19", state: "running", phase: "build", machine: "macmini", stalled: true),
            ]
        )

        let snapshot = FactorySnapshot.build(queues: queues, agents: nil, now: now)
        let stream = FactoryEventStream.build(snapshot: snapshot, now: now)

        #expect(stream.entries.count == snapshot.events.count)
        #expect(stream.counts.needsYou >= 3)
        #expect(stream.hosts == ["macmini", "nucbox"])
        #expect(stream.entries.first?.needsYou == true)

        // Control characters in reason/title are stripped by sanitization.
        for entry in stream.entries {
            #expect(!entry.cardID.contains("\n"))
            #expect(!(entry.title?.contains("\t") ?? false))
            #expect(!(entry.attentionReason?.contains("\n") ?? false))
        }
    }
}
