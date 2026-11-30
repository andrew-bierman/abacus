import Foundation

/// The plan's time to live, read from `expires_at` (the server's clock, shown against this Mac's).
public enum PlanExpiry {
    public static func date(_ s: String?) -> Date? {
        guard let s else { return nil }
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        if let d = f.date(from: s) { return d }
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f.date(from: s)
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
