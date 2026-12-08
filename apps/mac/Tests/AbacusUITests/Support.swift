import AbacusKit
import Foundation

actor ScriptedRunner: CommandRunning {
    enum Reply: Sendable { case json(String, exit: Int32), error(AbacusError) }
    private(set) var requests: [CommandRequest] = []
    private var replies: [Reply]
    private let gate: Gate?

    final class Gate: @unchecked Sendable {
        private let lock = NSLock(); private var waiters: [CheckedContinuation<Void, Never>] = []; private var open = false
        func wait() async { await withCheckedContinuation { c in lock.lock(); if open { lock.unlock(); c.resume() } else { waiters.append(c); lock.unlock() } } }
        func release() { lock.lock(); open = true; let w = waiters; waiters = []; lock.unlock(); w.forEach { $0.resume() } }
    }

    init(_ replies: [Reply], gate: Gate? = nil) { self.replies = replies; self.gate = gate }

    func run(_ request: CommandRequest) async throws -> CommandResult {
        requests.append(request)
        if let gate { await gate.wait() }
        guard !replies.isEmpty else { throw AbacusError.launchFailed("no reply") }
        switch replies.removeFirst() {
        case .json(let s, let exit): return CommandResult(exitCode: exit, stdout: Data(s.utf8))
        case .error(let e): throw e
        }
    }
}

enum J {
    static let digest = String(repeating: "a", count: 64)
    static let dryRun = #"{"schema_version":1,"dry_run":true,"argv":["bd","close","ac-1"],"change":["close task ac-1"],"plan_digest":"\#(digest)"}"#
    static let applied = #"{"schema_version":1,"applied":true,"plan_digest":"\#(digest)","result":{"id":"ac-1"}}"#
    static let unknown = #"{"schema_version":1,"error":{"code":"unknown_outcome","message":"result unknown: timed out; refresh before retrying","unknown_outcome":true}}"#
    static let leases = #"{"schema_version":1,"domain":"leases","title":"Leases","state":"not-connected","reason":"no lease tool","how_to_connect":"Run setup","leases":[]}"#
    /// A `tasks.list` answer as the engine's wire line (what a stubbed serve call returns).
    static var taskListReply: String { taskListReply(ids: ["a-1", "a-2"]) }
    static func taskListReply(ids: [String], progress: (done: Int, total: Int)? = nil) -> String { #"{"jsonrpc":"2.0","id":1,"result":"# + taskList(ids: ids, progress: progress) + #"}"# }
    static func taskList(ids: [String], progress: (done: Int, total: Int)? = nil) -> String {
        let rows = ids.map { #"{"id":"\#($0)","title":"t \#($0)","status":"open","priority":1}"# }.joined(separator: ",")
        let reading = progress.map { #","progress":{"done":\#($0.done),"total":\#($0.total)}"# } ?? ""
        return #"{"schema_version":1,"domain":"tasks","title":"Task list","state":"connected","matched":\#(ids.count),"preset":"open","ready":0,"rows":[\#(rows)],"sort":"priority","total":\#(ids.count)\#(reading)}"#
    }
}
