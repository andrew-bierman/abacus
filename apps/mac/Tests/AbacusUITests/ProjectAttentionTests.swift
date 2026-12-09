@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@Suite struct ProjectAttentionTests {
    func row(_ name: String, _ state: String = "error", problem: String? = nil) -> WorkspaceRow {
        WorkspaceRow(name: name, dir: "/code/\(name)", source: "root", state: state, error: state == "error" ? "why" : nil, problem: problem, suggest: nil, tasks: 0, open: 0, ready: 0, blocked: 0)
    }

    @Test func notSetUpProjectsAreNotFailures() {
        let a = ProjectAttention([row("ok", "ready"), row("clone", problem: "no_database"), row("wt", problem: "worktree"), row("down", problem: "server_down"), row("odd")])
        #expect(a.notSetUp.map(\.name) == ["clone", "wt"] && a.failed.map(\.name) == ["down", "odd"])
        #expect(ProjectAttention([row("ok", "ready"), row("clone", problem: "no_database")]).failed.isEmpty) // no line on Tasks for these
    }

    @Test func excludeAddsOnePathToTheWholeSetting() {
        #expect(ProjectAttention.exclude(adding: "/a", to: []) == "/a")
        #expect(ProjectAttention.exclude(adding: "/b", to: ["/a", "old-*"]) == "/a:old-*:/b")
        #expect(ProjectAttention.exclude(adding: "/a", to: ["/a"]) == "/a")
    }
}
