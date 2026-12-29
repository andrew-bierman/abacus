import AbacusKit
import SwiftUI

/// Renders the Factory Moving Cards / Event Stream (`Backlog → In progress → PR → Merged/Done`)
/// with interactive stage/host lane filtering, pinned human-gated **Needs You** highlights,
/// and relative timestamps using `AbacusUI`'s design token system.
public struct FactoryEventStreamView: View {
    public let events: [FactoryEvent]
    public let attention: [FactoryAttentionItem]
    public let lanes: [FactoryHostLane]
    public let searchText: String
    public let now: Date
    public let onSelectEntry: (@MainActor (FactoryEventStreamEntry) -> Void)?

    @State private var selectedHost: String?
    @State private var selectedStage: FactoryEventStage?
    @State private var needsYouOnly = false
    @State private var selectedEntryID: String?

    public init(
        snapshot: FactorySnapshot,
        searchText: String = "",
        now: Date = Date(),
        onSelectEntry: (@MainActor (FactoryEventStreamEntry) -> Void)? = nil
    ) {
        self.events = snapshot.events
        self.attention = snapshot.attention
        self.lanes = snapshot.lanes
        self.searchText = searchText
        self.now = now
        self.onSelectEntry = onSelectEntry
    }

    public init(
        events: [FactoryEvent],
        attention: [FactoryAttentionItem] = [],
        lanes: [FactoryHostLane] = [],
        searchText: String = "",
        now: Date = Date(),
        onSelectEntry: (@MainActor (FactoryEventStreamEntry) -> Void)? = nil
    ) {
        self.events = events
        self.attention = attention
        self.lanes = lanes
        self.searchText = searchText
        self.now = now
        self.onSelectEntry = onSelectEntry
    }

    private var activeFilter: FactoryEventStreamFilter {
        FactoryEventStreamFilter(
            host: selectedHost,
            stage: selectedStage,
            needsYouOnly: needsYouOnly,
            query: searchText,
            pinNeedsYou: true
        )
    }

    private var stream: FactoryEventStream {
        FactoryEventStream.build(
            events: events,
            attention: attention,
            lanes: lanes,
            filter: activeFilter,
            now: now
        )
    }

    public var body: some View {
        let current = stream
        VStack(alignment: .leading, spacing: Space.md) {
            headerBar(current)
            pipelineStrip(current)
            filterBar(current)
            timelineBody(current)
        }
        .motion(Motion.quick, value: current.entries.map(\.id))
    }

    // MARK: - Header & Pipeline Strip

    @ViewBuilder
    private func headerBar(_ current: FactoryEventStream) -> some View {
        SectionHeader("Moving Cards") {
            HStack(spacing: Space.sm) {
                if current.counts.needsYou > 0 {
                    StatusBadge(
                        verbatim: "\(current.counts.needsYou)",
                        symbol: "exclamationmark.octagon.fill",
                        tone: .danger
                    )
                    .font(.counter)
                }
                Text("Showing \(current.counts.filtered) of \(current.counts.total)")
                    .font(.counter)
                    .foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder
    private func pipelineStrip(_ current: FactoryEventStream) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Space.xs) {
                ForEach(Array(FactoryEventStage.pipelineStages.enumerated()), id: \.element.id) { index, stage in
                    if index > 0 {
                        Image(systemName: "chevron.right")
                            .font(.rowDetail)
                            .foregroundStyle(.secondary)
                            .accessibilityHidden(true)
                    }
                    let count = current.counts.count(for: stage)
                    let isSelected = selectedStage == stage
                    let tone = stage.uiTone
                    Button {
                        selectedStage = isSelected ? nil : stage
                    } label: {
                        HStack(spacing: Space.xs) {
                            Image(systemName: stage.symbolName)
                                .foregroundStyle(count > 0 || isSelected ? tone.color : Color.secondary)
                            Text(verbatim: stage.label)
                                .font(.rowDetail.weight(isSelected ? .semibold : .regular))
                            Text(verbatim: "\(count)")
                                .font(.counter)
                                .foregroundStyle(.secondary)
                        }
                        .padding(.horizontal, Space.sm)
                        .padding(.vertical, Space.xs)
                        .background(
                            isSelected ? tone.color.opacity(Fade.wash) : Color.secondary.opacity(Fade.faint),
                            in: RoundedRectangle(cornerRadius: Radius.sm)
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: Radius.sm)
                                .stroke(
                                    isSelected ? tone.color : Color.secondary.opacity(Fade.border),
                                    lineWidth: isSelected ? Stroke.emphasis : Stroke.hairline
                                )
                        )
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
                }
            }
        }
    }

    // MARK: - Host / Lane & Needs-You Filter Bar

    @ViewBuilder
    private func filterBar(_ current: FactoryEventStream) -> some View {
        let allHosts = current.hosts
        let activeHost = allHosts.contains(where: { $0.caseInsensitiveCompare(selectedHost ?? "") == .orderedSame })
            ? selectedHost
            : nil

        if !allHosts.isEmpty || current.counts.needsYou > 0 || current.filter.isActive {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: Space.xs) {
                    if !allHosts.isEmpty {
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
                                Label {
                                    Text(verbatim: host)
                                } icon: {
                                    Image(systemName: "desktopcomputer")
                                }
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(isSelected ? Tone.accent.color : Color.secondary.opacity(Fade.border))
                            .controlSize(.small)
                        }
                    }

                    Button {
                        needsYouOnly.toggle()
                    } label: {
                        Label {
                            Text("Needs You")
                        } icon: {
                            Image(systemName: "exclamationmark.octagon.fill")
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(needsYouOnly ? Tone.danger.color : Color.secondary.opacity(Fade.border))
                    .controlSize(.small)

                    if selectedHost != nil || selectedStage != nil || needsYouOnly {
                        Button("Show everything") {
                            selectedHost = nil
                            selectedStage = nil
                            needsYouOnly = false
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                    }
                }
            }
        }
    }

    // MARK: - Timeline Rows

    @ViewBuilder
    private func timelineBody(_ current: FactoryEventStream) -> some View {
        if current.entries.isEmpty {
            if current.allEntries.isEmpty {
                EmptyState("Factory is idle", symbol: "arrow.triangle.branch", detail: "Nothing recorded yet.")
            } else {
                VStack(spacing: Space.sm) {
                    ContentUnavailableView.search(text: searchText)
                    if selectedHost != nil || selectedStage != nil || needsYouOnly {
                        Button("Show everything") {
                            selectedHost = nil
                            selectedStage = nil
                            needsYouOnly = false
                        }
                        .buttonStyle(.bordered)
                    }
                }
                .frame(maxWidth: .infinity)
            }
        } else {
            let needsYouRows = current.needsYouEntries
            let routineRows = current.routineEntries

            VStack(alignment: .leading, spacing: Space.sm) {
                if !needsYouRows.isEmpty {
                    HStack(spacing: Space.xs) {
                        Image(systemName: "exclamationmark.octagon.fill")
                            .foregroundStyle(Tone.danger.color)
                            .accessibilityHidden(true)
                        Text("Needs You")
                            .font(.sectionTitle)
                            .accessibilityAddTraits(.isHeader)
                    }
                    ForEach(needsYouRows) { entry in
                        eventRow(entry)
                    }
                }

                if !routineRows.isEmpty {
                    if !needsYouRows.isEmpty {
                        Divider()
                    }
                    ForEach(routineRows) { entry in
                        eventRow(entry)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func eventRow(_ entry: FactoryEventStreamEntry) -> some View {
        let tone = entry.tone.uiTone
        let isSelected = selectedEntryID == entry.id
        let rowContent = HStack(alignment: .top, spacing: Space.sm) {
            Image(systemName: entry.toStage.symbolName)
                .foregroundStyle(tone.color)
                .frame(width: IconSize.slot, alignment: .center)
                .accessibilityHidden(true)

            RowContainer {
                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    if entry.needsYou {
                        Pill("Needs You", tone: tone == .warning ? .warning : .danger)
                    }
                    Safe(entry.cardID, selectable: false)
                        .font(.codeCaption)
                        .foregroundStyle(.secondary)
                    if let title = entry.title, !title.isEmpty {
                        Safe(title, selectable: false)
                            .font(.rowTitle)
                            .lineLimit(1)
                    }
                    Spacer(minLength: Space.sm)
                    if let relative = entry.relativeTime {
                        Text(verbatim: relative)
                            .font(.counter)
                            .foregroundStyle(.secondary)
                    }
                }

                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    StatusBadge(
                        verbatim: entry.transitionSummary,
                        symbol: "arrow.right.circle.fill",
                        tone: tone
                    )
                    .font(.rowDetail)

                    if let host = entry.host {
                        HStack(spacing: Space.xxs) {
                            Image(systemName: "desktopcomputer")
                                .accessibilityHidden(true)
                            Safe(host, selectable: false)
                        }
                        .rowDetail()
                    }

                    Spacer(minLength: Space.sm)

                    if let detail = entry.displayDetail {
                        Safe(detail, selectable: false)
                            .rowDetail()
                            .lineLimit(1)
                    }
                }
            }
        }
        .panel(entry.needsYou ? .danger : .card)
        .cardOutline(selected: isSelected)
        .contentShape(RoundedRectangle(cornerRadius: Radius.card))
        .accessibilityElement(children: .combine)

        if let onSelectEntry {
            Button {
                selectedEntryID = entry.id
                onSelectEntry(entry)
            } label: {
                rowContent
            }
            .buttonStyle(.plain)
        } else {
            rowContent
        }
    }
}

private extension FactoryEventStage {
    var uiTone: Tone {
        defaultTone.uiTone
    }
}

private extension FactoryTone {
    var uiTone: Tone {
        switch self {
        case .ok: .success
        case .info: .accent
        case .warn: .warning
        case .fail: .danger
        case .muted: .neutral
        }
    }
}
