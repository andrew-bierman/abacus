import AbacusKit
import Charts
import SwiftUI

/// Renders the ordered blocks of an `abacus.card.v1` payload, coalescing adjacent `stat` tiles into an adaptive grid.
struct ProbeCardBlockList: View {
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

private struct ProbeCardStatGrid: View, Equatable {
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

private struct ProbeCardStatTile: View, Equatable {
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
        .padding(Space.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
        .liquidGlassCard(tone: tone == .neutral ? nil : tone, prominence: .subtle)
    }
}

private struct ProbeCardProgressBlock: View, Equatable {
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

private struct ProbeCardBadgeBlock: View, Equatable {
    let block: ProbeCardBlock

    var body: some View {
        let tone = ProbeCardStyle.tone(block.tone)
        let symbol = ProbeCardStyle.symbol(block.icon) ?? ProbeCardStyle.defaultBadgeSymbol(tone)
        let headline = ProbeCardStyle.badgeHeadline(label: block.label, value: block.value)
        VStack(alignment: .leading, spacing: Space.xxs) {
            HStack(spacing: Space.sm) {
                StatusBadge(verbatim: headline, symbol: symbol, tone: tone)
                    .font(.rowDetail)
                    .padding(.horizontal, Space.sm)
                    .padding(.vertical, Space.xxs)
                    .liquidGlassCapsule(tone: tone, prominence: .subtle)
                if let text = block.text, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Safe(text)
                        .rowDetail()
                }
            }
            if let hint = block.hint, !hint.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Safe(hint)
                    .hint()
            }
        }
    }
}

private struct ProbeCardKVListBlock: View, Equatable {
    let block: ProbeCardBlock

    var body: some View {
        let items = block.items ?? []
        VStack(alignment: .leading, spacing: Space.xs) {
            if let title = block.title, !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Text(verbatim: Sanitize.line(title))
                    .font(.rowTitle)
                    .accessibilityAddTraits(.isHeader)
            }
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
            if let hint = block.hint, !hint.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Safe(hint)
                    .hint()
            }
        }
    }
}

private struct ProbeCardTableBlock: View {
    let block: ProbeCardBlock
    @State private var sortColumn: Int?
    @State private var sortAscending = true

    var body: some View {
        let columns = block.columns ?? []
        let rows = block.rows ?? []
        let sortedRows = ProbeCardStyle.sortedTableRows(rows, column: sortColumn, ascending: sortAscending)
        if !columns.isEmpty {
            VStack(alignment: .leading, spacing: Space.xs) {
                if let title = block.title, !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Text(verbatim: Sanitize.line(title))
                        .font(.rowTitle)
                        .accessibilityAddTraits(.isHeader)
                }
                ScrollView(.horizontal) {
                    Grid(alignment: .leading, horizontalSpacing: Space.md, verticalSpacing: Space.xs) {
                        GridRow {
                            ForEach(Array(columns.enumerated()), id: \.offset) { colIndex, column in
                                Button {
                                    toggleSort(colIndex)
                                } label: {
                                    HStack(spacing: Space.xxs) {
                                        Safe(column.label, selectable: false)
                                            .font(.rowDetail.weight(.semibold))
                                            .foregroundStyle(sortColumn == colIndex ? AnyShapeStyle(.primary) : AnyShapeStyle(.secondary))
                                        if sortColumn == colIndex {
                                            Image(systemName: sortAscending ? "chevron.up" : "chevron.down")
                                                .font(.canvasDetail)
                                                .foregroundStyle(Tone.accent.color)
                                                .accessibilityHidden(true)
                                        }
                                    }
                                }
                                .buttonStyle(.plain)
                                .gridColumnAlignment(ProbeCardStyle.horizontalAlignment(column.align))
                            }
                        }
                        Divider()
                        ForEach(Array(sortedRows.enumerated()), id: \.offset) { _, row in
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
                if let hint = block.hint, !hint.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Safe(hint)
                        .hint()
                }
            }
        }
    }

    private func toggleSort(_ colIndex: Int) {
        PlatformHaptics.selection()
        if sortColumn != colIndex {
            sortColumn = colIndex
            sortAscending = true
        } else if sortAscending {
            sortAscending = false
        } else {
            sortColumn = nil
            sortAscending = true
        }
    }
}

private struct ProbeCardSparklineBlock: View {
    let block: ProbeCardBlock
    @State private var selectedIndex: Int?

    var body: some View {
        let values = block.values ?? []
        let tone = ProbeCardStyle.tone(block.tone)
        let activeIndex = ProbeCardStyle.clampedSparklineIndex(selectedIndex, count: values.count)
        let readoutText = ProbeCardStyle.sparklineReadout(values: values, selectedIndex: activeIndex, unit: block.unit)
        let rangeText = ProbeCardStyle.sparklineRangeText(values: values, unit: block.unit)
        let a11yText = ProbeCardStyle.sparklineAccessibility(label: block.label, values: values, unit: block.unit)
        let hasLabel = !(block.label?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasHint = !(block.hint?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)

        VStack(alignment: .leading, spacing: Space.xs) {
            if hasLabel || !readoutText.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    if let label = block.label, hasLabel {
                        Safe(label)
                            .font(.rowTitle)
                    }
                    Spacer(minLength: Space.sm)
                    if !readoutText.isEmpty {
                        Text(verbatim: readoutText)
                            .font(.counter)
                            .foregroundStyle(activeIndex == nil ? AnyShapeStyle(.secondary) : AnyShapeStyle(tone.color))
                    }
                }
            }
            if !values.isEmpty {
                sparklineChart(values: values, tone: tone, activeIndex: activeIndex)
                    .frame(height: RowMetrics.sparkline)
                    .accessibilityLabel(a11yText)
                    .onChange(of: activeIndex) { oldValue, newValue in
                        if newValue != nil, oldValue != newValue {
                            PlatformHaptics.selection()
                        }
                    }
            }
            if hasHint || !rangeText.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    if let hint = block.hint, hasHint {
                        Safe(hint)
                            .hint()
                    }
                    Spacer(minLength: Space.sm)
                    if !rangeText.isEmpty {
                        Text(verbatim: rangeText)
                            .font(.canvasDetail)
                            .foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func sparklineChart(values: [Double], tone: Tone, activeIndex: Int?) -> some View {
        let chart = Chart {
            ForEach(Array(values.enumerated()), id: \.offset) { index, value in
                AreaMark(x: .value("Index", index), y: .value("Value", value))
                    .foregroundStyle(tone.color.opacity(Fade.border))
                LineMark(x: .value("Index", index), y: .value("Value", value))
                    .foregroundStyle(tone.color)
            }
            if let activeIndex {
                RuleMark(x: .value("Index", activeIndex))
                    .foregroundStyle(tone.color.opacity(Fade.quiet))
                    .lineStyle(StrokeStyle(lineWidth: Stroke.hairline))
                PointMark(x: .value("Index", activeIndex), y: .value("Value", values[activeIndex]))
                    .foregroundStyle(tone.color)
            }
        }
        .chartXAxis(.hidden)
        .chartYAxis(.hidden)
        .chartXSelection(value: $selectedIndex)

        if let domain = ProbeCardStyle.sparklineDomain(min: block.min, max: block.max, values: values) {
            chart.chartYScale(domain: domain)
        } else {
            chart
        }
    }
}

struct ProbeCardActionStrip: View {
    let actions: [ProbeCardAction]
    let onTrigger: @MainActor (ProbeCardAction) -> Void

    var body: some View {
        AbacusGlassContainer(spacing: Space.sm) {
            HStack(spacing: Space.sm) {
                ForEach(Array(actions.enumerated()), id: \.offset) { _, action in
                    ProbeCardActionButton(action: action, onTrigger: onTrigger)
                }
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
            PlatformHaptics.impact()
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
