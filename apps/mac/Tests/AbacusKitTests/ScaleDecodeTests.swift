import Foundation
import Testing
@testable import AbacusKit

/// What the app pays to take a whole-fleet task list off the wire (docs/scale.md). The budget is generous (it
/// must hold on a busy CI machine); it catches a decoder that went quadratic, not a few percent.
@Suite struct ScaleDecodeTests {
    static func list(rows n: Int) -> Data {
        let rows = (0..<n).map { i in
            #"{"id":"ws\#(i % 90):t-\#(i)","title":"Task \#(i): wire the thing","status":"open","priority":\#(i % 5),"type":"task","assignee":"agent-\#(i % 53)","labels":["perf","l\#(i % 7)"],"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-08T10:00:00Z","age":"3d","blocked":false,"ready":true,"workspace":"ws\#(i % 90)"}"#
        }.joined(separator: ",")
        return Data(#"{"schema_version":1,"domain":"tasks","title":"Task list","state":"connected","matched":\#(n),"preset":"open","ready":\#(n),"rows":[\#(rows)],"sort":"priority","total":\#(n)}"#.utf8)
    }

    @Test func aTwentyThousandRowListDecodesWithinABudget() throws {
        let data = Self.list(rows: 20_000)
        let t0 = ContinuousClock.now
        let r = try Contract.decoder.decode(TaskListReport.self, from: data)
        let took = ContinuousClock.now - t0
        #expect(r.rows.count == 20_000)
        #expect(took < .seconds(10), "decoding 20,000 rows took \(took)")
    }

    @Test func aWindowCarriesItsOffsetAndLimit() throws {
        let json = #"{"schema_version":1,"domain":"tasks","title":"Task list","state":"connected","matched":9,"offset":4,"limit":2,"preset":"open","ready":0,"rows":[],"sort":"priority","total":9}"#
        let r = try Contract.decoder.decode(TaskListReport.self, from: Data(json.utf8))
        #expect(r.offset == 4 && r.limit == 2)
    }
}
