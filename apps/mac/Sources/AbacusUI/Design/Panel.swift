import SwiftUI

/// What a panel is for. It picks the fill and the padding; the radius comes from `Radius`.
public enum PanelStyle: Sendable {
    /// A quiet notice or banner.
    case neutral
    /// A warning that must not be missed.
    case danger
    /// Verbatim text the user may copy (a command, a request).
    case code
    /// A card that sits on a column or a canvas.
    case card
    /// A container for cards (a kanban column).
    case column
}

private struct PanelModifier: ViewModifier {
    let style: PanelStyle
    let highlighted: Bool

    func body(content: Content) -> some View {
        let padded = content
            .padding(padding)
            .frame(maxWidth: .infinity, alignment: .leading)

        switch style {
        case .card:
            padded.liquidGlassCard(prominence: .regular)
        case .column:
            padded.liquidGlass(
                in: RoundedRectangle(cornerRadius: Radius.panel, style: .continuous),
                tone: highlighted ? .accent : nil,
                prominence: .subtle
            )
        case .danger:
            padded.liquidGlassCard(tone: .danger, prominence: .subtle)
        case .neutral:
            padded.background(.quaternary, in: RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
        case .code:
            padded.background(.quaternary, in: RoundedRectangle(cornerRadius: Radius.sm, style: .continuous))
        }
    }

    private var padding: CGFloat {
        switch style {
        case .neutral, .danger, .column: Space.md
        case .code, .card: Space.sm
        }
    }
}

public extension View {
    /// The one card/notice/banner surface. `highlighted` is a drop target (columns only).
    func panel(_ style: PanelStyle = .neutral, highlighted: Bool = false) -> some View {
        modifier(PanelModifier(style: style, highlighted: highlighted))
    }

    /// A card's outline: a hairline, or the emphasis line when `selected`.
    func cardOutline(selected: Bool) -> some View {
        overlay(
            RoundedRectangle(cornerRadius: Radius.card, style: .continuous)
                .stroke(selected ? Tone.accent.color : Color.secondary.opacity(Fade.border),
                        lineWidth: selected ? Stroke.emphasis : Stroke.hairline)
        )
    }
}

/// Every `GroupBox` in the app: the title sits above the box like a section header, and the content has the same padding,
/// fill and radius as a neutral notice. The system style insets the content by a few points only, which left text almost
/// touching the card's edge beside a notice.
public struct PanelGroupBoxStyle: GroupBoxStyle {
    public init() {}
    public func makeBody(configuration: Configuration) -> some View {
        VStack(alignment: .leading, spacing: Space.sm) {
            configuration.label.font(.sectionTitle).accessibilityAddTraits(.isHeader)
            configuration.content
                .padding(Space.md)
                .frame(maxWidth: .infinity, alignment: .leading)
                .liquidGlassCard(prominence: .subtle)
        }
    }
}
