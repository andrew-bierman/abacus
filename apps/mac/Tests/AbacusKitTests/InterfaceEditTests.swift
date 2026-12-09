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

    /// Every setting the Mac UI can change must be a key the engine lists (`config list`), and every such change must
    /// pass validation: a key missing from the allowlist made Exclude fail with "That change is not valid".
    @Test func everySettingTheAppEditsIsAnEngineKeyAndValidates() throws {
        let list = try JSONSerialization.jsonObject(with: Fixtures.data("contract/config-list.golden.json")) as? [String: Any]
        let engine = Set((list?["settings"] as? [[String: Any]] ?? []).compactMap { $0["key"] as? String })
        #expect(!engine.isEmpty)
        for key in TaskChange.configKeys {
            #expect(engine.contains(key) || (key == "ui" && engine.contains { $0.hasPrefix("ui.") }), "\(key) is not a setting of the engine") // `ui` alone resets every ui.* key
            try TaskChange.configSet(key: key, value: "x").validate()
        }
        #expect(TaskChange.configKeys.contains("exclude") && TaskChange.configKeys.contains("include"))
    }
}
