import AbacusTestSupport
import Foundation
import Testing
@testable import AbacusKit

// MARK: helpers

final class Factory: @unchecked Sendable {
    private let lock = NSLock()
    private var queue: [ScriptedTransport]
    private(set) var made: [ScriptedTransport] = []
    init(_ q: [ScriptedTransport]) { queue = q }
    func next() throws -> any ServeTransport {
        try lock.withLock {
            guard !queue.isEmpty else { throw AbacusError.launchFailed("no more transports") }
            let t = queue.removeFirst()
            made.append(t)
            return t
        }
    }
    var count: Int { lock.withLock { made.count } }
}

/// A fake server that answers the handshake and hands every other request to `other`.
func fakeServer(maxInFlight: Int = 8, schema: Int = 1, proto: Int = 1, methods: [String]? = nil,
                other: @escaping @Sendable (Sent, ScriptedTransport) -> Void = { _, _ in }) -> ScriptedTransport {
    ScriptedTransport { data, t in
        guard let m = Sent(data), let id = m.id ?? (m.method.hasPrefix("$/") ? 0 : nil) else { return }
        switch m.method {
        case "initialize": t.emit(ScriptedTransport.initializeAnswer(id: id, protocolVersion: proto, schemaVersion: schema, maxInFlight: maxInFlight, methods: methods))
        case "subscribe": t.emit(#"{"jsonrpc":"2.0","id":\#(id),"result":{"active":["tasks"],"schema_version":1}}"#)
        case "shutdown": t.emit(#"{"jsonrpc":"2.0","id":\#(id),"result":{"schema_version":1}}"#)
        default: other(m, t)
        }
    }
}

func ok(_ id: Int, _ result: String = "{}") -> String { #"{"jsonrpc":"2.0","id":\#(id),"result":\#(result)}"# }
func fail(_ id: Int, _ code: String, _ msg: String = "m", extra: String = "") -> String {
    #"{"jsonrpc":"2.0","id":\#(id),"error":{"code":-32000,"message":"\#(msg)","data":{"code":"\#(code)","message":"\#(msg)"\#(extra)}}}"#
}

func fastConfig() -> ServeClient.Config {
    var c = ServeClient.Config()
    c.timeoutGrace = 0.1
    c.backoff = [0.05, 0.05, 0.1]
    c.maxRestartAttempts = 3
    c.exitWait = 0.5
    c.shutdownWait = 1
    return c
}

/// Returns as soon as cond holds. The limit is only for a real failure: every test starts at once, and a busy runner
/// can leave the main actor waiting for seconds.
func eventually(_ seconds: Double = 30, _ cond: @Sendable () async -> Bool) async -> Bool {
    let end = Date().addingTimeInterval(seconds)
    while Date() < end { if await cond() { return true }; try? await Task.sleep(for: .milliseconds(10)) }
    return await cond()
}

// MARK: framing

@Suite struct LineFramerTests {
    @Test func linesAcrossChunksAndBlankLines() {
        var f = LineFramer(maxLine: 100)
        #expect(f.push(Data("ab".utf8)).isEmpty)
        #expect(f.push(Data("c\n\n  \r\nde".utf8)) == [.line(Data("abc".utf8))])
        #expect(f.push(Data("f\ng".utf8)) == [.line(Data("def".utf8))])
        #expect(f.pendingBytes == 1) // "g" has no newline: not a line
    }

    @Test func anOverlongLineIsDroppedOnceAndTheNextOneSurvives() {
        var f = LineFramer(maxLine: 8)
        var out = f.push(Data("0123456789".utf8))       // already over the bound, no newline yet
        out += f.push(Data("more more more".utf8))      // still the same line: nothing buffered
        #expect(f.pendingBytes == 0)
        out += f.push(Data("\nok\n".utf8))
        #expect(out == [.oversize, .line(Data("ok".utf8))])
        // a complete overlong line in one chunk
        out = f.push(Data("123456789\nfine\n".utf8))
        #expect(out == [.oversize, .line(Data("fine".utf8))])
    }

    @Test func aLineExactlyAtTheLimitIsKept() {
        var f = LineFramer(maxLine: 4)
        #expect(f.push(Data("abcd\n".utf8)) == [.line(Data("abcd".utf8))])
    }
}

// MARK: client

@Suite(.serialized) struct ServeClientTests {
    @Test func handshakeSendsProtocolVersionGatesAndSubscribes() async throws {
        let t = fakeServer()
        let c = ServeClient(config: fastConfig()) { t }
        let info = try await c.start()
        #expect(info.initialize.protocolVersion == 1 && info.generation == 1)
        let sent = t.sentMessages
        #expect(sent[0].method == "initialize")
        #expect(sent[0].params["protocol_version"] as? Int == 1)
        #expect((sent[0].params["client"] as? [String: Any])?["name"] as? String == "Abacus")
        #expect(await eventually { t.sentMessages.contains { $0.method == "subscribe" } })
        // the scripted engine offers tasks and workspace only: `agents` is not asked for
        #expect(t.sentMessages.first { $0.method == "subscribe" }?.params["topics"] as? [String] == ["tasks", "workspace"])
        #expect(await c.currentState == .ready)
        await c.shutdown()
    }

    @Test func aNewerSchemaIsRefusedAndNothingElseIsSent() async throws {
        let t = fakeServer(schema: 2)
        let c = ServeClient(config: fastConfig()) { t }
        await #expect(throws: AbacusError.unsupportedSchema(found: 2)) { try await c.start() }
        #expect(t.terminated)
        #expect(t.sentMessages.map(\.method) == ["initialize"])
        #expect(await c.currentState == .failed(.unsupportedSchema(found: 2)))
        // and it does not retry on its own
        try await Task.sleep(for: .milliseconds(200))
        #expect(await c.currentState == .failed(.unsupportedSchema(found: 2)))
    }

    @Test func aDifferentProtocolVersionIsRefused() async throws {
        let c = ServeClient(config: fastConfig()) { fakeServer(proto: 2) }
        await #expect(throws: AbacusError.self) { try await c.start() }
    }

    @Test func requestsGetIncreasingIdsADeadlineAndAnswersMatchByIdOutOfOrder() async throws {
        let t = fakeServer { m, t in
            // answer the first request after the second
            if m.method == "tasks.list" { t.emit(ok(m.id!, #"{"who":"list"}"#)) }
            if m.method == "board" { t.emit(ok(m.id!, #"{"who":"board"}"#)) }
        }
        let c = ServeClient(config: fastConfig()) { t }
        async let a = c.call("tasks.list", nil, timeout: 5, write: false)
        async let b = c.call("board", nil, timeout: 7, write: false)
        let (la, lb) = try await (a, b)
        #expect(String(decoding: la, as: UTF8.self).contains("\"list\"") && String(decoding: lb, as: UTF8.self).contains("\"board\""))
        let reqs = t.sentMessages.filter { $0.method == "tasks.list" || $0.method == "board" }
        #expect(Set(reqs.compactMap(\.id)).count == 2)
        #expect(Set(reqs.compactMap(\.deadlineMs)) == [5000, 7000])
        await c.shutdown()
    }

    @Test func serverErrorsMapByDataCodeAndCarryThePlan() async throws {
        let t = fakeServer { m, t in
            switch m.method {
            case "tasks.show": t.emit(fail(m.id!, "not_found", "no task"))
            case "apply": t.emit(fail(m.id!, "unknown_outcome", "result unknown", extra: #","unknown_outcome":true,"plan_id":"plan_1","outcome":"unknown""#))
            default: t.emit(ok(m.id!))
            }
        }
        let c = ServeClient(config: fastConfig()) { t }
        do { _ = try await c.call("tasks.show", nil, timeout: 5, write: false); Issue.record("should throw") } catch let f as ServeFailure {
            #expect(f.error == .tool(code: .notFound, message: "no task", retryable: false))
        }
        do { _ = try await c.call("apply", nil, timeout: 5, write: true); Issue.record("should throw") } catch let f as ServeFailure {
            #expect(f.error.isUnknownOutcome && f.planID == "plan_1" && f.outcome == "unknown")
        }
        await c.shutdown()
    }

    @Test func aMethodTheServerDoesNotListIsUnavailableWithoutSendingIt() async throws {
        let t = fakeServer(methods: ["initialize", "subscribe", "shutdown"])
        let c = ServeClient(config: fastConfig()) { t }
        await #expect(throws: AbacusError.tool(code: .unsupported, message: "This engine does not offer board.", retryable: false)) {
            try await c.call("board", nil, timeout: 5, write: false)
        }
        #expect(!t.sentMessages.contains { $0.method == "board" })
        await c.shutdown()
    }

    @Test func aSilentReadTimesOutAndIsCancelledOnTheServer() async throws {
        let t = fakeServer() // never answers board
        var cfg = fastConfig(); cfg.timeoutGrace = 0.05
        let c = ServeClient(config: cfg) { t }
        await #expect(throws: AbacusError.timedOut(seconds: 0.1)) { try await c.call("board", nil, timeout: 0.1, write: false) }
        let cancel = t.sentMessages.first { $0.method == "$/cancelRequest" }
        let sent = t.sentMessages.first { $0.method == "board" }
        #expect(cancel != nil && cancel?.params["id"] as? Int == sent?.id)
        await c.shutdown()
    }

    @Test func cancellingTheCallerCancelsTheRequestAndFreesTheSlot() async throws {
        let t = fakeServer(maxInFlight: 1) { m, t in if m.method == "version" { t.emit(ok(m.id!)) } }
        let c = ServeClient(config: fastConfig()) { t }
        let task = Task { try await c.call("board", nil, timeout: 30, write: false) }
        #expect(await eventually { t.sentMessages.contains { $0.method == "board" } })
        task.cancel()
        await #expect(throws: CancellationError.self) { try await task.value }
        #expect(await eventually { t.sentMessages.contains { $0.method == "$/cancelRequest" } })
        // the single slot is free again: the next call goes through
        _ = try await c.call("version", nil, timeout: 5, write: false)
        await c.shutdown()
    }

    @Test func aWriteIsNotCancelledByItsCallerAndTimesOutAsUnknown() async throws {
        let t = fakeServer() // never answers apply
        var cfg = fastConfig(); cfg.timeoutGrace = 0.05
        let c = ServeClient(config: cfg) { t }
        let task = Task { try await c.call("apply", nil, timeout: 0.1, write: true) }
        #expect(await eventually { t.sentMessages.contains { $0.method == "apply" } })
        task.cancel()
        do { _ = try await task.value; Issue.record("should throw") } catch let f as ServeFailure {
            #expect(f.error.isUnknownOutcome)
        }
        #expect(!t.sentMessages.contains { $0.method == "$/cancelRequest" }) // a started write cannot be un-written
        await c.shutdown()
    }

    @Test func atMostMaxInFlightRequestsAreOutstanding() async throws {
        let held = Locked<[Sent]>([])
        let t = fakeServer(maxInFlight: 2) { m, _ in held.mutate { $0.append(m) } }
        let c = ServeClient(config: fastConfig()) { t }
        _ = try await c.start()
        let tasks = (0..<5).map { _ in Task { try await c.call("board", nil, timeout: 30, write: false) } }
        #expect(await eventually { held.value.count == 2 })
        try await Task.sleep(for: .milliseconds(100))
        #expect(held.value.count == 2) // the other three wait in the client, not in the server
        for m in held.value { t.emit(ok(m.id!)) }
        #expect(await eventually { held.value.count == 4 })
        for m in held.value.suffix(2) { t.emit(ok(m.id!)) }
        #expect(await eventually { held.value.count == 5 })
        t.emit(ok(held.value[4].id!))
        for task in tasks { _ = try await task.value }
        await c.shutdown()
    }

    @Test func callsQueuedForASlotDoNotSendToADeadConnection() async throws {
        let first = fakeServer(maxInFlight: 1), second = fakeServer { m, t in t.emit(ok(m.id!, #"{"after":"restart"}"#)) }
        let f = Factory([first, second])
        let c = ServeClient(config: fastConfig()) { try f.next() }
        _ = try await c.start()
        let a = Task { try await c.call("board", nil, timeout: 30, write: false) }      // holds the only slot
        #expect(await eventually { first.sentMessages.contains { $0.method == "board" } })
        let b = Task { try await c.call("version", nil, timeout: 30, write: false) }    // waits for it
        try await Task.sleep(for: .milliseconds(50))
        first.exit(9, signaled: true)
        await #expect(throws: AbacusError.crashed(signal: 9)) { try await a.value }
        // b was never sent to the dead process: it fails at once instead of waiting for its watchdog
        do { _ = try await b.value; Issue.record("should fail") } catch {
            #expect(error as? AbacusError == .tool(code: .timeout, message: "The engine is restarting. Try again in a moment.", retryable: true))
        }
        #expect(!first.sentMessages.contains { $0.method == "version" })
        #expect(await eventually { await c.currentState == .ready })
        await c.shutdown()
    }

    @Test func notificationsArriveOnTheEventStream() async throws {
        let t = fakeServer()
        let c = ServeClient(config: fastConfig()) { t }
        _ = try await c.start()
        t.emit(#"{"jsonrpc":"2.0","method":"tasks.changed","params":{"topic":"tasks","seq":3,"reason":"fingerprint"}}"#)
        var got: ServeNotification?
        for await e in c.events { if case .notification(let n) = e { got = n; break } }
        #expect(got == ServeNotification(method: "tasks.changed", topic: "tasks", seq: 3, reason: "fingerprint"))
        await c.shutdown()
    }

    @Test func idsNotificationsKeepTheirKindFingerprintAndIDs() async throws {
        let t = fakeServer()
        let c = ServeClient(config: fastConfig()) { t }
        _ = try await c.start()
        t.emit(#"{"jsonrpc":"2.0","method":"agents.changed","params":{"topic":"agents","seq":1,"reason":"snapshot","kind":"ids","fingerprint":"abc","changed_ids":["a1","a2"]}}"#)
        var got: ServeNotification?
        for await e in c.events { if case .notification(let n) = e { got = n; break } }
        #expect(got == ServeNotification(method: "agents.changed", topic: "agents", seq: 1, reason: "snapshot", kind: "ids", fingerprint: "abc", changedIds: ["a1", "a2"]))
        await c.shutdown()
    }

    @Test func aDeadChildFailsReadsAsUnknownForWritesAndRestartsWithBackoff() async throws {
        let first = fakeServer(), second = fakeServer()
        let f = Factory([first, second])
        let c = ServeClient(config: fastConfig()) { try f.next() }
        let info1 = try await c.start()
        let read = Task { try await c.call("board", nil, timeout: 30, write: false) }
        let write = Task { try await c.call("apply", nil, timeout: 30, write: true) }
        #expect(await eventually { first.sentMessages.contains { $0.method == "apply" } && first.sentMessages.contains { $0.method == "board" } })
        first.exit(9, signaled: true)
        await #expect(throws: AbacusError.crashed(signal: 9)) { try await read.value }
        do { _ = try await write.value; Issue.record("should throw") } catch let f as ServeFailure { #expect(f.error.isUnknownOutcome) }
        #expect(await eventually { await c.currentState == .ready && f.count == 2 })
        let info2 = await c.info
        #expect(info2?.generation == info1.generation + 1) // plans of the first connection are gone
        await c.shutdown()
    }

    @Test func restartGivesUpAfterTheConfiguredAttempts() async throws {
        let first = fakeServer()
        let f = Factory([first]) // nothing to restart with
        let c = ServeClient(config: fastConfig()) { try f.next() }
        _ = try await c.start()
        first.exit(1)
        #expect(await eventually(5) { if case .failed = await c.currentState { true } else { false } })
    }

    @Test func anOversizeLineDropsTheConnectionAndItRestarts() async throws {
        let first = fakeServer(), second = fakeServer()
        let f = Factory([first, second])
        let c = ServeClient(config: fastConfig()) { try f.next() }
        _ = try await c.start()
        first.emitOversize()
        #expect(await eventually { first.terminated })
        #expect(await eventually { await c.currentState == .ready && f.count == 2 })
        await c.shutdown()
    }

    @Test func shutdownSendsShutdownClosesInputAndDoesNotRestart() async throws {
        let first = fakeServer(), second = fakeServer()
        let f = Factory([first, second])
        let c = ServeClient(config: fastConfig()) { try f.next() }
        _ = try await c.start()
        await c.shutdown()
        #expect(first.sentMessages.contains { $0.method == "shutdown" })
        #expect(first.inputClosed)
        #expect(await c.currentState == .stopped)
        try await Task.sleep(for: .milliseconds(250))
        #expect(f.count == 1)
        await #expect(throws: AbacusError.self) { try await c.call("board", nil, timeout: 1, write: false) }
    }

    @Test func calling_beforeStart_startsTheEngine() async throws {
        let t = fakeServer { m, t in t.emit(ok(m.id!, #"{"x":1}"#)) }
        let c = ServeClient(config: fastConfig()) { t }
        let line = try await c.call("board", nil, timeout: 5, write: false)
        #expect(String(decoding: line, as: UTF8.self).contains("\"x\":1"))
        await c.shutdown()
    }

    @Test func aLaunchFailureIsMappedAndStaysFailedUntilRestart() async throws {
        let f = Factory([])
        let c = ServeClient(config: fastConfig()) { try f.next() }
        await #expect(throws: AbacusError.launchFailed("no more transports")) { try await c.start() }
        #expect(await c.currentState == .failed(.launchFailed("no more transports")))
    }
}

/// Small lock-protected box for test state.
final class Locked<T: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var v: T
    init(_ v: T) { self.v = v }
    var value: T { lock.withLock { v } }
    func mutate(_ f: (inout T) -> Void) { lock.withLock { f(&v) } }
}
