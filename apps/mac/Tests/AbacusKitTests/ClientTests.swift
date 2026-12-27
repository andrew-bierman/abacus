import Foundation
import Testing
@testable import AbacusKit

@Suite struct ClientReadTests {
    @Test func readRunsTheJSONCommandWithTheTrackerAndDecodes() async throws {
        let fake = FakeRunner([try .golden("contract/leases.golden.json")])
        let c = AbacusClient(runner: fake, settings: .init(trackerDir: "/tmp/t"))
        let r = try await c.leases()
        #expect(r.leases.count == 4)
        let req = await fake.requests[0]
        #expect(req.arguments == ["leases", "--json"] && req.trackerDir == "/tmp/t")
    }

    @Test func taskListPassesQuerySortPresetToCoreAndKeepsItsOrder() async throws {
        let fake = FakeRunner([try .golden("testdata/tasks-list.golden.json")])
        let c = AbacusClient(runner: fake)
        let r = try await c.taskList(.init(query: "label:ui", sort: "updated", reverse: true, preset: "all"))
        #expect(await fake.requests[0].arguments == ["tasks", "list", "--preset=all", "--query=label:ui", "--sort=updated", "--reverse", "--json"])
        #expect(r.rows.first?.id == "tk-tbr") // order of the report, not re-sorted
    }

    @Test func allWorkspacesAsksForTheGlobalReadAndDecodesTheTable() async throws {
        #expect(TaskQuery(all: true).params["scope"] == .string("all") && TaskQuery().params["scope"] == nil)
        #expect(KanbanQuery(all: true).arguments.contains("--all") && !KanbanQuery().arguments.contains("--all"))
        let json = #"{"schema_version":1,"roots":["/r"],"workspaces":[{"name":"a","dir":"/r/a","source":"root","state":"ready","tasks":3,"open":2,"ready":1,"blocked":0},{"name":"b","dir":"/r/b","source":"root","state":"error","error":"x","tasks":0,"open":0,"ready":0,"blocked":0}],"totals":{"blocked":0,"closed":0,"deferred":0,"in_progress":0,"open":2,"ready":1,"total":3}}"#
        let fake = FakeRunner([.result(.init(exitCode: 0, stdout: Data(json.utf8)))])
        let r = try await AbacusClient(runner: fake).workspaces()
        #expect(await fake.requests[0].arguments == ["workspaces", "--json"])
        #expect(r.workspaces.map(\.name) == ["a", "b"] && r.workspaces[1].error == "x")
    }

    @Test func errorDocumentMapsToACode() async throws {
        let fake = FakeRunner([try .golden("contract/error-not-connected.golden.json", exit: 1)])
        await #expect(throws: AbacusError.self) { try await AbacusClient(runner: fake).board() }
        let fake2 = FakeRunner([try .golden("contract/error-not-connected.golden.json", exit: 1)])
        do { _ = try await AbacusClient(runner: fake2).board() } catch let e as AbacusError {
            guard case .tool(let code, _, _) = e else { Issue.record("wrong error \(e)"); return }
            #expect(code == .notConnected)
        }
    }

    @Test func newerSchemaVersionIsRefusedNotPartiallyShown() async throws {
        let json = #"{"schema_version":2,"domain":"leases","title":"L","state":"connected","leases":[]}"#
        let fake = FakeRunner([.result(.init(exitCode: 0, stdout: Data(json.utf8)))])
        do { _ = try await AbacusClient(runner: fake).leases(); Issue.record("should throw") } catch {
            #expect(error as? AbacusError == .unsupportedSchema(found: 2))
        }
    }

    @Test func doctorWithFailingCheckStillDecodesOnExit1() async throws {
        let fake = FakeRunner([try .golden("contract/doctor.golden.json", exit: 1)])
        let r = try await AbacusClient(runner: fake).doctor()
        #expect(r.overview?.headline.isEmpty == false)
    }

    @Test func emptyStdoutIsAMappedFailure() async throws {
        let fake = FakeRunner([.result(.init(exitCode: 2, stdout: Data(), stderr: "bad flag\nusage"))])
        do { _ = try await AbacusClient(runner: fake).leases() } catch {
            #expect(error as? AbacusError == .tool(code: .usage, message: "bad flag", retryable: false))
        }
    }

    @Test func garbageStdoutIsMalformedNotACrash() async throws {
        let fake = FakeRunner([.result(.init(exitCode: 0, stdout: Data("<html>".utf8)))])
        do { _ = try await AbacusClient(runner: fake).leases(); Issue.record("should throw") } catch {
            guard case .malformedOutput = error as? AbacusError else { Issue.record("\(error)"); return }
        }
    }

    @Test func taskIDIsValidatedBeforeAnythingRuns() async throws {
        let fake = FakeRunner([])
        await #expect(throws: TaskChange.Invalid.self) { try await AbacusClient(runner: fake).taskDetail(id: "--help") }
        #expect(await fake.requests.isEmpty)
    }
}

@Suite struct WriteFlowTests {
    func plan(_ fake: FakeRunner, _ change: TaskChange = .close(id: "ac-12", reason: "done")) async throws -> (AbacusClient, WritePlan) {
        let c = AbacusClient(runner: fake)
        return (c, try await c.plan(change))
    }

    @Test func planIsADryRunThatCarriesTheDigest() async throws {
        let fake = FakeRunner([try .golden("contract/dry-run-close.golden.json")])
        let (_, p) = try await plan(fake)
        #expect(await fake.requests[0].arguments == ["tasks", "close", "ac-12", "--reason=done", "--dry-run", "--json"])
        #expect(p.digest == "5f6720e791c225d760348e7a89b8a5989edf6cf2337fceb7c1ccd09f16aaf0f8")
        #expect(p.lines == ["close task ac-12", "title: \"wire the lease heartbeat\"", "status: \"in_progress\" -> \"closed\"", "reason: \"done\""])
        #expect(p.applyArguments == ["tasks", "close", "ac-12", "--reason=done", "--yes", "--expect-digest", p.digest, "--json"])
        #expect(p.displayCommand == "abacus tasks close ac-12 '--reason=done' --yes --expect-digest \(p.digest) --json" || p.displayCommand.hasPrefix("abacus tasks close ac-12 --reason=done --yes"))
        #expect(p.coreCommand == "bd close ac-12 --json --reason=done")
    }

    @Test func applySendsExactlyTheConfirmedCommandAndReportsApplied() async throws {
        let fake = FakeRunner([try .golden("contract/dry-run-close.golden.json"), try .golden("contract/applied-update.golden.json")])
        let (c, p) = try await plan(fake)
        let out = await c.apply(p)
        guard case .applied(let a) = out else { Issue.record("\(out)"); return }
        #expect(a.taskID == "demo-1" && a.planDigest.count == 64)
        let reqs = await fake.requests
        #expect(reqs[1].arguments == p.applyArguments)
    }

    @Test func aPlanIsSingleUseInTheClient() async throws {
        let fake = FakeRunner([try .golden("contract/dry-run-close.golden.json"), try .golden("contract/applied-update.golden.json")])
        let (c, p) = try await plan(fake)
        _ = await c.apply(p)
        let second = await c.apply(p)
        #expect(second == .notApplied(.tool(code: .alreadyApplied, message: "this plan was already applied", retryable: false)))
        #expect(await fake.requests.count == 2) // the second apply never reached the runner
    }

    @Test func unknownOutcomeFromCoreIsShownAsUnknown() async throws {
        let fake = FakeRunner([try .golden("contract/dry-run-close.golden.json"), try .golden("contract/error-unknown-outcome.golden.json", exit: 1)])
        let (c, p) = try await plan(fake)
        guard case .unknown(let m) = await c.apply(p) else { Issue.record("not unknown"); return }
        #expect(m.contains("result unknown"))
    }

    @Test(arguments: [AbacusError.timedOut(seconds: 60), .outputTooLarge(limit: 1), .crashed(signal: 9)])
    func aWriteThatDiesAfterLaunchIsUnknownNeverNotApplied(error: AbacusError) async throws {
        let fake = FakeRunner([try .golden("contract/dry-run-close.golden.json"), .error(error)])
        let (c, p) = try await plan(fake)
        guard case .unknown = await c.apply(p) else { Issue.record("expected unknown"); return }
    }

    @Test func cancelMidWriteIsUnknown() async throws {
        let fake = FakeRunner([try .golden("contract/dry-run-close.golden.json"), .cancelled])
        let (c, p) = try await plan(fake)
        guard case .unknown = await c.apply(p) else { Issue.record("expected unknown"); return }
    }

    @Test func aWriteThatNeverStartedIsNotApplied() async throws {
        let fake = FakeRunner([try .golden("contract/dry-run-close.golden.json"), .error(.binaryNotFound(searched: []))])
        let (c, p) = try await plan(fake)
        guard case .notApplied = await c.apply(p) else { Issue.record("expected notApplied"); return }
    }

    @Test func unreadableAnswerToAWriteIsUnknown() async throws {
        let fake = FakeRunner([try .golden("contract/dry-run-close.golden.json"), .result(.init(exitCode: 1, stdout: Data()))])
        let (c, p) = try await plan(fake)
        guard case .unknown = await c.apply(p) else { Issue.record("expected unknown"); return }
    }

    @Test func changedIsNotAppliedAndNothingRetries() async throws {
        let json = #"{"schema_version":1,"error":{"code":"changed","message":"moved","retryable":true}}"#
        let fake = FakeRunner([try .golden("contract/dry-run-close.golden.json"), .result(.init(exitCode: 1, stdout: Data(json.utf8)))])
        let (c, p) = try await plan(fake)
        #expect(await c.apply(p) == .notApplied(.tool(code: .changed, message: "moved", retryable: true)))
        #expect(await fake.requests.count == 2)
    }

    @Test func aMalformedDigestIsRefusedBeforeConfirm() async throws {
        let json = #"{"schema_version":1,"dry_run":true,"argv":["bd"],"change":["x"],"plan_digest":"nope"}"#
        let fake = FakeRunner([.result(.init(exitCode: 0, stdout: Data(json.utf8)))])
        await #expect(throws: AbacusError.self) { try await AbacusClient(runner: fake).plan(.close(id: "a-1", reason: nil)) }
    }

    @Test func changeArgumentsAreValidated() throws {
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.close(id: "-rf", reason: nil).arguments() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.close(id: "a b", reason: nil).arguments() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.label(id: "a-1", label: "-x", add: true).arguments() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.assign(id: "a-1", name: "--clear").arguments() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.setPriority(id: "a-1", priority: 5).arguments() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.update(id: "a-1", title: nil, status: "closed", priority: nil).arguments() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.update(id: "a-1", title: nil, status: nil, priority: nil).arguments() }
        #expect(throws: TaskChange.Invalid.self) { try TaskChange.comment(id: "a-1", text: "  ").arguments() }
        #expect(try TaskChange.comment(id: "a-1", text: "-starts with dash").arguments() == ["tasks", "comment", "a-1", "--text=-starts with dash"])
        #expect(try TaskChange.assign(id: "a-1", name: nil).arguments() == ["tasks", "assign", "a-1", "--clear"])
        #expect(try TaskChange.label(id: "a-1", label: "ui", add: false).arguments() == ["tasks", "label", "remove", "a-1", "ui"])
    }
}
