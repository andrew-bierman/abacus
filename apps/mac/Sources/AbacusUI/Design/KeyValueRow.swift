import AbacusKit
import SwiftUI

/// A label and a value, aligned the way a Form aligns them. Tool text is passed through `Safe`.
public struct KeyValueRow: View {
    let key: LocalizedStringKey
    let value: String?
    var mono = false

    public init(_ key: LocalizedStringKey, _ value: String?, mono: Bool = false) {
        self.key = key; self.value = value; self.mono = mono
    }

    public var body: some View {
        LabeledContent(key) {
            Safe(value).font(mono ? .code : .body)
        }
    }
}

/// A list row with a title and lines under it. One spacing and one alignment for every list in the app.
public struct RowContainer<Content: View>: View {
    @ViewBuilder let content: Content
    public init(@ViewBuilder _ content: () -> Content) { self.content = content() }

    public var body: some View {
        VStack(alignment: .leading, spacing: Space.xxs) { content }
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

public extension View {
    /// Secondary text under a row title.
    func rowDetail() -> some View { font(.rowDetail).foregroundStyle(.secondary) }

    /// Secondary footnote text: hints under a field, counts under a table.
    func hint() -> some View { font(.footer).foregroundStyle(.secondary) }

    /// The inset and height of a bar at the foot of a screen. The sidebar's footer and the detail's status bar
    /// both use it, so they share one height and one inset.
    func barInsets() -> some View {
        padding(.horizontal, Space.md)
            .padding(.vertical, Space.xs)
            .frame(maxWidth: .infinity, minHeight: RowMetrics.barMinHeight, alignment: .leading)
    }

    /// The strip at the foot of a screen: counts, live state, hints.
    func footerBar() -> some View { barInsets().background(.bar) }

    /// The horizontal inset of content that sits above or beside a table or list.
    func screenInset() -> some View { padding(.horizontal, Space.lg) }

    /// A text field in a toolbar or header row.
    func filterField() -> some View { textFieldStyle(.roundedBorder).frame(minWidth: Layout.fieldMinWidth, idealWidth: Layout.fieldWidth, maxWidth: Layout.fieldMaxWidth) }
}
