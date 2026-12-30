import Foundation

/// How the app words an instant the engine reports as an ISO 8601 string: relative to now, never the raw text.
/// A string that is not a date is returned as it came (the caller sanitizes it).
public enum TimeText {
    /// Parses an RFC 3339 / ISO 8601 internet timestamp (`YYYY-MM-DDTHH:MM:SS[.fraction](Z|±HH:MM|±HHMM)`)
    /// directly from UTF-8 bytes without allocating Objective-C `ISO8601DateFormatter` instances.
    public static func parse(_ s: String) -> Date? {
        let bytes = s.utf8
        var i = bytes.startIndex
        let end = bytes.endIndex

        func digit() -> Int? {
            guard i < end else { return nil }
            let b = bytes[i]
            guard b >= 0x30 && b <= 0x39 else { return nil }
            bytes.formIndex(after: &i)
            return Int(b - 0x30)
        }
        func digits(_ count: Int) -> Int? {
            var value = 0
            for _ in 0..<count {
                guard let d = digit() else { return nil }
                value = value * 10 + d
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
              i < end, bytes[i] == 0x54 || bytes[i] == 0x74
        else { return nil }
        bytes.formIndex(after: &i)

        guard let hour = digits(2), consume(0x3A),
              let minute = digits(2), consume(0x3A),
              let second = digits(2)
        else { return nil }

        guard (1...12).contains(month),
              (1...daysInMonth(year: year, month: month)).contains(day),
              (0...23).contains(hour),
              (0...59).contains(minute),
              (0...59).contains(second)
        else { return nil }

        var fractional = 0.0
        if i < end, bytes[i] == 0x2E {
            bytes.formIndex(after: &i)
            var nanos = 0
            var scale = 100_000_000
            var fracDigits = 0
            while let d = digit() {
                fracDigits += 1
                if scale > 0 {
                    nanos += d * scale
                    scale /= 10
                }
            }
            guard fracDigits > 0 else { return nil }
            fractional = Double(nanos) / 1_000_000_000.0
        }

        guard i < end else { return nil }
        let tzByte = bytes[i]
        let offsetSeconds: Int
        if tzByte == 0x5A || tzByte == 0x7A {
            bytes.formIndex(after: &i)
            offsetSeconds = 0
        } else if tzByte == 0x2B || tzByte == 0x2D {
            bytes.formIndex(after: &i)
            let sign = tzByte == 0x2B ? 1 : -1
            guard let tzH = digits(2), (0...23).contains(tzH) else { return nil }
            let tzM: Int
            if i == end {
                tzM = 0
            } else {
                _ = consume(0x3A)
                guard let m = digits(2), (0...59).contains(m) else { return nil }
                tzM = m
            }
            offsetSeconds = sign * (tzH * 3600 + tzM * 60)
        } else {
            return nil
        }
        guard i == end else { return nil }

        let days = daysFromCivil(year: year, month: month, day: day)
        let wholeSeconds = days * 86_400 + hour * 3600 + minute * 60 + second - offsetSeconds
        return Date(timeIntervalSince1970: Double(wholeSeconds) + fractional)
    }

    private static func daysInMonth(year: Int, month: Int) -> Int {
        switch month {
        case 1, 3, 5, 7, 8, 10, 12: return 31
        case 4, 6, 9, 11: return 30
        case 2:
            let leap = (year % 4 == 0 && year % 100 != 0) || year % 400 == 0
            return leap ? 29 : 28
        default: return 0
        }
    }

    /// Howard Hinnant's civil-to-days Gregorian epoch formula (days since 1970-01-01).
    private static func daysFromCivil(year: Int, month: Int, day: Int) -> Int {
        let y = month <= 2 ? year - 1 : year
        let era = (y >= 0 ? y : y - 399) / 400
        let yoe = y - era * 400
        let doy = (153 * (month + (month > 2 ? -3 : 9)) + 2) / 5 + day - 1
        let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy
        return era * 146_097 + doe - 719_468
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
        guard !attention.isEmpty, !lines.isEmpty else { return lines }
        var suppressed = Set<String>(minimumCapacity: attention.count * 2)
        for item in attention {
            suppressed.insert(item)
            var searchStart = item.startIndex
            while let range = item.range(of: ": ", range: searchStart..<item.endIndex) {
                suppressed.insert(String(item[range.upperBound...]))
                searchStart = range.upperBound
            }
        }
        return lines.filter { !suppressed.contains($0) }
    }
}
