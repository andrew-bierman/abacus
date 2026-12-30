import AbacusKit
import Foundation
import SwiftUI

/// Pure formatting, semantic-tone, SF Symbol validation, and deep-search helpers for `ProbeCardView` and `ProbeCardDeckView`.
enum ProbeCardStyle {
    static func tone(_ raw: String?) -> Tone {
        switch raw?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "ok", "success", "good": .success
        case "warn", "warning", "attention": .warning
        case "error", "danger", "fail", "critical": .danger
        case "info", "accent", "active": .accent
        default: .neutral
        }
    }

    /// Zero-regex ASCII validator matching `^[a-z0-9][a-z0-9.]*$` for untrusted SF Symbol names.
    static func symbol(_ raw: String?) -> String? {
        guard let raw else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let first = trimmed.utf8.first, isSymbolStart(first) else { return nil }
        for byte in trimmed.utf8.dropFirst() {
            guard isSymbolStart(byte) || byte == UInt8(ascii: ".") else { return nil }
        }
        return trimmed
    }

    private static func isSymbolStart(_ byte: UInt8) -> Bool {
        (byte >= UInt8(ascii: "a") && byte <= UInt8(ascii: "z"))
            || (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9"))
    }

    static func defaultBadgeSymbol(_ tone: Tone) -> String {
        switch tone {
        case .success: "checkmark.circle.fill"
        case .warning: "exclamationmark.triangle.fill"
        case .danger: "xmark.octagon.fill"
        case .accent: "info.circle.fill"
        case .neutral, .demo: "circle.fill"
        }
    }

    static func defaultActionSymbol(_ kind: ProbeCardActionKind) -> String {
        switch kind {
        case .openURL: "arrow.up.right.square"
        case .copy: "doc.on.doc"
        case .refresh: "arrow.clockwise"
        case .pigeonCall: "bolt.horizontal"
        case .rexFocus: "terminal"
        case .unknown: "ellipsis.circle"
        }
    }

    static func horizontalAlignment(_ align: ProbeCardTableAlign?) -> HorizontalAlignment {
        switch align {
        case .center: .center
        case .right: .trailing
        case .left, .none, .unknown: .leading
        }
    }

    static func metricText(value: String?, unit: String?) -> String {
        let v = Sanitize.line(value ?? "")
        let u = Sanitize.line(unit ?? "").trimmingCharacters(in: .whitespaces)
        return u.isEmpty ? v : "\(v) \(u)"
    }

    static func badgeHeadline(label: String?, value: String?) -> String {
        let cleanLabel = Sanitize.line(label ?? "").trimmingCharacters(in: .whitespaces)
        let cleanValue = Sanitize.line(value ?? "").trimmingCharacters(in: .whitespaces)
        if !cleanLabel.isEmpty && !cleanValue.isEmpty {
            return "\(cleanLabel): \(cleanValue)"
        }
        return cleanLabel.isEmpty ? cleanValue : cleanLabel
    }

    static func progressDisplay(_ display: String?, pct: Double) -> String {
        if let display, !display.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return Sanitize.line(display)
        }
        return "\(Int(pct.rounded()))%"
    }

    static func metadataLine(_ card: ProbeCardPayload) -> String {
        let parts = [card.host, card.probe, card.source]
            .compactMap { $0 }
            .map { Sanitize.line($0).trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
        return parts.joined(separator: " · ")
    }

    static func latestSparklineText(values: [Double], unit: String?) -> String {
        guard let last = values.last else { return "" }
        let formatted = formatNumber(last)
        let u = Sanitize.line(unit ?? "").trimmingCharacters(in: .whitespaces)
        return u.isEmpty ? formatted : "\(formatted) \(u)"
    }

    static func clampedSparklineIndex(_ raw: Int?, count: Int) -> Int? {
        guard let raw, count > 0 else { return nil }
        return min(max(raw, 0), count - 1)
    }

    static func sparklineReadout(values: [Double], selectedIndex: Int?, unit: String?) -> String {
        if let idx = clampedSparklineIndex(selectedIndex, count: values.count) {
            let formatted = formatNumber(values[idx])
            let u = Sanitize.line(unit ?? "").trimmingCharacters(in: .whitespaces)
            let valPart = u.isEmpty ? formatted : "\(formatted) \(u)"
            return "\(valPart) (#\(idx + 1)/\(values.count))"
        }
        return latestSparklineText(values: values, unit: unit)
    }

    static func sparklineRangeText(values: [Double], unit: String?) -> String {
        guard values.count >= 2, let lo = values.min(), let hi = values.max() else { return "" }
        let u = Sanitize.line(unit ?? "").trimmingCharacters(in: .whitespaces)
        let range = "\(formatNumber(lo))–\(formatNumber(hi))"
        return u.isEmpty ? range : "\(range) \(u)"
    }

    static func sortedTableRows(_ rows: [[String]], column: Int?, ascending: Bool) -> [[String]] {
        guard let column, column >= 0, rows.count > 1 else { return rows }
        return rows.enumerated().sorted { lhs, rhs in
            let left = column < lhs.element.count ? Sanitize.line(lhs.element[column]).trimmingCharacters(in: .whitespaces) : ""
            let right = column < rhs.element.count ? Sanitize.line(rhs.element[column]).trimmingCharacters(in: .whitespaces) : ""
            let cmp: ComparisonResult
            if let lNum = parseSortableNumber(left), let rNum = parseSortableNumber(right) {
                if lNum < rNum {
                    cmp = .orderedAscending
                } else if lNum > rNum {
                    cmp = .orderedDescending
                } else {
                    cmp = .orderedSame
                }
            } else {
                cmp = left.localizedStandardCompare(right)
            }
            if cmp == .orderedSame {
                return lhs.offset < rhs.offset
            }
            return ascending ? (cmp == .orderedAscending) : (cmp == .orderedDescending)
        }.map(\.element)
    }

    private static func parseSortableNumber(_ raw: String) -> Double? {
        guard !raw.isEmpty else { return nil }
        var cleaned = raw
        if cleaned.hasPrefix("$") || cleaned.hasPrefix("€") || cleaned.hasPrefix("£") {
            cleaned.removeFirst()
        }
        if cleaned.hasSuffix("%") {
            cleaned.removeLast()
        }
        cleaned = cleaned.replacingOccurrences(of: ",", with: "").trimmingCharacters(in: .whitespaces)
        guard !cleaned.isEmpty, let value = Double(cleaned), value.isFinite else { return nil }
        return value
    }

    static func sparklineDomain(min explicitMin: Double?, max explicitMax: Double?, values: [Double]) -> ClosedRange<Double>? {
        guard explicitMin != nil || explicitMax != nil else { return nil }
        guard let dataMin = values.min(), let dataMax = values.max() else { return nil }
        let lo = explicitMin ?? dataMin
        let hi = explicitMax ?? dataMax
        return lo < hi ? lo...hi : nil
    }

    static func sparklineAccessibility(label: String?, values: [Double], unit: String?) -> String {
        let title = Sanitize.line(label ?? "").trimmingCharacters(in: .whitespaces)
        let prefix = title.isEmpty ? "Sparkline" : title
        guard let last = values.last, let lo = values.min(), let hi = values.max() else {
            return "\(prefix), no data"
        }
        let suffix = Sanitize.line(unit ?? "").trimmingCharacters(in: .whitespaces)
        let unitPart = suffix.isEmpty ? "" : " \(suffix)"
        return "\(prefix), \(values.count) points, latest \(formatNumber(last))\(unitPart), range \(formatNumber(lo)) to \(formatNumber(hi))"
    }

    /// True when the card needs user attention (error banner, stale flag, or warn/danger card or block tone).
    static func needsAttention(_ card: ProbeCardPayload) -> Bool {
        if card.stale == true { return true }
        if let err = card.error, !err.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return true }
        let cardTone = tone(card.tone)
        if cardTone == .warning || cardTone == .danger { return true }
        return blocksNeedAttention(card.blocks)
    }

    private static func blocksNeedAttention(_ blocks: [ProbeCardBlock]) -> Bool {
        for block in blocks {
            let t = tone(block.tone)
            if t == .warning || t == .danger { return true }
            if let items = block.items, items.contains(where: {
                let itemTone = tone($0.tone)
                return itemTone == .warning || itemTone == .danger
            }) {
                return true
            }
            if let children = block.blocks, blocksNeedAttention(children) { return true }
        }
        return false
    }

    /// Matches a lowercased query needle against card envelope metadata AND nested block content
    /// (stat labels/values, badge labels/text, kv_list keys/values, table headers/cells, and sections).
    static func matchesQuery(_ needle: String, in card: ProbeCardPayload) -> Bool {
        guard !needle.isEmpty else { return true }
        let headerFields = [card.id, card.title, card.subtitle ?? "", card.host ?? "", card.probe ?? "", card.source ?? "", card.error ?? ""]
        if headerFields.contains(where: { $0.lowercased().contains(needle) }) {
            return true
        }
        return blocksMatch(needle, in: card.blocks)
    }

    private static func blocksMatch(_ needle: String, in blocks: [ProbeCardBlock]) -> Bool {
        for block in blocks {
            let direct = [block.title, block.subtitle, block.label, block.value, block.text, block.hint, block.display]
            if direct.contains(where: { ($0 ?? "").lowercased().contains(needle) }) {
                return true
            }
            if let items = block.items,
               items.contains(where: { $0.key.lowercased().contains(needle) || $0.value.lowercased().contains(needle) }) {
                return true
            }
            if let columns = block.columns,
               columns.contains(where: { $0.label.lowercased().contains(needle) }) {
                return true
            }
            if let rows = block.rows,
               rows.contains(where: { row in row.contains(where: { $0.lowercased().contains(needle) }) }) {
                return true
            }
            if let children = block.blocks, blocksMatch(needle, in: children) {
                return true
            }
        }
        return false
    }

    private static func formatNumber(_ value: Double) -> String {
        if value.rounded() == value, abs(value) < 1_000_000_000 {
            return String(Int(value))
        }
        return String(format: "%.1f", value)
    }
}
