import Foundation

/// Why a local task folder or file could not be read.
public enum LocalTasksError: Error, Equatable, Sendable {
    case noTasks
    case tooLarge(limit: Int)
    case unreadable(file: String, detail: String)

    public var userMessage: String {
        switch self {
        case .noTasks:
            "No local task files found. Choose a folder with .tickets/, tasks.json or Markdown task files."
        case .tooLarge(let limit):
            "Local tasks exceed \(limit >> 20) MiB."
        case .unreadable(let file, let detail):
            "Could not read \(Sanitize.line(file)): \(Sanitize.line(detail))"
        }
    }
}

/// Reads `.tickets/`, `tasks/`, `tasks.json`, `tasks.jsonl` and Markdown task files without subprocesses,
/// so it works in the App Sandbox. It follows the discovery and parsing rules of Go's `internal/localtasks`.
public enum LocalTasksReader {
    static let maxFiles = 4096
    static let maxTotalBytes = 64 << 20
    private static let defaultPriority = 2

    /// Reads a folder or a single task file. A security-scoped bookmark URL is opened for the duration.
    public static func read(_ url: URL, now: Date = Date()) throws -> TaskSourceSnapshot {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }

        let (root, files) = try discover(url.standardizedFileURL)
        var items: [SourceTaskItem] = []
        var seen: Set<String> = []
        var warnings: [String] = []
        var totalBytes = 0

        for file in files {
            let name = file.lastPathComponent
            let data: Data
            let modified: Date
            do {
                let resolved = file.resolvingSymlinksInPath()
                let attributes = try FileManager.default.attributesOfItem(atPath: resolved.path)
                modified = attributes[.modificationDate] as? Date ?? now
                // Checked before reading so one huge file is never loaded.
                totalBytes += (attributes[.size] as? Int) ?? 0
                guard totalBytes <= maxTotalBytes else { throw LocalTasksError.tooLarge(limit: maxTotalBytes) }
                data = try Data(contentsOf: resolved)
            } catch let error as LocalTasksError {
                throw error
            } catch {
                warnings.append("\(Sanitize.line(name)): \(Sanitize.line(error.localizedDescription))")
                continue
            }

            let parsed: [SourceTaskItem]
            if isMarkdown(file) {
                parsed = parseMarkdown(file, data: data, modified: modified)
                if parsed.isEmpty {
                    warnings.append("\(Sanitize.line(name)): no frontmatter or checklist tasks found")
                }
            } else {
                parsed = try parseJSON(file, data: data, modified: modified)
            }
            for item in parsed {
                if seen.insert(item.id).inserted {
                    items.append(item)
                } else {
                    warnings.append("duplicate task id \"\(item.id)\" skipped")
                }
            }
        }

        return TaskSourceSnapshot(
            tracker: Sanitize.line(root.lastPathComponent),
            root: root.path,
            readAt: now,
            items: items,
            warnings: warnings
        )
    }

    // MARK: - Discovery

    private static func isMarkdown(_ url: URL) -> Bool {
        switch url.pathExtension.lowercased() {
        case "md", "markdown": true
        default: false
        }
    }

    private static func isTaskFile(_ url: URL) -> Bool {
        switch url.pathExtension.lowercased() {
        case "md", "markdown", "json", "jsonl", "ndjson": true
        default: false
        }
    }

    private static func discover(_ url: URL) throws -> (root: URL, files: [URL]) {
        var isDirectory: ObjCBool = false
        guard FileManager.default.fileExists(atPath: url.path, isDirectory: &isDirectory) else {
            throw LocalTasksError.noTasks
        }
        if !isDirectory.boolValue {
            guard isTaskFile(url) else { throw LocalTasksError.noTasks }
            return (url.deletingLastPathComponent(), [url])
        }

        let tickets = taskFiles(in: url.appendingPathComponent(".tickets"))
        if !tickets.isEmpty { return (url, tickets) }

        for relative in ["tasks.json", "tasks.jsonl", ".abacus/tasks.json", ".abacus/tasks.jsonl"] {
            let candidate = url.appendingPathComponent(relative)
            var candidateIsDirectory: ObjCBool = false
            if FileManager.default.fileExists(atPath: candidate.path, isDirectory: &candidateIsDirectory),
               !candidateIsDirectory.boolValue {
                return (url, [candidate])
            }
        }

        for directory in [url.appendingPathComponent("tasks"), url] {
            let files = taskFiles(in: directory)
            if !files.isEmpty { return (url, files) }
        }
        throw LocalTasksError.noTasks
    }

    /// Task files under `directory`, skipping hidden entries and not following directory links.
    private static func taskFiles(in directory: URL) -> [URL] {
        guard let walker = FileManager.default.enumerator(atPath: directory.path) else { return [] }
        var paths: [String] = []
        while let relative = walker.nextObject() as? String {
            let isDirectory = walker.fileAttributes?[.type] as? FileAttributeType == .typeDirectory
            if (relative as NSString).lastPathComponent.hasPrefix(".") {
                if isDirectory { walker.skipDescendants() }
                continue
            }
            if !isDirectory, isTaskFile(URL(fileURLWithPath: relative)) {
                paths.append(relative)
                if paths.count >= maxFiles { break }
            }
        }
        return paths.sorted().map { directory.appendingPathComponent($0) }
    }

    // MARK: - JSON

    /// A priority written as a number or as a word such as `"high"`.
    private struct RawPriority: Decodable {
        let value: Int

        init(from decoder: Decoder) throws {
            let container = try decoder.singleValueContainer()
            if let number = try? container.decode(Int.self) {
                value = min(4, max(0, number))
            } else if let text = try? container.decode(String.self) {
                value = LocalTasksReader.priority(text)
            } else {
                value = LocalTasksReader.defaultPriority
            }
        }
    }

    private struct RawTask: Decodable {
        let id, title, name, description, body, status, state, type, issue_type, assignee: String?
        let priority: RawPriority?
        let labels, tags, deps, depends_on, blocked_by: [String]?
        let created_at, created, updated_at, updated, closed_at, closed, defer_until, close_reason: String?
    }

    private struct Envelope: Decodable {
        let tasks: [RawTask]?
        let issues: [RawTask]?
    }

    private static func decodeJSON(_ data: Data) throws -> [RawTask] {
        let decoder = JSONDecoder()
        let first = data.first { !$0.isJSONWhitespace }
        guard let first else { return [] }
        if first == UInt8(ascii: "[") {
            return try decoder.decode([RawTask].self, from: data)
        }
        // Fast-path NDJSON/JSONL: when multiple non-blank lines exist and the first line closes its
        // own object (`}`), decode line-by-line without a wasted full-file `Envelope` parse first.
        let lines = data.split(separator: UInt8(ascii: "\n")).filter { !$0.allSatisfy(\.isJSONWhitespace) }
        if lines.count > 1,
           let firstLineLast = lines[0].last(where: { !$0.isJSONWhitespace }),
           firstLineLast == UInt8(ascii: "}"),
           let tasks = try? lines.map({ try decoder.decode(RawTask.self, from: Data($0)) }) {
            return tasks
        }
        if let envelope = try? decoder.decode(Envelope.self, from: data),
           let tasks = envelope.tasks ?? envelope.issues {
            return tasks
        }
        if lines.count > 1, let tasks = try? lines.map({ try decoder.decode(RawTask.self, from: Data($0)) }) {
            return tasks
        }
        return [try decoder.decode(RawTask.self, from: data)]
    }

    private static func parseJSON(_ file: URL, data: Data, modified: Date) throws -> [SourceTaskItem] {
        let raws: [RawTask]
        do {
            raws = try decodeJSON(data)
        } catch {
            throw LocalTasksError.unreadable(file: file.lastPathComponent, detail: error.localizedDescription)
        }
        let stem = file.deletingPathExtension().lastPathComponent
        return raws.enumerated().map { index, raw in
            var id = clean(raw.id)
            if id.isEmpty { id = "\(stem)-\(index + 1)" }
            let title = clean(firstNonEmpty(raw.title, raw.name))
            return item(
                id: id,
                title: title.isEmpty ? id : title,
                body: firstNonEmpty(raw.description, raw.body),
                status: firstNonEmpty(raw.status, raw.state),
                priority: raw.priority?.value ?? defaultPriority,
                type: firstNonEmpty(raw.type, raw.issue_type),
                assignee: raw.assignee,
                labels: (raw.labels ?? []) + (raw.tags ?? []),
                dependsOn: (raw.deps ?? []) + (raw.depends_on ?? []) + (raw.blocked_by ?? []),
                created: firstNonEmpty(raw.created_at, raw.created),
                updated: firstNonEmpty(raw.updated_at, raw.updated),
                closed: firstNonEmpty(raw.closed_at, raw.closed),
                deferUntil: raw.defer_until,
                closeReason: raw.close_reason,
                modified: modified
            )
        }
    }

    // MARK: - Markdown

    private static func parseMarkdown(_ file: URL, data: Data, modified: Date) -> [SourceTaskItem] {
        var text = String(decoding: data, as: UTF8.self)
        if text.utf8.contains(0x0D) {
            text = text
                .replacingOccurrences(of: "\r\n", with: "\n")
                .replacingOccurrences(of: "\r", with: "\n")
        }
        if text.hasPrefix("\u{FEFF}") { text.unicodeScalars.removeFirst() }
        let stem = file.deletingPathExtension().lastPathComponent

        guard let (frontmatter, body) = splitFrontmatter(text) else {
            return checklist(stem: stem, text: text, modified: modified)
        }
        let lowerStem = stem.lowercased()
        if lowerStem == "tasks" || lowerStem == "todo" {
            let items = checklist(stem: stem, text: body, modified: modified)
            if !items.isEmpty { return items }
        }
        return [ticket(stem: stem, frontmatter: frontmatter, body: body, modified: modified)]
    }

    private static func splitFrontmatter(_ text: String) -> (String, String)? {
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        guard lines.first == "---", let end = lines.dropFirst().firstIndex(of: "---") else { return nil }
        return (lines[1..<end].joined(separator: "\n"), lines[(end + 1)...].joined(separator: "\n"))
    }

    private static func checklist(stem: String, text: String, modified: Date) -> [SourceTaskItem] {
        let cleanStem = Sanitize.line(stem)
        var items: [SourceTaskItem] = []
        for line in text.split(separator: "\n") {
            let utf8 = line.utf8
            var i = utf8.startIndex
            let end = utf8.endIndex
            while i < end, utf8[i] == 0x20 || utf8[i] == 0x09 { utf8.formIndex(after: &i) }
            guard let b0 = nextByte(utf8, &i, end), (b0 == 0x2D || b0 == 0x2A),
                  let b1 = nextByte(utf8, &i, end), b1 == 0x20,
                  let b2 = nextByte(utf8, &i, end), b2 == 0x5B,
                  let b3 = nextByte(utf8, &i, end), (b3 == 0x20 || b3 == 0x78 || b3 == 0x58),
                  let b4 = nextByte(utf8, &i, end), b4 == 0x5D,
                  let b5 = nextByte(utf8, &i, end), (b5 == 0x20 || b5 == 0x09),
                  i < end
            else { continue }
            let title = clean(String(line[i...]))
            if title.isEmpty { continue }
            items.append(item(
                id: "\(cleanStem)-\(items.count + 1)",
                title: title,
                status: b3 == 0x20 ? "open" : "closed",
                modified: modified
            ))
        }
        return items
    }

    private static func nextByte(_ utf8: Substring.UTF8View, _ index: inout Substring.UTF8View.Index, _ end: Substring.UTF8View.Index) -> UInt8? {
        guard index < end else { return nil }
        let value = utf8[index]
        utf8.formIndex(after: &index)
        return value
    }

    private static func ticket(stem: String, frontmatter: String, body: String, modified: Date) -> SourceTaskItem {
        var fields: [String: String] = [:]
        var lists: [String: [String]] = [:]
        var listKey = ""
        for line in frontmatter.split(separator: "\n") {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.isEmpty || trimmed.hasPrefix("#") { continue }
            if trimmed.hasPrefix("- "), !listKey.isEmpty {
                lists[listKey, default: []].append(unquote(String(trimmed.dropFirst(2))))
                continue
            }
            guard let colon = line.firstIndex(of: ":"), colon != line.startIndex else {
                listKey = ""
                continue
            }
            let key = line[..<colon].trimmingCharacters(in: .whitespaces).lowercased()
            let value = line[line.index(after: colon)...].trimmingCharacters(in: .whitespaces)
            listKey = value.isEmpty ? key : ""
            if value.hasPrefix("["), value.hasSuffix("]") {
                lists[key, default: []] += inlineList(value)
            } else if !value.isEmpty {
                fields[key] = unquote(value)
            }
        }
        func list(_ keys: String...) -> [String] {
            keys.flatMap { (lists[$0] ?? []) + inlineList(fields[$0] ?? "") }
        }

        var id = clean(fields["id"])
        if id.isEmpty { id = Sanitize.line(stem) }
        var title = clean(fields["title"])
        var description = body.trimmingCharacters(in: .whitespacesAndNewlines)
        if title.isEmpty {
            var lines = description.split(separator: "\n", omittingEmptySubsequences: false)
            if let heading = lines.firstIndex(where: { $0.hasPrefix("# ") }) {
                title = clean(String(lines[heading].dropFirst(2)))
                lines.remove(at: heading)
                description = lines.joined(separator: "\n")
            }
        }
        return item(
            id: id,
            title: title.isEmpty ? id : title,
            body: description,
            status: firstNonEmpty(fields["status"], fields["state"]),
            priority: fields["priority"].map(priority) ?? defaultPriority,
            type: firstNonEmpty(fields["type"], fields["issue_type"]),
            assignee: fields["assignee"],
            labels: list("labels", "tags"),
            dependsOn: list("deps", "depends_on", "blocked_by"),
            created: firstNonEmpty(fields["created_at"], fields["created"]),
            updated: firstNonEmpty(fields["updated_at"], fields["updated"]),
            closed: firstNonEmpty(fields["closed_at"], fields["closed"]),
            deferUntil: fields["defer_until"],
            closeReason: fields["close_reason"],
            modified: modified
        )
    }

    private static func inlineList(_ value: String) -> [String] {
        var inner = Substring(value.trimmingCharacters(in: .whitespaces))
        if inner.hasPrefix("[") { inner = inner.dropFirst() }
        if inner.hasSuffix("]") { inner = inner.dropLast() }
        return inner.split(separator: ",").map { unquote($0.trimmingCharacters(in: .whitespaces)) }
    }

    private static func unquote(_ value: String) -> String {
        let trimmed = value.trimmingCharacters(in: .whitespaces)
        guard trimmed.count >= 2, let first = trimmed.first, first == trimmed.last,
              first == "\"" || first == "'"
        else { return trimmed }
        return String(trimmed.dropFirst().dropLast())
    }

    // MARK: - Normalizing

    private static func item(
        id: String,
        title: String,
        body: String? = nil,
        status: String? = nil,
        priority: Int = defaultPriority,
        type: String? = nil,
        assignee: String? = nil,
        labels: [String] = [],
        dependsOn: [String] = [],
        created: String? = nil,
        updated: String? = nil,
        closed: String? = nil,
        deferUntil: String? = nil,
        closeReason: String? = nil,
        modified: Date
    ) -> SourceTaskItem {
        let createdDate = date(created) ?? modified
        let assigneeName = clean(assignee)
        let reason = clean(closeReason)
        let kind = clean(type)
        return SourceTaskItem(
            id: id,
            title: title,
            body: Sanitize.text((body ?? "").trimmingCharacters(in: .whitespacesAndNewlines), multiline: true),
            status: Self.status(status),
            priority: priority,
            type: kind.isEmpty ? "task" : kind,
            assignee: assigneeName.isEmpty ? nil : assigneeName,
            labels: unique(labels),
            createdAt: TaskSourceSnapshot.isoTimestamp(createdDate),
            updatedAt: TaskSourceSnapshot.isoTimestamp(date(updated) ?? createdDate),
            closedAt: date(closed).map(TaskSourceSnapshot.isoTimestamp),
            closeReason: reason.isEmpty ? nil : reason,
            dependsOn: unique(dependsOn),
            deferUntil: date(deferUntil).map(TaskSourceSnapshot.isoTimestamp)
        )
    }

    private static func clean(_ value: String?) -> String {
        Sanitize.line((value ?? "").trimmingCharacters(in: .whitespacesAndNewlines))
    }

    private static func unique(_ values: [String]) -> [String] {
        var seen: Set<String> = []
        return values.map { clean($0) }.filter { !$0.isEmpty && seen.insert($0).inserted }
    }

    private static func firstNonEmpty(_ values: String?...) -> String? {
        values.compactMap { $0 }.first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }

    private static func status(_ raw: String?) -> TaskStatus {
        switch (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "in_progress", "in-progress", "doing", "active", "started": .inProgress
        case "blocked", "waiting": .blocked
        case "deferred", "snoozed": .deferred
        case "closed", "done", "completed", "resolved", "wontfix": .closed
        default: .open
        }
    }

    private static func priority(_ raw: String) -> Int {
        let text = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if let number = Int(text) { return min(4, max(0, number)) }
        return switch text {
        case "p0", "urgent", "critical": 0
        case "p1", "high": 1
        case "p3", "low": 3
        case "p4", "backlog", "none": 4
        default: defaultPriority
        }
    }

    /// Zero-`DateFormatter` parser supporting full RFC 3339 plus UTC `YYYY-MM-DD`,
    /// `YYYY-MM-DDTHH:MM:SS`, and `YYYY-MM-DD HH:MM:SS`.
    private static func date(_ raw: String?) -> Date? {
        guard let text = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !text.isEmpty else { return nil }
        if let date = TaskSourceSnapshot.parseRFC3339(text) { return date }
        return parsePlainUTCDate(text)
    }

    private static func parsePlainUTCDate(_ text: String) -> Date? {
        let bytes = text.utf8
        var i = bytes.startIndex
        let end = bytes.endIndex

        func digits(_ count: Int) -> Int? {
            var value = 0
            for _ in 0..<count {
                guard i < end else { return nil }
                let b = bytes[i]
                guard b >= 0x30 && b <= 0x39 else { return nil }
                bytes.formIndex(after: &i)
                value = value * 10 + Int(b - 0x30)
            }
            return value
        }
        func consume(_ expected: UInt8) -> Bool {
            guard i < end, bytes[i] == expected else { return false }
            bytes.formIndex(after: &i)
            return true
        }

        guard let year = digits(4), consume(0x2D),
              let month = digits(2), consume(0x2D),
              let day = digits(2),
              (1...12).contains(month),
              (1...TaskSourceSnapshot.daysInMonth(year: year, month: month)).contains(day)
        else { return nil }

        let hour: Int
        let minute: Int
        let second: Int
        if i == end {
            hour = 0; minute = 0; second = 0
        } else {
            let sep = bytes[i]
            guard sep == 0x54 || sep == 0x20 else { return nil }
            bytes.formIndex(after: &i)
            guard let h = digits(2), consume(0x3A),
                  let m = digits(2), consume(0x3A),
                  let s = digits(2),
                  i == end,
                  (0...23).contains(h), (0...59).contains(m), (0...59).contains(s)
            else { return nil }
            hour = h; minute = m; second = s
        }

        let days = TaskSourceSnapshot.daysFromCivil(year: year, month: month, day: day)
        return Date(timeIntervalSince1970: Double(days * 86_400 + hour * 3600 + minute * 60 + second))
    }
}

private extension UInt8 {
    var isJSONWhitespace: Bool { self == 0x20 || self == 0x09 || self == 0x0A || self == 0x0D }
}
