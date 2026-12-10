@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@Suite struct CopyableErrorsTests {
    @Test func theReportHasTheMessageTheDetailAndBothVersionsAndNothingElse() {
        let t = ErrorReport.text(message: "The engine's answer could not be read.", detail: "tasks.list: missing rows[0].id", app: "0.21.2", engine: "0.21.2")
        #expect(t == "The engine's answer could not be read.\nDetail: tasks.list: missing rows[0].id\nAbacus 0.21.2, engine 0.21.2")
        #expect(ErrorReport.text(message: "x\u{1b}[31m", app: "1", engine: nil) == "x\nAbacus 1, engine unknown" || ErrorReport.text(message: "x\u{1b}[31m", app: "1", engine: nil).hasSuffix("Abacus 1, engine unknown"))
    }

    @Test func anAbacusErrorCarriesItsRequestInTheDetailLine() {
        let e = AbacusError.unreadable("tasks.show", DecodingError.keyNotFound(AnyKey("id"), .init(codingPath: [], debugDescription: "")))
        let t = ErrorReport.text(e, app: "0.21.2", engine: "0.21.2")
        #expect(t.contains("tasks.show") && t.contains("Abacus 0.21.2"))
    }

    /// An error or notice is shown through `ErrorBanner` or `CopyableMessage`, never as bare text.
    @Test func screensShowErrorsThroughTheSharedCopyComponent() throws {
        let files = try ViewSource.files()
        for (name, text) in files where name != "Components.swift" {
            #expect(!text.contains("Text(verbatim: error.userMessage)") && !text.contains("Text(verbatim: e.userMessage)"), "\(name) shows an error as bare text")
        }
        for name in ["RootView.swift", "WelcomeView.swift", "DiagnosticsView.swift", "WriteSheets.swift", "Components.swift"] {
            let text = files.first { $0.name == name }?.text ?? ""
            #expect(text.contains("CopyableMessage"), "\(name) must use CopyableMessage for its errors")
        }
        let c = files.first { $0.name == "Components.swift" }?.text ?? ""
        // a selectable Text shows the system menu over ours (its Copy copies only the selection), so the message must not be one
        let comp = c.components(separatedBy: "struct CopyableMessage").last?.components(separatedBy: "enum Pasteboard").first ?? ""
        #expect(comp.contains("Button(\"Copy error\")") && comp.contains(".contextMenu") && !comp.contains(".textSelection(.enabled)"))
    }

    /// A sheet sees only the environment set outside the view it hangs on: the versions go on after the sheet.
    @Test func theVersionsReachTheChangeSheet() throws {
        let root = try ViewSource.files().first { $0.name == "RootView.swift" }?.text ?? ""
        let sheet = root.range(of: ".sheet(isPresented: Binding(get: { model.write.isPresented }")
        let env = root.range(of: ".environment(\\.appVersions")
        #expect(sheet != nil && env != nil && sheet!.lowerBound < env!.lowerBound, "set appVersions after the write sheet, or the sheet's Copy error says \"engine unknown\"")
    }
}

private struct AnyKey: CodingKey {
    var stringValue: String; var intValue: Int? { nil }
    init(_ s: String) { stringValue = s }
    init?(stringValue: String) { self.stringValue = stringValue }
    init?(intValue: Int) { nil }
}
