import AbacusKit
import Foundation
import Observation

/// Loads one report. At most one read in flight (the TUI rule); a failed refresh keeps the last good value
/// on screen next to the error instead of blanking it.
@MainActor @Observable
public final class Loader<Value: Sendable> {
    public private(set) var value: Value?
    public private(set) var error: AbacusError?
    public private(set) var isLoading = false
    public private(set) var refreshedAt: Date?
    public var fetch: @Sendable () async throws -> Value
    /// When set and the new value equals the shown one, the shown one is kept: a refresh that found nothing new
    /// must not make a list of thousands of rows redraw (the 30 second tick and every live notice do this).
    public var same: (@Sendable (Value, Value) -> Bool)?
    private var again = false
    private let now: @Sendable () -> Date

    public init(now: @escaping @Sendable () -> Date = { Date() }, fetch: @escaping @Sendable () async throws -> Value) {
        self.fetch = fetch
        self.now = now
    }

    public func refresh() async {
        // one read in flight; a request that arrives meanwhile (a new query) runs once after it
        guard !isLoading else { again = true; return }
        isLoading = true
        defer { isLoading = false }
        defer { if again { again = false; Task { await refresh() } } }
        do {
            let v = try await fetch()
            if let old = value, let same, same(old, v) {} else { value = v }
            error = nil
            refreshedAt = now()
        } catch let e as AbacusError {
            error = e
        } catch is CancellationError {
            // a cancelled read changes nothing
        } catch {
            self.error = .malformedOutput(String(describing: error))
        }
    }

    public func reset() {
        value = nil
        error = nil
    }
}
