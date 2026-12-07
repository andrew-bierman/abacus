import SwiftUI

/// Semantic text styles. They are built on Dynamic Type text styles, never on fixed point sizes, so they follow
/// the user's text size. Name the role, not the size.
public extension Font {
    /// The first-run headline.
    static let hero: Font = .largeTitle.bold()
    /// A number on a stat tile.
    static let metric: Font = .title.weight(.semibold)
    /// The first line of a card or inspector.
    static let cardTitle: Font = .title3.weight(.semibold)
    /// A section or group title inside a screen.
    static let sectionTitle: Font = .headline
    /// The title line of a row that has a second line.
    static let rowTitle: Font = .subheadline.weight(.medium)
    /// Second and third lines of a row.
    static let rowDetail: Font = .caption
    /// Counts and hints at the foot of a screen.
    static let footer: Font = .footnote
    /// An id or a command inline with other text.
    static let code: Font = .callout.monospaced()
    static let codeCaption: Font = .caption.monospaced()
    static let codeBlock: Font = .body.monospaced()
    static let codeFooter: Font = .footnote.monospaced()
    /// A timer or any number that changes in place.
    static let counter: Font = .footnote.monospacedDigit()
    /// Text drawn on the graph canvas.
    static let canvasTitle: Font = .callout.weight(.medium)
    static let canvasDetail: Font = .caption2
}
