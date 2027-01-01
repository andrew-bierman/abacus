import Foundation
import Testing
@testable import AbacusKit

/// Key paths of the non-null values in a JSON document. Arrays collapse to `[]`, so heterogeneous
/// elements union their keys.
func keyPaths(_ v: Any, prefix: String = "") -> Set<String> {
    var out = Set<String>()
    if let d = v as? [String: Any] {
        for (k, x) in d where !(x is NSNull) {
            let p = prefix.isEmpty ? k : "\(prefix).\(k)"
            out.insert(p)
            out.formUnion(keyPaths(x, prefix: p))
        }
    } else if let a = v as? [Any] {
        for x in a where !(x is NSNull) { out.formUnion(keyPaths(x, prefix: prefix + "[]")) }
    }
    return out
}

/// Decodes `data` as `T`, encodes it back, and returns the key paths the model dropped.
func droppedKeys<T: Codable>(_ type: T.Type, _ data: Data) throws -> Set<String> {
    let model = try Contract.decoder.decode(T.self, from: data)
    let back = try Contract.encoder.encode(model)
    let a = try JSONSerialization.jsonObject(with: data)
    let b = try JSONSerialization.jsonObject(with: back)
    return keyPaths(a).subtracting(keyPaths(b))
}

@Suite struct ContractTests {
    /// golden path -> check closure. A golden missing here must be in `unmodeled`.
    static let checks: [String: @Sendable (Data) throws -> Set<String>] = {
        var m: [String: @Sendable (Data) throws -> Set<String>] = [:]
        func add<T: Codable>(_ t: T.Type, _ names: [String]) {
            for n in names { m[n] = { try droppedKeys(T.self, $0) } }
        }
        add(AgentsReport.self, ["contract/agents"])
        add(Applied.self, ["contract/applied-board-post", "contract/applied-update"])
        add(BulkResult.self, ["contract/applied-bulk"])
        add(BoardReport.self, ["contract/board"])
        add(ConfigShow.self, ["contract/config-show"])
        add(Report.self, ["contract/doctor", "contract/doctor-demo", "contract/version", "contract/status", "testdata/status-no-workspace"])
        add(BulkDryRun.self, ["contract/dry-run-bulk"])
        add(DryRun.self, ["assign", "board-post", "board-reply", "close", "comment", "create", "dep", "label",
                          "priority", "reopen", "update"].map { "contract/dry-run-\($0)" })
        add(ErrorEnvelope.self, ["contract/error-not-connected", "contract/error-unknown-outcome", "contract/error-usage"])
        add(FactorySnapshot.self, ["contract/factory"])
        add(LeasesReport.self, ["contract/leases"])
        add(QueuesReport.self, ["contract/queues"])
        add(SetupReport.self, ["contract/setup", "contract/setup-applied"])
        add(TasksReport.self, ["contract/tasks"])
        add(TaskListReport.self, ["testdata/tasks-list"])
        add(TaskDetailReport.self, ["testdata/tasks-show"])
        add(KanbanReport.self, ["testdata/tasks-board"])
        add(TaskTreeReport.self, ["testdata/tasks-tree"])
        add(GraphReport.self, ["testdata/tasks-graph", "testdata/tasks-graph-whole"])
        add(HistoryReport.self, ["contract/tasks-history"])
        add(SearchReport.self, ["contract/search", "testdata/search", "testdata/search-excerpt", "testdata/search-limit"])
        add(WorkspacesReport.self, ["contract/workspaces"])
        return m
    }()

    /// The app has no model for the schema index or the CLI-only config list and task export.
    /// List them explicitly so new goldens fail `everyGoldenIsAccountedFor`.
    static let unmodeled: Set<String> = ["contract/schema-index", "contract/config-list", "testdata/tasks-export",
        // factory.v1 adapter outputs (version/doctor/lanes/attention/runs): the app has no model for them yet.
        "contract/factory-version", "contract/factory-doctor", "contract/factory-lanes", "contract/factory-attention", "contract/factory-runs", "contract/factory-queue", "contract/factory-history",
        // machines.v1 adapter outputs: the app has no model for them yet.
        "contract/machines-version", "contract/machines", "contract/machine-exec"]

    static func key(_ path: String) -> String { path.replacingOccurrences(of: ".golden.json", with: "") }

    @Test func everyGoldenIsAccountedFor() throws {
        let all = Set(try Fixtures.allGoldens().map(Self.key))
        #expect(all.subtracting(Self.checks.keys).subtracting(Self.unmodeled).isEmpty,
                "golden without a model or an entry in `unmodeled`")
        #expect(Set(Self.checks.keys).subtracting(all).isEmpty, "check for a golden that is not vendored")
        #expect(all.count >= 40)
    }

    @Test func everyModeledGoldenDecodesAndDropsNoKey() throws {
        for (name, check) in Self.checks.sorted(by: { $0.key < $1.key }) {
            let data = try Fixtures.data(name + ".golden.json")
            let dropped = try check(data)
            #expect(dropped.isEmpty, "\(name): the model lacks \(dropped.sorted())")
        }
    }

    @Test func unmodeledGoldensAreSchemaVersion1() throws {
        for name in Self.unmodeled {
            let obj = try JSONSerialization.jsonObject(with: try Fixtures.data(name + ".golden.json")) as? [String: Any]
            guard let obj else { continue } // bare-array goldens (factory doctor -json) carry no schema_version
            #expect(obj["schema_version"] as? Int == 1, "\(name)")
        }
    }

    /// The drift check must actually bite: a golden with a field the model lacks is reported.
    @Test func driftIsDetected() throws {
        var obj = try JSONSerialization.jsonObject(with: try Fixtures.data("contract/dry-run-close.golden.json")) as! [String: Any]
        obj["brand_new_field"] = ["nested": 1]
        let data = try JSONSerialization.data(withJSONObject: obj)
        #expect(try droppedKeys(DryRun.self, data) == ["brand_new_field", "brand_new_field.nested"])
    }

    @Test func everyGoldenIsOneSchemaVersion1Document() throws {
        for p in try Fixtures.allGoldens() {
            let obj = try JSONSerialization.jsonObject(with: try Fixtures.data(p)) as? [String: Any]
            guard let obj else { continue } // bare-array goldens (factory doctor -json) carry no schema_version
            #expect(obj["schema_version"] as? Int == 1, "\(p)")
        }
    }

    // MARK: tolerance

    @Test func unknownEnumValuesDoNotBreakDecoding() throws {
        let json = #"{"schema_version":1,"domain":"leases","title":"Leases","state":"brand-new","leases":[{"resource":"x","state":"frozen"}]}"#
        let r = try Contract.decoder.decode(LeasesReport.self, from: Data(json.utf8))
        #expect(r.state == .unknown("brand-new"))
        #expect(r.leases[0].state == .unknown("frozen"))
    }

    @Test func unknownErrorCodeIsFailed() throws {
        let json = #"{"schema_version":1,"error":{"code":"from_the_future","message":"m"}}"#
        #expect(try Contract.decoder.decode(ErrorEnvelope.self, from: Data(json.utf8)).error.code == .failed)
    }

    @Test func absentOptionalsAndNullListsDecode() throws {
        let json = #"{"schema_version":1,"domain":"agents","title":"Agents","state":"connected","agents":[{"id":"a","harness":"h","state":"idle","source":"s","sources":null,"ports":null}]}"#
        let r = try Contract.decoder.decode(AgentsReport.self, from: Data(json.utf8))
        #expect(r.agents[0].sources == nil && r.agents[0].pid == nil)
    }

    @Test func decodedValuesAreRight() throws {
        let leases = try Contract.decoder.decode(LeasesReport.self, from: try Fixtures.data("contract/leases.golden.json"))
        #expect(leases.leases.map(\.state) == [.held, .held, .stale, .free])
        let list = try Contract.decoder.decode(TaskListReport.self, from: try Fixtures.data("testdata/tasks-list.golden.json"))
        #expect(list.rows.count == 9 && list.rows[0].status == .inProgress && list.rows[4].blocked == true)
    }
}
