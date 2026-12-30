import Foundation

public struct ServeInfo: Sendable, Equatable {
    public var initialize: ServeInitialize {
        didSet { methodSet = initialize.capabilities.methods.map(Set.init) }
    }
    /// Counts connections: a plan id is only good on the connection that made it.
    public var generation: Int
    private var methodSet: Set<String>?

    public init(initialize: ServeInitialize, generation: Int) {
        self.initialize = initialize
        self.generation = generation
        self.methodSet = initialize.capabilities.methods.map(Set.init)
    }
    public func supports(_ method: String) -> Bool { methodSet?.contains(method) ?? false }
    public var limits: ServeLimits { initialize.capabilities.limits }

    public static func == (lhs: ServeInfo, rhs: ServeInfo) -> Bool {
        lhs.initialize == rhs.initialize && lhs.generation == rhs.generation
    }
}

public enum ServeState: Sendable, Equatable {
    case idle, starting, ready, restarting(attempt: Int), failed(AbacusError), stopped
}

public enum ServeEvent: Sendable, Equatable {
    case state(ServeState)
    case notification(ServeNotification)
}

/// A failed request, with what the server said about the plan it concerned.
public struct ServeFailure: Error, Equatable, Sendable {
    public var error: AbacusError
    public var planID: String?
    public var outcome: String?
    public init(error: AbacusError, planID: String? = nil, outcome: String? = nil) { self.error = error; self.planID = planID; self.outcome = outcome }
}

/// The seam view-model tests replace with a transcript replayer.
public protocol ServeCalling: Sendable {
    var events: AsyncStream<ServeEvent> { get }
    var info: ServeInfo? { get async }
    func start() async throws -> ServeInfo
    /// Returns the whole response line (`{"jsonrpc":..,"result":..}`). Throws `ServeFailure`, `AbacusError`
    /// or `CancellationError`. A `write` is never cancelled by the caller: once sent it runs to an answer.
    func call(_ method: String, _ params: Params?, timeout: TimeInterval?, write: Bool) async throws -> Data
    func shutdown() async
}

struct Reply<T: Decodable>: Decodable { var result: T }

public extension ServeCalling {
    func call<T: Decodable & Sendable>(_ type: T.Type, _ method: String, _ params: Params? = nil, timeout: TimeInterval? = nil) async throws -> T {
        let line = try await call(method, params, timeout: timeout, write: false)
        do { return try Contract.decoder.decode(Reply<T>.self, from: line).result } catch {
            throw AbacusError.unreadable(method, error)
        }
    }
}

/// JSON-RPC 2.0 over a child process, per docs/serve-protocol.md.
public actor ServeClient: ServeCalling {
    public struct Config: Sendable {
        public var clientName = "Abacus"
        public var clientVersion = "0"
        public var handshakeTimeout: TimeInterval = 15
        public var readTimeout: TimeInterval = 30
        public var writeTimeout: TimeInterval = 120
        /// Past the server's own deadline the client stops waiting (and cancels, for a read).
        public var timeoutGrace: TimeInterval = 3
        public var backoff: [TimeInterval] = [0.5, 1, 2, 4, 8, 16, 30]
        public var maxRestartAttempts = 7
        /// What the app follows; only the ones the engine lists in `capabilities.topics` are asked for.
        public var topics = ["tasks", "workspace", "agents"]
        public var shutdownWait: TimeInterval = 6
        public var exitWait: TimeInterval = 3
        public init() {}
    }

    private final class Box: @unchecked Sendable {
        private let lock = NSLock()
        private var cont: CheckedContinuation<Data, Error>?
        private var early: Result<Data, Error>?
        func wait() async throws -> Data {
            try await withCheckedThrowingContinuation { c in
                lock.lock()
                if let e = early { lock.unlock(); c.resume(with: e) } else { cont = c; lock.unlock() }
            }
        }
        func finish(_ r: Result<Data, Error>) {
            lock.lock()
            if let c = cont { cont = nil; lock.unlock(); c.resume(with: r) }
            else { if early == nil { early = r }; lock.unlock() }
        }
    }

    private struct Entry { var box: Box; var write: Bool; var slot: Bool }

    private struct Header: Decodable {
        var id: Int?
        var method: String?
        var error: ServeErrorObject?
        var params: Note?
        struct Note: Decodable { var topic: String?; var seq: Int?; var reason: String?; var kind: String?; var fingerprint: String?; var changedIds: [String]? }
        enum K: String, CodingKey { case id, method, error, params }
        init(from d: Decoder) throws {
            let c = try d.container(keyedBy: K.self)
            id = try? c.decode(Int.self, forKey: .id)
            method = try? c.decode(String.self, forKey: .method)
            error = try? c.decode(ServeErrorObject.self, forKey: .error)
            params = try? c.decode(Note.self, forKey: .params)
        }
    }

    public nonisolated let events: AsyncStream<ServeEvent>
    private let eventsOut: AsyncStream<ServeEvent>.Continuation
    private let config: Config
    private let makeTransport: @Sendable () throws -> any ServeTransport
    private let encoder = JSONEncoder.compact

    private var transport: (any ServeTransport)?
    private var state: ServeState = .idle
    private var currentInfo: ServeInfo?
    private var generation = 0
    private var nextID = 1
    private var pending: [Int: Entry] = [:]
    private var slotsFree = 8
    private var slotWaiters: [(UUID, CheckedContinuation<Void, Error>)] = []
    private var connecting: Task<ServeInfo, Error>?
    private var restartTask: Task<Void, Never>?
    private var exitWaiters: [CheckedContinuation<Void, Never>] = []
    private var closing = false
    private var childGone = true

    public init(config: Config = .init(), makeTransport: @escaping @Sendable () throws -> any ServeTransport) {
        self.config = config
        self.makeTransport = makeTransport
        (events, eventsOut) = AsyncStream.makeStream(bufferingPolicy: .bufferingNewest(64))
    }

    public var info: ServeInfo? { currentInfo }
    public var currentState: ServeState { state }

    private func set(_ s: ServeState) {
        guard s != state else { return }
        state = s
        eventsOut.yield(.state(s))
    }

    // MARK: lifecycle

    @discardableResult
    public func start() async throws -> ServeInfo {
        if case .ready = state, let i = currentInfo { return i }
        if let t = connecting { return try await t.value }
        closing = false
        restartTask?.cancel(); restartTask = nil
        let t = Task { try await self.connect() }
        connecting = t
        defer { connecting = nil }
        return try await t.value
    }

    private func connect() async throws -> ServeInfo {
        guard !closing else { throw AbacusError.launchFailed("The engine was stopped.") } // `shutdown` ran before this did
        set(.starting)
        let t: any ServeTransport
        let stream: AsyncStream<TransportEvent>
        do {
            t = try makeTransport()
            stream = try t.start()
        } catch let e as AbacusError {
            set(.failed(e)); throw e
        } catch {
            let e = AbacusError.launchFailed(error.localizedDescription); set(.failed(e)); throw e
        }
        transport = t
        childGone = false
        generation += 1
        let gen = generation
        slotsFree = 8
        Task { [weak self] in
            for await ev in stream { await self?.handle(ev, generation: gen) }
        }
        do {
            let line = try await rawCall("initialize", ["protocol_version": 1, "client": ["name": .string(config.clientName), "version": .string(config.clientVersion)]],
                                         timeout: config.handshakeTimeout, write: false, gated: false)
            let init_ = try Contract.decoder.decode(Reply<ServeInitialize>.self, from: line).result
            guard init_.protocolVersion == 1 else { throw AbacusError.unsupportedSchema(found: init_.protocolVersion) }
            guard init_.schemaVersion <= Contract.supportedSchemaVersion else { throw AbacusError.unsupportedSchema(found: init_.schemaVersion) }
            slotsFree = max(1, min(8, init_.capabilities.limits.maxInFlight))
            let info = ServeInfo(initialize: init_, generation: gen)
            currentInfo = info
            set(.ready)
            let offered = Set(init_.capabilities.topics ?? ["tasks", "workspace"])
            let topics = config.topics.filter(offered.contains)
            if init_.capabilities.methods?.contains("subscribe") == true, !topics.isEmpty {
                // Best effort: without it the app still works, only live refresh is missing.
                _ = try? await rawCall("subscribe", ["topics": .array(topics.map { .string($0) })], timeout: 10, write: false, gated: false)
            }
            return info
        } catch {
            let e = (error as? ServeFailure)?.error ?? (error as? AbacusError) ?? .unreadable("initialize", error)
            teardown()
            set(.failed(e))
            throw e
        }
    }

    private func teardown() {
        transport?.closeInput()
        transport?.terminate()
        failAll { _ in .crashed(signal: 0) }
        currentInfo = nil
    }

    public func shutdown() async {
        closing = true
        restartTask?.cancel(); restartTask = nil
        connecting?.cancel()
        guard let t = transport else { set(.stopped); return }
        if currentInfo != nil {
            _ = try? await rawCall("shutdown", nil, timeout: config.shutdownWait, write: false, gated: false)
        }
        set(.stopped)
        t.closeInput()
        if !childGone {
            let waiter = Task { [config] in
                try? await Task.sleep(for: .seconds(config.exitWait))
                await self.exitTimedOut()
            }
            await withCheckedContinuation { c in exitWaiters.append(c) }
            waiter.cancel()
        }
        failAll { _ in .crashed(signal: 0) }
        currentInfo = nil
        transport = nil
    }

    private func exitTimedOut() {
        guard !childGone else { return }
        transport?.terminate()
    }

    // MARK: calls

    public func call(_ method: String, _ params: Params?, timeout: TimeInterval?, write: Bool) async throws -> Data {
        try await ensureReady()
        if let info = currentInfo, !info.supports(method) {
            throw AbacusError.tool(code: .unsupported, message: "This engine does not offer \(method).", retryable: false)
        }
        return try await rawCall(method, params, timeout: timeout ?? (write ? config.writeTimeout : config.readTimeout), write: write, gated: true)
    }

    private func ensureReady() async throws {
        switch state {
        case .ready: return
        case .idle: _ = try await start()
        case .starting: if let t = connecting { _ = try await t.value } else { throw AbacusError.launchFailed("starting") }
        case .restarting: throw AbacusError.tool(code: .timeout, message: "The engine is restarting. Try again in a moment.", retryable: true)
        case .failed(let e): throw e
        case .stopped: throw AbacusError.launchFailed("The engine was stopped.")
        }
    }

    private func rawCall(_ method: String, _ params: Params?, timeout: TimeInterval, write: Bool, gated: Bool) async throws -> Data {
        // A write that has not been sent yet may not be cancelled into a half state: it waits for its slot.
        if gated { try await acquireSlot(cancellable: !write) }
        // The wait for a slot can span a restart: look at the connection only after it.
        guard let transport, !gated || currentInfo != nil else {
            if gated { releaseSlot() }
            throw AbacusError.tool(code: .timeout, message: "The engine is restarting. Try again in a moment.", retryable: true)
        }
        let id = nextID; nextID += 1
        let box = Box()
        pending[id] = Entry(box: box, write: write, slot: gated)

        var req: [String: JSONValue] = ["jsonrpc": "2.0", "id": .int(id), "method": .string(method)]
        if let params { req["params"] = .object(params) }
        let maxMs = currentInfo?.limits.maxDeadlineMs ?? 600_000
        req["deadline_ms"] = .int(max(1, min(maxMs, Int(timeout * 1000))))
        do {
            transport.send(try encoder.encode(JSONValue.object(req)))
        } catch {
            finish(id, .failure(AbacusError.malformedOutput("request could not be encoded")))
        }

        let watchdog = Task { [config] in
            try? await Task.sleep(for: .seconds(timeout + config.timeoutGrace))
            if !Task.isCancelled { await self.expire(id, timeout: timeout) }
        }
        defer { watchdog.cancel() }
        if write { return try await box.wait() } // a started write is never walked away from
        return try await withTaskCancellationHandler {
            try await box.wait()
        } onCancel: {
            Task { await self.cancelLocal(id) }
        }
    }

    private func finish(_ id: Int, _ r: Result<Data, Error>) {
        guard let e = pending.removeValue(forKey: id) else { return }
        if e.slot { releaseSlot() }
        e.box.finish(r)
    }

    private func cancelLocal(_ id: Int) {
        guard pending[id] != nil else { return }
        sendCancel(id)
        finish(id, .failure(CancellationError()))
    }

    private func expire(_ id: Int, timeout: TimeInterval) {
        guard let e = pending[id] else { return }
        if e.write {
            finish(id, .failure(ServeFailure(error: .unknownOutcome(message: "The engine did not answer in time."), planID: nil, outcome: "unknown")))
        } else {
            sendCancel(id)
            finish(id, .failure(AbacusError.timedOut(seconds: timeout)))
        }
    }

    private func sendCancel(_ id: Int) {
        let m: JSONValue = ["jsonrpc": "2.0", "method": "$/cancelRequest", "params": ["id": .int(id)]]
        if let d = try? encoder.encode(m) { transport?.send(d) }
    }

    private func failAll(_ make: (Entry) -> AbacusError) {
        for (id, e) in pending {
            let err = make(e)
            finish(id, .failure(e.write
                ? ServeFailure(error: .unknownOutcome(message: "The engine stopped while the change was running."), planID: nil, outcome: "unknown")
                : err))
        }
    }

    // MARK: in-flight slots (the server refuses more than `max_in_flight`)

    private func acquireSlot(cancellable: Bool) async throws {
        if slotsFree > 0 { slotsFree -= 1; return }
        let token = UUID()
        if !cancellable {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in slotWaiters.append((token, c)) }
            return
        }
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in slotWaiters.append((token, c)) }
        } onCancel: {
            Task { await self.dropWaiter(token) }
        }
    }

    private func dropWaiter(_ token: UUID) {
        if let i = slotWaiters.firstIndex(where: { $0.0 == token }) {
            slotWaiters.remove(at: i).1.resume(throwing: CancellationError())
        }
    }

    private func releaseSlot() {
        if !slotWaiters.isEmpty { slotWaiters.removeFirst().1.resume() } else { slotsFree += 1 }
    }

    // MARK: incoming

    private func handle(_ ev: TransportEvent, generation gen: Int) {
        guard gen == generation else { return }
        switch ev {
        case .line(let data):
            transport?.eventHandled()
            route(data)
        case .oversize:
            transport?.eventHandled()
            // A response was lost: nothing can be matched any more. Drop the connection (restart policy applies).
            transport?.terminate()
        case .exited(let status, let signaled):
            childExited(status: status, signaled: signaled)
        }
    }

    private func route(_ line: Data) {
        if let id = Self.fastSuccessResponseID(in: line) {
            finish(id, .success(line))
            return
        }
        guard let h = try? Contract.decoder.decode(Header.self, from: line) else { return }
        if let id = h.id, h.method == nil {
            if let e = h.error {
                finish(id, .failure(Self.failure(e)))
            } else {
                finish(id, .success(line))
            }
        } else if h.id == nil, let m = h.method {
            eventsOut.yield(.notification(ServeNotification(method: m, topic: h.params?.topic, seq: h.params?.seq, reason: h.params?.reason,
                                                                kind: h.params?.kind, fingerprint: h.params?.fingerprint, changedIds: h.params?.changedIds)))
        }
        // A request from the server is not part of the protocol: ignored.
    }

    /// Zero-allocation top-level JSON scanner that extracts the integer `id` of a valid JSON-RPC
    /// success response (`{"id": N, "result": ...}` without `"error"` or `"method"`), avoiding a
    /// full `JSONDecoder` parse of multi-megabyte `result` payloads just to dispatch by `id`.
    /// Returns `nil` for errors, notifications, escaped keys, deep nesting (> 64), or malformed JSON
    /// so `route(_:)` falls back to `Contract.decoder.decode(Header.self, from:)`.
    nonisolated static func fastSuccessResponseID(in line: Data) -> Int? {
        line.withUnsafeBytes { raw -> Int? in
            let count = raw.count
            guard count >= 2 else { return nil }

            func skipWS(_ i: inout Int) {
                while i < count {
                    let b = raw[i]
                    if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D { i += 1 } else { break }
                }
            }

            func skipString(_ i: inout Int) -> Bool {
                guard i < count, raw[i] == 0x22 else { return false }
                i += 1
                while i < count {
                    let b = raw[i]
                    if b == 0x22 { i += 1; return true }
                    if b == 0x5C {
                        i += 2
                        guard i <= count else { return false }
                        continue
                    }
                    if b < 0x20 { return false }
                    i += 1
                }
                return false
            }

            func parsePlainKey(_ i: inout Int) -> (start: Int, end: Int)? {
                guard i < count, raw[i] == 0x22 else { return nil }
                i += 1
                let start = i
                while i < count {
                    let b = raw[i]
                    if b == 0x22 {
                        let end = i
                        i += 1
                        return (start, end)
                    }
                    if b == 0x5C || b < 0x20 { return nil }
                    i += 1
                }
                return nil
            }

            func matches(_ range: (start: Int, end: Int), _ literal: StaticString) -> Bool {
                let len = literal.utf8CodeUnitCount
                guard range.end - range.start == len else { return false }
                return literal.withUTF8Buffer { lit in
                    for k in 0..<len where raw[range.start + k] != lit[k] { return false }
                    return true
                }
            }

            func parseInt(_ i: inout Int) -> Int? {
                skipWS(&i)
                guard i < count else { return nil }
                var negative = false
                if raw[i] == 0x2D {
                    negative = true
                    i += 1
                    guard i < count else { return nil }
                }
                let first = raw[i]
                guard first >= 0x30 && first <= 0x39 else { return nil }
                if first == 0x30, i + 1 < count, raw[i + 1] >= 0x30 && raw[i + 1] <= 0x39 { return nil }
                var value = 0
                while i < count {
                    let b = raw[i]
                    guard b >= 0x30 && b <= 0x39 else { break }
                    let digit = Int(b - 0x30)
                    let (scaled, overflow1) = value.multipliedReportingOverflow(by: 10)
                    if overflow1 { return nil }
                    let (next, overflow2) = negative
                        ? scaled.subtractingReportingOverflow(digit)
                        : scaled.addingReportingOverflow(digit)
                    if overflow2 { return nil }
                    value = next
                    i += 1
                }
                if i < count {
                    let next = raw[i]
                    guard next == 0x20 || next == 0x09 || next == 0x0A || next == 0x0D || next == 0x2C || next == 0x7D else {
                        return nil
                    }
                }
                return value
            }

            func consumeLiteral(_ i: inout Int, _ literal: StaticString) -> Bool {
                let len = literal.utf8CodeUnitCount
                guard i + len <= count else { return false }
                let ok = literal.withUTF8Buffer { lit in
                    for k in 0..<len where raw[i + k] != lit[k] { return false }
                    return true
                }
                guard ok else { return false }
                i += len
                if i < count {
                    let next = raw[i]
                    guard next == 0x20 || next == 0x09 || next == 0x0A || next == 0x0D || next == 0x2C || next == 0x7D || next == 0x5D else {
                        return false
                    }
                }
                return true
            }

            func skipValue(_ i: inout Int) -> Bool {
                skipWS(&i)
                guard i < count else { return false }
                switch raw[i] {
                case 0x22:
                    return skipString(&i)
                case 0x7B, 0x5B:
                    var depth = 0
                    var mask: UInt64 = 0
                    while i < count {
                        let b = raw[i]
                        if b == 0x22 {
                            guard skipString(&i) else { return false }
                        } else if b == 0x7B {
                            guard depth < 64 else { return false }
                            mask &= ~(UInt64(1) << depth)
                            depth += 1
                            i += 1
                        } else if b == 0x5B {
                            guard depth < 64 else { return false }
                            mask |= (UInt64(1) << depth)
                            depth += 1
                            i += 1
                        } else if b == 0x7D {
                            guard depth > 0 else { return false }
                            depth -= 1
                            guard ((mask >> depth) & 1) == 0 else { return false }
                            i += 1
                            if depth == 0 { return true }
                        } else if b == 0x5D {
                            guard depth > 0 else { return false }
                            depth -= 1
                            guard ((mask >> depth) & 1) == 1 else { return false }
                            i += 1
                            if depth == 0 { return true }
                        } else {
                            i += 1
                        }
                    }
                    return false
                case 0x74:
                    return consumeLiteral(&i, "true")
                case 0x66:
                    return consumeLiteral(&i, "false")
                case 0x6E:
                    return consumeLiteral(&i, "null")
                case 0x2D, 0x30...0x39:
                    let start = i
                    while i < count {
                        let b = raw[i]
                        if (b >= 0x30 && b <= 0x39) || b == 0x2D || b == 0x2B || b == 0x2E || b == 0x65 || b == 0x45 {
                            i += 1
                        } else if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x2C || b == 0x7D || b == 0x5D {
                            break
                        } else {
                            return false
                        }
                    }
                    return i > start
                default:
                    return false
                }
            }

            var i = 0
            skipWS(&i)
            guard i < count, raw[i] == 0x7B else { return nil }
            i += 1
            skipWS(&i)
            if i < count, raw[i] == 0x7D { return nil }

            var foundID: Int?
            var sawResult = false
            while i < count {
                skipWS(&i)
                guard let key = parsePlainKey(&i) else { return nil }
                skipWS(&i)
                guard i < count, raw[i] == 0x3A else { return nil }
                i += 1

                if matches(key, "id") {
                    guard foundID == nil, let parsed = parseInt(&i) else { return nil }
                    foundID = parsed
                } else if matches(key, "result") {
                    sawResult = true
                    guard skipValue(&i) else { return nil }
                } else if matches(key, "error") || matches(key, "method") {
                    return nil
                } else {
                    guard skipValue(&i) else { return nil }
                }

                skipWS(&i)
                guard i < count else { return nil }
                if raw[i] == 0x2C {
                    i += 1
                    continue
                } else if raw[i] == 0x7D {
                    i += 1
                    break
                } else {
                    return nil
                }
            }

            skipWS(&i)
            guard i == count, sawResult, let id = foundID else { return nil }
            return id
        }
    }

    public static func failure(_ e: ServeErrorObject) -> ServeFailure {
        let code: ErrorCode = e.data?.code ?? (e.code == -32800 ? .timeout : [-32700, -32600, -32601, -32602].contains(e.code) ? .usage : .failed)
        let msg = e.data?.message ?? e.message
        let err: AbacusError
        switch code {
        case _ where code == .unknownOutcome || e.data?.unknownOutcome == true: err = .unknownOutcome(message: msg)
        case .expired: err = .expired(expiresAt: e.data?.expiresAt)
        case .busy: err = .busy(retryAfterMs: e.data?.retryAfterMs)
        default: err = .tool(code: code, message: msg, retryable: e.data?.retryable ?? false)
        }
        return ServeFailure(error: err, planID: e.data?.planId, outcome: e.data?.outcome)
    }

    private func childExited(status: Int32, signaled: Bool) {
        childGone = true
        let waiters = exitWaiters; exitWaiters = []
        waiters.forEach { $0.resume() }
        let wasReady = currentInfo != nil
        currentInfo = nil
        failAll { _ in signaled ? .crashed(signal: status) : .tool(code: .failed, message: "The engine stopped.", retryable: true) }
        guard !closing else { return }
        transport = nil
        if wasReady, restartTask == nil { scheduleRestart() }
    }

    private func scheduleRestart() {
        restartTask = Task { [config] in
            var attempt = 1
            while !Task.isCancelled, attempt <= config.maxRestartAttempts {
                await self.set(.restarting(attempt: attempt))
                let delay = config.backoff[min(attempt - 1, config.backoff.count - 1)]
                try? await Task.sleep(for: .seconds(delay))
                if Task.isCancelled { return }
                do {
                    _ = try await self.connect()
                    await self.restartDone()
                    return
                } catch AbacusError.unsupportedSchema { await self.restartDone(); return } // newer engine: no point retrying
                catch { attempt += 1 }
            }
            await self.restartDone()
        }
    }

    private func restartDone() { restartTask = nil }
}

extension JSONEncoder {
    static var compact: JSONEncoder {
        let e = JSONEncoder()
        e.outputFormatting = [.withoutEscapingSlashes, .sortedKeys]
        return e
    }
}
