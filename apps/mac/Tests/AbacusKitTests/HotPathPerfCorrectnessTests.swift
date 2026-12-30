import Foundation
import Testing
@testable import AbacusKit

@Suite struct HotPathPerfCorrectnessTests {
    // MARK: - Sanitize ASCII fast path vs Unicode slow path

    @Test func sanitizeFastPathPreservesCleanASCIIAndStripsUnsafeControls() {
        #expect(Sanitize.line("") == "")
        let ascii = "Task #403: SwiftUI [iOS/macOS] 100% ready! ~`!@#$%^&*()_+-={}[]|\\:;\"'<>,.?/"
        #expect(Sanitize.line(ascii) == ascii)
        #expect(Sanitize.text(ascii, multiline: true) == ascii)

        let multilineClean = "line 1\n\tindented line 2\nline 3"
        #expect(Sanitize.text(multilineClean, multiline: true) == multilineClean)
        #expect(Sanitize.line(multilineClean) == "line 1  indented line 2 line 3")

        // Carriage return and DEL (0x7F) must exit the ASCII fast path.
        #expect(Sanitize.text("a\rb\u{7F}c", multiline: true) == "a bc")
        #expect(Sanitize.line("a\rb\u{7F}c") == "a bc")

        // Control chars, bidi overrides, zero-width format chars, and line/paragraph separators.
        #expect(Sanitize.line("ok\u{0000}\u{001F}\u{202E}\u{200B}\u{2028}\u{2029}end") == "ok  end")
        #expect(Sanitize.text("ok\u{2028}\u{2029}end", multiline: true) == "ok\n\nend")

        // Legitimate non-ASCII Unicode (accented Latin, CJK, emoji) stays intact.
        let unicode = "Café 🚀 任务"
        #expect(Sanitize.line(unicode) == unicode)
        #expect(Sanitize.text(unicode, multiline: true) == unicode)
    }

    // MARK: - LineFramer zero-COW single-chunk & split-chunk parity

    @Test func lineFramerHandlesMultiLineChunksBlankLinesAndSplitsIdentically() {
        var framer = LineFramer(maxLine: 16)

        // Complete lines + blank lines in a single chunk (buffer stays empty).
        let frames1 = framer.push(Data("{\"a\":1}\n\n   \t\r\n{\"b\":2}\n".utf8))
        #expect(frames1 == [.line(Data("{\"a\":1}".utf8)), .line(Data("{\"b\":2}".utf8))])
        #expect(framer.pendingBytes == 0)

        // Exact maxLine boundary (16 bytes) in single chunk and split chunk.
        let exact16 = String(repeating: "x", count: 16)
        #expect(framer.push(Data((exact16 + "\n").utf8)) == [.line(Data(exact16.utf8))])
        #expect(framer.push(Data(exact16.prefix(7).utf8)).isEmpty)
        #expect(framer.pendingBytes == 7)
        #expect(framer.push(Data((exact16.dropFirst(7) + "\n").utf8)) == [.line(Data(exact16.utf8))])
        #expect(framer.pendingBytes == 0)

        // Blank split line across chunks is dropped cleanly.
        #expect(framer.push(Data("   ".utf8)).isEmpty)
        #expect(framer.pendingBytes == 3)
        #expect(framer.push(Data("\t\r\n".utf8)).isEmpty)
        #expect(framer.pendingBytes == 0)
    }

    @Test func lineFramerDiscardsSingleAndMultiChunkOversizeAndRecovers() {
        var framer = LineFramer(maxLine: 8)

        // Single-chunk oversize followed immediately by a valid line.
        let frames1 = framer.push(Data("123456789\nok\n".utf8))
        #expect(frames1 == [.oversize, .line(Data("ok".utf8))])
        #expect(framer.pendingBytes == 0)

        // Multi-chunk oversize: reports `.oversize` once and ignores remaining chunks until `\n`.
        #expect(framer.push(Data("12345".utf8)).isEmpty)
        #expect(framer.push(Data("6789".utf8)) == [.oversize])
        #expect(framer.pendingBytes == 0)
        #expect(framer.push(Data("still-too-long".utf8)).isEmpty)
        #expect(framer.push(Data("end\nnext\n".utf8)) == [.line(Data("next".utf8))])
        #expect(framer.pendingBytes == 0)
    }

    // MARK: - AppStoreBackend cached static reports

    @Test func appStoreBackendReturnsConsistentCachedReportsAcrossRepeatedCalls() async throws {
        let standard = AppStoreBackend(appVersion: "1.2.3", demo: false)
        let demo = AppStoreBackend(appVersion: "1.2.3", demo: true)

        let v1 = try await standard.version()
        let v2 = try await standard.version()
        #expect(v1.version == "1.2.3" && v2.version == "1.2.3")
        #expect(v1.schemaVersion == v2.schemaVersion)

        let d1 = try await standard.doctor()
        let d2 = try await standard.doctor()
        let dDemo = try await demo.doctor()
        #expect(d1.demo == false && d2.demo == false && dDemo.demo == true)

        let s1 = try await standard.status()
        let s2 = try await standard.status()
        #expect(s1.demo == false && s2.demo == false)

        let b1 = try await standard.board()
        let b2 = try await standard.board()
        #expect(b1.state == .notConnected && b2.state == .notConnected && b1.howToConnect == b2.howToConnect)

        let l1 = try await standard.leases()
        let l2 = try await standard.leases()
        #expect(l1.state == .notConnected && l2.leases.isEmpty)

        let q1 = try await standard.queues()
        let q2 = try await standard.queues()
        #expect(q1.state == .notConnected && q2.state == .notConnected)

        let a1 = try await standard.agents()
        let a2 = try await standard.agents()
        #expect(a1.agents.isEmpty && a2.agents.isEmpty)

        let t1 = try await standard.tasksSummary()
        let t2 = try await standard.tasksSummary()
        #expect(t1.counts.total == 0 && t2.counts.total == 0)

        let setup1 = try await standard.setupState()
        let setup2 = try await standard.setupState()
        #expect(setup1.steps?.count == 1 && setup2.steps?.count == 1)

        let cfg1 = try await standard.configShow()
        let cfg2 = try await standard.configShow()
        #expect(cfg1.schemaVersion == 1 && cfg2.schemaVersion == 1)

        let w1 = try await standard.workspaces()
        let w2 = try await standard.suggestedWorkspaces()
        #expect(w1.workspaces.isEmpty && w2.workspaces.isEmpty)
    }
}
