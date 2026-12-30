import Foundation
import Testing
@testable import AbacusKit

@Suite struct LocalTasksReaderTests {
    private let now = Date(timeIntervalSince1970: 1_798_545_600) // 2026-12-29T12:00:00Z

    private func folder(_ files: [String: String]) throws -> URL {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("local-tasks-\(UUID().uuidString)")
        for (path, contents) in files {
            let url = root.appendingPathComponent(path)
            try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try Data(contents.utf8).write(to: url)
        }
        return root
    }

    @Test func readsTicketsBeforeAnyOtherSource() throws {
        let root = try folder([
            ".tickets/a.md": "---\nid: a\nstatus: open\npriority: 1\ntags: [ui, \"ui\", core]\ndeps:\n  - b\n---\n# First ticket\n\nDetails\n",
            ".tickets/b.md": "---\nstatus: in-progress\ntype: bug\nassignee: sam\n---\n# Second\n",
            ".tickets/c.md": "---\ntitle: Later\ndefer_until: 2027-01-15\n---\n",
            ".tickets/.hidden.md": "- [ ] ignored\n",
            "tasks.json": "[{\"id\":\"ignored\"}]",
        ])
        defer { try? FileManager.default.removeItem(at: root) }

        let snapshot = try LocalTasksReader.read(root, now: now)
        #expect(snapshot.items.map(\.id) == ["a", "b", "c"])
        #expect(snapshot.items[0].title == "First ticket")
        #expect(snapshot.items[0].body == "Details")
        #expect(snapshot.items[0].labels == ["ui", "core"])
        #expect(snapshot.items[1].status == .inProgress)
        #expect(snapshot.items[1].type == "bug")
        #expect(snapshot.items[1].assignee == "sam")

        let report = snapshot.toTaskListReport(query: TaskQuery(preset: "all"))
        let rows = Dictionary(uniqueKeysWithValues: report.rows.map { ($0.id, $0) })
        #expect(rows["a"]?.blocked == true)
        #expect(rows["b"]?.blocks == 1)
        #expect(rows["c"]?.ready == nil)
        #expect(rows["c"]?.deferUntil == "2027-01-15T00:00:00Z")
        #expect(report.ready == 0)
    }

    @Test(arguments: [
        #"[{"id":"x","title":"One","priority":"high"},{"name":"Two","state":"done"}]"#,
        #"{"tasks":[{"id":"x","title":"One","priority":1},{"name":"Two","status":"closed"}]}"#,
        "{\"id\":\"x\",\"title\":\"One\",\"priority\":1}\n{\"name\":\"Two\",\"status\":\"done\"}\n",
    ])
    func readsEveryJSONShape(_ json: String) throws {
        let root = try folder(["tasks.json": json])
        defer { try? FileManager.default.removeItem(at: root) }

        let items = try LocalTasksReader.read(root, now: now).items
        #expect(items.map(\.id) == ["x", "tasks-2"])
        #expect(items.map(\.title) == ["One", "Two"])
        #expect(items.map(\.priority) == [1, 2])
        #expect(items.map(\.status) == [.open, .closed])
    }

    @Test func readsChecklistsAndSkipsFrontmatterInTodoFiles() throws {
        let root = try folder([
            "TODO.md": "\u{FEFF}---\r\ntitle: Plan\r\n---\r\n- [ ]\tTabbed\r\n  * [X] Done one\r\n- [] not a task\r\n",
            "notes.md": "no tasks here\n",
        ])
        defer { try? FileManager.default.removeItem(at: root) }

        let snapshot = try LocalTasksReader.read(root, now: now)
        #expect(snapshot.items.map(\.id) == ["TODO-1", "TODO-2"])
        #expect(snapshot.items.map(\.title) == ["Tabbed", "Done one"])
        #expect(snapshot.items.map(\.status) == [.open, .closed])
        #expect(snapshot.warnings == ["notes.md: no frontmatter or checklist tasks found"])
    }

    @Test func reportsMissingAndBrokenSources() throws {
        let empty = try folder(["readme.txt": "nothing"])
        let broken = try folder(["tasks.json": "{not json"])
        defer {
            try? FileManager.default.removeItem(at: empty)
            try? FileManager.default.removeItem(at: broken)
        }

        #expect(throws: LocalTasksError.noTasks) { try LocalTasksReader.read(empty) }
        #expect {
            try LocalTasksReader.read(broken)
        } throws: { error in
            guard case .unreadable(let file, _) = error as? LocalTasksError else { return false }
            return file == "tasks.json"
        }
    }
}
