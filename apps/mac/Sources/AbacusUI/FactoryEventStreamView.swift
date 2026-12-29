import AbacusKit
import SwiftUI

public extension FactoryCardStage {
    /// Semantic SF Symbol paired with this normalized lifecycle or off-track stage.
    var symbol: String {
        switch self {
        case .backlog: "tray"
        case .inProgress: "play.circle.fill"
        case .pr: "arrow.triangle.pull"
        case .mergedDone: "checkmark.circle.fill"
        case .needsInput: "exclamationmark.octagon.fill"
        case .blocked: "pause.circle.fill"
        case .stalled: "clock.badge.exclamationmark"
        case .failed: "xmark.octagon.fill"
        case .canceled: "slash.circle"
        }
    }
}

extension FactoryTone {
    var streamUITone: Tone {
        switch self {
        case .ok: .success
        case .info: .accent
        case .warn: .warning
        case .fail: .danger
        case .muted: .neutral
        }
    }
}

/// Dedicated Moving Cards / Event Stream timeline view for the Factory tab.
/// Normalizes card transitions onto `Backlog → In progress → PR → Merged/Done`,
/// pins and emphasizes human-gated Needs You events, supports host/lane and
/// free-text filters, and renders sanitized relative timestamps.
public struct FactoryEventStreamView: View {
    public let snapshot: FactorySnapshot
    @Binding public var filter: FactoryEventStreamFilter
    public var now: Date
    public var showsSearchField: Bool

    public init(
        snapshot: FactorySnapshot,
        filter: Binding<FactoryEventStreamFilter>,
        now: Date = Date(),
        showsSearchField: Bool = true
    ) {
        self.snapshot = snapshot
        _filter = filter
        self.now = now
        self.showsSearchField = showsSearchField
    }

    public var body: some View {
        let stream = FactoryEventStream.build(snapshot: snapshot, filter: filter, now: now)
        VStack(alignment: .leading, spacing: Space.sm) {
            pipelineStrip(stream)
            if showsSearchField || !stream.hosts.isEmpty {
                filterControls(stream)
            }
            if stream.totalCount == 0 {
                EmptyState("No card transitions yet", symbol: "arrow.triangle.branch")
            } else if stream.items.isEmpty {
                VStack(spacing: Space.sm) {
                    EmptyState("No matching card transitions", symbol: "line.3.horizontal.decrease.circle")
                    if filter.isActive {
                        Button("Clear filters") {
                            filter.reset()
                        }
                    }
                }
                .frame(maxWidth: .infinity)
            } else {
                if !stream.needsYouItems.isEmpty {
                    needsYouGroup(stream.needsYouItems)
                }
                if !stream.lifecycleItems.isEmpty {
                    timelineGroup(stream.lifecycleItems, showHeader: !stream.needsYouItems.isEmpty)
                }
            }
        }
        .padding(.vertical, Space.xxs)
    }

    @ViewBuilder
    private func pipelineStrip(_ stream: FactoryEventStream) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Space.sm) {
                ForEach(Array(FactoryCardStage.canonicalLifecycle.enumerated()), id: \.element) { idx, stage in
                    if idx > 0 {
                        Image(systemName: "arrow.right")
                            .font(.rowDetail)
                            .foregroundStyle(.secondary)
                    }
                    HStack(spacing: Space.xs) {
                        Image(systemName: stage.symbol)
                            .font(.rowDetail)
                            .foregroundStyle(stage.defaultTone.streamUITone.color)
                        Text(verbatim: stage.label)
                            .font(.rowDetail)
                        Text(stream.count(for: stage), format: .number)
                            .font(.counter)
                            .foregroundStyle(.secondary)
                    }
                    .padding(.horizontal, Space.sm)
                    .padding(.vertical, Space.xxs)
                    .background(Color.secondary.opacity(Fade.faint), in: Capsule())
                }
                if stream.needsYouCount > 0 {
                    HStack(spacing: Space.xs) {
                        StatusBadge("Needs You", symbol: "exclamationmark.octagon.fill", tone: .danger)
                            .font(.rowDetail)
                        Text(stream.needsYouCount, format: .number)
                            .font(.counter)
                    }
                    .padding(.horizontal, Space.sm)
                    .padding(.vertical, Space.xxs)
                    .background(Tone.danger.color.opacity(Fade.wash), in: Capsule())
                }
            }
        }
    }

    @ViewBuilder
    private func filterControls(_ stream: FactoryEventStream) -> some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            if showsSearchField {
                HStack(spacing: Space.sm) {
                    TextField("Filter events", text: $filter.query)
                        .filterField()
                    Toggle("Needs You", isOn: $filter.needsYouOnly)
                }
            }
            if !stream.hosts.isEmpty {
                let selectedHost = filter.host.map {
                    Sanitize.line($0).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                } ?? ""
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: Space.xs) {
                        Button("All hosts") {
                            filter.host = nil
                        }
                        .buttonStyle(.plain)
                        .font(.rowDetail)
                        .padding(.horizontal, Space.sm)
                        .padding(.vertical, Space.xxs)
                        .background(
                            selectedHost.isEmpty ? Tone.accent.color.opacity(Fade.wash) : Color.secondary.opacity(Fade.faint),
                            in: Capsule()
                        )
                        .overlay(
                            Capsule().stroke(
                                selectedHost.isEmpty ? Tone.accent.color : Color.secondary.opacity(Fade.border),
                                lineWidth: Stroke.hairline
                            )
                        )
                        .accessibilityAddTraits(selectedHost.isEmpty ? .isSelected : [])

                        ForEach(stream.hosts, id: \.self) { host in
                            let isSelected = selectedHost == host.lowercased()
                            Button {
                                filter.host = isSelected ? nil : host
                            } label: {
                                Safe(host, selectable: false)
                                    .font(.rowDetail)
                            }
                            .buttonStyle(.plain)
                            .padding(.horizontal, Space.sm)
                            .padding(.vertical, Space.xxs)
                            .background(
                                isSelected ? Tone.accent.color.opacity(Fade.wash) : Color.secondary.opacity(Fade.faint),
                                in: Capsule()
                            )
                            .overlay(
                                Capsule().stroke(
                                    isSelected ? Tone.accent.color : Color.secondary.opacity(Fade.border),
                                    lineWidth: Stroke.hairline
                                )
                            )
                            .accessibilityAddTraits(isSelected ? .isSelected : [])
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func needsYouGroup(_ items: [FactoryEventStreamItem]) -> some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack(spacing: Space.sm) {
                StatusBadge("Needs You", symbol: "exclamationmark.octagon.fill", tone: .danger)
                    .font(.sectionTitle)
                Text(items.count, format: .number)
                    .font(.counter)
                    .foregroundStyle(.secondary)
                Spacer()
            }
            ForEach(items) { item in
                let uiTone = item.tone.streamUITone
                eventRow(item, emphasized: true)
                    .padding(Space.sm)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(uiTone.color.opacity(Fade.wash), in: RoundedRectangle(cornerRadius: Radius.card))
                    .overlay(
                        RoundedRectangle(cornerRadius: Radius.card)
                            .stroke(uiTone.color.opacity(Fade.border), lineWidth: Stroke.hairline)
                    )
            }
        }
    }

    @ViewBuilder
    private func timelineGroup(_ items: [FactoryEventStreamItem], showHeader: Bool) -> some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            if showHeader {
                HStack(spacing: Space.sm) {
                    Text("Timeline")
                        .font(.sectionTitle)
                        .foregroundStyle(.secondary)
                    Text(items.count, format: .number)
                        .font(.counter)
                        .foregroundStyle(.secondary)
                    Spacer()
                }
            }
            ForEach(Array(items.enumerated()), id: \.element.id) { idx, item in
                if idx > 0 {
                    Divider()
                }
                eventRow(item, emphasized: false)
                    .padding(.vertical, Space.xxs)
            }
        }
    }

    @ViewBuilder
    private func eventRow(_ item: FactoryEventStreamItem, emphasized: Bool) -> some View {
        let uiTone = item.tone.streamUITone
        RowContainer {
            HStack(spacing: Space.sm) {
                StatusBadge(
                    verbatim: item.toStage.label,
                    symbol: item.toStage.symbol,
                    tone: uiTone
                )
                Safe(item.displayTitle)
                    .font(emphasized ? .rowTitle : .body)
                    .lineLimit(1)
                if item.title != nil, !item.cardID.isEmpty, item.title != item.cardID {
                    Safe(item.cardID)
                        .font(.codeCaption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: Space.sm)
                if let relativeAt = item.relativeAt {
                    Safe(relativeAt)
                        .font(.counter)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            HStack(spacing: Space.sm) {
                Safe(item.transitionLabel)
                    .font(.rowDetail)
                    .foregroundStyle(emphasized ? uiTone.color : Color.secondary)
                if let host = item.host {
                    Label {
                        Safe(host)
                    } icon: {
                        Image(systemName: "desktopcomputer")
                    }
                    .font(.rowDetail)
                    .foregroundStyle(.secondary)
                }
                if let detail = item.detail {
                    Safe(detail)
                        .font(.rowDetail)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
        }
    }
}
