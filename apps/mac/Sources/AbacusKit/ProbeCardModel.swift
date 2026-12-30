import Foundation

/// Constants and safety bounds for `abacus.card.v1` probe cards.
/// Mirrors `docs/schema/v1/probe-card.schema.json` and `internal/probes/card.go`.
public enum ProbeCardLimits {
    public static let schemaCardV1 = "abacus.card.v1"
    public static let maxPayloadBytes = 1 << 20
    public static let maxDepth = 4
    public static let maxBlocks = 128
    public static let maxActions = 16
    public static let maxKVItems = 64
    public static let maxTableColumns = 16
    public static let maxTableRows = 200
    public static let maxSparklinePoints = 256
    public static let maxActionLabelLen = 120
    public static let maxActionURLLen = 2048
    public static let maxActionCopyLen = 4096
    public static let maxActionTargetLen = 128
}

/// Arbitrary JSON value used for extensible `meta` and `pigeon_call` `args` dictionaries.
public enum ProbeCardJSONValue: Sendable, Equatable, Codable {
    case string(String)
    case int(Int)
    case double(Double)
    case bool(Bool)
    case null
    case array([ProbeCardJSONValue])
    case object([String: ProbeCardJSONValue])

    public init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        if container.decodeNil() {
            self = .null
        } else if let b = try? container.decode(Bool.self) {
            self = .bool(b)
        } else if let i = try? container.decode(Int.self) {
            self = .int(i)
        } else if let d = try? container.decode(Double.self) {
            self = .double(d)
        } else if let s = try? container.decode(String.self) {
            self = .string(s)
        } else if let a = try? container.decode([ProbeCardJSONValue].self) {
            self = .array(a)
        } else {
            self = .object(try container.decode([String: ProbeCardJSONValue].self))
        }
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .string(let s): try container.encode(s)
        case .int(let i): try container.encode(i)
        case .double(let d): try container.encode(d)
        case .bool(let b): try container.encode(b)
        case .null: try container.encodeNil()
        case .array(let a): try container.encode(a)
        case .object(let o): try container.encode(o)
        }
    }
}

/// The 8 constrained render primitives of `abacus.card.v1`.
public enum ProbeCardBlockType: OpenEnum {
    case section, stat, progress, badge, kvList, table, sparkline, action, unknown(String)

    public static let supported: [ProbeCardBlockType] = [
        .section, .stat, .progress, .badge, .kvList, .table, .sparkline, .action,
    ]

    public init(raw: String) {
        switch raw {
        case "section": self = .section
        case "stat": self = .stat
        case "progress": self = .progress
        case "badge": self = .badge
        case "kv_list": self = .kvList
        case "table": self = .table
        case "sparkline": self = .sparkline
        case "action": self = .action
        default: self = .unknown(raw)
        }
    }

    public var raw: String {
        switch self {
        case .section: "section"
        case .stat: "stat"
        case .progress: "progress"
        case .badge: "badge"
        case .kvList: "kv_list"
        case .table: "table"
        case .sparkline: "sparkline"
        case .action: "action"
        case .unknown(let s): s
        }
    }
}

/// Closed set of sandbox-safe action kinds allowed on `abacus.card.v1` cards.
public enum ProbeCardActionKind: OpenEnum {
    case openURL, copy, refresh, pigeonCall, rexFocus, unknown(String)

    public init(raw: String) {
        switch raw {
        case "open_url": self = .openURL
        case "copy": self = .copy
        case "refresh": self = .refresh
        case "pigeon_call": self = .pigeonCall
        case "rex_focus": self = .rexFocus
        default: self = .unknown(raw)
        }
    }

    public var raw: String {
        switch self {
        case .openURL: "open_url"
        case .copy: "copy"
        case .refresh: "refresh"
        case .pigeonCall: "pigeon_call"
        case .rexFocus: "rex_focus"
        case .unknown(let s): s
        }
    }
}

/// Column text alignment for a `table` block.
public enum ProbeCardTableAlign: OpenEnum {
    case left, center, right, unknown(String)

    public init(raw: String) {
        switch raw {
        case "left": self = .left
        case "center": self = .center
        case "right": self = .right
        default: self = .unknown(raw)
        }
    }

    public var raw: String {
        switch self {
        case .left: "left"
        case .center: "center"
        case .right: "right"
        case .unknown(let s): s
        }
    }
}

/// Validation and decoding failures for `abacus.card.v1` payloads.
public enum ProbeCardValidationError: Error, Equatable, Sendable, LocalizedError {
    case emptyPayload
    case payloadTooLarge(actual: Int, limit: Int)
    case decodingFailed(String)
    case unsupportedSchema(String)
    case missingRequiredField(path: String, field: String)
    case controlCharacters(path: String)
    case invalidTimestamp(path: String, value: String)
    case invalidNumber(path: String, detail: String)
    case limitExceeded(path: String, detail: String)
    case unsupportedBlockType(path: String, type: String)
    case unsupportedActionKind(path: String, kind: String)
    case unsafeAction(path: String, detail: String)
    case tableRowMismatch(path: String, actual: Int, expected: Int)
    case invalidTableAlign(path: String, value: String)

    public var errorDescription: String? {
        switch self {
        case .emptyPayload:
            "card probe payload is empty"
        case .payloadTooLarge(let actual, let limit):
            "card probe payload exceeds \(limit) byte limit (\(actual) bytes)"
        case .decodingFailed(let detail):
            "decode card probe: \(detail)"
        case .unsupportedSchema(let got):
            "card probe schema must be \"\(ProbeCardLimits.schemaCardV1)\", got \"\(got)\""
        case .missingRequiredField(let path, let field):
            "\(path): missing required \(field)"
        case .controlCharacters(let path):
            "\(path) must not contain control characters"
        case .invalidTimestamp(let path, let value):
            "\(path) must be RFC 3339, got \"\(value)\""
        case .invalidNumber(let path, let detail):
            "\(path): \(detail)"
        case .limitExceeded(let path, let detail):
            "\(path): \(detail)"
        case .unsupportedBlockType(let path, let type):
            "\(path): unsupported block type \"\(type)\""
        case .unsupportedActionKind(let path, let kind):
            "\(path): unsupported action kind \"\(kind)\""
        case .unsafeAction(let path, let detail):
            "\(path): \(detail)"
        case .tableRowMismatch(let path, let actual, let expected):
            "\(path): has \(actual) cells, want \(expected)"
        case .invalidTableAlign(let path, let value):
            "\(path): invalid align \"\(value)\""
        }
    }
}

/// Top-level `abacus.card.v1` probe card payload.
public struct ProbeCardPayload: Codable, Equatable, Sendable, Identifiable {
    public var schema: String
    public var id: String
    public var title: String
    public var subtitle: String?
    public var icon: String?
    public var tone: String?
    public var probe: String?
    public var source: String?
    public var host: String?
    public var collectedAt: String
    public var ttlSeconds: Int?
    public var stale: Bool?
    public var error: String?
    public var blocks: [ProbeCardBlock]
    public var actions: [ProbeCardAction]?
    public var meta: [String: ProbeCardJSONValue]?

    public enum CodingKeys: String, CodingKey {
        case schema, id, title, subtitle, icon, tone, probe, source, host
        case collectedAt = "collected_at"
        case ttlSeconds = "ttl_seconds"
        case stale, error, blocks, actions, meta
    }

    public init(
        schema: String = ProbeCardLimits.schemaCardV1,
        id: String,
        title: String,
        subtitle: String? = nil,
        icon: String? = nil,
        tone: String? = nil,
        probe: String? = nil,
        source: String? = nil,
        host: String? = nil,
        collectedAt: String,
        ttlSeconds: Int? = nil,
        stale: Bool? = nil,
        error: String? = nil,
        blocks: [ProbeCardBlock],
        actions: [ProbeCardAction]? = nil,
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.schema = schema
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.icon = icon
        self.tone = tone
        self.probe = probe
        self.source = source
        self.host = host
        self.collectedAt = collectedAt
        self.ttlSeconds = ttlSeconds
        self.stale = stale
        self.error = error
        self.blocks = blocks
        self.actions = actions
        self.meta = meta
    }

    /// Parses and validates an `abacus.card.v1` JSON payload (capped at 1 MiB).
    /// Unknown JSON fields are ignored to preserve forward compatibility with additive producers.
    public static func decode(from data: Data, using decoder: JSONDecoder = JSONDecoder()) throws -> ProbeCardPayload {
        if data.isEmpty {
            throw ProbeCardValidationError.emptyPayload
        }
        if data.count > ProbeCardLimits.maxPayloadBytes {
            throw ProbeCardValidationError.payloadTooLarge(
                actual: data.count,
                limit: ProbeCardLimits.maxPayloadBytes
            )
        }
        let payload: ProbeCardPayload
        do {
            payload = try decoder.decode(ProbeCardPayload.self, from: data)
        } catch {
            throw ProbeCardValidationError.decodingFailed(error.localizedDescription)
        }
        try payload.validate()
        return payload
    }

    /// Validates required envelope fields, all 8 primitive constraints,
    /// structural nesting/count caps, and action safety bounds.
    public func validate() throws {
        guard schema == ProbeCardLimits.schemaCardV1 else {
            throw ProbeCardValidationError.unsupportedSchema(schema)
        }
        guard !Self.isBlank(id) else {
            throw ProbeCardValidationError.missingRequiredField(path: "card", field: "id")
        }
        if Self.hasControlChar(id) {
            throw ProbeCardValidationError.controlCharacters(path: "id")
        }
        guard !Self.isBlank(title) else {
            throw ProbeCardValidationError.missingRequiredField(path: "card", field: "title")
        }
        try Self.validateRFC3339(collectedAt, path: "collected_at")
        if let ttl = ttlSeconds, ttl < 0 {
            throw ProbeCardValidationError.invalidNumber(path: "ttl_seconds", detail: "must be >= 0, got \(ttl)")
        }

        var totalBlocks = 0
        var totalActions = 0
        try Self.validateBlocks(
            blocks,
            prefix: "blocks",
            depth: 1,
            totalBlocks: &totalBlocks,
            totalActions: &totalActions
        )
        if let actions {
            for (index, action) in actions.enumerated() {
                totalActions += 1
                if totalActions > ProbeCardLimits.maxActions {
                    throw ProbeCardValidationError.limitExceeded(
                        path: "actions[\(index)]",
                        detail: "card probe exceeds max \(ProbeCardLimits.maxActions) actions"
                    )
                }
                try Self.validateAction(action, path: "actions[\(index)]")
            }
        }
    }

    private static func validateBlocks(
        _ blocks: [ProbeCardBlock],
        prefix: String,
        depth: Int,
        totalBlocks: inout Int,
        totalActions: inout Int
    ) throws {
        if depth > ProbeCardLimits.maxDepth {
            throw ProbeCardValidationError.limitExceeded(
                path: prefix,
                detail: "exceeds max nesting depth \(ProbeCardLimits.maxDepth)"
            )
        }
        for (index, block) in blocks.enumerated() {
            totalBlocks += 1
            if totalBlocks > ProbeCardLimits.maxBlocks {
                throw ProbeCardValidationError.limitExceeded(
                    path: "\(prefix)[\(index)]",
                    detail: "card probe exceeds max \(ProbeCardLimits.maxBlocks) total blocks"
                )
            }
            try validateBlock(
                block,
                path: "\(prefix)[\(index)]",
                depth: depth,
                totalBlocks: &totalBlocks,
                totalActions: &totalActions
            )
        }
    }

    private static func validateBlock(
        _ block: ProbeCardBlock,
        path: String,
        depth: Int,
        totalBlocks: inout Int,
        totalActions: inout Int
    ) throws {
        switch block.type {
        case .section:
            guard !isBlank(block.title) else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (section)", field: "title")
            }
            guard let children = block.blocks else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (section)", field: "blocks")
            }
            try validateBlocks(
                children,
                prefix: "\(path).blocks",
                depth: depth + 1,
                totalBlocks: &totalBlocks,
                totalActions: &totalActions
            )

        case .stat:
            guard !isBlank(block.label) else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (stat)", field: "label")
            }
            guard !isBlank(block.value) else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (stat)", field: "value")
            }

        case .progress:
            guard !isBlank(block.label) else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (progress)", field: "label")
            }
            guard let progress = block.progress else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (progress)", field: "progress")
            }
            guard progress.isFinite, progress >= 0 else {
                throw ProbeCardValidationError.invalidNumber(
                    path: "\(path).progress",
                    detail: "must be a finite number >= 0, got \(progress)"
                )
            }
            if let maxVal = block.max {
                guard maxVal.isFinite, maxVal > 0 else {
                    throw ProbeCardValidationError.invalidNumber(
                        path: "\(path).max",
                        detail: "must be a finite number > 0, got \(maxVal)"
                    )
                }
            }

        case .badge:
            guard !isBlank(block.label) else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (badge)", field: "label")
            }

        case .kvList:
            guard let items = block.items else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (kv_list)", field: "items")
            }
            if items.count > ProbeCardLimits.maxKVItems {
                throw ProbeCardValidationError.limitExceeded(
                    path: "\(path) (kv_list)",
                    detail: "\(items.count) items exceeds max \(ProbeCardLimits.maxKVItems)"
                )
            }
            for (index, item) in items.enumerated() {
                guard !isBlank(item.key) else {
                    throw ProbeCardValidationError.missingRequiredField(path: "\(path).items[\(index)]", field: "key")
                }
            }

        case .table:
            guard let columns = block.columns, !columns.isEmpty else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (table)", field: "columns")
            }
            if columns.count > ProbeCardLimits.maxTableColumns {
                throw ProbeCardValidationError.limitExceeded(
                    path: "\(path) (table)",
                    detail: "\(columns.count) columns exceeds max \(ProbeCardLimits.maxTableColumns)"
                )
            }
            for (index, column) in columns.enumerated() {
                guard !isBlank(column.label) else {
                    throw ProbeCardValidationError.missingRequiredField(
                        path: "\(path).columns[\(index)]",
                        field: "label"
                    )
                }
                if case .unknown(let raw) = column.align {
                    throw ProbeCardValidationError.invalidTableAlign(
                        path: "\(path).columns[\(index)].align",
                        value: raw
                    )
                }
            }
            guard let rows = block.rows else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (table)", field: "rows")
            }
            if rows.count > ProbeCardLimits.maxTableRows {
                throw ProbeCardValidationError.limitExceeded(
                    path: "\(path) (table)",
                    detail: "\(rows.count) rows exceeds max \(ProbeCardLimits.maxTableRows)"
                )
            }
            for (index, row) in rows.enumerated() where row.count != columns.count {
                throw ProbeCardValidationError.tableRowMismatch(
                    path: "\(path).rows[\(index)]",
                    actual: row.count,
                    expected: columns.count
                )
            }

        case .sparkline:
            guard let values = block.values, !values.isEmpty else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (sparkline)", field: "values")
            }
            if values.count > ProbeCardLimits.maxSparklinePoints {
                throw ProbeCardValidationError.limitExceeded(
                    path: "\(path) (sparkline)",
                    detail: "\(values.count) points exceeds max \(ProbeCardLimits.maxSparklinePoints)"
                )
            }
            for (index, value) in values.enumerated() where !value.isFinite {
                throw ProbeCardValidationError.invalidNumber(
                    path: "\(path).values[\(index)]",
                    detail: "must be finite, got \(value)"
                )
            }
            if let minVal = block.min, !minVal.isFinite {
                throw ProbeCardValidationError.invalidNumber(path: "\(path).min", detail: "must be finite")
            }
            if let maxVal = block.max, !maxVal.isFinite {
                throw ProbeCardValidationError.invalidNumber(path: "\(path).max", detail: "must be finite")
            }
            if let minVal = block.min, let maxVal = block.max, minVal > maxVal {
                throw ProbeCardValidationError.invalidNumber(
                    path: path,
                    detail: "min (\(minVal)) must be <= max (\(maxVal))"
                )
            }

        case .action:
            guard let action = block.action else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (action)", field: "action")
            }
            totalActions += 1
            if totalActions > ProbeCardLimits.maxActions {
                throw ProbeCardValidationError.limitExceeded(
                    path: "\(path).action",
                    detail: "card probe exceeds max \(ProbeCardLimits.maxActions) actions"
                )
            }
            try validateAction(action, path: "\(path).action")

        case .unknown(let raw):
            throw ProbeCardValidationError.unsupportedBlockType(path: path, type: raw)
        }
    }

    private static func validateAction(_ action: ProbeCardAction, path: String) throws {
        guard !isBlank(action.label) else {
            throw ProbeCardValidationError.missingRequiredField(path: path, field: "label")
        }
        if action.label.utf8.count > ProbeCardLimits.maxActionLabelLen {
            throw ProbeCardValidationError.limitExceeded(
                path: "\(path).label",
                detail: "exceeds max length \(ProbeCardLimits.maxActionLabelLen)"
            )
        }
        if hasControlChar(action.label) {
            throw ProbeCardValidationError.controlCharacters(path: "\(path).label")
        }

        switch action.kind {
        case .openURL:
            try validateSafeHTTPURL(action.url, path: "\(path).url")

        case .copy:
            guard let value = action.value, !value.isEmpty else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (copy)", field: "value")
            }
            if value.utf8.count > ProbeCardLimits.maxActionCopyLen {
                throw ProbeCardValidationError.limitExceeded(
                    path: "\(path).value",
                    detail: "exceeds max length \(ProbeCardLimits.maxActionCopyLen)"
                )
            }

        case .refresh:
            if let target = action.target, !target.isEmpty {
                try validateSafeToken(target, path: "\(path).target", maxLen: ProbeCardLimits.maxActionTargetLen)
            }

        case .pigeonCall:
            let machine = action.machine ?? ""
            guard isValidPigeonMachine(machine) else {
                throw ProbeCardValidationError.unsafeAction(
                    path: "\(path) (pigeon_call)",
                    detail: "invalid machine \"\(machine)\""
                )
            }
            let act = action.action ?? ""
            guard isValidPigeonAction(act) else {
                throw ProbeCardValidationError.unsafeAction(
                    path: "\(path) (pigeon_call)",
                    detail: "invalid action \"\(act)\""
                )
            }
            if act == "shell" {
                throw ProbeCardValidationError.unsafeAction(
                    path: "\(path) (pigeon_call)",
                    detail: "raw shell actions are forbidden in cards"
                )
            }

        case .rexFocus:
            guard let target = action.target, !isBlank(target) else {
                throw ProbeCardValidationError.missingRequiredField(path: "\(path) (rex_focus)", field: "target")
            }
            try validateSafeToken(target, path: "\(path).target", maxLen: ProbeCardLimits.maxActionTargetLen)

        case .unknown(let raw):
            throw ProbeCardValidationError.unsupportedActionKind(path: path, kind: raw)
        }
    }

    private static func validateSafeHTTPURL(_ raw: String?, path: String) throws {
        guard let raw, !isBlank(raw) else {
            throw ProbeCardValidationError.missingRequiredField(path: path, field: "url")
        }
        if raw.utf8.count > ProbeCardLimits.maxActionURLLen {
            throw ProbeCardValidationError.limitExceeded(
                path: path,
                detail: "exceeds max length \(ProbeCardLimits.maxActionURLLen)"
            )
        }
        if hasControlChar(raw) {
            throw ProbeCardValidationError.controlCharacters(path: path)
        }
        guard let components = URLComponents(string: raw) else {
            throw ProbeCardValidationError.unsafeAction(path: path, detail: "invalid url")
        }
        let scheme = components.scheme?.lowercased() ?? ""
        guard scheme == "https" || scheme == "http" else {
            throw ProbeCardValidationError.unsafeAction(
                path: path,
                detail: "scheme \"\(components.scheme ?? "")\" not allowed (must be http or https)"
            )
        }
        guard let host = components.host, !host.isEmpty else {
            throw ProbeCardValidationError.unsafeAction(path: path, detail: "missing host")
        }
        guard components.user == nil && components.password == nil else {
            throw ProbeCardValidationError.unsafeAction(path: path, detail: "embedded credentials are forbidden")
        }
    }

    private static func validateSafeToken(_ value: String, path: String, maxLen: Int) throws {
        if value.utf8.count > maxLen {
            throw ProbeCardValidationError.limitExceeded(path: path, detail: "exceeds max length \(maxLen)")
        }
        if value.utf8.first == 0x2D { // '-'
            throw ProbeCardValidationError.unsafeAction(path: path, detail: "must not start with '-'")
        }
        for b in value.utf8 {
            if b <= 0x20 || b == 0x7F {
                throw ProbeCardValidationError.unsafeAction(
                    path: path,
                    detail: "must not contain whitespace or control characters"
                )
            }
        }
    }

    private static func validateRFC3339(_ raw: String, path: String) throws {
        guard !isBlank(raw) else {
            throw ProbeCardValidationError.missingRequiredField(path: "card", field: path)
        }
        guard ProbeRFC3339.parseStrict(raw) != nil else {
            throw ProbeCardValidationError.invalidTimestamp(path: path, value: raw)
        }
    }

    private static func isBlank(_ s: String?) -> Bool {
        guard let s else { return true }
        return ProbeRFC3339.isBlank(s)
    }

    private static func hasControlChar(_ s: String) -> Bool {
        s.utf8.contains { $0 < 0x20 || $0 == 0x7F }
    }

    /// Zero-regex UTF-8 check matching `^[a-z0-9][a-z0-9-]{0,47}$`.
    private static func isValidPigeonMachine(_ s: String) -> Bool {
        let utf8 = s.utf8
        guard !utf8.isEmpty, utf8.count <= 48, let first = utf8.first else { return false }
        guard (first >= 0x61 && first <= 0x7A) || (first >= 0x30 && first <= 0x39) else { return false }
        for b in utf8.dropFirst() {
            let ok = (b >= 0x61 && b <= 0x7A) || (b >= 0x30 && b <= 0x39) || b == 0x2D
            if !ok { return false }
        }
        return true
    }

    /// Zero-regex UTF-8 check matching `^[a-z][a-z0-9_.-]{0,63}$`.
    private static func isValidPigeonAction(_ s: String) -> Bool {
        let utf8 = s.utf8
        guard !utf8.isEmpty, utf8.count <= 64, let first = utf8.first else { return false }
        guard first >= 0x61 && first <= 0x7A else { return false }
        for b in utf8.dropFirst() {
            let ok = (b >= 0x61 && b <= 0x7A)
                || (b >= 0x30 && b <= 0x39)
                || b == 0x5F // '_'
                || b == 0x2E // '.'
                || b == 0x2D // '-'
            if !ok { return false }
        }
        return true
    }
}

/// One discriminated render block in a `ProbeCardPayload`.
public struct ProbeCardBlock: Codable, Equatable, Sendable {
    public var type: ProbeCardBlockType
    public var id: String?
    public var title: String?
    public var subtitle: String?
    public var label: String?
    public var value: String?
    public var text: String?
    public var unit: String?
    public var delta: String?
    public var display: String?
    public var hint: String?
    public var icon: String?
    public var tone: String?
    public var collapsible: Bool?
    public var collapsed: Bool?
    public var progress: Double?
    public var min: Double?
    public var max: Double?
    public var blocks: [ProbeCardBlock]?
    public var items: [ProbeCardKVItem]?
    public var columns: [ProbeCardTableColumn]?
    public var rows: [[String]]?
    public var values: [Double]?
    public var action: ProbeCardAction?
    public var meta: [String: ProbeCardJSONValue]?

    public init(
        type: ProbeCardBlockType,
        id: String? = nil,
        title: String? = nil,
        subtitle: String? = nil,
        label: String? = nil,
        value: String? = nil,
        text: String? = nil,
        unit: String? = nil,
        delta: String? = nil,
        display: String? = nil,
        hint: String? = nil,
        icon: String? = nil,
        tone: String? = nil,
        collapsible: Bool? = nil,
        collapsed: Bool? = nil,
        progress: Double? = nil,
        min: Double? = nil,
        max: Double? = nil,
        blocks: [ProbeCardBlock]? = nil,
        items: [ProbeCardKVItem]? = nil,
        columns: [ProbeCardTableColumn]? = nil,
        rows: [[String]]? = nil,
        values: [Double]? = nil,
        action: ProbeCardAction? = nil,
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.type = type
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.label = label
        self.value = value
        self.text = text
        self.unit = unit
        self.delta = delta
        self.display = display
        self.hint = hint
        self.icon = icon
        self.tone = tone
        self.collapsible = collapsible
        self.collapsed = collapsed
        self.progress = progress
        self.min = min
        self.max = max
        self.blocks = blocks
        self.items = items
        self.columns = columns
        self.rows = rows
        self.values = values
        self.action = action
        self.meta = meta
    }
}

/// One key-value pair inside a `kv_list` block.
public struct ProbeCardKVItem: Codable, Equatable, Sendable {
    public var key: String
    public var value: String
    public var tone: String?
    public var copyable: Bool?
    public var meta: [String: ProbeCardJSONValue]?

    public init(
        key: String,
        value: String,
        tone: String? = nil,
        copyable: Bool? = nil,
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.key = key
        self.value = value
        self.tone = tone
        self.copyable = copyable
        self.meta = meta
    }
}

/// One column header inside a `table` block.
public struct ProbeCardTableColumn: Codable, Equatable, Sendable {
    public var key: String?
    public var label: String
    public var align: ProbeCardTableAlign?

    public init(key: String? = nil, label: String, align: ProbeCardTableAlign? = nil) {
        self.key = key
        self.label = label
        self.align = align
    }
}

/// A declarative, sandbox-safe action attached to a card or `action` block.
public struct ProbeCardAction: Codable, Equatable, Sendable {
    public var kind: ProbeCardActionKind
    public var label: String
    public var icon: String?
    public var tone: String?
    public var confirm: Bool?
    public var url: String?
    public var value: String?
    public var target: String?
    public var machine: String?
    public var action: String?
    public var args: [String: ProbeCardJSONValue]?
    public var meta: [String: ProbeCardJSONValue]?

    public init(
        kind: ProbeCardActionKind,
        label: String,
        icon: String? = nil,
        tone: String? = nil,
        confirm: Bool? = nil,
        url: String? = nil,
        value: String? = nil,
        target: String? = nil,
        machine: String? = nil,
        action: String? = nil,
        args: [String: ProbeCardJSONValue]? = nil,
        meta: [String: ProbeCardJSONValue]? = nil
    ) {
        self.kind = kind
        self.label = label
        self.icon = icon
        self.tone = tone
        self.confirm = confirm
        self.url = url
        self.value = value
        self.target = target
        self.machine = machine
        self.action = action
        self.args = args
        self.meta = meta
    }
}
