@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct DiagnosticsAndSheetAdaptiveTests {
    @Test func statusBarReportsModeAndConnectionStatesCleanly() {
        #expect(StatusBar.liveText(mode: nil, state: nil) == "Starting")
        #expect(StatusBar.liveText(mode: .spawn, state: nil) == "Refreshes every 30 seconds")
        #expect(StatusBar.liveText(mode: .serve, state: .restarting) == "Reconnecting")
        #expect(StatusBar.liveText(mode: .serve, state: .failed(.malformedOutput("err"))) == "Disconnected")
        #expect(StatusBar.liveText(mode: .serve, state: .ready) == "Live")

        #expect(StatusBar.liveSymbol(mode: .serve, state: .ready) == "bolt.fill")
        #expect(StatusBar.liveSymbol(mode: .serve, state: .restarting) == "bolt.slash")
        #expect(StatusBar.liveSymbol(mode: .spawn, state: nil) == "arrow.clockwise")
    }

    @Test func diagnosticsTextSanitizesCheckNamesAndFormatsPlainReport() throws {
        #expect(DiagnosticsText.checkName("bd doctor") == "Self-check")
        #expect(DiagnosticsText.checkName("probe\ncheck") == "probe check")

        let report = try Contract.decoder.decode(
            Report.self,
            from: Data(
                """
                {
                  "schema_version": 1,
                  "version": "1.2.3",
                  "modules": [
                    {
                      "id": "bd",
                      "name": "Tasks",
                      "status": "ok",
                      "checks": [
                        {"name": "bd doctor", "status": "ok", "detail": "healthy"}
                      ]
                    }
                  ]
                }
                """.utf8
            )
        )
        let text = DiagnosticsText.report(report, app: "1.2.4")
        #expect(text.contains("Abacus 1.2.3 doctor"))
        #expect(text.contains("Abacus app 1.2.4 with engine 1.2.3"))
        #expect(text.contains("[Ok] Self-check: healthy"))
    }
}
