import Foundation
import Testing
@testable import AbacusKit

private final class MockPairingTransport: RemoteHostHTTPTransport, @unchecked Sendable {
    typealias Handler = @Sendable (URLRequest) async throws -> RemoteHostHTTPResponse

    private let lock = NSLock()
    private var recorded: [URLRequest] = []
    private let handler: Handler

    init(handler: @escaping Handler) {
        self.handler = handler
    }

    func send(_ request: URLRequest) async throws -> RemoteHostHTTPResponse {
        lock.withLock { recorded.append(request) }
        return try await handler(request)
    }

    var requests: [URLRequest] {
        lock.withLock { recorded }
    }
}

@Suite struct RemoteHostPairingAndFactoryTests {
    @Test func parsesMagicDNSAndQueryPairingLink() throws {
        let link = try RemoteHostPairingLink.parse(
            "http://macmini.tailnet.ts.net:8443/?host=studio-mac&token_env=ABACUS_MACMINI_TOKEN"
        )
        #expect(link.hostName == "studio-mac")
        #expect(link.baseURL == "http://macmini.tailnet.ts.net:8443")
        #expect(link.tailscaleHost == "macmini.tailnet.ts.net")
        #expect(link.tokenEnvHint == "ABACUS_MACMINI_TOKEN")

        let synced = link.toSyncedHost()
        #expect(synced.id == "studio-mac")
        #expect(synced.name == "studio-mac")
        #expect(synced.url == "http://macmini.tailnet.ts.net:8443")
        #expect(synced.tailscaleHost == "macmini.tailnet.ts.net")
        #expect(synced.enabled)
    }

    @Test func derivesShortNameFromMagicDNSAndDetectsTailscaleCGNAT() throws {
        let dnsLink = try RemoteHostPairingLink.parse("https://hetzner-5.tailnet.ts.net:8443")
        #expect(dnsLink.hostName == "hetzner-5")
        #expect(dnsLink.tailscaleHost == "hetzner-5.tailnet.ts.net")
        #expect(dnsLink.tokenEnvHint == nil)

        let ipLink = try RemoteHostPairingLink.parse("http://100.64.12.9:8443")
        #expect(ipLink.hostName == "100.64.12.9")
        #expect(ipLink.tailscaleHost == "100.64.12.9")

        let lanLink = try RemoteHostPairingLink.parse("http://192.168.1.42:8443")
        #expect(lanLink.hostName == "192.168.1.42")
        #expect(lanLink.tailscaleHost == nil)
    }

    @Test func rejectsUnsafePairingURLsAndNonAbacusTokenEnvHints() {
        let badURLs = [
            "",
            "file:///etc/passwd",
            "javascript:alert(1)",
            "http://user:secret@macmini.ts.net:8443",
            "http://macmini.ts.net:8443?token_env=GITHUB_TOKEN",
            "http://macmini.ts.net:8443?token_env=ABACUS_BAD-NAME!",
            "http://macmini.ts.net:8443\n?host=x",
        ]
        for raw in badURLs {
            #expect(throws: RemoteHostProbeError.self) {
                _ = try RemoteHostPairingLink.parse(raw)
            }
        }
    }

    @Test func discoverPairingTargetProbesPairEndpointWithoutBearerToken() async throws {
        let pairJSON = """
        {
          "host": "macmini",
          "auth_required": true,
          "ttl_seconds": 45,
          "endpoints": ["/healthz", "/pair", "/quota", "/spend", "/tasks", "/cards", "/factory"]
        }
        """
        let transport = MockPairingTransport { req in
            #expect(req.url?.path == "/v1/pair")
            #expect(req.value(forHTTPHeaderField: "Authorization") == nil)
            return RemoteHostHTTPResponse(statusCode: 200, body: Data(pairJSON.utf8))
        }
        let client = RemoteHostProbeClient(transport: transport)
        let (link, info) = try await client.discoverPairingTarget(
            "http://macmini.tailnet.ts.net:8443?host=macmini&token_env=ABACUS_HOST_TOKEN"
        )
        #expect(link.hostName == "macmini")
        #expect(info.host == "macmini")
        #expect(info.authRequired)
        #expect(info.ttlSeconds == 45)
        #expect(info.supportsEndpoint("/factory"))
        #expect(info.supportsEndpoint("cards"))
        #expect(!info.supportsEndpoint("/unknown"))
    }

    @Test func discoverPairingTargetFallsBackToHealthzWhenPairReturns404() async throws {
        let transport = MockPairingTransport { req in
            switch req.url?.path {
            case "/v1/pair":
                return RemoteHostHTTPResponse(statusCode: 404, body: Data(#"{"error":"not found"}"#.utf8))
            case "/healthz":
                #expect(req.value(forHTTPHeaderField: "Authorization") == "Bearer fleet-secret")
                return RemoteHostHTTPResponse(statusCode: 200, body: Data(#"{"ok":true}"#.utf8))
            default:
                return RemoteHostHTTPResponse(statusCode: 500)
            }
        }
        let client = RemoteHostProbeClient(transport: transport)
        let (link, info) = try await client.discoverPairingTarget(
            "http://nucbox.tailnet.ts.net:8443?host=nucbox&token_env=ABACUS_HOST_TOKEN",
            bearerToken: "fleet-secret"
        )
        #expect(link.hostName == "nucbox")
        #expect(info.host == "nucbox")
        #expect(info.authRequired)
        #expect(info.supportsEndpoint("/healthz"))
        #expect(transport.requests.count == 2)
    }
}
