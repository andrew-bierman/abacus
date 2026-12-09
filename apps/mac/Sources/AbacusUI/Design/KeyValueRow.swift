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

    /// A pinned row at the foot of the sidebar. It lines up with the list's rows above it: the same icon column and the same
    /// selection pill, so no row sits flush against the sidebar's edge. The sidebar's own material shows through.
    func sidebarFooterRow(selected: Bool = false) -> some View {
        padding(.horizontal, Space.md)
            .padding(.vertical, Space.xs)
            .frame(maxWidth: .infinity, minHeight: RowMetrics.barMinHeight, alignment: .leading)
            .background(selected ? AnyShapeStyle(.selection) : AnyShapeStyle(.clear), in: RoundedRectangle(cornerRadius: Radius.card))
            .contentShape(RoundedRectangle(cornerRadius: Radius.card))
            .padding(.horizontal, Space.sm)
    }

    /// The strip at the foot of a screen: counts, live state, hints.
    func footerBar() -> some View { barInsets().background(.bar) }

    /// The strip at the foot of the window (the status bar). It stands `Space.sm` off the window's bottom edge, like the sidebar's
    /// footer rows beside it, so both read as one line and neither touches the rounded corner.
    func windowFooterBar() -> some View { barInsets().padding(.bottom, Space.sm).background(.bar) }

    /// The horizontal inset of content that sits above or beside a table or list.
    func screenInset() -> some View { padding(.horizontal, Space.lg) }

    /// A row of controls at the top of a screen, under the toolbar (a field and its button): the screen inset, and `Space.sm` of air above.
    func headerRow() -> some View { screenInset().padding(.top, Space.sm) }

    /// A text field in a toolbar or header row.
    func filterField() -> some View { textFieldStyle(.roundedBorder).frame(minWidth: Layout.fieldMinWidth, idealWidth: Layout.fieldWidth, maxWidth: Layout.fieldMaxWidth) }
}
