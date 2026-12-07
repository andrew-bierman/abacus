import SwiftUI

/// Empty, first-load and loading states, so every screen says "nothing here" and "working" the same way.
public struct EmptyState: View {
    let title: LocalizedStringKey
    let symbol: String
    let detail: LocalizedStringKey?

    public init(_ title: LocalizedStringKey, symbol: String, detail: LocalizedStringKey? = nil) {
        self.title = title; self.symbol = symbol; self.detail = detail
    }

    public var body: some View {
        ContentUnavailableView {
            Label(title, systemImage: symbol)
        } description: {
            if let detail { Text(detail) }
        }
    }
}

/// A spinner with a caption, centered in the space it is given.
public struct LoadingState: View {
    let title: LocalizedStringKey
    public init(_ title: LocalizedStringKey = "Loading") { self.title = title }

    public var body: some View {
        ProgressView(title).frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
