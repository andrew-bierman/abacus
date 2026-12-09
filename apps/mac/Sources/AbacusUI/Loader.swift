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
    /// `value` is what was read so far of a read still in flight (a first read of many projects), not its answer.
    public private(set) var isPartial = false
    /// When the read in flight started: what the "still working" state of a screen counts from.
    public private(set) var loadingSince: Date?
    public private(set) var refreshedAt: Date?
    public var fetch: @Sendable () async throws -> Value
    /// When set and the new value equals the shown one, the shown one is kept: a refresh that found nothing new
    /// must not make a list of thousands of rows redraw (the 30 second tick and every live notice do this).
    public var same: (@Sendable (Value, Value) -> Bool)?
    private var again = false
    /// Bumped by `restart`: a read that was started before it finishes into nothing.
    private var generation = 0
    private let now: @Sendable () -> Date

    public init(now: @escaping @Sendable () -> Date = { Date() }, fetch: @escaping @Sendable () async throws -> Value) {
        self.fetch = fetch
        self.now = now
    }

    /// Callers waiting on the read in flight (`refresh(joining:)`).
    private var joiners: [CheckedContinuation<Void, Never>] = []

    /// `joining`: a read already in flight answers this request too (several windows asking for the same report after the
    /// same notice share one read); otherwise a request that arrives meanwhile runs once after it.
    public func refresh(joining: Bool = false) async {
        if isLoading, joining { await withCheckedContinuation { joiners.append($0) }; return }
        // one read in flight; a request that arrives meanwhile (a new query) runs once after it
        guard !isLoading else { again = true; return }
        isLoading = true
        loadingSince = now()
        let mine = generation
        defer {
            let waiting = joiners; joiners = []
            waiting.forEach { $0.resume() }
        }
        defer {
            if mine == generation {
                isLoading = false
                loadingSince = nil
                if again { again = false; Task { await refresh() } }
            }
        }
        do {
            let v = try await fetch()
            guard mine == generation else { return }
            if let old = value, let same, same(old, v) {} else { value = v }
            error = nil
            isPartial = false
            refreshedAt = now()
        } catch let e as AbacusError {
            if mine == generation { error = e; isPartial = false }
        } catch is CancellationError {
            // a cancelled read changes nothing
        } catch {
            // Something that is not an engine answer failed (a task id this engine cannot look up, say): say so by its kind.
            if mine == generation { self.error = error is TaskChange.Invalid ? Self.unavailable : .malformedOutput("unexpected \(type(of: error))") }
        }
    }

    /// An id from All workspaces ("project:id") is not one this engine can look up.
    static var unavailable: AbacusError { .tool(code: .usage, message: "This task cannot be looked up here. Choose it again.", retryable: false) }

    /// Shows `e` without asking the engine (a read that cannot be made from this view).
    public func fail(_ e: AbacusError) {
        error = e
        isPartial = false
        refreshedAt = now()
    }

    /// Shows what the read in flight has so far, while there is nothing better on screen. The real answer replaces it.
    public func showPartial(_ v: Value) {
        guard isLoading, value == nil || isPartial else { return }
        value = v
        isPartial = true
    }

    /// Gives up on the read in flight (a screen that has waited too long: its answer is dropped when it comes) and reads again.
    public func restart() async {
        generation += 1
        isLoading = false
        loadingSince = nil
        again = false
        await refresh()
    }

    public func reset() {
        value = nil
        error = nil
        isPartial = false
    }
}

/// What a screen says while it waits for its first data: first a plain "loading", and after `slowAfter` seconds
/// that it is still working, what for, and a way to try again. A wait never looks like a frozen screen.
public enum LoadPhase: Equatable, Sendable {
    case working
    case slow(seconds: Int)

    public static let slowAfter: TimeInterval = 15

    public init(since: Date?, now: Date) {
        guard let since, now.timeIntervalSince(since) >= Self.slowAfter else { self = .working; return }
        self = .slow(seconds: Int(now.timeIntervalSince(since)))
    }
}
