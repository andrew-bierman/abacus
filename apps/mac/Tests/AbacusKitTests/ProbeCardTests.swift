import Foundation
import Testing
@testable import AbacusKit

@Suite struct ProbeCardTests {
    private static let fullValidJSON = """
    {
      "schema": "abacus.card.v1",
      "id": "docker-containers",
      "title": "Docker Containers",
      "subtitle": "nucbox runtime",
      "icon": "shippingbox",
      "tone": "ok",
      "probe": "docker",
      "source": "docker ps",
      "host": "nucbox",
      "collected_at": "2026-12-28T20:15:00Z",
      "ttl_seconds": 60,
      "stale": false,
      "meta": {
        "engine_version": "27.1.0",
        "ratio": 0.95,
        "experimental": true,
        "nullable": null
      },
      "unknown_future_envelope_field": "ignored-safely",
      "blocks": [
        {
          "type": "stat",
          "id": "running",
          "label": "Running",
          "value": "6",
          "unit": "containers",
          "delta": "+1",
          "tone": "ok",
          "hint": "All healthy"
        },
        {
          "type": "progress",
          "label": "Memory",
          "progress": 64.5,
          "max": 100,
          "display": "10.3 / 16 GB",
          "tone": "warn"
        },
        {
          "type": "badge",
          "label": "Healthy",
          "text": "0 restarts",
          "tone": "ok"
        },
        {
          "type": "kv_list",
          "items": [
            { "key": "Daemon", "value": "unix:///var/run/docker.sock", "copyable": true },
            { "key": "Driver", "value": "overlay2", "tone": "neutral" }
          ]
        },
        {
          "type": "table",
          "columns": [
            { "key": "name", "label": "Container", "align": "left" },
            { "key": "state", "label": "State", "align": "center" },
            { "key": "cpu", "label": "CPU", "align": "right" }
          ],
          "rows": [
            ["postgres", "running", "1.2%"],
            ["redis", "running", "0.3%"]
          ]
        },
        {
          "type": "sparkline",
          "label": "CPU Load",
          "unit": "%",
          "min": 0,
          "max": 100,
          "values": [12, 18.5, 24, 19.2, 15]
        },
        {
          "type": "section",
          "title": "Quick Controls",
          "subtitle": "sandboxed",
          "collapsible": true,
          "collapsed": false,
          "blocks": [
            {
              "type": "action",
              "action": {
                "kind": "pigeon_call",
                "label": "Restart Redis",
                "machine": "nucbox",
                "action": "docker.restart",
                "confirm": true,
                "args": { "container": "redis", "timeout": 10 }
              }
            }
          ]
        }
      ],
      "actions": [
        { "kind": "open_url", "label": "Open Docs", "url": "https://docs.docker.com/engine/" },
        { "kind": "copy", "label": "Copy Host", "value": "nucbox" },
        { "kind": "refresh", "label": "Refresh", "target": "docker" },
        { "kind": "rex_focus", "label": "Focus Session", "target": "session:docker-logs" }
      ]
    }
    """

    @Test func vendoredProbeCardSchemaFixtureMatchesContract() throws {
        let data = try Fixtures.data("schema/probe-card.schema.json")
        let obj = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(obj["title"] as? String == ProbeCardLimits.schemaCardV1)
        #expect(obj["$schema"] as? String == "https://json-schema.org/draft/2020-12/schema")

        let defs = try #require(obj["$defs"] as? [String: Any])
        let blockDef = try #require(defs["CardBlock"] as? [String: Any])
        let blockProps = try #require(blockDef["properties"] as? [String: Any])
        let typeProp = try #require(blockProps["type"] as? [String: Any])
        let schemaTypes = Set(try #require(typeProp["enum"] as? [String]))
        let swiftTypes = Set(ProbeCardBlockType.supported.map(\.raw))
        #expect(schemaTypes == swiftTypes)
    }

    @Test func decodeValidAllEightPrimitivesAndPreserveMeta() throws {
        let card = try ProbeCardPayload.decode(from: Data(Self.fullValidJSON.utf8))
        #expect(card.schema == ProbeCardLimits.schemaCardV1)
        #expect(card.id == "docker-containers")
        #expect(card.title == "Docker Containers")
        #expect(card.host == "nucbox")
        #expect(card.ttlSeconds == 60)
        #expect(card.blocks.count == 7)
        #expect(card.actions?.count == 4)

        #expect(card.meta?["engine_version"] == .string("27.1.0"))
        #expect(card.meta?["ratio"] == .double(0.95))
        #expect(card.meta?["experimental"] == .bool(true))
        #expect(card.meta?["nullable"] == .null)

        let section = card.blocks[6]
        #expect(section.type == .section)
        #expect(section.blocks?.count == 1)
        #expect(section.blocks?[0].type == .action)
        #expect(section.blocks?[0].action?.kind == .pigeonCall)
        #expect(section.blocks?[0].action?.args?["timeout"] == .int(10))

        // Round-trip through Codable without losing validation.
        let encoded = try JSONEncoder().encode(card)
        let roundTripped = try ProbeCardPayload.decode(from: encoded)
        #expect(roundTripped == card)
    }

    @Test func rejectEmptyAndOversizedPayloads() {
        #expect(throws: ProbeCardValidationError.emptyPayload) {
            _ = try ProbeCardPayload.decode(from: Data())
        }
        let huge = Data(repeating: UInt8(ascii: " "), count: ProbeCardLimits.maxPayloadBytes + 1)
        #expect(throws: ProbeCardValidationError.payloadTooLarge(
            actual: ProbeCardLimits.maxPayloadBytes + 1,
            limit: ProbeCardLimits.maxPayloadBytes
        )) {
            _ = try ProbeCardPayload.decode(from: huge)
        }
    }

    @Test func rejectEnvelopeViolations() {
        var badSchema = minimalCard()
        badSchema.schema = "abacus.card.v2"
        #expect(throws: ProbeCardValidationError.unsupportedSchema("abacus.card.v2")) {
            try badSchema.validate()
        }

        var controlID = minimalCard()
        controlID.id = "bad\nid"
        #expect(throws: ProbeCardValidationError.controlCharacters(path: "id")) {
            try controlID.validate()
        }

        var badTimestamp = minimalCard()
        badTimestamp.collectedAt = "2026-12-28 20:15:00"
        #expect(throws: ProbeCardValidationError.invalidTimestamp(path: "collected_at", value: "2026-12-28 20:15:00")) {
            try badTimestamp.validate()
        }

        var negativeTTL = minimalCard()
        negativeTTL.ttlSeconds = -1
        #expect(throws: ProbeCardValidationError.self) {
            try negativeTTL.validate()
        }
    }

    @Test func rejectNestingDepthAndBlockCountCaps() {
        // Depth 5 (1 -> 2 -> 3 -> 4 -> 5) exceeds max depth 4.
        let level5 = ProbeCardBlock(type: .badge, label: "too deep")
        let level4 = ProbeCardBlock(type: .section, title: "L4", blocks: [level5])
        let level3 = ProbeCardBlock(type: .section, title: "L3", blocks: [level4])
        let level2 = ProbeCardBlock(type: .section, title: "L2", blocks: [level3])
        let level1 = ProbeCardBlock(type: .section, title: "L1", blocks: [level2])
        var deepCard = minimalCard(blocks: [level1])
        #expect(throws: ProbeCardValidationError.self) {
            try deepCard.validate()
        }

        // Depth 4 succeeds.
        let okLevel4 = ProbeCardBlock(type: .badge, label: "ok")
        let okLevel3 = ProbeCardBlock(type: .section, title: "L3", blocks: [okLevel4])
        let okLevel2 = ProbeCardBlock(type: .section, title: "L2", blocks: [okLevel3])
        let okLevel1 = ProbeCardBlock(type: .section, title: "L1", blocks: [okLevel2])
        deepCard.blocks = [okLevel1]
        #expect(throws: Never.self) {
            try deepCard.validate()
        }

        // 129 blocks exceeds max 128.
        let tooMany = Array(repeating: ProbeCardBlock(type: .badge, label: "ok"), count: ProbeCardLimits.maxBlocks + 1)
        #expect(throws: ProbeCardValidationError.self) {
            try minimalCard(blocks: tooMany).validate()
        }
    }

    @Test func rejectPrimitiveConstraintViolations() {
        let badBlocks: [ProbeCardBlock] = [
            ProbeCardBlock(type: .unknown("custom_html"), label: "x"),
            ProbeCardBlock(type: .stat, label: "CPU", value: ""),
            ProbeCardBlock(type: .progress, label: "Disk", progress: -1),
            ProbeCardBlock(type: .progress, label: "Disk", progress: 10, max: 0),
            ProbeCardBlock(type: .table, columns: [ProbeCardTableColumn(label: "A")], rows: [["x", "y"]]),
            ProbeCardBlock(type: .table, columns: [ProbeCardTableColumn(label: "A", align: .unknown("justify"))], rows: [["x"]]),
            ProbeCardBlock(type: .sparkline, label: "Load", values: []),
            ProbeCardBlock(type: .sparkline, label: "Load", min: 50, max: 10, values: [20]),
            ProbeCardBlock(type: .sparkline, label: "Load", values: [.nan]),
            ProbeCardBlock(type: .action, action: nil),
        ]
        for block in badBlocks {
            #expect(throws: ProbeCardValidationError.self) {
                try minimalCard(blocks: [block]).validate()
            }
        }
    }

    @Test func rejectUnsafeActions() {
        let unsafeActions: [ProbeCardAction] = [
            ProbeCardAction(kind: .openURL, label: "XSS", url: "javascript:alert(1)"),
            ProbeCardAction(kind: .openURL, label: "Local", url: "file:///etc/passwd"),
            ProbeCardAction(kind: .openURL, label: "Creds", url: "https://user:pass@example.com/"),
            ProbeCardAction(kind: .pigeonCall, label: "Shell", machine: "nucbox", action: "shell"),
            ProbeCardAction(kind: .pigeonCall, label: "Bad Host", machine: "../etc", action: "git_pull"),
            ProbeCardAction(kind: .pigeonCall, label: "Bad Action", machine: "nucbox", action: "bad action"),
            ProbeCardAction(kind: .rexFocus, label: "Flag", target: "--exec=sh"),
            ProbeCardAction(kind: .rexFocus, label: "Spaces", target: "sess 1"),
            ProbeCardAction(kind: .copy, label: "Empty", value: ""),
            ProbeCardAction(kind: .copy, label: "Huge", value: String(repeating: "a", count: ProbeCardLimits.maxActionCopyLen + 1)),
            ProbeCardAction(kind: .refresh, label: "Bad\nLabel", target: "docker"),
            ProbeCardAction(kind: .unknown("exec"), label: "Unknown"),
        ]
        for action in unsafeActions {
            var card = minimalCard()
            card.actions = [action]
            #expect(throws: ProbeCardValidationError.self, "Expected unsafe action \(action.label) to be rejected") {
                try card.validate()
            }
        }

        // Total actions across inline blocks + footer cannot exceed 16.
        var tooManyActions = minimalCard()
        tooManyActions.actions = Array(
            repeating: ProbeCardAction(kind: .refresh, label: "Refresh"),
            count: ProbeCardLimits.maxActions + 1
        )
        #expect(throws: ProbeCardValidationError.self) {
            try tooManyActions.validate()
        }
    }

    private func minimalCard(blocks: [ProbeCardBlock] = [ProbeCardBlock(type: .badge, label: "OK")]) -> ProbeCardPayload {
        ProbeCardPayload(
            id: "sample",
            title: "Sample Card",
            collectedAt: "2026-12-28T20:15:00.123Z",
            blocks: blocks
        )
    }
}
