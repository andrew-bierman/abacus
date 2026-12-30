import Foundation
import Testing
@testable import AbacusKit

@Suite struct TaskChangeAndServeBackendPerfTests {
    @Test func bareIDBoundariesAndProjectSplit() {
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

    @Test func shellQuoteFastPathAndEscaping() {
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
        #expect(!ServeBackend.isLowercaseHexDigest64(String(valid.dropLast()) + "\n"))
        #expect(!ServeBackend.isLowercaseHexDigest64(String(repeating: "g", count: 64)))
    }
}
