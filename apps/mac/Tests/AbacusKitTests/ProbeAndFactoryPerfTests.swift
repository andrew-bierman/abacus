import Foundation
import Testing
@testable import AbacusKit

@Suite struct ProbeAndFactoryPerfTests {
    @Test func rfc3339PureSwiftParserMatchesReferenceDatesAndCalendarRules() throws {
        let cases: [(String, Double)] = [
            ("1970-01-01T00:00:00Z", 0),
            ("2000-02-29T12:34:56Z", 951_827_696),
            ("2024-02-29T23:59:59Z", 1_709_251_199),
            ("2026-12-29T18:00:00Z", 1_798_567_200),
            ("2026-12-29t18:00:00z", 1_798_567_200),
            ("2026-12-29T13:00:00-05:00", 1_798_567_200),
            ("2026-12-29T23:30:00+05:30", 1_798_567_200),
            ("2026-12-29T13:00:00-0500", 1_798_567_200),
            ("  2026-12-29T18:00:00.250Z  ", 1_798_567_200.25),
            ("2026-12-29T18:00:00.123456789999Z", 1_798_567_200.123456789),
            ("1969-12-31T23:59:59Z", -1),
        ]

        for (raw, expectedEpoch) in cases {
            let parsed = try #require(ProbeRFC3339.parse(raw), "Failed to parse \(raw)")
            #expect(abs(parsed.timeIntervalSince1970 - expectedEpoch) < 1e-6, "Mismatch for \(raw)")
        }

        // Strict validation rejects compact offsets, leading/trailing whitespace, invalid leap dates, and bad hours/offsets.
        let strictInvalid = [
            "2026-02-29T00:00:00Z",
            "2100-02-29T00:00:00Z",
            "2026-13-01T00:00:00Z",
            "2026-04-31T00:00:00Z",
            "2026-12-29T24:00:00Z",
            "2026-12-29T18:60:00Z",
            "2026-12-29T18:00:60Z",
            "2026-12-29T18:00:00.Z",
            "2026-12-29T18:00:00+24:00",
            "2026-12-29T18:00:00+05:60",
            "2026-12-29T13:00:00-0500",
            " 2026-12-29T18:00:00Z",
            "2026-12-29T18:00:00Z ",
            "2026-12-29 18:00:00Z",
        ]
        for raw in strictInvalid {
            #expect(ProbeRFC3339.parseStrict(raw) == nil, "Strict parser should reject \(raw)")
            #expect(throws: ProbeCardValidationError.invalidTimestamp(path: "collected_at", value: raw)) {
                try ProbeRFC3339.validate(raw, path: "collected_at")
            }
        }

        #expect(throws: ProbeCardValidationError.missingRequiredField(path: "probe", field: "collected_at")) {
            try ProbeRFC3339.validate("   \t\n ", path: "collected_at")
        }
    }

    @Test func rfc3339FormatterRoundTripsBoundaryDates() throws {
        let formatStyle = Date.ISO8601FormatStyle(
            dateSeparator: .dash,
            dateTimeSeparator: .standard,
            timeSeparator: .colon,
            timeZoneSeparator: .colon,
            includingFractionalSeconds: false,
            timeZone: TimeZone(secondsFromGMT: 0)!
        )
        let epochs: [Double] = [
            -86_400,
            -1,
            0,
            951_782_400,     // 2000-02-29T00:00:00Z (century leap year)
            1_709_251_199,   // 2024-02-29T23:59:59Z
            1_798_567_200,   // 2026-12-29T18:00:00Z
            1_798_567_200.9, // truncates subsecond consistently
            4_102_444_799,   // 2099-12-31T23:59:59Z
        ]
        for epoch in epochs {
            let date = Date(timeIntervalSince1970: epoch)
            let formatted = ProbeRFC3339.format(date)
            #expect(formatted == formatStyle.format(date), "Format mismatch for epoch \(epoch)")
            let parsed = try #require(ProbeRFC3339.parseStrict(formatted))
            #expect(parsed.timeIntervalSince1970 == floor(epoch))
        }
    }

    @Test func probeCardByteValidatorsEnforceExactLengthAndCharacterBounds() throws {
        let maxMachine = String(repeating: "a", count: 48)
        let tooLongMachine = String(repeating: "a", count: 49)
        let maxAction = "a" + String(repeating: "9", count: 63)
        let tooLongAction = "a" + String(repeating: "9", count: 64)

        func card(machine: String, action: String) -> ProbeCardPayload {
            ProbeCardPayload(
                id: "pigeon-bounds",
                title: "Pigeon Bounds",
                collectedAt: "2026-12-29T18:00:00Z",
                blocks: [ProbeCardBlock(type: .badge, label: "OK")],
                actions: [
                    ProbeCardAction(
                        kind: .pigeonCall,
                        label: "Run",
                        machine: machine,
                        action: action
                    ),
                ]
            )
        }

        // Exact upper bounds and allowed punctuation pass.
        #expect(throws: Never.self) {
            try card(machine: maxMachine, action: maxAction).validate()
            try card(machine: "0-host-9", action: "docker.restart_fast-1").validate()
        }

        // Length overflow, leading punctuation/digit, uppercase, and shell are rejected.
        let invalidPairs: [(String, String)] = [
            (tooLongMachine, "status"),
            ("-host", "status"),
            ("Host", "status"),
            ("host_1", "status"),
            ("", "status"),
            ("nucbox", tooLongAction),
            ("nucbox", "1action"),
            ("nucbox", "Action"),
            ("nucbox", "shell"),
            ("nucbox", ""),
        ]
        for (machine, act) in invalidPairs {
            #expect(throws: ProbeCardValidationError.self, "Expected (\(machine), \(act)) to fail") {
                try card(machine: machine, action: act).validate()
            }
        }

        // Custom reusable JSONDecoder parameter works identically to default decode.
        let decoder = JSONDecoder()
        let encoded = try JSONEncoder().encode(card(machine: "nucbox", action: "status"))
        let decoded = try ProbeCardPayload.decode(from: encoded, using: decoder)
        #expect(decoded.id == "pigeon-bounds")
    }

    @Test func quotaAndSpendCompactSummarySinglePassMatchesPriorityAndFiltering() {
        let quota = ProbeQuotaPayload(
            collectedAt: "2026-12-29T18:00:00Z",
            entries: [
                ProbeQuotaEntry(
                    provider: "inactive-many",
                    active: false,
                    windows: [
                        ProbeQuotaWindow(name: "1h", usedPct: 10),
                        ProbeQuotaWindow(name: "5h", usedPct: 20),
                        ProbeQuotaWindow(name: "7d", usedPct: 30),
                    ]
                ),
                ProbeQuotaEntry(
                    provider: "active-empty",
                    active: true,
                    windows: [
                        ProbeQuotaWindow(name: "   ", usedPct: 50),
                        ProbeQuotaWindow(name: "bad", usedPct: .nan),
                    ]
                ),
                ProbeQuotaEntry(
                    provider: "active-first",
                    active: true,
                    windows: [
                        ProbeQuotaWindow(name: "5h", usedPct: 62.4),
                        ProbeQuotaWindow(name: "7d", remainingPct: 61.6),
                    ]
                ),
                ProbeQuotaEntry(
                    provider: "active-tie",
                    active: true,
                    windows: [
                        ProbeQuotaWindow(name: "5h", usedPct: 99),
                        ProbeQuotaWindow(name: "7d", usedPct: 99),
                    ]
                ),
            ]
        )
        // Active entry with valid windows beats inactive-many and active-empty, and preserves first-seen on ties.
        #expect(quota.compactSummary() == "5h 62% 7d 38%")

        let spendFallback = ProbeSpendPayload(
            collectedAt: "2026-12-29T18:00:00Z",
            entries: [
                ProbeSpendEntry(provider: "claude", period: "today", costUSD: 4.25),
                ProbeSpendEntry(provider: "bad", period: "today", costUSD: -10.0),
                ProbeSpendEntry(provider: "nan", period: "today", costUSD: .nan),
                ProbeSpendEntry(provider: "codex", period: "today", costUSD: 3.50),
            ]
        )
        #expect(spendFallback.compactSummary() == "$7.75")

        let spendEmpty = ProbeSpendPayload(
            collectedAt: "2026-12-29T18:00:00Z",
            entries: [
                ProbeSpendEntry(provider: "bad", period: "today", costUSD: -1.0),
            ]
        )
        #expect(spendEmpty.compactSummary() == nil)
    }

    @Test func factorySnapshotMergeRemoteCountsAndWhitespaceTrimParity() {
        let local = FactorySnapshot.build(
            queues: QueuesReport(
                domain: "queues",
                title: "Queues",
                state: .connected,
                runs: [
                    QueueRun(issue: "  ab-1  ", state: "running", phase: "\timplement\n", machine: " macmini "),
                ]
            ),
            agents: AgentsReport(
                domain: "agents",
                title: "Agents",
                state: .connected,
                agents: [
                    Agent(id: "ag-1", harness: "claude", state: .running, source: "local", repo: "abacus"),
                ],
                rateLimits: [
                    RateLimit(harness: "claude", fiveHourPct: 97.0, sevenDayPct: 40.0, stale: false),
                ]
            )
        )
        #expect(local.attention.first?.detail == "5h 97% 7d 40%")
        #expect(local.lanes.first(where: { $0.host == "macmini" })?.items.first?.id == "ab-1")

        let fleet = RemoteFleetSnapshot(
            hosts: [
                RemoteHostPollResult(
                    host: SyncedHost(id: "nucbox", name: "nucbox", url: "https://nucbox.ts.net"),
                    reachable: true,
                    quota: ProbeQuotaPayload(
                        collectedAt: "2026-12-29T18:00:00Z",
                        entries: [
                            ProbeQuotaEntry(
                                provider: "claude",
                                active: true,
                                windows: [ProbeQuotaWindow(name: "5h", usedPct: 98.0)]
                            ),
                        ]
                    ),
                    spend: nil,
                    tasks: nil
                ),
            ],
            cards: [],
            offlineHosts: [],
            collectedAt: Date(timeIntervalSince1970: 1_798_567_200)
        )
        let merged = FactorySnapshot.mergeRemote(local: local, fleet: fleet)
        #expect(merged.totalRuns == 1)
        #expect(merged.totalAgents == 1)
        #expect(merged.lanes.first(where: { $0.host == "nucbox" })?.quotaSummary == "5h 98%")
        #expect(merged.attention.first(where: { $0.id == "nucbox:claude" })?.detail == "5h 98%")
    }
}
