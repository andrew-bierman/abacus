import Foundation
@testable import AbacusKit

enum Fixtures {
    static var root: URL { Bundle.module.resourceURL!.appendingPathComponent("Fixtures") }

    static func data(_ path: String) throws -> Data { try Data(contentsOf: root.appendingPathComponent(path)) }

    /// Every vendored golden, as paths relative to Fixtures (contract/x.golden.json, testdata/y.golden.json).
    static func allGoldens() throws -> [String] {
        var out: [String] = []
        for dir in ["contract", "testdata"] {
            let files = try FileManager.default.contentsOfDirectory(atPath: root.appendingPathComponent(dir).path)
            out += files.filter { $0.hasSuffix(".golden.json") }.map { "\(dir)/\($0)" }
        }
        return out.sorted()
    }
}

/// A runner that returns canned results and records what it was asked.
actor FakeRunner: CommandRunning {
    enum Reply: Sendable {
        case result(CommandResult), error(AbacusError), cancelled
        static func golden(_ path: String, exit: Int32 = 0) throws -> Reply {
            .result(CommandResult(exitCode: exit, stdout: try Fixtures.data(path)))
        }
    }
    private(set) var requests: [CommandRequest] = []
    var replies: [Reply]

    init(_ replies: [Reply]) { self.replies = replies }

    func run(_ request: CommandRequest) async throws -> CommandResult {
        requests.append(request)
        let r = replies.isEmpty ? Reply.error(.launchFailed("no canned reply")) : replies.removeFirst()
        switch r {
        case .result(let c): return c
        case .error(let e): throw e
        case .cancelled: throw CancellationError()
        }
    }
}
