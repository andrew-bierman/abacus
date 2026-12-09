import Foundation
import Testing
@testable import AbacusKit

/// "The answer could not be read" must name the request and the field (never a value), and say what to do.
@Suite struct UnreadableAnswerTests {
    private struct Row: Decodable { var id: String; var count: Int }
    private struct Doc: Decodable { var rows: [Row] }

    private func failure(_ json: String) -> AbacusError {
        do { _ = try JSONDecoder().decode(Reply<Doc>.self, from: Data(json.utf8)); return .launchFailed("decoded") } catch {
            return AbacusError.unreadable("tasks.history", error)
        }
    }

    @Test func aMissingFieldIsNamedByItsPath() {
        #expect(failure(#"{"result":{"rows":[{"id":"secret task text"}]}}"#) == .malformedOutput("tasks.history: missing rows[0].count"))
    }

    @Test func aWrongTypeNamesThePathAndNoValue() {
        let e = failure(#"{"result":{"rows":[{"id":"x","count":"my private title"}]}}"#)
        #expect(e == .malformedOutput("tasks.history: unexpected type at rows[0].count"))
        #expect(!"\(e)".contains("private"))
    }

    @Test func theMessageHasACalmExplanationAndOneStep() {
        let m = AbacusError.malformedOutput("tasks.list: missing rows").userMessage
        #expect(m == "The engine's answer could not be read. Try again. If it keeps happening, copy the report in Settings > Diagnostics and send it.")
        #expect(AbacusError.outputTooLarge(limit: 20 << 20).userMessage.contains("abacus config add exclude PATH"))
        #expect(AbacusError.malformedOutput("x").isUnreadable && AbacusError.outputTooLarge(limit: 1).isUnreadable && !AbacusError.busy(retryAfterMs: nil).isUnreadable)
    }

    @Test func differentAppAndEngineVersionsSayToOpenTheAppAgain() {
        let e = AbacusError.malformedOutput("tasks.list: missing rows")
        let a = e.advice(app: "0.21.0", engine: "0.21.1")
        #expect(a.step == "Abacus 0.21.0 is open with engine 0.21.1. Quit Abacus and open it again.")
        #expect(a.detail == "tasks.list: missing rows")
        // the same version, a development engine or an unknown app version: the general step
        for (app, eng) in [("0.21.1", "0.21.1"), ("0.21.0", "dev"), ("0", "0.21.1")] {
            #expect(e.advice(app: app, engine: eng).step.hasPrefix("Try again."))
        }
    }
}
