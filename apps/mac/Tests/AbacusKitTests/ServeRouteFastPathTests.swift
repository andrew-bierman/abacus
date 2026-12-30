import AbacusTestSupport
import Foundation
import Testing
@testable import AbacusKit

@Suite struct ServeRouteFastPathTests {
    // MARK: - fastSuccessResponseID

    @Test func fastPathExtractsIDAcrossKeyOrdersWhitespaceAndEscapedPayloads() {
        let cases: [(String, Int)] = [
            (#"{"jsonrpc":"2.0","id":1,"result":{}}"#, 1),
            (#"{"result":{"nested":[1,2,{"a":"b"}]},"id":42,"jsonrpc":"2.0"}"#, 42),
            (#"  { "jsonrpc" : "2.0" , "id" : 9001 , "result" : null }  "#, 9001),
            (#"{"id":0,"result":true}"#, 0),
            (#"{"id":-7,"result":false}"#, -7),
            // Decoy `"error"` and `"method"` tokens inside nested string values must not abort the fast path.
            (#"{"jsonrpc":"2.0","id":19,"result":{"text":"}\",\"error\":{\"code\":-1},\"method\":\"x\"\\","arr":["[{\"id\":999}]"]}}"#, 19),
            (#"{"jsonrpc":"2.0","id":123456789,"result":3.14e-2}"#, 123456789),
        ]
        for (raw, expected) in cases {
            #expect(ServeClient.fastSuccessResponseID(in: Data(raw.utf8)) == expected, "failed for \(raw)")
        }
    }

    @Test func fastPathFallsBackForErrorsNotificationsMalformedAndEscapedKeys() {
        let fallbacks = [
            "",
            "{}",
            #"{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"boom"}}"#,
            #"{"jsonrpc":"2.0","id":1,"result":{},"error":{"code":-32000,"message":"both"}}"#,
            #"{"jsonrpc":"2.0","method":"tasks.changed","params":{"topic":"tasks"}}"#,
            #"{"jsonrpc":"2.0","id":1,"method":"server.req","result":{}}"#,
            #"{"jsonrpc":"2.0","id":"str-1","result":{}}"#,
            #"{"jsonrpc":"2.0","id":1.5,"result":{}}"#,
            #"{"jsonrpc":"2.0","id":01,"result":{}}"#,
            #"{"jsonrpc":"2.0","id":1,"id":2,"result":{}}"#,
            #"{"jsonrpc":"2.0","\u0069d":1,"result":{}}"#,
            #"{"jsonrpc":"2.0","id":1,"result":{}} trailing"#,
            #"{"jsonrpc":"2.0","id":1,"result":{"unclosed":true}"#,
            #"{"jsonrpc":"2.0","id":1,"result":{]}"#,
            #"{"jsonrpc":"2.0","id":1,"result":bogus}"#,
        ]
        for raw in fallbacks {
            #expect(ServeClient.fastSuccessResponseID(in: Data(raw.utf8)) == nil, "expected fallback for \(raw)")
        }
    }

    @Test func fastPathFallsBackCleanlyWhenNestingExceeds64Levels() {
        let open = String(repeating: "[", count: 65)
        let close = String(repeating: "]", count: 65)
        let deep = #"{"jsonrpc":"2.0","id":5,"result":\#(open)1\#(close)}"#
        #expect(ServeClient.fastSuccessResponseID(in: Data(deep.utf8)) == nil)
    }

    // MARK: - ServeInfo O(1) method lookup

    @Test func serveInfoSupportsLookupUpdatesWhenInitializeChanges() throws {
        let json1 = Data(ScriptedTransport.initializeAnswer(id: 1, methods: ["board", "tasks.list"]).utf8)
        let json2 = Data(ScriptedTransport.initializeAnswer(id: 2, methods: ["queues"]).utf8)
        let init1 = try Contract.decoder.decode(ResultOf<ServeInitialize>.self, from: json1).result
        let init2 = try Contract.decoder.decode(ResultOf<ServeInitialize>.self, from: json2).result

        var info = ServeInfo(initialize: init1, generation: 1)
        #expect(info.supports("board"))
        #expect(info.supports("tasks.list"))
        #expect(!info.supports("queues"))
        #expect(info == ServeInfo(initialize: init1, generation: 1))

        info.initialize = init2
        #expect(!info.supports("board"))
        #expect(info.supports("queues"))
        #expect(info != ServeInfo(initialize: init1, generation: 1))
    }

    // MARK: - End-to-end ServeClient routing on large payload

    @Test func serveClientRoutesLargeResultAndSubsequentNotificationAndError() async throws {
        let bigPayload = (0..<200).map { i in
            #"{"id":"t-\#(i)","title":"item \"\#(i)\" with } and \"error\" text"}"#
        }.joined(separator: ",")
        let transport = ScriptedTransport { data, t in
            guard let m = Sent(data), let id = m.id else { return }
            switch m.method {
            case "initialize":
                t.emit(ScriptedTransport.initializeAnswer(id: id))
            case "subscribe":
                t.emit(#"{"jsonrpc":"2.0","id":\#(id),"result":{"active":["tasks"],"schema_version":1}}"#)
            case "shutdown":
                t.emit(#"{"jsonrpc":"2.0","id":\#(id),"result":{"schema_version":1}}"#)
            case "tasks.list":
                t.emit(#"{"jsonrpc":"2.0","id":\#(id),"result":{"rows":[\#(bigPayload)]}}"#)
            case "tasks.show":
                t.emit(#"{"jsonrpc":"2.0","id":\#(id),"error":{"code":-32000,"message":"missing","data":{"code":"not_found","message":"missing"}}}"#)
            default:
                t.emit(#"{"jsonrpc":"2.0","id":\#(id),"result":{}}"#)
            }
        }
        var cfg = ServeClient.Config()
        cfg.timeoutGrace = 0.1
        cfg.exitWait = 0.5
        cfg.shutdownWait = 1

        let client = ServeClient(config: cfg) { transport }
        let line = try await client.call("tasks.list", nil, timeout: 5, write: false)
        #expect(String(decoding: line, as: UTF8.self).contains("t-199"))

        await #expect(throws: ServeFailure.self) {
            _ = try await client.call("tasks.show", nil, timeout: 5, write: false)
        }
        await client.shutdown()
    }
}
