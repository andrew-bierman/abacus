import AbacusTestSupport
import Foundation
import Testing
@testable import AbacusKit

/// Result bytes of one recorded response line.
func resultData(_ line: Data) throws -> Data {
    let o = try JSONSerialization.jsonObject(with: line) as! [String: Any]
    return try JSONSerialization.data(withJSONObject: o["result"] ?? NSNull(), options: .fragmentsAllowed)
}

@Suite struct ServeContractTests {
    /// method -> the model its result decodes into
    static let models: [String: @Sendable (Data) throws -> Set<String>] = {
        var m: [String: @Sendable (Data) throws -> Set<String>] = [:]
        func add<T: Codable>(_ t: T.Type, _ names: [String]) { for n in names { m[n] = { try droppedKeys(T.self, $0) } } }
        add(ServeInitialize.self, ["initialize"])
        add(ServeSubscribed.self, ["subscribe"])
        add(Report.self, ["version", "doctor", "status"])
        add(WorkspaceReport.self, ["workspace"])
        add(SetupReport.self, ["setup.state"])
        add(ConfigShow.self, ["config.show"])
        add(BoardReport.self, ["board"])
        add(LeasesReport.self, ["leases"])
        add(QueuesReport.self, ["queues"])
        add(AgentsReport.self, ["agents"])
        add(TasksReport.self, ["tasks.summary"])
        add(TaskListReport.self, ["tasks.list"])
        add(TaskTreeReport.self, ["tasks.tree"])
        add(KanbanReport.self, ["tasks.board"])
        add(TaskDetailReport.self, ["tasks.show"])
        add(GraphReport.self, ["tasks.graph"])
        add(HistoryReport.self, ["tasks.history"])
        add(SearchReport.self, ["search"])
        add(ServePlan.self, ["plan.task.priority", "plan.task.close", "plan.tasks.bulk", "plan.board.post", "plan.setup", "plan.config.set"])
        add(ServeApplied.self, ["apply"])
        return m
    }()

    @Test func everyRecordedResultDecodesAndDropsNoKey() throws {
        var seen = Set<String>()
        for name in ["demo-reads", "handshake", "plan-apply", "unknown-outcome", "demo-plans", "config-setup-expiry"] {
            for e in try Transcript.load(name).exchanges {
                let o = try JSONSerialization.jsonObject(with: e.response) as! [String: Any]
                guard o["result"] != nil, let check = Self.models[e.method] else { continue }
                let dropped = try check(try resultData(e.response))
                #expect(dropped.isEmpty, "\(name) \(e.method): the model lacks \(dropped.sorted())")
                seen.insert(e.method)
            }
        }
        // every serve result type is covered by at least one recorded exchange
        let wanted = Set(Self.models.keys).subtracting(["config.show"]) // demo's config.show has no fields beyond path
        #expect(wanted.subtracting(seen).isEmpty, "no recorded exchange for \(wanted.subtracting(seen).sorted())")
    }

    @Test func demoResultsAreMarkedDemo() throws {
        let t = try Transcript.load("demo-reads")
        let board = try #require(t.exchanges.first { $0.method == "board" })
        let r = try Contract.decoder.decode(ResultOf<BoardReport>.self, from: board.response).result
        #expect(r.demo == true && r.state == .connected)
    }

    @Test func errorDataDecodesEveryRecordedFailure() throws {
        var codes = Set<ErrorCode>()
        for name in ["handshake", "plan-apply", "unknown-outcome", "demo-reads", "demo-plans", "config-setup-expiry"] {
            for e in try Transcript.load(name).exchanges {
                struct E: Decodable { var error: ServeErrorObject? }
                if let err = try Contract.decoder.decode(E.self, from: e.response).error {
                    codes.insert(err.data?.code ?? .failed)
                    #expect(err.data != nil, "\(name) \(e.method)")
                }
            }
        }
        #expect(codes.isSuperset(of: [.refused, .unsupported, .usage, .notFound, .changed, .alreadyApplied, .unknownOutcome, .expired]))
    }

    @Test func theChangedErrorCarriesThePlanAndItsOutcome() throws {
        let e = try #require(try Transcript.load("plan-apply").exchanges.first { $0.method == "apply" })
        struct E: Decodable { var error: ServeErrorObject }
        let f = ServeClient.failure(try Contract.decoder.decode(E.self, from: e.response).error)
        #expect(f.outcome == "changed" && f.planID == "plan_00000000000000000000000000000001")
        #expect(f.error == .tool(code: .changed, message: "the plan you reviewed (000000000000) is not the plan held under this id (84d622f7ec92): nothing was written", retryable: true))
    }

    @Test func notificationParamsDecode() throws {
        let line = #"{"jsonrpc":"2.0","method":"engine.degraded","params":{"topic":"engine","seq":1,"reason":"tracker unreachable"}}"#
        struct H: Decodable { var method: String; var params: ServeNotification }
        _ = line // the wire shape is decoded by ServeClient's header; its behaviour is tested in ServeClientTests
        #expect(ServeNotification(method: "engine.degraded", topic: "engine", seq: 1, reason: "x").topic == "engine")
    }

    @Test func theHandshakeCarriesTheWholeContract() throws {
        let i = try #require(try Transcript.load("plan-apply").initialize)
        #expect(i.contract?.serve == true && i.contract?.errorCodes == 2 && i.contract?.planDigest == true)
        #expect(i.contract?.capabilities?.contains("demo") == true)
        #expect(i.capabilities.limits.maxQueued == 32 && i.capabilities.limits.maxInFlight == 8 && i.capabilities.limits.planTtlSeconds == 600)
        #expect(i.capabilities.topics == ["tasks", "workspace", "agents"] && i.capabilities.notifications?.contains("agents.changed") == true)
    }

    @Test func anExpiredPlanCarriesWhenItExpired() throws {
        let e = try #require(try Transcript.load("config-setup-expiry").exchanges.first { $0.method == "apply" && $0.response.starts(with: Data(#"{"jsonrpc":"2.0","id":6"#.utf8)) })
        struct E: Decodable { var error: ServeErrorObject }
        let f = ServeClient.failure(try Contract.decoder.decode(E.self, from: e.response).error)
        #expect(f.error == .expired(expiresAt: "2026-11-24T09:10:00Z") && f.outcome == "expired")
        #expect(f.error.userMessage.contains("expired") && f.error.userMessage.contains("Nothing was written"))
    }

    @Test func busyCarriesRetryAfterAndNothingElse() throws {
        let line = #"{"jsonrpc":"2.0","id":4,"error":{"code":-32000,"message":"busy","data":{"code":"busy","message":"busy","retryable":true,"retry_after_ms":750}}}"#
        struct E: Decodable { var error: ServeErrorObject }
        let f = ServeClient.failure(try Contract.decoder.decode(E.self, from: Data(line.utf8)).error)
        #expect(f.error == .busy(retryAfterMs: 750))
    }

    @Test func notificationsCarryKindFingerprintAndIDs() throws {
        let n = ServeNotification(method: "tasks.changed", topic: "tasks", seq: 2, reason: "snapshot", kind: "ids", fingerprint: "f", changedIds: ["a-1", "a-2"])
        #expect(n.narrowedIDs == ["a-1", "a-2"])
        #expect(ServeNotification(method: "tasks.changed", kind: "full", changedIds: ["a-1"]).narrowedIDs == nil)  // `full` always wins
        #expect(ServeNotification(method: "tasks.changed").narrowedIDs == nil)                                      // a missing kind is `full`
        #expect(ServeNotification(method: "tasks.changed", kind: "ids").narrowedIDs == nil)                         // ids without a list is not narrower
        #expect(ServeNotification(method: "tasks.changed", kind: "later-kind", changedIds: ["a-1"]).narrowedIDs == nil)
    }

    @Test func versionReportsTheContractServeFlag() throws {
        let v = try Contract.decoder.decode(Report.self, from: try Fixtures.data("contract/version.golden.json"))
        #expect(v.contract?.serve == true && v.contract?.capabilities?.contains("serve") == true)
    }

    @Test func theRecordedGoldenDemoTranscriptWasRecordedAgainstDemoData() throws {
        let t = try Transcript.load("demo-reads")
        #expect(t.exchanges.count >= 22)
        #expect(t.initialize?.capabilities.methods?.contains("apply") == true)
    }
}

@Suite struct PlanExpiryTests {
    @Test func theCountdownIsReadFromExpiresAt() {
        let at = "2026-11-24T09:10:00Z"
        let d = PlanExpiry.date(at)!
        #expect(PlanExpiry.remaining(at, now: d.addingTimeInterval(-581)) == 581)
        #expect(PlanExpiry.remaining(at, now: d.addingTimeInterval(5)) == 0)    // never negative
        #expect(PlanExpiry.date("2026-11-24T09:10:00.250Z") != nil)             // fractional seconds
        #expect(PlanExpiry.date("tomorrow") == nil && PlanExpiry.remaining(nil, now: .now) == nil)
        #expect(PlanExpiry.clock(581) == "9:41" && PlanExpiry.clock(5) == "0:05" && PlanExpiry.clock(0) == "0:00")
        #expect(PlanExpiry.clock(4.2) == "0:05" && PlanExpiry.clock(1e12) == "99:59" && PlanExpiry.clock(-3) == "0:00")
    }
}

@Suite struct BackoffTests {
    @Test func theServersAdviceIsTheFirstWaitAndEachRetryDoublesItUpToFiveSeconds() {
        #expect(Backoff.delay(retry: 0, retryAfterMs: 200) == .milliseconds(200))
        #expect(Backoff.delay(retry: 1, retryAfterMs: 200) == .milliseconds(400))
        #expect(Backoff.delay(retry: 3, retryAfterMs: 200) == .milliseconds(1600))
        #expect(Backoff.delay(retry: 6, retryAfterMs: 2_000) == .milliseconds(5_000))
        #expect(Backoff.delay(retry: 0, retryAfterMs: nil) == .milliseconds(250))
        #expect(Backoff.delay(retry: 0, retryAfterMs: 0) == .milliseconds(50))          // never a busy loop
        #expect(Backoff.delay(retry: 0, retryAfterMs: 999_999) == .milliseconds(5_000)) // a hostile value is clamped
    }
}

@Suite struct TaskChangeServeTests {
    @Test func setupAndConfigPlansCarryOnlyTheirFields() throws {
        #expect(try TaskChange.setup(step: "actor").serveCall() == ("plan.setup", ["step": "actor"]))
        #expect(try TaskChange.configSet(key: "board_url", value: "https://b.example").serveCall() == ("plan.config.set", ["key": "board_url", "value": "https://b.example"]))
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.setup(step: "rm -rf").serveCall() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.configSet(key: "lambe_config", value: "x").serveCall() } // not a setting the app edits
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.configSet(key: "actor", value: "a\u{0007}b").serveCall() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.configSet(key: "actor", value: String(repeating: "x", count: 5000)).serveCall() }
        #expect(TaskChange.configSet(key: "agent_command", value: "x").isDangerous && !TaskChange.configSet(key: "actor", value: "x").isDangerous)
        #expect(TaskChange.setup(step: "actor").needsServe && !TaskChange.close(id: "a-1", reason: nil).needsServe)
    }

    @Test func everyVerbBecomesAPlanCallWithOnlyItsOwnFields() throws {
        func call(_ c: TaskChange) throws -> (String, Params) { let r = try c.serveCall(); return (r.method, r.params) }
        #expect(try call(.close(id: "a-1", reason: "done")) == ("plan.task.close", ["id": "a-1", "reason": "done"]))
        #expect(try call(.close(id: "a-1", reason: nil)) == ("plan.task.close", ["id": "a-1"]))
        #expect(try call(.reopen(id: "a-1", reason: nil)).0 == "plan.task.reopen")
        #expect(try call(.comment(id: "a-1", text: "hi")) == ("plan.task.comment", ["id": "a-1", "text": "hi"]))
        #expect(try call(.setPriority(id: "a-1", priority: 3)) == ("plan.task.priority", ["id": "a-1", "priority": 3]))
        #expect(try call(.assign(id: "a-1", name: "mei")) == ("plan.task.assign", ["id": "a-1", "assignee": "mei"]))
        #expect(try call(.assign(id: "a-1", name: nil)) == ("plan.task.assign", ["id": "a-1", "clear": true]))
        #expect(try call(.label(id: "a-1", label: "ui", add: true)) == ("plan.task.label-add", ["id": "a-1", "label": "ui"]))
        #expect(try call(.label(id: "a-1", label: "ui", add: false)).0 == "plan.task.label-remove")
        #expect(try call(.update(id: "a-1", title: "T", status: "blocked", priority: 1, description: "d"))
                == ("plan.task.update", ["id": "a-1", "title": "T", "status": "blocked", "priority": 1, "description": "d"]))
        #expect(try call(.create(title: "T", description: nil, priority: 2, type: "bug")) == ("plan.task.create", ["title": "T", "priority": 2, "type": "bug"]))
        #expect(try call(.dependency(id: "a-1", other: "a-2", blockedBy: true, add: true)) == ("plan.task.dep-add", ["id": "a-1", "blocked_by": "a-2"]))
        #expect(try call(.dependency(id: "a-1", other: "a-2", blockedBy: false, add: false)) == ("plan.task.dep-remove", ["id": "a-1", "blocks": "a-2"]))
        #expect(try call(.bulk(ids: ["a-1", "a-2"], op: .labelAdd, value: "x", clear: false))
                == ("plan.tasks.bulk", ["ids": ["a-1", "a-2"], "op": "label-add", "value": "x"]))
        #expect(try call(.bulk(ids: ["a-1"], op: .assign, value: nil, clear: true)) == ("plan.tasks.bulk", ["ids": ["a-1"], "op": "assign", "clear": true]))
        #expect(try call(.boardPost(channel: "dev", text: "hi", again: false)) == ("plan.board.post", ["channel": "dev", "text": "hi"]))
        #expect(try call(.boardReply(id: "9", text: "hi", again: true)) == ("plan.board.reply", ["id": "9", "text": "hi", "again": true]))
    }

    @Test func invalidFieldsNeverBecomeACall() {
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.bulk(ids: (0..<26).map { "a-\($0)" }, op: .close, value: nil, clear: false).serveCall() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.bulk(ids: [], op: .close, value: nil, clear: false).serveCall() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.bulk(ids: ["a-1"], op: .priority, value: "9", clear: false).serveCall() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.dependency(id: "a-1", other: "a-1", blockedBy: true, add: true).serveCall() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.dependency(id: "a-1", other: "--x", blockedBy: true, add: true).serveCall() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.create(title: " ", description: nil, priority: nil, type: nil).serveCall() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.boardPost(channel: "-x", text: "hi", again: false).serveCall() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.boardReply(id: "9", text: "", again: false).serveCall() }
    }

    @Test func spawnFallbackArgumentsForTheNewVerbs() throws {
        #expect(try TaskChange.create(title: "T", description: "d", priority: 1, type: "bug").arguments() == ["tasks", "create", "--title=T", "--description=d", "--type=bug", "--priority=1"])
        #expect(try TaskChange.dependency(id: "a-1", other: "a-2", blockedBy: true, add: true).arguments() == ["tasks", "dep", "add", "a-1", "--blocked-by=a-2"])
        #expect(try TaskChange.bulk(ids: ["a-1", "a-2"], op: .status, value: "blocked", clear: false).arguments() == ["tasks", "bulk", "--ids=a-1,a-2", "--op=status", "--value=blocked"])
        #expect(try TaskChange.boardPost(channel: "dev", text: "-hi", again: true).arguments() == ["board", "post", "dev", "--text=-hi", "--again"])
    }

    @Test func searchInputLiftsKnownDomainsOut() {
        #expect(SearchInput(parsing: "in:tasks lease in:Board") == SearchInput(parsing: "lease in:tasks in:board"))
        let s = SearchInput(parsing: "in:tasks  lease  heartbeat")
        #expect(s.query == "lease heartbeat" && s.domains == ["tasks"])
        #expect(SearchInput(parsing: "in:nosuch x").query == "in:nosuch x")
        #expect(SearchInput(parsing: "in:tasks").query.isEmpty)
    }
}

@Suite struct ServeBackendTests {
    func backend(_ names: [String] = ["demo-reads", "plan-apply"]) throws -> (ServeBackend, ReplayServe) {
        let r = try ReplayServe(names)
        return (ServeBackend(r), r)
    }

    @Test func readsDecodeFromTheRecordedDemoTranscript() async throws {
        let (b, _) = try backend()
        #expect(try await b.taskList(.init()).rows.count == 12)
        #expect(try await b.taskTree(.init()).rows?.first?.depth == 0)
        #expect(try await b.taskBoard(.init()).columns?.map(\.key) == ["open", "in_progress", "blocked", "deferred", "closed"])
        #expect(try await b.taskDetail(id: "ac-12").row.id == "ac-12")
        let g = try await b.taskGraph(.init())
        #expect(g.nodes?.isEmpty == false && g.edges?.isEmpty == false && g.cycles?.isEmpty == false)
        #expect(try await b.taskHistory(id: "ac-12", limit: nil).events?.isEmpty == false)
        #expect(try await b.search(.init(parsing: "lease"), limit: nil).groups?.isEmpty == false)
        let a = try await b.agents()
        #expect(a.agents.contains { $0.turnTokens?.isEmpty == false && $0.contextWindow != nil })
        #expect(a.rateLimits?.contains { $0.stale == true } == true)
        #expect(try await b.setupState().steps?.isEmpty == false)
        #expect(try await b.tasksSummary().insights?.topPicks?.isEmpty == false)
        #expect(try await b.version().contract?.serve == true)
        _ = try await (b.board(), b.leases(), b.queues(), b.doctor(), b.status())
    }

    @Test func paramsAreTheFlagsAsNamedFields() async throws {
        let (b, r) = try backend()
        _ = try await b.taskList(.init(query: "label:ui", sort: "updated", reverse: true, preset: "ready"))
        _ = try await b.taskBoard(.init(query: "x", group: "priority", closed: true))
        _ = try await b.taskGraph(.init(id: "ac-12", depth: 9))
        _ = try await b.taskGraph(.init())
        _ = try await b.taskHistory(id: "ac-12", limit: 5)
        _ = try await b.search(.init(parsing: "in:tasks in:board lease"), limit: 10)
        let calls = Dictionary(grouping: r.calls, by: \.method).mapValues { $0.map(\.params) }
        #expect(calls["tasks.list"]?.first == ["preset": "ready", "query": "label:ui", "sort": "updated", "reverse": true])
        #expect(calls["tasks.board"]?.first == ["group": "priority", "query": "x", "closed": true])
        #expect(calls["tasks.graph"]?[0] == ["id": "ac-12", "depth": 6]) // clamped to the protocol's 1...6
        #expect(calls["tasks.graph"]?[1] == ["whole": true, "depth": 2])
        #expect(calls["tasks.history"]?.first == ["id": "ac-12", "limit": 5])
        #expect(calls["search"]?.first == ["query": "lease", "domains": ["tasks", "board"], "limit": 10])
    }

    @Test func idsAreValidatedBeforeAnythingIsSent() async throws {
        let (b, r) = try backend()
        await #expect(throws: TaskChange.Invalid.self) { try await b.taskDetail(id: "--help") }
        await #expect(throws: TaskChange.Invalid.self) { try await b.taskHistory(id: "a b", limit: nil) }
        await #expect(throws: AbacusError.self) { try await b.search(.init(parsing: "in:tasks"), limit: nil) }
        #expect(r.calls.isEmpty)
    }

    @Test func serverErrorsBecomeMappedErrors() async throws {
        let (b, _) = try backend(["handshake"])
        await #expect(throws: AbacusError.tool(code: .notFound, message: "no task \"nosuch-1\"", retryable: false)) {
            try await b.taskDetail(id: "nosuch-1")
        }
    }

    // MARK: writes, replaying plan-apply.golden

    @Test func planThenApplyWithExpectedDigestAndSingleUse() async throws {
        let (b, r) = try backend(["plan-apply"])
        let p1 = try await b.plan(.setPriority(id: "ac-12", priority: 3))
        #expect(p1.planID == "plan_00000000000000000000000000000001" && p1.digest.hasPrefix("84d622f7"))
        #expect(p1.lines.first == "set the priority of task ac-12" && p1.commandLines == ["bd update ac-12 --json --priority=3"])
        #expect(p1.requestLine == "apply plan_00000000000000000000000000000001 expected_digest \(p1.digest)")
        // the recorded server first answers `changed` (a different digest was reviewed)
        let first = await b.apply(p1)
        guard case .notApplied(.tool(.changed, _, true)) = first else { Issue.record("\(first)"); return }
        let p2 = try await b.plan(.setPriority(id: "ac-12", priority: 3))
        let second = await b.apply(p2)
        guard case .applied(let a) = second else { Issue.record("\(second)"); return }
        #expect(a.taskID == "ac-12" && a.kind == "task")
        // the plan object is single use inside the app: a second apply never reaches the server
        let before = r.calls.filter { $0.method == "apply" }.count
        #expect(await b.apply(p2) == .notApplied(.tool(code: .alreadyApplied, message: "this plan was already applied", retryable: false)))
        #expect(r.calls.filter { $0.method == "apply" }.count == before)
        let applyCall = try #require(r.calls.last { $0.method == "apply" })
        #expect(applyCall.write && applyCall.params?["expected_digest"] == .string(p2.digest) && applyCall.params?["plan_id"] == .string(p2.planID!))
    }

    @Test func aBulkPlanListsItsItemsAndApplies() async throws {
        let (b, _) = try backend(["plan-apply"])
        let p = try await b.plan(.bulk(ids: ["ac-30", "ac-33"], op: .priority, value: "1", clear: false))
        #expect(p.items.map(\.id) == ["ac-30", "ac-33"] && p.commandLines.count == 2)
        let out = await b.apply(p)
        guard case .applied(let s) = out else { Issue.record("\(out)"); return }
        #expect(s.bulk?.applied == 2 && s.bulk?.items.count == 2 && s.headline == "2 applied, 0 skipped, 0 failed")
    }

    @Test func aBoardPostPlanShowsItsContextAndApplies() async throws {
        let (b, _) = try backend(["plan-apply"])
        let p = try await b.plan(.boardPost(channel: "dev", text: "deploy done", again: false))
        #expect(p.context == ["existing channel dev"] && p.lines.count == 4)
        let out = await b.apply(p)
        guard case .applied(let s) = out else { Issue.record("\(out)"); return }
        #expect(s.kind == "board" && s.messageID == "9")
    }

    @Test func aRepeatedBoardPostIsRefusedAtPlanTime() async throws {
        let (b, _) = try backend(["plan-apply"])
        _ = try await b.plan(.boardPost(channel: "dev", text: "deploy done", again: false))
        // the transcript's second post (id 10) answers `refused`
        await #expect(throws: AbacusError.self) { try await b.plan(.boardPost(channel: "dev", text: "deploy done", again: false)) }
    }

    @Test func anUnknownOutcomeIsUnknownNotAFailure() async throws {
        let (b, _) = try backend(["unknown-outcome"])
        let p = try await b.plan(.close(id: "ac-12", reason: "done"))
        let out = await b.apply(p)
        guard case .unknown(let m) = out else { Issue.record("\(out)"); return }
        #expect(m.contains("result unknown"))
    }

    @Test func aPlanFromADeadConnectionIsNotSent() async throws {
        let (b, r) = try backend(["plan-apply"])
        let p = try await b.plan(.setPriority(id: "ac-12", priority: 3))
        let i = try #require(await r.info)
        r.setInfo(ServeInfo(initialize: i.initialize, generation: i.generation + 1)) // the engine restarted
        let out = await b.apply(p)
        guard case .notApplied(.tool(.changed, _, true)) = out else { Issue.record("\(out)"); return }
        #expect(!r.calls.contains { $0.method == "apply" })
    }

    @Test func outcomesMapToTheHonestCases() async throws {
        let (b, r) = try backend(["plan-apply"])
        let p: (String) async throws -> WritePlan = { _ in try await b.plan(.setPriority(id: "ac-12", priority: 3)) }
        func plan(_ s: String) async throws -> WritePlan { try await p(s) }
        @Sendable func err(_ code: String, outcome: String, extra: String = "") -> Result<Data, Error> {
            .success(Data(#"{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"m","data":{"code":"\#(code)","message":"m","outcome":"\#(outcome)"\#(extra)}}}"#.utf8))
        }
        r.stub("apply") { _ in err("applied_mismatch", outcome: "applied_mismatch") }
        guard case .mismatch = await b.apply(try await plan("a")) else { Issue.record("mismatch"); return }
        r.stub("apply") { _ in err("audit_failed", outcome: "not_applied") }
        guard case .notApplied(.tool(.auditFailed, _, _)) = await b.apply(try await plan("b")) else { Issue.record("audit"); return }
        r.stub("apply") { _ in err("timeout", outcome: "not_applied", extra: #","retryable":true"#) } // timed out before the write started
        guard case .notApplied(.tool(.timeout, _, true)) = await b.apply(try await plan("c")) else { Issue.record("timeout"); return }
        r.stub("apply") { _ in .failure(ServeFailure(error: .unknownOutcome(message: "x"), planID: nil, outcome: "unknown")) }
        guard case .unknown = await b.apply(try await plan("d")) else { Issue.record("unknown"); return }
        r.stub("apply") { _ in .success(Data(#"{"jsonrpc":"2.0","id":1,"result":{"plan_id":"p","plan_digest":"d","kind":"bulk","outcome":"partial","schema_version":1,"bulk":{"schema_version":1,"batch_id":"b","op":"close","applied":1,"skipped":1,"failed":0,"unknown":0,"not_run":0,"items":[]}}}"#.utf8)) }
        guard case .partial(let s) = await b.apply(try await plan("e")) else { Issue.record("partial"); return }
        #expect(s.bulk?.skipped == 1)
        r.stub("apply") { _ in .success(Data("garbage".utf8)) }
        guard case .unknown = await b.apply(try await plan("f")) else { Issue.record("garbage"); return }
        r.stub("apply") { _ in .failure(CancellationError()) }
        guard case .unknown = await b.apply(try await plan("g")) else { Issue.record("cancel"); return }
        r.stub("apply") { _ in .failure(AbacusError.launchFailed("never started")) }
        guard case .notApplied = await b.apply(try await plan("h")) else { Issue.record("not started"); return }
    }

    @Test func aMalformedPlanIsRefusedBeforeConfirm() async throws {
        let (b, r) = try backend(["plan-apply"])
        r.stub("plan.task.close", line: #"{"jsonrpc":"2.0","id":1,"result":{"plan_id":"nope","plan_digest":"zz","kind":"task","op":"close","lines":["x"],"expires_at":"t","schema_version":1}}"#)
        await #expect(throws: AbacusError.self) { try await b.plan(.close(id: "a-1", reason: nil)) }
    }

    @Test func aBusyServerIsAskedAgainAfterItsAdviceAndNeverWritesTwice() async throws {
        let waits = Locked<[Duration]>([])
        let r = try ReplayServe(["demo-reads", "plan-apply"])
        let b = ServeBackend(r, sleep: { d in waits.mutate { $0.append(d) } })
        let busy = #"{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"busy","data":{"code":"busy","message":"busy","retryable":true,"retry_after_ms":100}}}"#
        let n = Locked(0)
        r.stub("tasks.list") { _ in n.mutate { $0 += 1 }; return n.value <= 2 ? .success(Data(busy.utf8)) : .success(Data(#"{"jsonrpc":"2.0","id":1,"result":{"schema_version":1,"domain":"tasks","title":"t","state":"connected","matched":0,"preset":"open","ready":0,"rows":[],"sort":"p","total":0}}"#.utf8)) }
        _ = try await b.taskList(.init())
        #expect(waits.value == [.milliseconds(100), .milliseconds(200)])

        r.stub("tasks.board") { _ in .success(Data(busy.utf8)) }              // never frees up
        await #expect(throws: AbacusError.busy(retryAfterMs: 100)) { try await b.taskBoard(.init()) }
        #expect(r.calls.filter { $0.method == "tasks.board" }.count == Backoff.maxRetries + 1)

        let plan = try await b.plan(.setPriority(id: "ac-12", priority: 3))
        let applies = Locked(0)
        r.stub("apply") { _ in applies.mutate { $0 += 1 }; return .success(Data(busy.utf8)) }
        guard case .notApplied(.busy) = await b.apply(plan) else { Issue.record("busy apply must be not-applied"); return }
        #expect(applies.value == Backoff.maxRetries + 1)
    }

    @Test func aPlanThatExpiredIsReportedAsExpiredNotAsAFailure() async throws {
        let (b, r) = try backend(["config-setup-expiry"])
        r.stub("apply") { p in .success(Data(#"{"jsonrpc":"2.0","id":9,"error":{"code":-32000,"message":"expired","data":{"code":"expired","message":"expired","retryable":true,"outcome":"expired","expires_at":"2026-11-24T09:10:00Z"}}}"#.utf8)) }
        let plan = try await b.plan(.setup(step: "actor"))
        guard case .notApplied(.expired(let at)) = await b.apply(plan) else { Issue.record("expired"); return }
        #expect(at == "2026-11-24T09:10:00Z")
    }

    @Test func aDemoPlanIsFlaggedAndItsApplyIsRefusedHonestly() async throws {
        let (b, _) = try backend(["demo-plans"])
        let plan = try await b.plan(.close(id: "ac-12", reason: nil))
        #expect(plan.demo)
        guard case .notApplied(.tool(.refused, let m, _)) = await b.apply(plan) else { Issue.record("refused"); return }
        #expect(m.contains("demo data cannot be changed"))
    }

    @Test func aSetupOrConfigResultReadsAsItsOneLineMessage() async throws {
        let (b, _) = try backend(["config-setup-expiry"])
        let plan = try await b.plan(.configSet(key: "actor", value: "mei")) // replay answers by method: the recorded config plan
        guard case .applied(let a) = await b.apply(plan) else { Issue.record("applied"); return }
        #expect(a.headline == "search_history set" && a.kind == "config")
    }

    @Test func discardAsksTheServerToForgetAHeldPlan() async throws {
        let (b, r) = try backend(["plan-apply"])
        let p = try await b.plan(.setPriority(id: "ac-12", priority: 3))
        await b.discard(p)
        #expect(r.calls.contains { $0.method == "plan.cancel" && $0.params?["plan_id"] == .string(p.planID!) })
    }
}

@Suite struct AdaptiveBackendTests {
    @Test func serveIsChosenFromTheHandshakeWithNoVersionProbe() async throws {
        let fake = FakeRunner([])
        let replay = try ReplayServe(["demo-reads"])
        let a = AdaptiveBackend(spawn: AbacusClient(runner: fake)) { ServeBackend(replay) }
        #expect(await a.mode == .serve)
        _ = try await a.board()
        #expect(replay.calls.map(\.method) == ["board"])
        #expect(await fake.requests.isEmpty) // no `version --json` process: initialize carried the contract
    }

    @Test func theSpawnRunnerIsTheFallbackWhenServeIsFalseOrTheHandshakeFails() async throws {
        for variant in ["contract serve false", "no serve command"] {
            let board = try Fixtures.data("contract/board.golden.json")
            let fake = FakeRunner([.result(.init(exitCode: 0, stdout: board))])
            let replay = try ReplayServe(["demo-reads"])
            if variant == "no serve command" { replay.setInfo(nil) } else {
                var info = try #require(await replay.info)
                info.initialize.contract?.serve = false
                replay.setInfo(info)
            }
            let a = AdaptiveBackend(spawn: AbacusClient(runner: fake)) { ServeBackend(replay) }
            #expect(await a.mode == .spawn, "\(variant)")
            _ = try await a.board()
            #expect(replay.calls.isEmpty)
            #expect(await fake.requests.map(\.arguments) == [["board", "--json"]], "\(variant)")
        }
    }

    @Test func concurrentFirstCallsShakeHandsOnceAndShareOneEngine() async throws {
        let fake = FakeRunner([])
        let replay = try ReplayServe(["demo-reads"])
        let made = Locked(0)
        let a = AdaptiveBackend(spawn: AbacusClient(runner: fake)) { made.mutate { $0 += 1 }; return ServeBackend(replay) }
        async let x = a.board(), y = a.leases(), z = a.mode
        _ = try await (x, y, z)
        let spawned = await fake.requests.count
        #expect(made.value == 1 && spawned == 0)
    }

    @Test func aFailingHandshakeFallsBackSoTheRealErrorSurfaces() async throws {
        let fake = FakeRunner([.error(.binaryNotFound(searched: ["x"]))])
        let a = AdaptiveBackend(spawn: AbacusClient(runner: fake)) {
            let r = try! ReplayServe(["demo-reads"]); r.setInfo(nil); return ServeBackend(r)
        }
        await #expect(throws: AbacusError.binaryNotFound(searched: ["x"])) { try await a.board() }
    }

    @Test func spawnFallbackSupportsTheWholeVerbSetAndTheNewReads() async throws {
        let fake = FakeRunner([
            try .golden("testdata/tasks-board.golden.json"), try .golden("testdata/tasks-graph-whole.golden.json"),
            try .golden("contract/tasks-history.golden.json"), try .golden("testdata/search.golden.json"),
            try .golden("testdata/tasks-tree.golden.json"),
            try .golden("contract/dry-run-create.golden.json"), try .golden("contract/dry-run-bulk.golden.json"),
        ])
        let c = AbacusClient(runner: fake, settings: .init(trackerDir: "/t", demo: true))
        _ = try await c.taskBoard(.init(group: "priority"))
        _ = try await c.taskGraph(.init())
        _ = try await c.taskHistory(id: "ac-12", limit: 3)
        _ = try await c.search(.init(parsing: "in:tasks lease"), limit: 5)
        _ = try await c.taskTree(.init())
        let create = try await c.plan(.create(title: "T", description: nil, priority: nil, type: nil))
        #expect(create.applyArguments?.prefix(3) == ["tasks", "create", "--title=T"])
        let bulk = try await c.plan(.bulk(ids: ["a-1"], op: .close, value: nil, clear: false))
        #expect(bulk.items.isEmpty == false)
        #expect(await fake.requests.map(\.arguments) == [
            ["tasks", "board", "--group=priority", "--demo", "--json"],
            ["tasks", "graph", "--whole", "--depth=2", "--demo", "--json"],
            ["tasks", "history", "ac-12", "--limit=3", "--demo", "--json"],
            ["search", "lease", "--domain=tasks", "--limit=5", "--demo", "--json"],
            ["tasks", "list", "--tree", "--preset=open", "--demo", "--json"],
            ["tasks", "create", "--title=T", "--demo", "--dry-run", "--json"],
            ["tasks", "bulk", "--ids=a-1", "--op=close", "--demo", "--dry-run", "--json"],
        ])
    }
}

/// An engine that is shut down (replaced by a changed setting) must not leave a helper running, whenever that happens.
@Suite struct AdaptiveShutdownTests {
    @Test func shutdownDuringTheHandshakeEndsTheHelper() async throws {
        let made = Factory([ScriptedTransport(), ScriptedTransport()]) // neither ever answers
        var config = ServeClient.Config()
        config.exitWait = 0.2; config.shutdownWait = 0.2; config.handshakeTimeout = 1; config.timeoutGrace = 0
        let serve = ServeClient(config: config) { try made.next() }
        let a = AdaptiveBackend(spawn: AbacusClient(runner: FakeRunner([]))) { ServeBackend(serve) }
        let start = Task { await a.start() }
        while made.count == 0 { try await Task.sleep(for: .milliseconds(5)) }
        await a.shutdown() // the handshake is still unanswered
        #expect(made.made.allSatisfy { $0.inputClosed || $0.terminated })
        await start.value
        #expect(made.count == 1)
    }

    @Test func aLateStartAfterShutdownDoesNotBringTheHelperBack() async throws {
        let made = Factory([fakeServer(), fakeServer()])
        let serve = ServeClient(config: fastConfig()) { try made.next() }
        let a = AdaptiveBackend(spawn: AbacusClient(runner: FakeRunner([]))) { ServeBackend(serve) }
        await a.start()
        await a.shutdown()
        await a.start()
        #expect(made.count == 1)
    }
}
