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
        content
            .padding(padding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(fill, in: RoundedRectangle(cornerRadius: radius))
    }

    private var padding: CGFloat {
        switch style {
        case .neutral, .danger, .column: Space.md
        case .code, .card: Space.sm
        }
    }
    private var radius: CGFloat {
        switch style {
        case .code: Radius.sm
        case .neutral, .danger, .card: Radius.card
        case .column: Radius.panel
        }
    }
    private var fill: AnyShapeStyle {
        switch style {
        case .neutral, .code: AnyShapeStyle(.quaternary)
        case .danger: AnyShapeStyle(Tone.danger.color.opacity(Fade.wash))
        case .card: AnyShapeStyle(.background)
        case .column: AnyShapeStyle(highlighted ? Tone.accent.color.opacity(Fade.wash) : Color.secondary.opacity(Fade.faint))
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
            RoundedRectangle(cornerRadius: Radius.card)
                .stroke(selected ? Tone.accent.color : Color.secondary.opacity(Fade.border),
                        lineWidth: selected ? Stroke.emphasis : Stroke.hairline)
        )
    }
}
