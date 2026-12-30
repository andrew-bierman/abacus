import Foundation

/// Public host discovery metadata returned by `GET /pair` or `GET /v1/pair` on an Abacus `HostServer`.
/// Contains zero secrets so native clients can verify reachability, host identity, and bearer auth
/// requirements before prompting the user for a token.
public struct RemoteHostPairInfo: Codable, Sendable, Equatable {
    public let host: String
    public let authRequired: Bool
    public let ttlSeconds: Int
    public let endpoints: [String]

    enum CodingKeys: String, CodingKey {
        case host
        case authRequired = "auth_required"
        case ttlSeconds = "ttl_seconds"
        case endpoints
    }

    public init(
        host: String,
        authRequired: Bool = false,
        ttlSeconds: Int = 60,
        endpoints: [String] = []
    ) {
        self.host = Sanitize.line(host)
        self.authRequired = authRequired
        self.ttlSeconds = max(0, ttlSeconds)
        self.endpoints = endpoints.map { Sanitize.line($0) }
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let rawHost = try c.decodeIfPresent(String.self, forKey: .host) ?? ""
        self.host = Sanitize.line(rawHost)
        self.authRequired = try c.decodeIfPresent(Bool.self, forKey: .authRequired) ?? false
        let rawTTL = try c.decodeIfPresent(Int.self, forKey: .ttlSeconds) ?? 60
        self.ttlSeconds = max(0, rawTTL)
        let rawEndpoints = try c.decodeIfPresent([String].self, forKey: .endpoints) ?? []
        self.endpoints = rawEndpoints.map { Sanitize.line($0) }
    }

    /// Returns true if the remote host advertises the given endpoint path (e.g. `"/factory"`).
    public func supportsEndpoint(_ path: String) -> Bool {
        let normalized = path.hasPrefix("/") ? path : "/\(path)"
        return endpoints.contains { $0 == normalized || $0 == "/v1\(normalized)" }
    }
}

/// Parsed and validated pairing URL scanned from an `abacus up` QR code or `abacus init --join` command.
///
/// Enforces App Store & Tailscale security invariants:
/// - Only `http` and `https` schemes are permitted.
/// - Embedded URL credentials (`user:pass@host`) are rejected so secrets stay strictly in Keychain.
/// - Optional `token_env` query hints must be `ABACUS_`-prefixed identifier names (never raw tokens).
public struct RemoteHostPairingLink: Sendable, Equatable {
    public let hostName: String
    public let baseURL: String
    public let tailscaleHost: String?
    public let tokenEnvHint: String?

    public init(
        hostName: String,
        baseURL: String,
        tailscaleHost: String? = nil,
        tokenEnvHint: String? = nil
    ) {
        self.hostName = hostName
        self.baseURL = baseURL
        self.tailscaleHost = tailscaleHost
        self.tokenEnvHint = tokenEnvHint
    }

    /// Parses and validates a raw pairing URL such as
    /// `http://macmini.tailnet.ts.net:8443?host=macmini&token_env=ABACUS_HOST_TOKEN`.
    public static func parse(_ raw: String) throws -> RemoteHostPairingLink {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !containsControlCharacter(trimmed) else {
            throw RemoteHostProbeError.invalidURL(raw)
        }
        guard var components = URLComponents(string: trimmed) else {
            throw RemoteHostProbeError.invalidURL(raw)
        }
        guard let scheme = components.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let rawHost = components.host, !rawHost.isEmpty else {
            throw RemoteHostProbeError.unsafeURL(raw)
        }
        guard components.user == nil && components.password == nil else {
            throw RemoteHostProbeError.unsafeURL(raw)
        }

        let queryItems = components.queryItems ?? []
        let explicitHost = queryItems
            .first(where: { $0.name == "host" })?
            .value
            .map { Sanitize.line($0).trimmingCharacters(in: .whitespacesAndNewlines) }
            .flatMap { $0.isEmpty ? nil : $0 }

        var tokenEnvHint: String?
        if let rawTokenEnv = queryItems.first(where: { $0.name == "token_env" })?.value {
            let cleanEnv = rawTokenEnv.trimmingCharacters(in: .whitespacesAndNewlines)
            if !cleanEnv.isEmpty {
                guard isSafePairingTokenEnv(cleanEnv) else {
                    throw RemoteHostProbeError.unsafeURL(raw)
                }
                tokenEnvHint = cleanEnv
            }
        }

        // Normalize baseURL by stripping query/fragment and trailing path slashes.
        components.scheme = scheme
        var normalizedPath = components.path
        while normalizedPath.hasSuffix("/") {
            normalizedPath.removeLast()
        }
        components.path = normalizedPath
        components.query = nil
        components.fragment = nil
        guard let cleanBaseURL = components.url?.absoluteString else {
            throw RemoteHostProbeError.invalidURL(raw)
        }

        let derivedHostName = explicitHost ?? defaultDisplayHostName(from: rawHost)
        let tailscaleHost = isTailscaleHost(rawHost) ? rawHost : nil

        return RemoteHostPairingLink(
            hostName: derivedHostName,
            baseURL: cleanBaseURL,
            tailscaleHost: tailscaleHost,
            tokenEnvHint: tokenEnvHint
        )
    }

    /// Converts this pairing link into a `SyncedHost` ready to persist in `HostConfigSyncStore`.
    public func toSyncedHost(id: String? = nil, enabled: Bool = true) -> SyncedHost {
        let resolvedID: String
        if let id, !id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            resolvedID = Sanitize.line(id)
        } else {
            resolvedID = hostName.lowercased()
        }
        return SyncedHost(
            id: resolvedID,
            name: hostName,
            url: baseURL,
            tailscaleHost: tailscaleHost,
            enabled: enabled
        )
    }

    private static func defaultDisplayHostName(from host: String) -> String {
        let clean = Sanitize.line(host)
        if isIPv4Address(clean) || clean.contains(":") {
            return clean
        }
        if let dot = clean.firstIndex(of: ".") {
            let prefix = String(clean[..<dot])
            if !prefix.isEmpty {
                return prefix
            }
        }
        return clean
    }

    private static func isTailscaleHost(_ host: String) -> Bool {
        let lower = host.lowercased()
        if lower.hasSuffix(".ts.net") || lower.hasSuffix(".ts.net.") {
            return true
        }
        return isTailscaleCGNATIPv4(lower)
    }

    /// Matches Tailscale's RFC 6598 CGNAT range (`100.64.0.0/10`, i.e. `100.64.*.*` through `100.127.*.*`).
    private static func isTailscaleCGNATIPv4(_ host: String) -> Bool {
        let parts = host.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 4,
              let a = UInt8(parts[0]),
              let b = UInt8(parts[1]),
              UInt8(parts[2]) != nil,
              UInt8(parts[3]) != nil else {
            return false
        }
        return a == 100 && (64...127).contains(b)
    }

    private static func isIPv4Address(_ host: String) -> Bool {
        let parts = host.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 4 else { return false }
        return parts.allSatisfy { UInt8($0) != nil }
    }

    private static func containsControlCharacter(_ s: String) -> Bool {
        s.unicodeScalars.contains { $0.value < 0x20 || $0.value == 0x7F }
    }

    /// Matches Go's `pairingTokenEnv` policy: valid ASCII env identifier starting with `ABACUS_`.
    private static func isSafePairingTokenEnv(_ value: String) -> Bool {
        guard value.hasPrefix("ABACUS_"), value.count > "ABACUS_".count, value.count <= 64 else {
            return false
        }
        for (idx, scalar) in value.unicodeScalars.enumerated() {
            let v = scalar.value
            let isLetter = (v >= 0x41 && v <= 0x5A) || (v >= 0x61 && v <= 0x7A)
            let isDigit = (v >= 0x30 && v <= 0x39)
            let isUnderscore = (v == 0x5F)
            if idx == 0 {
                guard isLetter || isUnderscore else { return false }
            } else {
                guard isLetter || isDigit || isUnderscore else { return false }
            }
        }
        return true
    }
}
