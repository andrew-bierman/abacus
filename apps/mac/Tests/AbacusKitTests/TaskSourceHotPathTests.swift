import Foundation
import Testing
@testable import AbacusKit

@Suite struct TaskSourceHotPathTests {
    // MARK: - Zero-formatter RFC 3339 parse & UTC serialize parity

    @Test func parseAndSerializeRFC3339MatchISO8601DateFormatterExactly() throws {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime]
        formatter.timeZone = TimeZone(secondsFromGMT: 0)

        let timestamps = [
            "1969-12-31T23:59:59Z",
            "1970-01-01T00:00:00Z",
            "2000-02-29T12:34:56Z",
            "2024-02-29T23:59:59Z",
            "2026-12-30T06:15:42Z",
            "2027-01-15T00:00:00Z",
        ]
        for raw in timestamps {
            let parsed = try #require(TaskSourceSnapshot.parseRFC3339(raw))
            let expected = try #require(formatter.date(from: raw))
            #expect(parsed == expected, "parse mismatch for \(raw)")
            #expect(TaskSourceSnapshot.isoTimestamp(parsed) == raw, "serialize mismatch for \(raw)")
        }

        // Offset & fractional timestamps parse cleanly.
        let offset = try #require(TaskSourceSnapshot.parseRFC3339("2026-12-30T01:15:42-05:00"))
        let compactOffset = try #require(TaskSourceSnapshot.parseRFC3339("2026-12-30T01:15:42-0500"))
        let utc = try #require(TaskSourceSnapshot.parseRFC3339("2026-12-30T06:15:42Z"))
        #expect(offset == utc)
        #expect(compactOffset == utc)

        let frac = try #require(TaskSourceSnapshot.parseRFC3339("2026-12-30T06:15:42.500Z"))
        #expect(abs(frac.timeIntervalSince(utc) - 0.5) < 1e-6)

        // Impossible dates and malformed offsets are rejected.
        #expect(TaskSourceSnapshot.parseRFC3339("2026-02-29T00:00:00Z") == nil)
        #expect(TaskSourceSnapshot.parseRFC3339("1900-02-29T00:00:00Z") == nil)
        #expect(TaskSourceSnapshot.parseRFC3339("2026-12-30T24:00:00Z") == nil)
        #expect(TaskSourceSnapshot.parseRFC3339("2026-12-30T06:15:42+05") == nil)
        #expect(TaskSourceSnapshot.parseRFC3339("2026-12-30T06:15:42+05:0") == nil)
        #expect(TaskSourceSnapshot.parseRFC3339("not-a-date") == nil)
    }

    // MARK: - Pre-parsed TaskQuery filtering, Schwartzian title sort & Kanban column keys

    @Test func preParsedQueryFiltersStructuredAndTextTermsAndSortsByTitleCaseInsensitively() {
        let now = Date(timeIntervalSince1970: 1_798_610_400)
        let snapshot = TaskSourceSnapshot(
            tracker: "test",
            root: "/tmp/test",
            readAt: now,
            items: [
                SourceTaskItem(id: "t-1", title: "zebra fix", status: .open, projectStatus: "In Review!!", priority: 2, type: "bug", assignee: "sam", labels: ["UI", "ios"], workspace: "abacus"),
                SourceTaskItem(id: "t-2", title: "Alpha feature", status: .open, projectStatus: "  Ready / Next  ", priority: 1, type: "feature", assignee: "alex", labels: ["core"], workspace: "abacus"),
                SourceTaskItem(id: "t-3", title: "beta chore", status: .inProgress, projectStatus: "---", priority: 3, type: "chore", assignee: "sam", labels: ["ios"], workspace: "other"),
            ]
        )

        let byTitle = snapshot.toTaskListReport(query: TaskQuery(sort: "title", preset: "all"))
        #expect(byTitle.rows.map(\.id) == ["t-2", "t-3", "t-1"])

        let filtered = snapshot.toTaskListReport(query: TaskQuery(query: "assignee:sam label:ios abacus zebra", preset: "all"))
        #expect(filtered.rows.map(\.id) == ["t-1"])

        let kanban = snapshot.toKanbanReport(query: KanbanQuery(group: "project_status", closed: true))
        let keys = (kanban.columns ?? []).map(\.key)
        #expect(keys == ["ready_next", "in_review", "status"])
    }

    // MARK: - LocalTasksReader plain dates, LF-only markdown, and NDJSON fast path

    @Test func localTasksReaderParsesPlainDatesAndFastPathNDJSONAndChecklists() throws {
        let now = Date(timeIntervalSince1970: 1_798_610_400)
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("local-hotpath-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: root.appendingPathComponent(".tickets"), withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }

        try """
        ---
        id: d-1
        title: Date formats
        created_at: 2026-12-01 08:30:00
        updated_at: 2026-12-02T09:45:15
        defer_until: 2027-01-15
        ---
        Body line
        """.write(to: root.appendingPathComponent(".tickets/d-1.md"), atomically: true, encoding: .utf8)

        let snap = try LocalTasksReader.read(root, now: now)
        let item = try #require(snap.items.first)
        #expect(item.createdAt == "2026-12-01T08:30:00Z")
        #expect(item.updatedAt == "2026-12-02T09:45:15Z")
        #expect(item.deferUntil == "2027-01-15T00:00:00Z")

        // Verify NDJSON multi-line fast path.
        let jsonlRoot = FileManager.default.temporaryDirectory.appendingPathComponent("local-jsonl-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: jsonlRoot, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: jsonlRoot) }
        try """
        {"id":"j-1","title":"First","status":"open","priority":"high"}
        {"id":"j-2","title":"Second","status":"done","priority":3}
        """.write(to: jsonlRoot.appendingPathComponent("tasks.jsonl"), atomically: true, encoding: .utf8)

        let jsonlSnap = try LocalTasksReader.read(jsonlRoot, now: now)
        #expect(jsonlSnap.items.map(\.id) == ["j-1", "j-2"])
        #expect(jsonlSnap.items.map(\.priority) == [1, 3])
        #expect(jsonlSnap.items.map(\.status) == [.open, .closed])
    }
}
