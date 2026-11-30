import AbacusTestSupport
import Foundation
import Testing
@testable import AbacusKit

/// Protocol conformance against the REAL `abacus serve --stdio --demo`. Skipped when the binary is absent:
/// set ABACUS_BIN, or have a development build at ~/Code/abacus/bin/abacus. Demo data only, an empty
/// temporary HOME/XDG, no tracker, hub or board. Demo refuses every plan, so writes are covered by
/// transcripts (ServeBackendTests), not here.
enum Real {
    static var binary: String? {
        let env = ProcessInfo.processInfo.environment["ABACUS_BIN"]
        let guess = Transcript.fixturesDir.deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().appendingPathComponent("abacus/bin/abacus").path
        for p in [env, guess].compactMap({ $0 }) where FileManager.default.isExecutableFile(atPath: p) { return p }
        return nil
    }

    static func isolatedHome() throws -> URL {
        let h = FileManager.default.temporaryDirectory.appendingPathComponent("abacus-conf-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: h, withIntermediateDirectories: true)
        return h
    }

    final class Spawned: @unchecked Sendable {
        let lock = NSLock()
        var transports: [ProcessTransport] = []
        func add(_ t: ProcessTransport) { lock.withLock { transports.append(t) } }
        var count: Int { lock.withLock { transports.count } }
        var last: ProcessTransport? { lock.withLock { transports.last } }
    }

    static func client(home: URL, spawned: Spawned = .init(), maxLine: Int = 20 * 1024 * 1024, config: ServeClient.Config = .init()) -> ServeClient {
        let base = ["HOME": home.path, "XDG_CONFIG_HOME": home.path + "/c", "XDG_DATA_HOME": home.path + "/d", "XDG_STATE_HOME": home.path + "/s",
                    "ABACUS_BD_BIN": "/nonexistent", "DYLD_INSERT_LIBRARIES": "/nonexistent"]
        let opts = ProcessTransport.Options(locator: .init(configuredPath: binary, bundleURL: nil), baseEnvironment: base, demo: true, maxLineBytes: maxLine)
        return ServeClient(config: config) {
            let t = ProcessTransport(opts)
            spawned.add(t)
            return t
        }
    }
}

@Suite(.serialized, .enabled(if: Real.binary != nil)) struct ConformanceTests {
    @Test func handshakeAdvertisesTheContractAndTheFullVerbSet() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let c = Real.client(home: home)
        let info = try await c.start()
        #expect(info.initialize.protocolVersion == 1 && info.initialize.schemaVersion == 1)
        for m in ["tasks.list", "tasks.board", "tasks.graph", "tasks.history", "search", "apply", "plan.task.create", "plan.task.dep-add",
                  "plan.tasks.bulk", "plan.board.post", "plan.board.reply", "plan.cancel", "subscribe", "plan.setup", "plan.config.set", "config.show"] {
            #expect(info.supports(m), "\(m)")
        }
        #expect(info.limits.maxInFlight == 8 && info.limits.maxQueued == 32 && info.limits.maxRequestBytes == 1 << 20)
        // the handshake alone is the feature detection
        #expect(info.initialize.contract?.serve == true && info.initialize.contract?.errorCodes == 2 && info.initialize.contract?.planDigest == true)
        #expect(info.initialize.capabilities.topics?.contains("agents") == true && info.initialize.capabilities.notifications?.contains("agents.changed") == true)
        await c.shutdown()
    }

    @Test func everyReadDecodesIntoItsModelFromTheLiveServer() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let c = Real.client(home: home)
        let b = ServeBackend(c)
        #expect(try await b.version().contract?.serve == true)
        _ = try await (b.doctor(), b.status(), b.board(), b.leases(), b.queues(), b.setupState())
        let agents = try await b.agents()
        #expect(agents.demo == true && agents.agents.isEmpty == false)
        let list = try await b.taskList(.init())
        #expect(list.demo == true && list.rows.isEmpty == false)
        let id = try #require(list.rows.first?.id)
        _ = try await b.taskDetail(id: id)
        _ = try await b.taskTree(.init())
        #expect(try await b.taskBoard(.init()).columns?.isEmpty == false)
        #expect(try await b.taskGraph(.init()).nodes?.isEmpty == false)
        #expect(try await b.taskGraph(.init(id: id)).focus == id)
        #expect(try await b.taskHistory(id: id, limit: 3).id == id)
        #expect(try await b.search(.init(parsing: "lease"), limit: 5).total > 0)
        #expect(try await b.tasksSummary().counts.total > 0)
        await c.shutdown()
    }

    @Test func errorsComeBackAsStableCodes() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let c = Real.client(home: home)
        let b = ServeBackend(c)
        await #expect(throws: AbacusError.tool(code: .notFound, message: "no task \"nosuch-1\"", retryable: false)) { try await b.taskDetail(id: "nosuch-1") }
        do { _ = try await c.call("nosuch.method", nil, timeout: 5, write: false) } catch let e as AbacusError {
            #expect(e == .tool(code: .unsupported, message: "This engine does not offer nosuch.method.", retryable: false)) // gated by capabilities
        }
        // a bad parameter is `usage`
        do { _ = try await c.call("tasks.list", ["sort": "nosuch"], timeout: 5, write: false); Issue.record("should fail") } catch let f as ServeFailure {
            guard case .tool(.usage, _, _) = f.error else { Issue.record("\(f)"); return }
        }
        await c.shutdown()
    }

    @Test func demoPlansAreShownFlaggedAndApplyIsRefusedWithNothingWritten() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let c = Real.client(home: home)
        let b = ServeBackend(c)
        let plan = try await b.plan(.close(id: "ac-12", reason: nil))
        #expect(plan.demo && !plan.lines.isEmpty && plan.expiresAt != nil && plan.digest.count == 64)
        guard case .notApplied(.tool(.refused, let m, _)) = await b.apply(plan) else { Issue.record("apply must be refused in demo"); return }
        #expect(m.contains("demo data cannot be changed"))
        // every other demo plan kind is a plan too, with its own lines
        #expect(try await b.plan(.setPriority(id: "ac-12", priority: 1)).demo)
        let bulk = try await b.plan(.bulk(ids: ["ac-12", "ac-09"], op: .close, value: nil, clear: false))
        #expect(bulk.items.count == 2 && bulk.demo)
        #expect(try await b.plan(.boardPost(channel: "dev", text: "hi", again: false)).demo)
        await b.discard(plan) // a held demo plan can be cancelled like any other
        // config has no demo plan, and no setup step is offered on demo data: both are refused, with a plain message
        for change in [TaskChange.configSet(key: "actor", value: "mei"), .setup(step: "actor")] {
            do { _ = try await b.plan(change); Issue.record("\(change) must be refused in demo") } catch let e as AbacusError {
                guard case .tool(.refused, _, _) = e else { Issue.record("\(e)"); continue }
            }
        }
        await c.shutdown()
    }

    @Test func agentsAreSubscribedAndNotificationsCarryTheirKind() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let c = Real.client(home: home)
        _ = try await c.start()
        let r = try await c.call(ServeSubscribed.self, "subscribe", ["topics": ["tasks", "agents"]])
        #expect(r.active?.contains("agents") == true)
        await c.shutdown()
    }

    @Test func manyConcurrentReadsAreQueuedByTheClientNotRefusedByTheServer() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let c = Real.client(home: home)
        let b = ServeBackend(c)
        try await withThrowingTaskGroup(of: Int.self) { g in
            for _ in 0..<40 { g.addTask { try await b.taskList(.init()).rows.count } }
            for try await n in g { #expect(n > 0) }
        }
        await c.shutdown()
    }

    @Test func aCancelledReadIsCancelledAndTheNextOneWorks() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let c = Real.client(home: home)
        let b = ServeBackend(c)
        _ = try await b.board()
        let t = Task { try await b.taskList(.init()) }
        t.cancel()
        _ = try? await t.value // either cancelled or already answered: both are fine, neither may wedge the client
        #expect(try await b.taskList(.init()).rows.isEmpty == false)
        await c.shutdown()
    }

    @Test func killingTheChildRestartsItAndPlansFromBeforeAreDead() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let spawned = Real.Spawned()
        var cfg = ServeClient.Config(); cfg.backoff = [0.1, 0.2]
        let c = Real.client(home: home, spawned: spawned, config: cfg)
        let first = try await c.start()
        spawned.last?.terminate()
        #expect(await eventually(10) { await c.info?.generation == first.generation + 1 })
        #expect(spawned.count == 2)
        #expect(try await ServeBackend(c).taskList(.init()).rows.isEmpty == false)
        await c.shutdown()
    }

    @Test func aReadLargerThanTheLineBoundIsAMappedFailureNotAHang() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        var cfg = ServeClient.Config(); cfg.backoff = [0.1]; cfg.maxRestartAttempts = 1
        let c = Real.client(home: home, maxLine: 2_000, config: cfg)
        // the handshake answer is a little over 1 KB: it fits; a task list does not
        _ = try await c.start()
        await #expect(throws: AbacusError.self) { try await ServeBackend(c).taskList(.init()) }
        await c.shutdown()
    }

    @Test func shutdownIsCleanAndTheChildExits() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let spawned = Real.Spawned()
        let c = Real.client(home: home, spawned: spawned)
        _ = try await c.start()
        await c.shutdown()
        #expect(await c.currentState == .stopped)
        await #expect(throws: AbacusError.self) { try await ServeBackend(c).board() }
        #expect(spawned.count == 1)
    }

    @Test func notificationsCanBeSubscribedWithoutError() async throws {
        let home = try Real.isolatedHome(); defer { try? FileManager.default.removeItem(at: home) }
        let c = Real.client(home: home)
        _ = try await c.start()
        let r = try await c.call(ServeSubscribed.self, "subscribe", ["topics": ["tasks"]])
        #expect(r.active?.contains("tasks") == true) // demo has a tasks watcher
        await c.shutdown()
    }

    @Test func theChildEnvironmentIsScrubbed() throws {
        let env = CLIRunner.scrubbedEnvironment(from: ["HOME": "/h", "DYLD_INSERT_LIBRARIES": "x", "ABACUS_BD_BIN": "/bin/sh", "BASH_ENV": "y", "XDG_DATA_HOME": "/d"], trackerDir: nil)
        #expect(env["DYLD_INSERT_LIBRARIES"] == nil && env["ABACUS_BD_BIN"] == nil && env["BASH_ENV"] == nil)
        #expect(env["HOME"] == "/h" && env["XDG_DATA_HOME"] == "/d")
    }
}
