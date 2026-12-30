import SwiftUI

/// A symbol and a word in a tone: the one way a state is shown. The word is always there, so color is not
/// the only signal.
public struct StatusBadge: View {
    let title: Text
    let symbol: String
    let tone: Tone

    public init(_ title: LocalizedStringKey, symbol: String, tone: Tone = .neutral) {
        self.title = Text(title); self.symbol = symbol; self.tone = tone
    }

    public init(verbatim title: String, symbol: String, tone: Tone = .neutral) {
        self.title = Text(verbatim: title); self.symbol = symbol; self.tone = tone
    }

    public var body: some View {
        Label { title } icon: { Image(systemName: symbol).foregroundStyle(tone.color) }
    }
}

/// A small tinted Liquid Glass capsule for a note beside a title ("out of date").
public struct Pill: View {
    let title: Text
    let tone: Tone

    public init(_ title: LocalizedStringKey, tone: Tone = .neutral) {
        self.title = Text(title); self.tone = tone
    }

    public init(verbatim title: String, tone: Tone = .neutral) {
        self.title = Text(verbatim: title); self.tone = tone
    }

    public var body: some View {
        title
            .font(.rowDetail)
            .foregroundStyle(.primary) // not the tone: coloured text on a fill of the same colour is hard to read in either appearance
            .padding(.horizontal, Space.sm).padding(.vertical, Space.xxs)
            .liquidGlassCapsule(tone: tone, prominence: .subtle)
    }
}
