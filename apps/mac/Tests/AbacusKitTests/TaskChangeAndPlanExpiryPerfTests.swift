import Foundation
import Testing
@testable import AbacusKit

@Suite struct TaskChangeAndPlanExpiryPerfTests {
    @Test func bareIDBoundariesAndProjectSplitMatchRegexSemantics() {
        // Exact 1-char and 64-char bare IDs succeed; 65-char fails.
        #expect(TaskChange.split("a")?.id == "a")
        let max64 = "a" + String(repeating: "0", count: 63)
        #expect(TaskChange.split(max64)?.id == max64)
        #expect(TaskChange.split(max64 + "0") == nil)

        // Qualified project up to 200 UTF-8 bytes succeeds; 201 fails.
        let p200 = String(repeating: "p", count: 200)
        #expect(TaskChange.split("\(p200):ac-1")?.project == p200)
        #expect(TaskChange.split("\(p200)x:ac-1") == nil)

        // Leading punctuation and trailing newline are rejected.
        for bad in ["-a", ".a", "_a", "ac-1\n", "p:ac-1\n", "café", "p:café"] {
            #expect(TaskChange.split(bad) == nil, "expected nil for \(bad.debugDescription)")
        }
    }

    @Test func shellQuoteByteFastPathMatchesOriginalQuotingRules() {
        let safe = "abcXYZ019@%+=:,./-_"
        #expect(WritePlan.shellQuote(safe) == safe)
        #expect(WritePlan.shellQuote("") == "''")
        #expect(WritePlan.shellQuote("hello world") == "'hello world'")
        #expect(WritePlan.shellQuote("it's") == "'it'\\''s'")
        #expect(WritePlan.shellQuote("a\u{202E}b") == "'ab'")
    }

    @Test func hexDigest64RejectsUppercaseWrongLengthAndNewlines() {
        let valid = String(repeating: "0123456789abcdef", count: 4)
        #expect(ServeBackend.isLowercaseHexDigest64(valid))
        #expect(!ServeBackend.isLowercaseHexDigest64(valid.uppercased()))
        #expect(!ServeBackend.isLowercaseHexDigest64(String(valid.dropLast())))
        #expect(!ServeBackend.isLowercaseHexDigest64(valid + "a"))
        #expect(!ServeBackend.isLowercaseHexDigest64(valid + "\n"))
        #expect(!ServeBackend.isLowercaseHexDigest64(String(repeating: "g", count: 64)))
    }

    @Test func planExpiryDateParsesWholeFractionalAndOffsetTimestampsWithoutFormatter() throws {
        let ref = try #require(PlanExpiry.date("2026-11-24T09:10:00Z"))
        let frac = try #require(PlanExpiry.date("2026-11-24T09:10:00.250Z"))
        #expect(abs(frac.timeIntervalSince(ref) - 0.25) < 1e-6)
        let offset = try #require(PlanExpiry.date("2026-11-24T04:10:00-05:00"))
        #expect(offset == ref)

        // Whitespace-padded and malformed strings return nil.
        #expect(PlanExpiry.date(nil) == nil)
        #expect(PlanExpiry.date("") == nil)
        #expect(PlanExpiry.date(" 2026-11-24T09:10:00Z") == nil)
        #expect(PlanExpiry.date("2026-11-24T09:10:00Z\n") == nil)
        #expect(PlanExpiry.date("tomorrow") == nil)
    }
}
