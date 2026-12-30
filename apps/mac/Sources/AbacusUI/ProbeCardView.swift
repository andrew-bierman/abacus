import AbacusKit
import Foundation
import SwiftUI

/// Native SwiftUI renderer for an `abacus.card.v1` probe card payload.
/// Renders all 8 constrained primitives (`section`, `stat`, `progress`, `badge`, `kv_list`,
/// `table`, `sparkline`, `action`) on Liquid Glass surfaces using `AbacusUI`'s design tokens
/// and sanitizing every untrusted probe string through `Sanitize`.
public struct ProbeCardView: View {
    public let card: ProbeCardPayload
    public let onAction: (@MainActor (ProbeCardAction) -> Void)?

    @Environment(\.openURL) private var openURL
    @Environment(\.appVersions) private var versions
    @State private var pendingConfirmation: ProbeCardAction?
    @State private var feedback: (text: String, tone: Tone)?
    @State private var feedbackTask: Task<Void, Never>?

    public init(card: ProbeCardPayload, onAction: (@MainActor (ProbeCardAction) -> Void)? = nil) {
        self.card = card
        self.onAction = onAction
    }

    public var body: some View {
        let confirmTitle = pendingConfirmation.map { Sanitize.line($0.label) } ?? ""
        VStack(alignment: .leading, spacing: Space.md) {
            header
            if let err = card.error, !Self.isBlank(err) {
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
        .contextMenu {
            Button {
                Pasteboard.copy(Self.summaryText(for: card))
                PlatformHaptics.success()
                showFeedback("Copied", tone: .success)
            } label: {
                Label("Copy Details", systemImage: "doc.on.doc")
            }
            Button {
                guard let report = Self.prettyJSON(for: card) else {
                    PlatformHaptics.warning()
                    showFeedback("Copy failed", tone: .danger)
                    return
                }
                Pasteboard.copy(report)
                PlatformHaptics.success()
                showFeedback("Copied", tone: .success)
            } label: {
                Label("Copy report", systemImage: "curlybraces")
            }
        }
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
        .onDisappear {
            feedbackTask?.cancel()
            feedbackTask = nil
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
                    if let subtitle = card.subtitle, !Self.isBlank(subtitle) {
                        Safe(subtitle)
                            .rowDetail()
                    }
                }
                Spacer(minLength: Space.sm)
                if let feedback {
                    Pill(verbatim: feedback.text, tone: feedback.tone)
                }
                if card.stale == true {
                    Pill("out of date", tone: .warning)
                }
            }
            TimelineView(.periodic(from: .now, by: 1)) { context in
                let metaLine = Self.headerMetadata(for: card, now: context.date)
                if !metaLine.isEmpty {
                    Text(verbatim: metaLine)
                        .hint()
                }
            }
        }
    }

    public static func headerMetadata(for card: ProbeCardPayload, now: Date = Date()) -> String {
        var parts: [String] = []
        let base = ProbeCardStyle.metadataLine(card)
        if !base.isEmpty {
            parts.append(base)
        }
        let collected = card.collectedAt.trimmingCharacters(in: .whitespacesAndNewlines)
        if !collected.isEmpty {
            let rel = Sanitize.line(TimeText.relative(collected, now: now)).trimmingCharacters(in: .whitespaces)
            if !rel.isEmpty {
                parts.append(rel)
            }
        }
        return parts.joined(separator: " · ")
    }

    public static func prettyJSON(for card: ProbeCardPayload) -> String? {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        guard let data = try? encoder.encode(card),
              let text = String(data: data, encoding: .utf8) else {
            return nil
        }
        return text
    }

    public static func summaryText(for card: ProbeCardPayload) -> String {
        var lines: [String] = []
        let title = Sanitize.line(card.title).trimmingCharacters(in: .whitespaces)
        if let subtitle = card.subtitle, !subtitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            lines.append("\(title) — \(Sanitize.line(subtitle).trimmingCharacters(in: .whitespaces))")
        } else {
            lines.append(title)
        }
        let baseMeta = ProbeCardStyle.metadataLine(card)
        let collected = Sanitize.line(card.collectedAt).trimmingCharacters(in: .whitespaces)
        let metaParts = [baseMeta, collected].filter { !$0.isEmpty }
        if !metaParts.isEmpty {
            lines.append(metaParts.joined(separator: " · "))
        }
        if let err = card.error, !err.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            lines.append("error: \(Sanitize.line(err).trimmingCharacters(in: .whitespaces))")
        }
        if card.stale == true {
            lines.append("status: out of date")
        }
        appendSummaryLines(for: card.blocks, into: &lines)
        if let actions = card.actions {
            for action in actions {
                appendSummaryLine(for: action, into: &lines)
            }
        }
        return lines.joined(separator: "\n")
    }

    private static func appendSummaryLines(for blocks: [ProbeCardBlock], into lines: inout [String]) {
        for block in blocks {
            switch block.type {
            case .section:
                let heading = [clean(block.title), clean(block.subtitle)]
                    .filter { !$0.isEmpty }
                    .joined(separator: " — ")
                if !heading.isEmpty {
                    lines.append("[\(heading)]")
                }
                if let children = block.blocks {
                    appendSummaryLines(for: children, into: &lines)
                }
            case .stat:
                let label = clean(block.label)
                let metric = ProbeCardStyle.metricText(value: block.value, unit: block.unit).trimmingCharacters(in: .whitespaces)
                if !label.isEmpty || !metric.isEmpty {
                    lines.append("- \(label): \(metric)")
                }
            case .progress:
                let label = clean(block.label)
                let maxValue = (block.max ?? 100.0) > 0 ? (block.max ?? 100.0) : 100.0
                let clamped = min(max(0, block.progress ?? 0), maxValue)
                let display = ProbeCardStyle.progressDisplay(block.display, pct: (clamped / maxValue) * 100.0)
                lines.append("- \(label): \(display)")
            case .badge:
                let label = clean(block.label)
                let value = clean(block.value)
                let text = clean(block.text)
                let head = !value.isEmpty ? "\(label): \(value)" : label
                lines.append(text.isEmpty ? "- \(head)" : "- \(head) (\(text))")
            case .kvList:
                let title = clean(block.title)
                if !title.isEmpty {
                    lines.append("[\(title)]")
                }
                for item in block.items ?? [] {
                    lines.append("- \(Sanitize.line(item.key)): \(Sanitize.line(item.value))")
                }
            case .sparkline:
                let label = clean(block.label)
                let latest = ProbeCardStyle.latestSparklineText(values: block.values ?? [], unit: block.unit)
                if !latest.isEmpty {
                    lines.append(label.isEmpty ? "- \(latest)" : "- \(label): \(latest)")
                }
            case .table:
                let title = clean(block.title)
                if !title.isEmpty {
                    lines.append("[\(title)]")
                }
                let columns = (block.columns ?? []).map { clean($0.label) }.filter { !$0.isEmpty }
                if !columns.isEmpty {
                    lines.append("- \(columns.joined(separator: " | "))")
                }
                for row in block.rows ?? [] {
                    let cells = row.map { clean($0) }
                    if !cells.isEmpty {
                        lines.append("- \(cells.joined(separator: " | "))")
                    }
                }
            case .action:
                if let action = block.action {
                    appendSummaryLine(for: action, into: &lines)
                }
            case .unknown:
                let fields = [block.title, block.subtitle, block.label, block.value, block.text, block.hint]
                    .map { clean($0) }
                    .filter { !$0.isEmpty }
                if !fields.isEmpty {
                    lines.append("- \(fields.joined(separator: ": "))")
                }
            }
        }
    }

    private static func appendSummaryLine(for action: ProbeCardAction, into lines: inout [String]) {
        let label = clean(action.label)
        if !label.isEmpty {
            lines.append("- action: \(label)")
        }
    }

    private static func clean(_ raw: String?) -> String {
        Sanitize.line(raw ?? "").trimmingCharacters(in: .whitespaces)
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
                PlatformHaptics.success()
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
                PlatformHaptics.warning()
                showFeedback("Blocked unsafe URL", tone: .danger)
            }
        case .refresh, .pigeonCall, .rexFocus, .unknown:
            PlatformHaptics.warning()
            showFeedback("Connect host bridge to run", tone: .warning)
        }
    }

    private func showFeedback(_ text: String, tone: Tone) {
        feedbackTask?.cancel()
        feedback = (text, tone)
        feedbackTask = Task { @MainActor in
            try? await Task.sleep(for: .seconds(2))
            guard !Task.isCancelled else { return }
            if feedback?.text == text {
                feedback = nil
            }
            feedbackTask = nil
        }
    }

    fileprivate static func isBlank(_ raw: String?) -> Bool {
        guard let raw else { return true }
        for b in raw.utf8 {
            if b >= 0x80 {
                return raw.unicodeScalars.allSatisfy { CharacterSet.whitespacesAndNewlines.contains($0) }
            }
            if b != 0x20 && b != 0x09 && b != 0x0A && b != 0x0D && b != 0x0B && b != 0x0C {
                return false
            }
        }
        return true
    }
}

/// Renders an adaptive Liquid Glass grid of `abacus.card.v1` cards with interactive host filter pills
/// and deep search across card metadata and block content.
public struct ProbeCardDeckView: View {
    public let cards: [ProbeCardPayload]
    @Binding public var searchText: String
    @Binding public var attentionOnly: Bool
    public let onAction: (@MainActor (ProbeCardAction) -> Void)?

    @State private var selectedHost: String?
    @State private var localAttentionOnly = false

    public init(
        cards: [ProbeCardPayload],
        searchText: Binding<String> = .constant(""),
        attentionOnly: Binding<Bool> = .constant(false),
        onAction: (@MainActor (ProbeCardAction) -> Void)? = nil
    ) {
        self.cards = cards
        self._searchText = searchText
        self._attentionOnly = attentionOnly
        self.onAction = onAction
    }

    public init(
        cards: [ProbeCardPayload],
        searchText: String,
        attentionOnly: Bool = false,
        onAction: (@MainActor (ProbeCardAction) -> Void)? = nil
    ) {
        self.init(
            cards: cards,
            searchText: .constant(searchText),
            attentionOnly: .constant(attentionOnly),
            onAction: onAction
        )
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
        filter(cards: cards, query: query, host: nil, attentionOnly: false)
    }

    public static func filter(cards: [ProbeCardPayload], query: String, host: String?) -> [ProbeCardPayload] {
        filter(cards: cards, query: query, host: host, attentionOnly: false)
    }

    public static func filter(
        cards: [ProbeCardPayload],
        query: String,
        host: String?,
        attentionOnly: Bool
    ) -> [ProbeCardPayload] {
        let needle = ProbeCardView.isBlank(query) ? "" : query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let hostNeedle = ProbeCardView.isBlank(host) ? "" : (host ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if needle.isEmpty && hostNeedle.isEmpty && !attentionOnly {
            return cards
        }
        return cards.filter { card in
            if !hostNeedle.isEmpty {
                guard let cardHost = card.host, !ProbeCardView.isBlank(cardHost) else {
                    return false
                }
                if cardHost.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() != hostNeedle {
                    return false
                }
            }
            if attentionOnly && !ProbeCardStyle.needsAttention(card) {
                return false
            }
            return ProbeCardStyle.matchesQuery(needle, in: card)
        }
    }

    public static func attentionCount(in cards: [ProbeCardPayload]) -> Int {
        cards.reduce(into: 0) { count, card in
            if ProbeCardStyle.needsAttention(card) {
                count += 1
            }
        }
    }

    /// Stable priority order placing error/danger cards first, followed by warning, stale, and healthy cards.
    public static func ordered(cards: [ProbeCardPayload]) -> [ProbeCardPayload] {
        cards.enumerated().sorted { lhs, rhs in
            let lRank = severityRank(lhs.element)
            let rRank = severityRank(rhs.element)
            if lRank != rRank {
                return lRank > rRank
            }
            return lhs.offset < rhs.offset
        }.map(\.element)
    }

    private static func severityRank(_ card: ProbeCardPayload) -> Int {
        if let err = card.error, !err.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return 3
        }
        let maxTone = maxToneRank(cardTone: ProbeCardStyle.tone(card.tone), blocks: card.blocks)
        if maxTone >= 2 {
            return maxTone
        }
        if card.stale == true {
            return 1
        }
        return 0
    }

    private static func maxToneRank(cardTone: Tone, blocks: [ProbeCardBlock]) -> Int {
        var rank = toneRank(cardTone)
        for block in blocks {
            rank = max(rank, toneRank(ProbeCardStyle.tone(block.tone)))
            for item in block.items ?? [] {
                rank = max(rank, toneRank(ProbeCardStyle.tone(item.tone)))
            }
            if let children = block.blocks {
                rank = max(rank, maxToneRank(cardTone: .neutral, blocks: children))
            }
            if rank == 3 {
                return 3
            }
        }
        return rank
    }

    private static func toneRank(_ tone: Tone) -> Int {
        switch tone {
        case .danger: 3
        case .warning: 2
        case .success, .accent, .neutral, .demo: 0
        }
    }

    public var body: some View {
        let allHosts = Self.hosts(in: cards)
        let activeHost = allHosts.contains(where: { $0.caseInsensitiveCompare(selectedHost ?? "") == .orderedSame }) ? selectedHost : nil
        let attentionTotal = Self.attentionCount(in: cards)
        let effectiveAttentionOnly = attentionOnly || (localAttentionOnly && attentionTotal > 0)
        let filtered = Self.ordered(
            cards: Self.filter(cards: cards, query: searchText, host: activeHost, attentionOnly: effectiveAttentionOnly)
        )
        let showFilterBar = allHosts.count > 1 || (!attentionOnly && attentionTotal > 0)
        let hasActiveFilter = activeHost != nil || effectiveAttentionOnly || !ProbeCardView.isBlank(searchText)

        VStack(alignment: .leading, spacing: Space.md) {
            if showFilterBar {
                HStack(alignment: .center, spacing: Space.sm) {
                    ScrollView(.horizontal, showsIndicators: false) {
                        AbacusGlassContainer(spacing: Space.xs) {
                            HStack(spacing: Space.xs) {
                                if allHosts.count > 1 {
                                    hostPill(isSelected: activeHost == nil) {
                                        PlatformHaptics.selection()
                                        selectedHost = nil
                                    } label: {
                                        Text("All")
                                    }

                                    ForEach(allHosts, id: \.self) { host in
                                        let isSelected = activeHost?.caseInsensitiveCompare(host) == .orderedSame
                                        hostPill(isSelected: isSelected) {
                                            PlatformHaptics.selection()
                                            selectedHost = isSelected ? nil : host
                                        } label: {
                                            Text(verbatim: host)
                                        }
                                    }
                                }

                                if !attentionOnly && attentionTotal > 0 {
                                    hostPill(isSelected: localAttentionOnly, activeTone: .warning) {
                                        PlatformHaptics.selection()
                                        localAttentionOnly.toggle()
                                    } label: {
                                        HStack(spacing: Space.xs) {
                                            Image(systemName: "exclamationmark.triangle.fill")
                                                .foregroundStyle(Tone.warning.color)
                                                .accessibilityHidden(true)
                                            Text("Needs attention")
                                            Text(verbatim: "\(attentionTotal)")
                                                .font(.counter)
                                        }
                                    }
                                }
                            }
                            .padding(.vertical, Space.xxs)
                        }
                    }

                    if filtered.count < cards.count {
                        Text("Showing \(filtered.count) of \(cards.count)")
                            .hint()
                    }
                }
            }

            if filtered.isEmpty {
                if cards.isEmpty {
                    EmptyState("Nothing loaded yet", symbol: "rectangle.stack", detail: "Press Command-R to refresh.")
                } else {
                    VStack(spacing: Space.sm) {
                        ContentUnavailableView.search(text: searchText)
                        if hasActiveFilter {
                            Button("Show everything") {
                                PlatformHaptics.selection()
                                selectedHost = nil
                                localAttentionOnly = false
                                searchText = ""
                                attentionOnly = false
                            }
                            .buttonStyle(.bordered)
                        }
                    }
                }
            } else if filtered.count == 1, let only = filtered.first {
                ProbeCardView(card: only, onAction: onAction)
            } else {
                LazyVGrid(
                    columns: [GridItem(.adaptive(minimum: Layout.probeCard.min, maximum: Layout.probeCard.max), spacing: Space.md, alignment: .top)],
                    alignment: .leading,
                    spacing: Space.md
                ) {
                    ForEach(filtered) { card in
                        ProbeCardView(card: card, onAction: onAction)
                    }
                }
            }
        }
        .motion(Motion.quick, value: activeHost)
        .motion(Motion.quick, value: effectiveAttentionOnly)
        .onChange(of: attentionTotal) { _, total in
            if total == 0 {
                localAttentionOnly = false
            }
        }
        .onChange(of: attentionOnly) { _, _ in
            localAttentionOnly = false
        }
    }

    @ViewBuilder
    private func hostPill<PillLabel: View>(
        isSelected: Bool,
        activeTone: Tone = .accent,
        action: @escaping () -> Void,
        @ViewBuilder label: () -> PillLabel
    ) -> some View {
        Button {
            action()
        } label: {
            label()
                .font(.rowDetail.weight(isSelected ? .semibold : .regular))
                .foregroundStyle(isSelected ? AnyShapeStyle(activeTone.color) : AnyShapeStyle(.primary))
                .padding(.horizontal, Space.sm)
                .padding(.vertical, Space.xs)
                .liquidGlassCapsule(tone: isSelected ? activeTone : nil, interactive: true, prominence: isSelected ? .regular : .subtle)
        }
        .buttonStyle(.plain)
    }
}
