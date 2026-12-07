import Foundation

/// How the app words an instant the engine reports as an ISO 8601 string: relative to now, never the raw text.
/// A string that is not a date is returned as it came (the caller sanitizes it).
public enum TimeText {
    public static func parse(_ s: String) -> Date? {
        let plain = ISO8601DateFormatter()
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return plain.date(from: s) ?? fractional.date(from: s)
    }

    /// "5m", "1h 12m", "3d": the size of a gap, no direction.
    public static func span(_ seconds: TimeInterval) -> String {
        let s = Int(abs(seconds))
        if s < 60 { return "\(s)s" }
        let m = s / 60
        if m < 60 { return "\(m)m" }
        let h = m / 60
        if h < 48 { return m % 60 == 0 ? "\(h)h" : "\(h)h \(m % 60)m" }
        return "\(h / 24)d"
    }

    /// "5m ago", "in 1h 12m", "just now".
    public static func relative(_ iso: String, now: Date = Date()) -> String {
        guard let d = parse(iso) else { return iso }
        let gap = d.timeIntervalSince(now)
        if abs(gap) < 10 { return "just now" }
        return gap < 0 ? "\(span(gap)) ago" : "in \(span(gap))"
    }

    /// "resets in 1h 12m", or "reset" once the moment has passed.
    public static func resets(_ iso: String, now: Date = Date()) -> String {
        guard let d = parse(iso) else { return "resets \(iso)" }
        return d <= now ? "reset" : "resets in \(span(d.timeIntervalSince(now)))"
    }
}

/// Column sizing for the Kanban board: columns share the width when they fit and scroll sideways when they do not.
public enum KanbanLayout {
    public static let minColumn = Double(Layout.kanbanColumn.min)
    public static let maxColumn = Double(Layout.kanbanColumn.max)
    public static func columnWidth(available: Double, count: Int, spacing: Double = Space.md, padding: Double = 2 * Space.md) -> Double {
        guard count > 0 else { return maxColumn }
        let share = (available - padding - spacing * Double(count - 1)) / Double(count)
        return min(maxColumn, max(minColumn, share))
    }
}

/// Doctor lines: a domain line that only repeats an attention line is shown once.
public enum DoctorLines {
    public static func distinct(_ lines: [String], besides attention: [String]) -> [String] {
        lines.filter { l in !attention.contains { $0 == l || $0.hasSuffix(": " + l) } }
    }
}
