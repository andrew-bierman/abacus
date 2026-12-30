import Foundation

/// Versioned schema identifiers for Abacus host-probe HTTP endpoints (`/v1/quota`, `/v1/spend`, `/v1/tasks`, `/v1/cards`).
public enum ProbeSchema {
    public static let cardV1 = ProbeCardLimits.schemaCardV1
    public static let quotaV1 = "abacus.quota.v1"
    public static let spendV1 = "abacus.spend.v1"
    public static let tasksV1 = "abacus.tasks.v1"
}

/// Concurrency-safe, zero-formatter pure-Swift UTF-8 RFC 3339 timestamp parser, validator, and formatter.
public enum ProbeRFC3339 {
    private static let utc = TimeZone(secondsFromGMT: 0)!
    private static let fallbackFormat = Date.ISO8601FormatStyle(
        dateSeparator: .dash,
        dateTimeSeparator: .standard,
        timeSeparator: .colon,
        timeZoneSeparator: .colon,
        includingFractionalSeconds: false,
        timeZone: utc
    )

    /// Parses an RFC 3339 / ISO 8601 timestamp string (with or without fractional seconds, `Z`, `±HH:MM`, or `±HHMM`).
    public static func parse(_ raw: String) -> Date? {
        guard !raw.isEmpty else { return nil }
        if let first = raw.utf8.first, let last = raw.utf8.last, first < 0x80, last < 0x80 {
            return parseContiguous(raw, strict: false)
        }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        return parseContiguous(trimmed, strict: false)
    }

    /// Parses a strict RFC 3339 timestamp (`YYYY-MM-DD[Tt]HH:MM:SS(.frac)?([Zz]|[+-]HH:MM)`)
    /// with no leading/trailing whitespace and exact calendar validation.
    static func parseStrict(_ raw: String) -> Date? {
        guard !raw.isEmpty else { return nil }
        return parseContiguous(raw, strict: true)
    }

    /// Formats a `Date` as UTC RFC 3339 (`YYYY-MM-DDTHH:MM:SSZ`).
    public static func format(_ date: Date) -> String {
        let ts = date.timeIntervalSince1970
        guard ts.isFinite, ts >= -62_135_596_800, ts <= 253_402_300_799 else {
            return fallbackFormat.format(date)
        }
        let totalSeconds = Int64(ts.rounded(.down))
        var days = totalSeconds / 86_400
        var rem = totalSeconds % 86_400
        if rem < 0 {
            rem += 86_400
            days -= 1
        }
        let hour = Int(rem / 3_600)
        let remMin = Int(rem % 3_600)
        let minute = remMin / 60
        let second = remMin % 60

        let z = days + 719_468
        let era = (z >= 0 ? z : z - 146_096) / 146_097
        let doe = z - era * 146_097
        let yoe = (doe - doe / 1_460 + doe / 36_524 - doe / 146_096) / 365
        let y = yoe + era * 400
        let doy = doe - (365 * yoe + yoe / 4 - yoe / 100)
        let mp = (5 * doy + 2) / 153
        let day = Int(doy - (153 * mp + 2) / 5 + 1)
        let month = Int(mp + (mp < 10 ? 3 : -9))
        let year = Int(y + (month <= 2 ? 1 : 0))
        guard (0...9999).contains(year) else {
            return fallbackFormat.format(date)
        }

        let zero: UInt8 = 0x30
        return String(unsafeUninitializedCapacity: 20) { buf in
            buf[0] = zero + UInt8((year / 1_000) % 10)
            buf[1] = zero + UInt8((year / 100) % 10)
            buf[2] = zero + UInt8((year / 10) % 10)
            buf[3] = zero + UInt8(year % 10)
            buf[4] = 0x2D // '-'
            buf[5] = zero + UInt8(month / 10)
            buf[6] = zero + UInt8(month % 10)
            buf[7] = 0x2D // '-'
            buf[8] = zero + UInt8(day / 10)
            buf[9] = zero + UInt8(day % 10)
            buf[10] = 0x54 // 'T'
            buf[11] = zero + UInt8(hour / 10)
            buf[12] = zero + UInt8(hour % 10)
            buf[13] = 0x3A // ':'
            buf[14] = zero + UInt8(minute / 10)
            buf[15] = zero + UInt8(minute % 10)
            buf[16] = 0x3A // ':'
            buf[17] = zero + UInt8(second / 10)
            buf[18] = zero + UInt8(second % 10)
            buf[19] = 0x5A // 'Z'
            return 20
        }
    }

    /// Validates strict RFC 3339 grammar and calendar validity.
    static func validate(_ raw: String, path: String) throws {
        guard !isBlank(raw) else {
            throw ProbeCardValidationError.missingRequiredField(path: "probe", field: path)
        }
        guard parseStrict(raw) != nil else {
            throw ProbeCardValidationError.invalidTimestamp(path: path, value: raw)
        }
    }

    static func isBlank(_ s: String) -> Bool {
        for b in s.utf8 {
            if b >= 0x80 {
                return s.unicodeScalars.allSatisfy { CharacterSet.whitespacesAndNewlines.contains($0) }
            }
            if !isASCIIWhitespace(b) {
                return false
            }
        }
        return true
    }

    private static func isASCIIWhitespace(_ b: UInt8) -> Bool {
        b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C
    }

    private static func parseContiguous(_ raw: String, strict: Bool) -> Date? {
        if let result = raw.utf8.withContiguousStorageIfAvailable({ parseBuffer($0, strict: strict) }) {
            return result
        }
        let copy = Array(raw.utf8)
        return copy.withUnsafeBufferPointer { parseBuffer($0, strict: strict) }
    }

    private static func parseBuffer(_ bytes: UnsafeBufferPointer<UInt8>, strict: Bool) -> Date? {
        var lo = 0
        var hi = bytes.count
        if !strict {
            while lo < hi, isASCIIWhitespace(bytes[lo]) { lo += 1 }
            while hi > lo, isASCIIWhitespace(bytes[hi - 1]) { hi -= 1 }
        }
        guard hi - lo >= 20 else { return nil }

        @inline(__always)
        func digit(_ b: UInt8) -> Int? {
            guard b >= 0x30, b <= 0x39 else { return nil }
            return Int(b - 0x30)
        }
        @inline(__always)
        func digits2(_ idx: Int) -> Int? {
            guard let a = digit(bytes[idx]), let b = digit(bytes[idx + 1]) else { return nil }
            return a * 10 + b
        }

        guard let y0 = digit(bytes[lo]),
              let y1 = digit(bytes[lo + 1]),
              let y2 = digit(bytes[lo + 2]),
              let y3 = digit(bytes[lo + 3]),
              bytes[lo + 4] == 0x2D,
              let month = digits2(lo + 5),
              bytes[lo + 7] == 0x2D,
              let day = digits2(lo + 8),
              bytes[lo + 10] == 0x54 || bytes[lo + 10] == 0x74,
              let hour = digits2(lo + 11),
              bytes[lo + 13] == 0x3A,
              let minute = digits2(lo + 14),
              bytes[lo + 16] == 0x3A,
              let second = digits2(lo + 17)
        else { return nil }

        let year = y0 * 1_000 + y1 * 100 + y2 * 10 + y3
        guard (1...12).contains(month),
              (1...daysInMonth(year: year, month: month)).contains(day),
              (0...23).contains(hour),
              (0...59).contains(minute),
              (0...59).contains(second)
        else { return nil }

        var pos = lo + 19
        var frac = 0.0
        if pos < hi, bytes[pos] == 0x2E { // '.'
            pos += 1
            let fracStart = pos
            var fracValue: Int64 = 0
            var fracScale = 1.0
            var kept = 0
            while pos < hi, let d = digit(bytes[pos]) {
                if kept < 9 {
                    fracValue = fracValue * 10 + Int64(d)
                    fracScale *= 10.0
                    kept += 1
                }
                pos += 1
            }
            guard pos > fracStart else { return nil }
            frac = Double(fracValue) / fracScale
        }

        guard pos < hi else { return nil }
        let tzMarker = bytes[pos]
        let tzOffsetSeconds: Int
        if tzMarker == 0x5A || tzMarker == 0x7A { // 'Z' / 'z'
            guard pos + 1 == hi else { return nil }
            tzOffsetSeconds = 0
        } else if tzMarker == 0x2B || tzMarker == 0x2D { // '+' / '-'
            let sign = tzMarker == 0x2B ? 1 : -1
            let rem = hi - (pos + 1)
            if rem == 5, bytes[pos + 3] == 0x3A {
                guard let tzH = digits2(pos + 1), let tzM = digits2(pos + 4),
                      tzH <= 23, tzM <= 59 else { return nil }
                tzOffsetSeconds = sign * (tzH * 3_600 + tzM * 60)
            } else if !strict, rem == 4 {
                guard let tzH = digits2(pos + 1), let tzM = digits2(pos + 3),
                      tzH <= 23, tzM <= 59 else { return nil }
                tzOffsetSeconds = sign * (tzH * 3_600 + tzM * 60)
            } else {
                return nil
            }
        } else {
            return nil
        }

        let days = daysFromCivil(year: Int64(year), month: Int64(month), day: Int64(day))
        let whole = days * 86_400 + Int64(hour) * 3_600 + Int64(minute) * 60 + Int64(second) - Int64(tzOffsetSeconds)
        return Date(timeIntervalSince1970: Double(whole) + frac)
    }

    private static func daysInMonth(year: Int, month: Int) -> Int {
        switch month {
        case 1, 3, 5, 7, 8, 10, 12: 31
        case 4, 6, 9, 11: 30
        case 2: ((year % 4 == 0 && year % 100 != 0) || (year % 400 == 0)) ? 29 : 28
        default: 0
        }
    }

    private static func daysFromCivil(year: Int64, month: Int64, day: Int64) -> Int64 {
        let y = month <= 2 ? year - 1 : year
        let era = (y >= 0 ? y : y - 399) / 400
        let yoe = y - era * 400
        let doy = (153 * (month + (month > 2 ? -3 : 9)) + 2) / 5 + day - 1
        let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy
        return era * 146_097 + doe - 719_468
    }
}

// MARK: - /healthz

/// Response body returned by `GET /healthz` on an Abacus `HostServer`.
public struct ProbeHealthResponse: Codable, Equatable, Sendable {
    public let ok: Bool

    public init(ok: Bool) {
        self.ok = ok
    }
}

// MARK: - /v1/cards

/// Decodes either a single `abacus.card.v1` JSON object or a JSON array of cards, matching
/// `internal/probes/server.go`'s `HostServer.cachedCards` contract.
public enum ProbeCardsDecoder {
    public static func decodeDeck(from data: Data, using decoder: JSONDecoder = JSONDecoder()) throws -> [ProbeCardPayload] {
        guard !data.isEmpty else {
            throw ProbeCardValidationError.emptyPayload
        }
        guard data.count <= ProbeCardLimits.maxPayloadBytes else {
            throw ProbeCardValidationError.payloadTooLarge(
                actual: data.count,
                limit: ProbeCardLimits.maxPayloadBytes
            )
        }

        let firstNonWhitespace = data.first { byte in
            byte != 0x20 && byte != 0x09 && byte != 0x0A && byte != 0x0D
        }

        let cards: [ProbeCardPayload]
        do {
            if firstNonWhitespace == UInt8(ascii: "[") {
                cards = try decoder.decode([ProbeCardPayload].self, from: data)
            } else {
                cards = [try decoder.decode(ProbeCardPayload.self, from: data)]
            }
        } catch {
            throw ProbeCardValidationError.decodingFailed(error.localizedDescription)
        }

        for card in cards {
            try card.validate()
        }
        return cards
    }
}

// MARK: - /v1/quota (`abacus.quota.v1`)

/// Burn-rate and pace projection for one quota window (`probe-quota.schema.json`).
public struct ProbeQuotaPace: Codable, Equatable, Sendable {
    public var aheadOfPace: Bool?
    public var burnRatePerHour: Double?
    public var expectedPct: Double?
    public var projectedExhaustionAt: String?
    public var willLastToReset: Bool?

    public enum CodingKeys: String, CodingKey {
        case aheadOfPace = "ahead_of_pace"
        case burnRatePerHour = "burn_rate_per_hour"
        case expectedPct = "expected_pct"
        case projectedExhaustionAt = "projected_exhaustion_at"
        case willLastToReset = "will_last_to_reset"
    }

    public init(
        aheadOfPace: Bool? = nil,
        burnRatePerHour: Double? = nil,
        expectedPct: Double? = nil,
        projectedExhaustionAt: String? = nil,
        willLastToReset: Bool? = nil
    ) {
        self.aheadOfPace = aheadOfPace
        self.burnRatePerHour = burnRatePerHour
        self.expectedPct = expectedPct
        self.projectedExhaustionAt = projectedExhaustionAt
        self.willLastToReset = willLastToReset
    }
}

/// One quota or rate-limit window (`probe-quota.schema.json`).
public struct ProbeQuotaWindow: Codable, Equatable, Sendable {
    public var name: String
    public var used: Double?
    public var limit: Double?
    public var unit: String?
    public var usedPct: Double?
    public var remainingPct: Double?
    public var windowMinutes: Int?
    public var resetsAt: String?
    public var pace: ProbeQuotaPace?
    public var meta: [String: ProbeCardJSONValue]?

    public enum CodingKeys: String, CodingKey {
        case name, used, limit, unit, pace, meta
        case usedPct = "used_pct"
        case remainingPct = "remaining_pct"
        case windowMinutes = "window_minutes"
        case resetsAt = "resets_at"
    }

    public init(
        name: String,
        used: Double? = nil,
        limit: Double? = nil,
        unit: String? = nil,
        usedPct: Double? = nil,
        remainingPct: Double? = nil,
        windowMinutes: Int? = nil,
        resetsAt: String? = nil,
        pace: ProbeQuotaPace? = nil,
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.name = name
        self.used = used
        self.limit = limit
        self.unit = unit
        self.usedPct = usedPct
        self.remainingPct = remainingPct
        self.windowMinutes = windowMinutes
        self.resetsAt = resetsAt
        self.pace = pace
        self.meta = meta
    }

    /// Effective utilization percentage (0-100+, derived from `used_pct`, `remaining_pct`, or `used / limit`).
    public var effectiveUsedPct: Double? {
        if let usedPct, usedPct.isFinite {
            return max(0, usedPct)
        }
        if let remainingPct, remainingPct.isFinite {
            return max(0, 100.0 - remainingPct)
        }
        if let used, let limit, used.isFinite, limit.isFinite, limit > 0 {
            return max(0, (used / limit) * 100.0)
        }
        return nil
    }
}

/// One provider or account quota snapshot (`probe-quota.schema.json`).
public struct ProbeQuotaEntry: Codable, Equatable, Sendable {
    public var provider: String
    public var account: String?
    public var active: Bool?
    public var host: String?
    public var plan: String?
    public var status: String?
    public var updatedAt: String?
    public var windows: [ProbeQuotaWindow]
    public var meta: [String: ProbeCardJSONValue]?

    public enum CodingKeys: String, CodingKey {
        case provider, account, active, host, plan, status, windows, meta
        case updatedAt = "updated_at"
    }

    public init(
        provider: String,
        account: String? = nil,
        active: Bool? = nil,
        host: String? = nil,
        plan: String? = nil,
        status: String? = nil,
        updatedAt: String? = nil,
        windows: [ProbeQuotaWindow],
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.provider = provider
        self.account = account
        self.active = active
        self.host = host
        self.plan = plan
        self.status = status
        self.updatedAt = updatedAt
        self.windows = windows
        self.meta = meta
    }
}

/// Top-level `abacus.quota.v1` payload served by `GET /v1/quota`.
public struct ProbeQuotaPayload: Codable, Equatable, Sendable {
    public var schema: String
    public var collectedAt: String
    public var host: String?
    public var probe: String?
    public var source: String?
    public var ttlSeconds: Int?
    public var stale: Bool?
    public var error: String?
    public var entries: [ProbeQuotaEntry]
    public var meta: [String: ProbeCardJSONValue]?

    public enum CodingKeys: String, CodingKey {
        case schema, host, probe, source, stale, error, entries, meta
        case collectedAt = "collected_at"
        case ttlSeconds = "ttl_seconds"
    }

    public init(
        schema: String = ProbeSchema.quotaV1,
        collectedAt: String,
        host: String? = nil,
        probe: String? = nil,
        source: String? = nil,
        ttlSeconds: Int? = nil,
        stale: Bool? = nil,
        error: String? = nil,
        entries: [ProbeQuotaEntry],
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.schema = schema
        self.collectedAt = collectedAt
        self.host = host
        self.probe = probe
        self.source = source
        self.ttlSeconds = ttlSeconds
        self.stale = stale
        self.error = error
        self.entries = entries
        self.meta = meta
    }

    public static func decode(from data: Data, using decoder: JSONDecoder = JSONDecoder()) throws -> ProbeQuotaPayload {
        guard !data.isEmpty else { throw ProbeCardValidationError.emptyPayload }
        guard data.count <= ProbeCardLimits.maxPayloadBytes else {
            throw ProbeCardValidationError.payloadTooLarge(actual: data.count, limit: ProbeCardLimits.maxPayloadBytes)
        }
        let payload: ProbeQuotaPayload
        do {
            payload = try decoder.decode(ProbeQuotaPayload.self, from: data)
        } catch {
            throw ProbeCardValidationError.decodingFailed(error.localizedDescription)
        }
        try payload.validate()
        return payload
    }

    public func validate() throws {
        guard schema == ProbeSchema.quotaV1 else {
            throw ProbeCardValidationError.unsupportedSchema(schema)
        }
        try ProbeRFC3339.validate(collectedAt, path: "collected_at")
        if let ttl = ttlSeconds, ttl < 0 {
            throw ProbeCardValidationError.invalidNumber(path: "ttl_seconds", detail: "must be >= 0, got \(ttl)")
        }
    }

    /// Compact host-lane quota summary (for example `"5h 62% 7d 38%"`), favoring the active entry.
    public func compactSummary() -> String? {
        guard !entries.isEmpty else { return nil }
        var bestActive = false
        var bestWindowCount = -1
        var bestSummary: String?
        for entry in entries {
            let isActive = entry.active == true
            let winCount = entry.windows.count
            if bestSummary != nil {
                if bestActive && !isActive { continue }
                if bestActive == isActive && winCount <= bestWindowCount { continue }
            }
            var firstPart: String?
            var secondPart: String?
            for window in entry.windows.prefix(2) {
                guard let pct = window.effectiveUsedPct else { continue }
                let label = Sanitize.line(window.name).trimmingCharacters(in: .whitespacesAndNewlines)
                guard !label.isEmpty else { continue }
                let formatted = "\(label) \(Int(pct.rounded()))%"
                if firstPart == nil {
                    firstPart = formatted
                } else {
                    secondPart = formatted
                    break
                }
            }
            if let firstPart {
                bestActive = isActive
                bestWindowCount = winCount
                bestSummary = secondPart.map { "\(firstPart) \($0)" } ?? firstPart
            }
        }
        return bestSummary
    }
}

// MARK: - /v1/spend (`abacus.spend.v1`)

/// Token usage breakdown inside `abacus.spend.v1`.
public struct ProbeTokenUsage: Codable, Equatable, Sendable {
    public var input: Int?
    public var output: Int?
    public var cacheRead: Int?
    public var cacheWrite: Int?
    public var reasoning: Int?
    public var total: Int?

    public enum CodingKeys: String, CodingKey {
        case input, output, reasoning, total
        case cacheRead = "cache_read"
        case cacheWrite = "cache_write"
    }

    public init(
        input: Int? = nil,
        output: Int? = nil,
        cacheRead: Int? = nil,
        cacheWrite: Int? = nil,
        reasoning: Int? = nil,
        total: Int? = nil
    ) {
        self.input = input
        self.output = output
        self.cacheRead = cacheRead
        self.cacheWrite = cacheWrite
        self.reasoning = reasoning
        self.total = total
    }
}

/// Pre-aggregated totals in `abacus.spend.v1`.
public struct ProbeSpendTotals: Codable, Equatable, Sendable {
    public var period: String?
    public var costUSD: Double?
    public var budgetUSD: Double?
    public var burnRateUSDPerHour: Double?
    public var tokens: ProbeTokenUsage?
    public var meta: [String: ProbeCardJSONValue]?

    public enum CodingKeys: String, CodingKey {
        case period, tokens, meta
        case costUSD = "cost_usd"
        case budgetUSD = "budget_usd"
        case burnRateUSDPerHour = "burn_rate_usd_per_hour"
    }

    public init(
        period: String? = nil,
        costUSD: Double? = nil,
        budgetUSD: Double? = nil,
        burnRateUSDPerHour: Double? = nil,
        tokens: ProbeTokenUsage? = nil,
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.period = period
        self.costUSD = costUSD
        self.budgetUSD = budgetUSD
        self.burnRateUSDPerHour = burnRateUSDPerHour
        self.tokens = tokens
        self.meta = meta
    }
}

/// One spend or token-usage row (`probe-spend.schema.json`).
public struct ProbeSpendEntry: Codable, Equatable, Sendable {
    public var provider: String
    public var period: String
    public var account: String?
    public var host: String?
    public var model: String?
    public var project: String?
    public var repo: String?
    public var costUSD: Double?
    public var amount: Double?
    public var currency: String?
    public var budgetUSD: Double?
    public var burnRateUSDPerHour: Double?
    public var projectedPeriodUSD: Double?
    public var requests: Int?
    public var sessions: Int?
    public var tokens: ProbeTokenUsage?
    public var periodStart: String?
    public var periodEnd: String?
    public var updatedAt: String?
    public var meta: [String: ProbeCardJSONValue]?

    public enum CodingKeys: String, CodingKey {
        case provider, period, account, host, model, project, repo, amount, currency, requests, sessions, tokens, meta
        case costUSD = "cost_usd"
        case budgetUSD = "budget_usd"
        case burnRateUSDPerHour = "burn_rate_usd_per_hour"
        case projectedPeriodUSD = "projected_period_usd"
        case periodStart = "period_start"
        case periodEnd = "period_end"
        case updatedAt = "updated_at"
    }

    public init(
        provider: String,
        period: String,
        account: String? = nil,
        host: String? = nil,
        model: String? = nil,
        project: String? = nil,
        repo: String? = nil,
        costUSD: Double? = nil,
        amount: Double? = nil,
        currency: String? = nil,
        budgetUSD: Double? = nil,
        burnRateUSDPerHour: Double? = nil,
        projectedPeriodUSD: Double? = nil,
        requests: Int? = nil,
        sessions: Int? = nil,
        tokens: ProbeTokenUsage? = nil,
        periodStart: String? = nil,
        periodEnd: String? = nil,
        updatedAt: String? = nil,
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.provider = provider
        self.period = period
        self.account = account
        self.host = host
        self.model = model
        self.project = project
        self.repo = repo
        self.costUSD = costUSD
        self.amount = amount
        self.currency = currency
        self.budgetUSD = budgetUSD
        self.burnRateUSDPerHour = burnRateUSDPerHour
        self.projectedPeriodUSD = projectedPeriodUSD
        self.requests = requests
        self.sessions = sessions
        self.tokens = tokens
        self.periodStart = periodStart
        self.periodEnd = periodEnd
        self.updatedAt = updatedAt
        self.meta = meta
    }
}

/// Top-level `abacus.spend.v1` payload served by `GET /v1/spend`.
public struct ProbeSpendPayload: Codable, Equatable, Sendable {
    public var schema: String
    public var collectedAt: String
    public var currency: String?
    public var host: String?
    public var probe: String?
    public var source: String?
    public var ttlSeconds: Int?
    public var stale: Bool?
    public var error: String?
    public var totals: ProbeSpendTotals?
    public var entries: [ProbeSpendEntry]
    public var meta: [String: ProbeCardJSONValue]?

    public enum CodingKeys: String, CodingKey {
        case schema, currency, host, probe, source, stale, error, totals, entries, meta
        case collectedAt = "collected_at"
        case ttlSeconds = "ttl_seconds"
    }

    public init(
        schema: String = ProbeSchema.spendV1,
        collectedAt: String,
        currency: String? = nil,
        host: String? = nil,
        probe: String? = nil,
        source: String? = nil,
        ttlSeconds: Int? = nil,
        stale: Bool? = nil,
        error: String? = nil,
        totals: ProbeSpendTotals? = nil,
        entries: [ProbeSpendEntry],
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.schema = schema
        self.collectedAt = collectedAt
        self.currency = currency
        self.host = host
        self.probe = probe
        self.source = source
        self.ttlSeconds = ttlSeconds
        self.stale = stale
        self.error = error
        self.totals = totals
        self.entries = entries
        self.meta = meta
    }

    public static func decode(from data: Data, using decoder: JSONDecoder = JSONDecoder()) throws -> ProbeSpendPayload {
        guard !data.isEmpty else { throw ProbeCardValidationError.emptyPayload }
        guard data.count <= ProbeCardLimits.maxPayloadBytes else {
            throw ProbeCardValidationError.payloadTooLarge(actual: data.count, limit: ProbeCardLimits.maxPayloadBytes)
        }
        let payload: ProbeSpendPayload
        do {
            payload = try decoder.decode(ProbeSpendPayload.self, from: data)
        } catch {
            throw ProbeCardValidationError.decodingFailed(error.localizedDescription)
        }
        try payload.validate()
        return payload
    }

    public func validate() throws {
        guard schema == ProbeSchema.spendV1 else {
            throw ProbeCardValidationError.unsupportedSchema(schema)
        }
        try ProbeRFC3339.validate(collectedAt, path: "collected_at")
        if let ttl = ttlSeconds, ttl < 0 {
            throw ProbeCardValidationError.invalidNumber(path: "ttl_seconds", detail: "must be >= 0, got \(ttl)")
        }
    }

    /// Compact spend summary (for example `"$12.50"` or `"$12.50 ($1.80/h)"`) matching `internal/core/factory.go`.
    public func compactSummary() -> String? {
        let totalUSD: Double?
        if let explicit = totals?.costUSD, explicit.isFinite {
            totalUSD = max(0, explicit)
        } else {
            var sum = 0.0
            var hasValue = false
            for entry in entries {
                if let cost = entry.costUSD, cost.isFinite, cost >= 0 {
                    sum += cost
                    hasValue = true
                }
            }
            totalUSD = hasValue ? sum : nil
        }
        guard let totalUSD else { return nil }
        let formattedTotal = String(format: "$%.2f", totalUSD)
        if let burn = totals?.burnRateUSDPerHour, burn.isFinite, burn > 0 {
            return "\(formattedTotal) (\(String(format: "$%.2f/h", burn)))"
        }
        return formattedTotal
    }
}

// MARK: - /v1/tasks (`abacus.tasks.v1`)

/// One task entry reported by an `abacus.tasks.v1` host probe (`probe-tasks.schema.json`).
public struct ProbeTaskEntry: Codable, Equatable, Sendable, Identifiable {
    public var id: String
    public var title: String
    public var status: String?
    public var priority: Int?
    public var type: String?
    public var assignee: String?
    public var labels: [String]?
    public var dependsOn: [String]?
    public var description: String?
    public var notes: String?
    public var createdAt: String?
    public var updatedAt: String?
    public var closedAt: String?
    public var meta: [String: ProbeCardJSONValue]?

    public enum CodingKeys: String, CodingKey {
        case id, title, status, priority, type, assignee, labels, description, notes, meta
        case dependsOn = "depends_on"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case closedAt = "closed_at"
    }

    public init(
        id: String,
        title: String,
        status: String? = nil,
        priority: Int? = nil,
        type: String? = nil,
        assignee: String? = nil,
        labels: [String]? = nil,
        dependsOn: [String]? = nil,
        description: String? = nil,
        notes: String? = nil,
        createdAt: String? = nil,
        updatedAt: String? = nil,
        closedAt: String? = nil,
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.id = id
        self.title = title
        self.status = status
        self.priority = priority
        self.type = type
        self.assignee = assignee
        self.labels = labels
        self.dependsOn = dependsOn
        self.description = description
        self.notes = notes
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.closedAt = closedAt
        self.meta = meta
    }
}

/// Top-level `abacus.tasks.v1` payload served by `GET /v1/tasks`.
public struct ProbeTasksPayload: Codable, Equatable, Sendable {
    public var schema: String
    public var collectedAt: String
    public var host: String?
    public var probe: String?
    public var source: String?
    public var tracker: String?
    public var root: String?
    public var ttlSeconds: Int?
    public var stale: Bool?
    public var error: String?
    public var entries: [ProbeTaskEntry]
    public var meta: [String: ProbeCardJSONValue]?

    public enum CodingKeys: String, CodingKey {
        case schema, host, probe, source, tracker, root, stale, error, entries, meta
        case collectedAt = "collected_at"
        case ttlSeconds = "ttl_seconds"
    }

    public init(
        schema: String = ProbeSchema.tasksV1,
        collectedAt: String,
        host: String? = nil,
        probe: String? = nil,
        source: String? = nil,
        tracker: String? = nil,
        root: String? = nil,
        ttlSeconds: Int? = nil,
        stale: Bool? = nil,
        error: String? = nil,
        entries: [ProbeTaskEntry],
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.schema = schema
        self.collectedAt = collectedAt
        self.host = host
        self.probe = probe
        self.source = source
        self.tracker = tracker
        self.root = root
        self.ttlSeconds = ttlSeconds
        self.stale = stale
        self.error = error
        self.entries = entries
        self.meta = meta
    }

    public static func decode(from data: Data, using decoder: JSONDecoder = JSONDecoder()) throws -> ProbeTasksPayload {
        guard !data.isEmpty else { throw ProbeCardValidationError.emptyPayload }
        guard data.count <= ProbeCardLimits.maxPayloadBytes else {
            throw ProbeCardValidationError.payloadTooLarge(actual: data.count, limit: ProbeCardLimits.maxPayloadBytes)
        }
        let payload: ProbeTasksPayload
        do {
            payload = try decoder.decode(ProbeTasksPayload.self, from: data)
        } catch {
            throw ProbeCardValidationError.decodingFailed(error.localizedDescription)
        }
        try payload.validate()
        return payload
    }

    public func validate() throws {
        guard schema == ProbeSchema.tasksV1 else {
            throw ProbeCardValidationError.unsupportedSchema(schema)
        }
        try ProbeRFC3339.validate(collectedAt, path: "collected_at")
        if let ttl = ttlSeconds, ttl < 0 {
            throw ProbeCardValidationError.invalidNumber(path: "ttl_seconds", detail: "must be >= 0, got \(ttl)")
        }
    }
}
