import Foundation
import Testing

@testable import AbacusKit

@Suite struct InterfaceEditTests {
    @Test func hidingATabWritesTheListInTheEnginesOrder() {
        let r = InterfaceEdit.setShown(false, name: "leases", key: InterfaceEdit.hiddenTabs, hidden: ["agents"], all: InterfaceEdit.tabs)
        #expect(r.change == .configSet(key: "ui.hidden_tabs", value: "leases,agents"))
        #expect(r.problem == nil)
    }

    @Test func showingAgainRemovesItAndANoOpIsNoChange() {
        let r = InterfaceEdit.setShown(true, name: "agents", key: InterfaceEdit.hiddenTabs, hidden: ["agents"], all: InterfaceEdit.tabs)
        #expect(r.change == .configSet(key: "ui.hidden_tabs", value: ""))
        #expect(InterfaceEdit.setShown(true, name: "board", key: InterfaceEdit.hiddenTabs, hidden: nil, all: InterfaceEdit.tabs).change == nil)
    }

    @Test func theLastTabCannotBeHidden() {
        let r = InterfaceEdit.setShown(false, name: "tasks", key: InterfaceEdit.hiddenTabs, hidden: ["board", "leases", "queues", "agents"], all: InterfaceEdit.tabs)
        #expect(r.change == nil && r.problem != nil)
    }

    @Test func everyChangeIsAllowedAndValid() throws {
        for c in [InterfaceEdit.showEverything, InterfaceEdit.setHidden(true, key: InterfaceEdit.hideFooterHints),
                  InterfaceEdit.setShown(false, name: "age", key: InterfaceEdit.tasksColumns, hidden: nil, all: InterfaceEdit.columns).change!] {
            try c.validate()
        }
    }

    @Test func projectOverridesAreVisible() throws {
        let json = #"{"schema_version":1,"path":"/p","sources":{"ui.hidden_tabs":"project"}}"#
        let c = try Contract.decoder.decode(ConfigShow.self, from: Data(json.utf8))
        #expect(InterfaceEdit.overriddenByProject("ui.hidden_tabs", in: c))
        #expect(!InterfaceEdit.overriddenByProject("ui.hidden_views", in: c))
    }
}
