import AbacusKit
import Charts
import SwiftUI

/// Native SwiftUI renderer for an `abacus.card.v1` probe card payload.
/// Renders all 8 constrained primitives (`section`, `stat`, `progress`, `badge`, `kv_list`,
/// `table`, `sparkline`, `action`) using `AbacusUI`'s design token system and sanitizing every
/// untrusted probe string through `Sanitize`.
public struct ProbeCardView: View {
    public let card: ProbeCardPayload
    public let onAction: (@MainActor (ProbeCardAction) -> Void)?

    @Environment(\.openURL) private var openURL
    @Environment(\.appVersions) private var versions
    @State private var pendingConfirmation: ProbeCardAction?
    @State private var feedback: (text: String, tone: Tone)?

    public init(card: ProbeCardPayload, onAction: (@MainActor (ProbeCardAction) -> Void)? = nil) {
        self.card = card
        self.onAction = onAction
    }

    public var body: some View {
        let confirmTitle = pendingConfirmation.map { Sanitize.line($0.label) } ?? ""
        VStack(alignment: .leading, spacing: Space.md) {
            header
            if let err = card.error, !err.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                CopyableMessage(
                    report: ErrorReport.text(
                        message: Sanitize.line(err),
                        app: versions.app,
                        engine: versions.engine
                    )
                ) {
                    Label {
                        Safe(err, selectable: false)
                    } icon: {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .foregroundStyle(Tone.danger.color)
                    }
                }
                .panel(.danger)
            }
            ProbeCardBlockList(blocks: card.blocks, onTrigger: requestAction)
            if let actions = card.actions, !actions.isEmpty {
                Divider()
                ProbeCardActionStrip(actions: actions, onTrigger: requestAction)
            }
        }
        .panel(.card)
        .cardOutline(selected: false)
        .confirmationDialog(
            Text(verbatim: confirmTitle),
            isPresented: Binding(
                get: { pendingConfirmation != nil },
                set: { if !$0 { pendingConfirmation = nil } }
            ),
            titleVisibility: .visible
        ) {
            if let action = pendingConfirmation {
                Button {
                    pendingConfirmation = nil
                    dispatchAction(action)
                } label: {
                    Safe(action.label, selectable: false)
                }
            }
            Button(role: .cancel) {
                pendingConfirmation = nil
            } label: {
                Text("Cancel")
            }
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                if let icon = ProbeCardStyle.symbol(card.icon) {
                    Image(systemName: icon)
                        .foregroundStyle(ProbeCardStyle.tone(card.tone).color)
                        .accessibilityHidden(true)
                }
                VStack(alignment: .leading, spacing: Space.xxs) {
                    Safe(card.title)
                        .font(.cardTitle)
                        .accessibilityAddTraits(.isHeader)
                    if let subtitle = card.subtitle, !subtitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Safe(subtitle)
                            .rowDetail()
                    }
                }
                Spacer(minLength: Space.sm)
                if let feedback {
                    Pill(LocalizedStringKey(feedback.text), tone: feedback.tone)
                }
                if card.stale == true {
                    Pill("out of date", tone: .warning)
                }
            }
            let metaLine = ProbeCardStyle.metadataLine(card)
            if !metaLine.isEmpty {
                Text(verbatim: metaLine)
                    .hint()
            }
        }
    }

    private func requestAction(_ action: ProbeCardAction) {
        if action.confirm == true {
            pendingConfirmation = action
        } else {
            dispatchAction(action)
        }
    }

    private func dispatchAction(_ action: ProbeCardAction) {
        if let onAction {
            onAction(action)
            return
        }
        switch action.kind {
        case .copy:
            if let value = action.value {
                Pasteboard.copy(value)
                showFeedback("Copied \(Sanitize.line(action.label))", tone: .success)
            }
        case .openURL:
            if let raw = action.url,
               let components = URLComponents(string: raw),
               let scheme = components.scheme?.lowercased(),
               (scheme == "http" || scheme == "https"),
               let host = components.host, !host.isEmpty,
               components.user == nil && components.password == nil,
               let url = components.url {
                openURL(url)
            } else {
                showFeedback("Blocked unsafe URL", tone: .danger)
            }
        case .refresh, .pigeonCall, .rexFocus, .unknown:
            showFeedback("Connect host bridge to run", tone: .warning)
        }
    }

    private func showFeedback(_ text: String, tone: Tone) {
        feedback = (text, tone)
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(2))
            if feedback?.text == text {
                feedback = nil
            }
        }
    }
}

/// Renders an adaptive grid of `abacus.card.v1` cards with host filtering and search support.
public struct ProbeCardDeckView: View {
    public let cards: [ProbeCardPayload]
    public let searchText: String
    public let onAction: (@MainActor (ProbeCardAction) -> Void)?

    @State private var selectedHost: String?

    public init(
        cards: [ProbeCardPayload],
        searchText: String = "",
        onAction: (@MainActor (ProbeCardAction) -> Void)? = nil
    ) {
        self.cards = cards
        self.searchText = searchText
        self.onAction = onAction
    }

    public static func hosts(in cards: [ProbeCardPayload]) -> [String] {
        var seen = Set<String>()
        var result: [String] = []
        for card in cards {
            guard let raw = card.host?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else {
                continue
            }
            let key = raw.lowercased()
            if seen.insert(key).inserted {
                result.append(Sanitize.line(raw))
            }
        }
        return result.sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending }
    }

    public static func filter(cards: [ProbeCardPayload], query: String) -> [ProbeCardPayload] {
        filter(cards: cards, query: query, host: nil)
    }

    public static func filter(cards: [ProbeCardPayload], query: String, host: String?) -> [ProbeCardPayload] {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let hostNeedle = host?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
        return cards.filter { card in
            if !hostNeedle.isEmpty {
                let cardHost = card.host?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
                if cardHost != hostNeedle {
                    return false
                }
            }
            guard !needle.isEmpty else { return true }
            let fields = [card.id, card.title, card.subtitle ?? "", card.host ?? "", card.probe ?? "", card.source ?? ""]
            return fields.contains { $0.lowercased().contains(needle) }
        }
    }

    public var body: some View {
        let allHosts = Self.hosts(in: cards)
        let activeHost = allHosts.contains(where: { $0.caseInsensitiveCompare(selectedHost ?? "") == .orderedSame }) ? selectedHost : nil
        let filtered = Self.filter(cards: cards, query: searchText, host: activeHost)

        VStack(alignment: .leading, spacing: Space.md) {
            if allHosts.count > 1 {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: Space.xs) {
                        Button("All") {
                            selectedHost = nil
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(activeHost == nil ? Tone.accent.color : Color.secondary.opacity(Fade.border))
                        .controlSize(.small)

                        ForEach(allHosts, id: \.self) { host in
                            let isSelected = activeHost?.caseInsensitiveCompare(host) == .orderedSame
                            Button {
                                selectedHost = isSelected ? nil : host
                            } label: {
                                Text(verbatim: host)
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(isSelected ? Tone.accent.color : Color.secondary.opacity(Fade.border))
                            .controlSize(.small)
                        }
                    }
                }
            }

            if filtered.isEmpty {
                if cards.isEmpty {
                    EmptyState("Nothing loaded yet", symbol: "rectangle.stack", detail: "Press Command-R to refresh.")
                } else {
                    ContentUnavailableView.search(text: searchText)
                }
            } else if filtered.count == 1, let only = filtered.first {
                ProbeCardView(card: only, onAction: onAction)
            } else {
                LazyVGrid(
                    columns: [GridItem(.adaptive(minimum: 340, maximum: 560), spacing: Space.md, alignment: .top)],
                    alignment: .leading,
                    spacing: Space.md
                ) {
                    ForEach(filtered) { card in
                        ProbeCardView(card: card, onAction: onAction)
                    }
                }
            }
        }
    }
}

private struct ProbeCardBlockList: View {
    let blocks: [ProbeCardBlock]
    let onTrigger: @MainActor (ProbeCardAction) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Space.sm) {
            ForEach(Array(groupedEntries.enumerated()), id: \.offset) { _, entry in
                switch entry {
                case .stats(let statBlocks):
                    ProbeCardStatGrid(blocks: statBlocks)
                case .single(let block):
                    ProbeCardBlockView(block: block, onTrigger: onTrigger)
                }
            }
        }
    }

    private enum Entry {
        case stats([ProbeCardBlock])
        case single(ProbeCardBlock)
    }

    private var groupedEntries: [Entry] {
        var result: [Entry] = []
        var statRun: [ProbeCardBlock] = []
        for block in blocks {
            if block.type == .stat {
                statRun.append(block)
            } else {
                if !statRun.isEmpty {
                    result.append(.stats(statRun))
                    statRun.removeAll()
                }
                result.append(.single(block))
            }
        }
        if !statRun.isEmpty {
            result.append(.stats(statRun))
        }
        return result
    }
}

private struct ProbeCardBlockView: View {
    let block: ProbeCardBlock
    let onTrigger: @MainActor (ProbeCardAction) -> Void

    var body: some View {
        switch block.type {
        case .section:
            ProbeCardSectionBlock(block: block, onTrigger: onTrigger)
        case .stat:
            ProbeCardStatTile(block: block)
        case .progress:
            ProbeCardProgressBlock(block: block)
        case .badge:
            ProbeCardBadgeBlock(block: block)
        case .kvList:
            ProbeCardKVListBlock(block: block)
        case .table:
            ProbeCardTableBlock(block: block)
        case .sparkline:
            ProbeCardSparklineBlock(block: block)
        case .action:
            if let action = block.action {
                ProbeCardActionButton(action: action, onTrigger: onTrigger)
            }
        case .unknown:
            EmptyView()
        }
    }
}

private struct ProbeCardSectionBlock: View {
    let block: ProbeCardBlock
    let onTrigger: @MainActor (ProbeCardAction) -> Void
    @State private var isExpanded: Bool

    init(block: ProbeCardBlock, onTrigger: @escaping @MainActor (ProbeCardAction) -> Void) {
        self.block = block
        self.onTrigger = onTrigger
        _isExpanded = State(initialValue: !(block.collapsed ?? false))
    }

    var body: some View {
        let title = Sanitize.line(block.title ?? "")
        if block.collapsible == true {
            DisclosureGroup(isExpanded: $isExpanded) {
                sectionBody
                    .padding(.top, Space.xs)
            } label: {
                sectionHeaderLabel(title)
            }
            .panel(.neutral)
        } else {
            VStack(alignment: .leading, spacing: Space.sm) {
                SectionHeader(verbatim: title) {
                    if let subtitle = block.subtitle, !subtitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Safe(subtitle).rowDetail()
                    }
                }
                sectionBody
            }
            .panel(.neutral)
        }
    }

    private func sectionHeaderLabel(_ title: String) -> some View {
        HStack(spacing: Space.sm) {
            if let icon = ProbeCardStyle.symbol(block.icon) {
                Image(systemName: icon)
                    .foregroundStyle(ProbeCardStyle.tone(block.tone).color)
                    .accessibilityHidden(true)
            }
            Text(verbatim: title)
                .font(.sectionTitle)
                .accessibilityAddTraits(.isHeader)
            if let subtitle = block.subtitle, !subtitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Safe(subtitle)
                    .rowDetail()
            }
        }
    }

    @ViewBuilder
    private var sectionBody: some View {
        if let children = block.blocks, !children.isEmpty {
            ProbeCardBlockList(blocks: children, onTrigger: onTrigger)
        }
    }
}

private struct ProbeCardStatGrid: View {
    let blocks: [ProbeCardBlock]

    var body: some View {
        LazyVGrid(
            columns: [GridItem(.adaptive(minimum: Layout.gaugeCard), spacing: Space.sm)],
            alignment: .leading,
            spacing: Space.sm
        ) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in
                ProbeCardStatTile(block: block)
            }
        }
    }
}

private struct ProbeCardStatTile: View {
    let block: ProbeCardBlock

    var body: some View {
        let tone = ProbeCardStyle.tone(block.tone)
        let metricLine = ProbeCardStyle.metricText(value: block.value, unit: block.unit)
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(spacing: Space.xs) {
                if let icon = ProbeCardStyle.symbol(block.icon) {
                    Image(systemName: icon)
                        .foregroundStyle(tone.color)
                        .accessibilityHidden(true)
                }
                Safe(block.label)
                    .rowDetail()
            }
            HStack(alignment: .firstTextBaseline, spacing: Space.xs) {
                Text(verbatim: metricLine)
                    .font(.metric)
                    .foregroundStyle(tone == .neutral ? AnyShapeStyle(.primary) : AnyShapeStyle(tone.color))
                    .textSelection(.enabled)
                if let delta = block.delta, !delta.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Safe(delta)
                        .font(.rowDetail)
                        .foregroundStyle(tone.color)
                }
            }
            if let hint = block.hint, !hint.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Safe(hint)
                    .hint()
            }
        }
        .panel(.neutral)
    }
}

private struct ProbeCardProgressBlock: View {
    let block: ProbeCardBlock

    var body: some View {
        let maxValue = (block.max ?? 100.0) > 0 ? (block.max ?? 100.0) : 100.0
        let rawProgress = max(0, block.progress ?? 0)
        let clamped = min(rawProgress, maxValue)
        let pct = (clamped / maxValue) * 100.0
        let displayText = ProbeCardStyle.progressDisplay(block.display, pct: pct)
        let tone = block.tone != nil ? ProbeCardStyle.tone(block.tone) : Tone.usage(pct)

        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                Safe(block.label)
                    .font(.rowTitle)
                Spacer(minLength: Space.sm)
                Text(verbatim: displayText)
                    .font(.counter)
                    .foregroundStyle(.secondary)
            }
            ProgressView(value: clamped, total: maxValue)
                .progressViewStyle(.linear)
                .tint(tone.color)
            if let hint = block.hint, !hint.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Safe(hint)
                    .hint()
            }
        }
    }
}

private struct ProbeCardBadgeBlock: View {
    let block: ProbeCardBlock

    var body: some View {
        let tone = ProbeCardStyle.tone(block.tone)
        let symbol = ProbeCardStyle.symbol(block.icon) ?? ProbeCardStyle.defaultBadgeSymbol(tone)
        let label = Sanitize.line(block.label ?? "")
        HStack(spacing: Space.sm) {
            StatusBadge(verbatim: label, symbol: symbol, tone: tone)
                .font(.rowDetail)
                .padding(.horizontal, Space.sm)
                .padding(.vertical, Space.xxs)
                .background(tone.color.opacity(Fade.wash), in: Capsule())
            if let text = block.text, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Safe(text)
                    .rowDetail()
            }
        }
    }
}

private struct ProbeCardKVListBlock: View {
    let block: ProbeCardBlock

    var body: some View {
        let items = block.items ?? []
        VStack(alignment: .leading, spacing: Space.xs) {
            ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                let tone = ProbeCardStyle.tone(item.tone)
                LabeledContent {
                    HStack(spacing: Space.xs) {
                        Safe(item.value)
                            .font(.code)
                            .foregroundStyle(tone == .neutral ? AnyShapeStyle(.primary) : AnyShapeStyle(tone.color))
                        if item.copyable == true {
                            CopyButton(text: item.value)
                        }
                    }
                } label: {
                    Safe(item.key)
                        .foregroundStyle(.secondary)
                }
            }
        }
    }
}

private struct ProbeCardTableBlock: View {
    let block: ProbeCardBlock

    var body: some View {
        let columns = block.columns ?? []
        let rows = block.rows ?? []
        if !columns.isEmpty {
            ScrollView(.horizontal) {
                Grid(alignment: .leading, horizontalSpacing: Space.md, verticalSpacing: Space.xs) {
                    GridRow {
                        ForEach(Array(columns.enumerated()), id: \.offset) { _, column in
                            Safe(column.label, selectable: false)
                                .font(.rowDetail.weight(.semibold))
                                .foregroundStyle(.secondary)
                                .gridColumnAlignment(ProbeCardStyle.horizontalAlignment(column.align))
                        }
                    }
                    Divider()
                    ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                        GridRow {
                            ForEach(Array(row.enumerated()), id: \.offset) { colIndex, cell in
                                let align = colIndex < columns.count ? columns[colIndex].align : nil
                                Safe(cell, selectable: false)
                                    .font(.codeCaption)
                                    .gridColumnAlignment(ProbeCardStyle.horizontalAlignment(align))
                            }
                        }
                    }
                }
                .padding(.vertical, Space.xs)
            }
        }
    }
}

private struct ProbeCardSparklineBlock: View {
    let block: ProbeCardBlock

    var body: some View {
        let values = block.values ?? []
        let tone = ProbeCardStyle.tone(block.tone)
        let latestText = ProbeCardStyle.latestSparklineText(values: values, unit: block.unit)
        let a11yText = ProbeCardStyle.sparklineAccessibility(label: block.label, values: values, unit: block.unit)

        VStack(alignment: .leading, spacing: Space.xs) {
            if let label = block.label, !label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    Safe(label)
                        .font(.rowTitle)
                    Spacer(minLength: Space.sm)
                    if !latestText.isEmpty {
                        Text(verbatim: latestText)
                            .font(.counter)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            if !values.isEmpty {
                sparklineChart(values: values, tone: tone)
                    .frame(height: RowMetrics.sparkline)
                    .accessibilityLabel(a11yText)
            }
            if let hint = block.hint, !hint.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Safe(hint)
                    .hint()
            }
        }
    }

    @ViewBuilder
    private func sparklineChart(values: [Double], tone: Tone) -> some View {
        let chart = Chart(Array(values.enumerated()), id: \.offset) { index, value in
            AreaMark(x: .value("Index", index), y: .value("Value", value))
                .foregroundStyle(tone.color.opacity(Fade.border))
            LineMark(x: .value("Index", index), y: .value("Value", value))
                .foregroundStyle(tone.color)
        }
        .chartXAxis(.hidden)
        .chartYAxis(.hidden)

        if let domain = ProbeCardStyle.sparklineDomain(min: block.min, max: block.max, values: values) {
            chart.chartYScale(domain: domain)
        } else {
            chart
        }
    }
}

private struct ProbeCardActionStrip: View {
    let actions: [ProbeCardAction]
    let onTrigger: @MainActor (ProbeCardAction) -> Void

    var body: some View {
        HStack(spacing: Space.sm) {
            ForEach(Array(actions.enumerated()), id: \.offset) { _, action in
                ProbeCardActionButton(action: action, onTrigger: onTrigger)
            }
        }
    }
}

private struct ProbeCardActionButton: View {
    let action: ProbeCardAction
    let onTrigger: @MainActor (ProbeCardAction) -> Void

    var body: some View {
        let tone = ProbeCardStyle.tone(action.tone)
        let symbol = ProbeCardStyle.symbol(action.icon) ?? ProbeCardStyle.defaultActionSymbol(action.kind)
        Button {
            onTrigger(action)
        } label: {
            Label {
                Safe(action.label, selectable: false)
            } icon: {
                Image(systemName: symbol)
            }
        }
        .buttonStyle(.bordered)
        .tint(tone == .neutral ? nil : tone.color)
    }
}

/// Pure formatting and semantic-tone helpers for `ProbeCardView`.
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

    static func symbol(_ raw: String?) -> String? {
        guard let raw else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty,
              trimmed.range(of: #"^[a-z0-9][a-z0-9.]*$"#, options: .regularExpression) != nil
        else { return nil }
        return trimmed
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

    private static func formatNumber(_ value: Double) -> String {
        if value.rounded() == value, abs(value) < 1_000_000_000 {
            return String(Int(value))
        }
        return String(format: "%.1f", value)
    }
}
