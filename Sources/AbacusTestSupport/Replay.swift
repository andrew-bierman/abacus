import AbacusKit
import Foundation

/// Reads the checked-in serve transcripts (`-> request` / `<- response` lines) and answers calls from them.
public struct Transcript: Sendable {
    public struct Exchange: Sendable {
        public var method: String
        public var params: JSONValue?
        public var response: Data
    }
    public var exchanges: [Exchange]

    public static var fixturesDir: URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Tests/AbacusKitTests/Fixtures")
    }

    public static func load(_ name: String) throws -> Transcript {
        try parse(String(contentsOf: fixturesDir.appendingPathComponent("serve/\(name).golden"), encoding: .utf8))
    }

    public static func parse(_ text: String) -> Transcript {
        struct Req: Decodable { var method: String?; var params: JSONValue? }
        var out: [Exchange] = []
        var current: (String, JSONValue?)?
        for raw in text.split(separator: "\n") {
            let line = String(raw)
            if line.hasPrefix("-> ") {
                let body = Data(line.dropFirst(3).utf8)
                if let r = try? JSONDecoder().decode(Req.self, from: body), let m = r.method { current = (m, r.params) } else { current = nil }
            } else if line.hasPrefix("<- "), let (m, p) = current {
                out.append(Exchange(method: m, params: p, response: Data(line.dropFirst(3).utf8)))
                current = nil
            }
        }
        return Transcript(exchanges: out)
    }

    /// The recorded `initialize` answer, decoded.
    public var initialize: ServeInitialize? {
        guard let e = exchanges.first(where: { $0.method == "initialize" }) else { return nil }
        return try? Contract.decoder.decode(ResultOf<ServeInitialize>.self, from: e.response).result
    }
}

public struct ResultOf<T: Decodable>: Decodable { public var result: T }

/// A `ServeCalling` that answers from transcripts: no process, no clock. `calls` records what the code
/// under test asked. Tests can `emit` notifications and `stub` or `hold` a method.
public final class ReplayServe: ServeCalling, @unchecked Sendable {
    public struct Call: Sendable, Equatable { public var method: String; public var params: Params?; public var write: Bool }

    private let lock = NSLock()
    private var exchanges: [Transcript.Exchange]
    private var used = Set<Int>()
    private var stubs: [String: @Sendable (Params?) -> Result<Data, Error>] = [:]
    private var recorded: [Call] = []
    private var gates: [String: AsyncStream<Void>] = [:]
    private var holders: [String: AsyncStream<Void>.Continuation] = [:]
    private var infoValue: ServeInfo?
    public let events: AsyncStream<ServeEvent>
    private let out: AsyncStream<ServeEvent>.Continuation

    public init(_ names: [String] = ["demo-reads", "plan-apply"], generation: Int = 1) throws {
        var all: [Transcript.Exchange] = []
        var first: ServeInitialize?
        for n in names {
            let t = try Transcript.load(n)
            all += t.exchanges.filter { $0.method != "initialize" }
            first = first ?? t.initialize
        }
        exchanges = all
        infoValue = first.map { ServeInfo(initialize: $0, generation: generation) }
        (events, out) = AsyncStream.makeStream(bufferingPolicy: .bufferingNewest(64))
    }

    public var calls: [Call] { lock.lock(); defer { lock.unlock() }; return recorded }
    public var info: ServeInfo? { get async { lock.withLock { infoValue } } }
    public func setInfo(_ i: ServeInfo?) { lock.lock(); infoValue = i; lock.unlock() }
    public func emit(_ e: ServeEvent) { out.yield(e) }

    /// Answers `method` from `handler` instead of the transcript.
    public func stub(_ method: String, _ handler: @escaping @Sendable (Params?) -> Result<Data, Error>) {
        lock.lock(); stubs[method] = handler; lock.unlock()
    }
    public func stub(_ method: String, line: String) { stub(method) { _ in .success(Data(line.utf8)) } }
    public func unstub(_ method: String) { lock.lock(); stubs[method] = nil; lock.unlock() }

    /// Holds every call of `method` until `release(method)`.
    public func hold(_ method: String) {
        lock.lock(); let (s, c) = AsyncStream<Void>.makeStream(); gates[method] = s; holders[method] = c; lock.unlock()
    }
    public func release(_ method: String) {
        lock.lock(); let c = holders[method]; holders[method] = nil; gates[method] = nil; lock.unlock()
        c?.finish()
    }

    /// No info means an engine that cannot be served (an old one with no `serve` command): the handshake fails.
    public func start() async throws -> ServeInfo {
        guard let i = lock.withLock({ infoValue }) else { throw AbacusError.launchFailed("this engine has no serve command") }
        return i
    }
    public func shutdown() async {}

    public func call(_ method: String, _ params: Params?, timeout: TimeInterval?, write: Bool) async throws -> Data {
        let (gate, stub) = lock.withLock { () -> (AsyncStream<Void>?, (@Sendable (Params?) -> Result<Data, Error>)?) in
            recorded.append(Call(method: method, params: params, write: write))
            return (gates[method], stubs[method])
        }
        if let gate { for await _ in gate {} }
        try Task.checkCancellation()
        let line: Data = try stub.map { try $0(params).get() } ?? pick(method, params)
        if let f = Self.failure(in: line) { throw f }
        return line
    }

    private func pick(_ method: String, _ params: Params?) throws -> Data {
        lock.lock(); defer { lock.unlock() }
        let mine = exchanges.enumerated().filter { $0.element.method == method }
        let want = params.map { JSONValue.object($0) }
        // a recorded apply is the one for the same plan id, whatever else the request carries
        func planID(_ v: JSONValue?) -> JSONValue? { if case .object(let o) = v { return o["plan_id"] } else { return nil } }
        let byPlan = planID(want).flatMap { id in mine.first { !used.contains($0.offset) && planID($0.element.params) == id } }
        let hit = byPlan ?? mine.first { !used.contains($0.offset) && $0.element.params == want }
            ?? mine.first { !used.contains($0.offset) }
            ?? mine.last
        guard let p = hit else {
            throw ServeFailure(error: .tool(code: .usage, message: "no recorded answer for \(method)", retryable: false), planID: nil, outcome: nil)
        }
        used.insert(p.offset)
        return p.element.response
    }

    static func failure(in line: Data) -> ServeFailure? {
        struct E: Decodable { var error: ServeErrorObject? }
        guard let e = try? Contract.decoder.decode(E.self, from: line).error else { return nil }
        return ServeClient.failure(e)
    }
}

/// An in-memory `ServeTransport`: the test plays the server. Every message the client sends goes to
/// `handler`, which answers with `emit`.
public final class ScriptedTransport: ServeTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var cont: AsyncStream<TransportEvent>.Continuation?
    private var sentLines: [Data] = []
    private var finished = false
    private var _terminated = false, _inputClosed = false
    public var handler: (@Sendable (_ request: Data, _ transport: ScriptedTransport) -> Void)?
    public var stderrTail: String { "" }

    public init(handler: (@Sendable (Data, ScriptedTransport) -> Void)? = nil) { self.handler = handler }

    public var sent: [Data] { lock.lock(); defer { lock.unlock() }; return sentLines }
    public var sentMessages: [Sent] { sent.compactMap(Sent.init) }
    public var terminated: Bool { lock.lock(); defer { lock.unlock() }; return _terminated }
    public var inputClosed: Bool { lock.lock(); defer { lock.unlock() }; return _inputClosed }

    public func start() throws -> AsyncStream<TransportEvent> {
        let (s, c) = AsyncStream<TransportEvent>.makeStream(bufferingPolicy: .unbounded)
        lock.lock(); cont = c; lock.unlock()
        return s
    }
    public func send(_ message: Data) {
        lock.lock(); sentLines.append(message); lock.unlock()
        handler?(message, self)
    }
    public func closeInput() {
        lock.lock(); _inputClosed = true; lock.unlock()
        exit(0)
    }
    public func terminate() { lock.lock(); _terminated = true; lock.unlock(); exit(15, signaled: true) }

    public func emit(_ line: String) { lock.lock(); let c = cont; lock.unlock(); c?.yield(.line(Data(line.utf8))) }
    public func emitOversize() { lock.lock(); let c = cont; lock.unlock(); c?.yield(.oversize) }
    public func exit(_ status: Int32, signaled: Bool = false) {
        lock.lock(); let c = cont; let was = finished; finished = true; lock.unlock()
        guard !was else { return }
        c?.yield(.exited(status: status, signaled: signaled)); c?.finish()
    }

    /// The `initialize` answer for request `id`.
    public static func initializeAnswer(id: Int, protocolVersion: Int = 1, schemaVersion: Int = 1, maxInFlight: Int = 8,
                                        methods: [String]? = nil) -> String {
        let m = (methods ?? ["initialize", "subscribe", "shutdown", "tasks.list", "tasks.show", "board", "apply", "plan.task.close",
                             "plan.cancel", "plan.tasks.bulk", "search", "version"]).map { "\"\($0)\"" }.joined(separator: ",")
        return #"{"jsonrpc":"2.0","id":\#(id),"result":{"abacus_version":"test","capabilities":{"methods":[\#(m)],"notifications":["tasks.changed"],"topics":["tasks","workspace"],"limits":{"max_request_bytes":1048576,"max_response_bytes":16777216,"max_depth":32,"max_in_flight":\#(maxInFlight),"max_plans":64,"plan_ttl_seconds":600,"default_deadline_ms":30000,"max_deadline_ms":600000}},"protocol_version":\#(protocolVersion),"schema_version":\#(schemaVersion)}}"#
    }
}

/// The id, method and params of a message the client sent.
public struct Sent: Sendable {
    public var id: Int?
    public var method: String
    public var paramsJSON: Data
    public var deadlineMs: Int?
    public var params: [String: Any] { (try? JSONSerialization.jsonObject(with: paramsJSON) as? [String: Any]) ?? [:] }
    public init?(_ data: Data) {
        guard let o = try? JSONSerialization.jsonObject(with: data) as? [String: Any], let m = o["method"] as? String else { return nil }
        id = o["id"] as? Int
        method = m
        deadlineMs = o["deadline_ms"] as? Int
        paramsJSON = (try? JSONSerialization.data(withJSONObject: o["params"] ?? [String: Any]())) ?? Data("{}".utf8)
    }
}
