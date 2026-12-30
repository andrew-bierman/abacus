import Foundation

/// The plan's time to live, read from `expires_at` (the server's clock, shown against this Mac's).
public enum PlanExpiry {
    /// Parses an RFC 3339 plan expiration timestamp without allocating `ISO8601DateFormatter` on each tick.
    public static func date(_ s: String?) -> Date? {
        guard let s, !s.isEmpty else { return nil }
        // Match ISO8601DateFormatter: reject leading/trailing whitespace.
        guard let first = s.utf8.first, let last = s.utf8.last,
              first != 0x20, first != 0x09, first != 0x0A, first != 0x0D,
              last != 0x20, last != 0x09, last != 0x0A, last != 0x0D
        else { return nil }
        return ProbeRFC3339.parse(s)
    }

    /// Seconds left, never negative; nil when the plan has no usable `expires_at`.
    public static func remaining(_ expiresAt: String?, now: Date) -> TimeInterval? {
        date(expiresAt).map { max(0, $0.timeIntervalSince(now)) }
    }

    /// `9:41`, `0:05`; at most `99:59` (a plan lives ten minutes, a hostile value does not stretch the layout).
    public static func clock(_ seconds: TimeInterval) -> String {
        let t = Int(min(max(0, seconds.rounded(.up)), 99 * 60 + 59))
        return "\(t / 60):" + (t % 60 < 10 ? "0" : "") + "\(t % 60)"
    }
}
