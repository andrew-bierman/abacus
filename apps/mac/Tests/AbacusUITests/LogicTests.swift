@testable import AbacusKit
import AbacusTestSupport
import Foundation
import SwiftUI
import Testing
@testable import AbacusUI

// MARK: - the scroll-to-end gate, as a state machine

@MainActor @Suite struct ConfirmGateTests {
    func flow() throws -> (WriteFlow, ReplayServe) {
        let r = try ReplayServe(["demo-reads", "plan-apply"])
        return (WriteFlow(api: ServeBackend(r)), r)
    }
    func review(_ f: WriteFlow) async { f.begin(.priority, taskID: "ac-12"); f.form.priority = 3; await f.preview() }

    @Test func nothingCanBeConfirmedUntilAPlanWasShownAndScrolledToTheEnd() async throws {
        let (f, r) = try flow()
        #expect(f.phase == .idle && !f.canConfirm)
        f.markReviewed(); await f.confirm()                       // no plan: both are no-ops
        #expect(f.phase == .idle && !f.reviewedAll)
        f.begin(.priority, taskID: "ac-12")
        f.markReviewed(); await f.confirm()                       // editing is not reviewing
        #expect(f.phase == .editing && !f.reviewedAll)
        await review(f)                                           // already editing: begin() is ignored, preview() plans
        guard case .review = f.phase else { Issue.record("\(f.phase)"); return }
        await f.confirm()                                         // reviewed but not scrolled
        #expect(!f.canConfirm && r.calls.filter { $0.method == "apply" }.isEmpty)
        f.markReviewed()
        #expect(f.canConfirm)
    }

    @Test func aFormThatIsNotReadyNeverPlans() async throws {
        let (f, r) = try flow()
        f.begin(.comment, taskID: "ac-12")
        await f.preview()
        #expect(f.phase == .editing && f.formProblem == "Write a comment first." && r.calls.isEmpty)
    }

    @Test func aSecondFlowCannotStartWhileOneIsOpen() async throws {
        let (f, _) = try flow()
        await review(f)
        f.begin(.close, taskID: "other")
        await f.start(.close(id: "other", reason: nil))
        guard case .review(let p) = f.phase else { Issue.record("\(f.phase)"); return }
        #expect(p.change == .setPriority(id: "ac-12", priority: 3))
    }

    @Test func aRunningWriteCannotBeWalkedAwayFromAndSpentPlansCannotBeConfirmedAgain() async throws {
        let (f, r) = try flow()
        r.stub("apply") { _ in .success(Data(#"{"jsonrpc":"2.0","id":1,"result":{"plan_id":"p","plan_digest":"d","kind":"task","outcome":"applied","task":{"id":"ac-12"},"schema_version":1}}"#.utf8)) }
        r.hold("apply")
        await review(f); f.markReviewed()
        let running = Task { await f.confirm() }
        #expect(await eventually { if case .applying = f.phase { true } else { false } })
        f.dismiss()                                               // ignored while the write runs
        guard case .applying = f.phase else { Issue.record("\(f.phase)"); return }
        #expect(!f.canConfirm)
        r.release("apply"); await running.value
        guard case .finished(.applied) = f.phase else { Issue.record("\(f.phase)"); return }
        await f.confirm()                                         // a finished flow has nothing to confirm
        #expect(r.calls.filter { $0.method == "apply" }.count == 1)
    }

    @Test func eachNewPlanStartsTheGateOver() async throws {
        let (f, _) = try flow()
        await review(f); f.markReviewed()
        #expect(f.canConfirm)
        f.dismiss()
        await review(f)
        #expect(!f.canConfirm && !f.reviewedAll)
    }
}

// MARK: - kanban drop -> plan

@MainActor @Suite struct KanbanDropTests {
    @Test func everyDropIsAPlanForTheRightVerbOrNothing() async throws {
        let cases: [(from: String, to: String, method: String?, params: Params?)] = [
            ("open", "in_progress", "plan.task.update", ["id": "ac-12", "status": "in_progress"]),
            ("in_progress", "blocked", "plan.task.update", ["id": "ac-12", "status": "blocked"]),
            ("blocked", "deferred", "plan.task.update", ["id": "ac-12", "status": "deferred"]),
            ("open", "closed", "plan.task.close", ["id": "ac-12"]),
            ("in_progress", "closed", "plan.task.close", ["id": "ac-12"]),
            ("closed", "open", "plan.task.reopen", ["id": "ac-12"]),
            ("closed", "blocked", nil, nil),       // refused: reopen first
            ("open", "open", nil, nil),            // same column: nothing
            ("open", "p0", nil, nil),              // not a status column
        ]
        for c in cases {
            let r = try ReplayServe(["plan-apply"])
            for m in ["plan.task.update", "plan.task.close", "plan.task.reopen"] {
                r.stub(m) { _ in .success(Data(#"{"jsonrpc":"2.0","id":1,"result":{"plan_id":"plan_1","plan_digest":"\#(String(repeating: "d", count: 64))","kind":"task","op":"x","lines":["x"],"expires_at":"2026-11-24T09:10:00Z","schema_version":1}}"#.utf8)) }
            }
            let f = WriteFlow(api: ServeBackend(r))
            switch KanbanMove.verdict(id: "ac-12", from: c.from, to: c.to) {
            case .change(let change):
                await f.start(change)
                #expect(r.calls.map(\.method) == [c.method].compactMap { $0 }, "\(c.from) -> \(c.to)")
                #expect(r.calls.first?.params == c.params, "\(c.from) -> \(c.to)")
                guard case .review = f.phase else { Issue.record("\(c.from) -> \(c.to): \(f.phase)"); continue }
                #expect(!f.canConfirm)            // a drop never writes: it opens the review
            case .same, .refused:
                #expect(c.method == nil && r.calls.isEmpty && f.phase == .idle, "\(c.from) -> \(c.to)")
            }
        }
    }
}

// MARK: - graph layout, golden

@Suite struct GraphLayoutGoldenTests {
    static let golden = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("Goldens/graph-layout.txt")

    static func text(_ l: GraphLayout) -> String {
        var lines = ["size \(Int(l.size.width)) \(Int(l.size.height))"]
        for id in l.rects.keys.sorted() {
            let r = l.rects[id]!
            lines.append("\(id) \(Int(r.minX)) \(Int(r.minY)) \(Int(r.width)) \(Int(r.height))")
        }
        return lines.joined(separator: "\n") + "\n"
    }

    static func nodes() throws -> [GraphNode] {
        let d = try Data(contentsOf: Transcript.fixturesDir.appendingPathComponent("testdata/tasks-graph-whole.golden.json"))
        return try #require(try Contract.decoder.decode(GraphReport.self, from: d).nodes)
    }

    @Test func theWholeGraphGoldenLaysOutExactlyAsRecorded() throws {
        let out = Self.text(GraphLayout(nodes: try Self.nodes()))
        if ProcessInfo.processInfo.environment["UPDATE_GOLDENS"] == "1" { try out.write(to: Self.golden, atomically: true, encoding: .utf8) }
        #expect(out == (try String(contentsOf: Self.golden, encoding: .utf8)), "run with UPDATE_GOLDENS=1 to re-record after an intended change")
    }

    @Test func theLayoutDoesNotDependOnTheOrderNodesArriveIn() throws {
        let ns = try Self.nodes()
        let want = Self.text(GraphLayout(nodes: ns))
        var g = SystemRandomNumberGenerator()
        for _ in 0..<25 { #expect(Self.text(GraphLayout(nodes: ns.shuffled(using: &g))) == want) }
        #expect(Self.text(GraphLayout(nodes: ns.reversed())) == want)
    }

    @Test func tiesInOrderAreBrokenByID() {
        func n(_ id: String) -> GraphNode { GraphNode(id: id, title: "t", status: .open, priority: 1, layer: 0, order: 0) }
        let l = GraphLayout(nodes: [n("b"), n("c"), n("a")])
        #expect(l.rects["a"]!.minY < l.rects["b"]!.minY && l.rects["b"]!.minY < l.rects["c"]!.minY)
    }

    @Test func anEmptyGraphHasAnEmptyLayout() {
        let l = GraphLayout(nodes: [])
        #expect(l.rects.isEmpty && l.size == CGSize(width: GraphLayout.margin, height: GraphLayout.margin))
    }
}

// MARK: - keyboard shortcuts

@Suite struct ShortcutTableTests {
    @Test func noTwoShortcutsShareKeys() {
        var seen: [String: String] = [:]
        for b in Shortcuts.all {
            #expect(seen[b.signature] == nil, "\(b.id) collides with \(seen[b.signature] ?? "")")
            seen[b.signature] = b.id
        }
        #expect(Set(Shortcuts.all.map(\.id)).count == Shortcuts.all.count)
    }

    @Test func noShortcutTakesOneThatTheSystemMenusOwn() {
        let reserved = Dictionary(uniqueKeysWithValues: Shortcuts.reserved.map { ($0.signature, $0.id) })
        #expect(reserved.count == Shortcuts.reserved.count)       // the reserved list itself is consistent
        for b in Shortcuts.all {
            // New (Command-N) is replaced and Refresh (Command-R) is not a system key: neither is listed.
            #expect(reserved[b.signature] == nil, "\(b.id) uses the system's \(reserved[b.signature] ?? "")")
        }
    }

    @Test func everySectionButSearchHasOneAndTheTenDigitsComeFirst() {
        #expect(Set(Shortcuts.sections.map(\.0)) == Set(AppSection.allCases).subtracting([.search]))
        #expect(Shortcuts.sections.prefix(10).allSatisfy { $0.1.modifiers == .command })
        #expect(Shortcuts.sections.dropFirst(10).allSatisfy { $0.1.modifiers == [.command, .shift] })
    }

    @Test func everyShortcutIsALowercaseKeyOrDigitOrPunctuation() {
        for b in Shortcuts.all { #expect(String(b.key) == String(b.key).lowercased() && b.modifiers.contains(.command), "\(b.id)") }
    }
}

// MARK: - the host strip

@MainActor @Suite struct HostStripTests {
    @Test func showsWhatWasReadAndHidesWhatWasNot() throws {
        let full = HostVitals(cpuPercent: 37.5, memUsed: 11_811_160_064, memTotal: 17_179_869_184, load: [2.4, 1.9, 1.6])
        #expect(HostStrip.cpuText(full) == "38%")
        #expect(HostStrip.memText(full) == "11.0 / 16.0 GB")
        #expect(HostStrip.loadText(full) == "2.40 1.90 1.60")
        let none = HostVitals(cpuPercent: nil, memUsed: nil, memTotal: nil, load: nil)
        #expect(!HostStrip.hasAny(none, tokenRate: nil))
        let part = HostVitals(cpuPercent: nil, memUsed: 5, memTotal: 0, load: [1, 2])   // zero total, short load: unknown
        #expect(!HostStrip.hasAny(part, tokenRate: nil))
        #expect(HostStrip.hasAny(nil, tokenRate: 310)) // the token rate is part of the strip now, with or without vitals
    }

    @Test func decodesTheCoreObjectWithMissingPartsAsNil() throws {
        let json = Data(#"{"cpu_percent":12.5,"load":[0.5,0.4,0.3]}"#.utf8)
        let d = JSONDecoder(); d.keyDecodingStrategy = .convertFromSnakeCase
        let h = try d.decode(HostVitals.self, from: json)
        #expect(h.cpuPercent == 12.5 && h.memUsed == nil && h.memTotal == nil && h.load == [0.5, 0.4, 0.3])
    }
}
