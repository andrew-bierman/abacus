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

    @Test func excludingAProjectIsAValidChange() throws {
        let c = TaskChange.configSet(key: "exclude", value: ProjectAttention.exclude(adding: "/code/epsilon", to: ["/code/old"]))
        try c.validate()
        #expect(c.isDangerous == false && c.needsServe)
    }

    @Test func aBrokenProjectGivesItsRealReasonToCopy() {
        let r = WorkspaceRow(name: "eps", dir: "/code/eps", source: "root", state: "error", error: "bd export exited 1: corrupt manifest", problem: nil, suggest: nil, tasks: 0, open: 0, ready: 0, blocked: 0)
        let t = ProjectAttention.report(r, app: "0.21.4", engine: "0.21.4")
        #expect(t.contains("eps could not be read: bd export exited 1: corrupt manifest") && t.contains("Detail: /code/eps") && t.hasSuffix("Abacus 0.21.4, engine 0.21.4"))
    }
}

@MainActor @Suite struct ProjectsRefreshTests {
    /// Excluding a project, or pressing Refresh, reads the project list again: the "need attention" line followed a stale list.
    @Test func refreshByHandReadsTheProjectListAgain() async throws {
        let (m, r) = try serveModel()
        m.allWorkspaces = true
        await m.refreshByHand()
        let first = count(r, "workspaces")
        await m.refreshByHand()
        #expect(count(r, "workspaces") > first)
    }
}
