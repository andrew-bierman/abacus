import Foundation
import Testing

@testable import AbacusKit

@Suite struct UISettingsTests {
    @Test func configShowDecodesTheUIObjectAndSidebarItemsFollowIt() throws {
        let json = #"{"schema_version":1,"path":"/p","ui":{"hidden_tabs":["Leases","tasks"],"hidden_views":["graph"],"hide_footer_hints":true}}"#
        let c = try Contract.decoder.decode(ConfigShow.self, from: Data(json.utf8))
        let ui = try #require(c.ui)
        #expect(ui.hides("leases"))
        for s in ["tasks", "kanban", "graph", "history", "insights", "search"] { #expect(ui.hides(s), "\(s)") }
        #expect(!ui.hides("board") && !ui.hides("agents") && !ui.hides("queues"))
    }

    @Test func hiddenViewsHideOnlyThoseViews() {
        let ui = UISettings(hiddenViews: ["graph", "insights"])
        #expect(ui.hides("graph") && ui.hides("insights"))
        #expect(!ui.hides("tasks") && !ui.hides("kanban") && !ui.hides("search") && !ui.hides("board"))
    }
}
