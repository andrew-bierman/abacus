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
    public init(_ title: LocalizedStringKey) { self.title = title }

    public var body: some View {
        ProgressView(title).frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// The wait for a screen's first data. Plain "Loading" at first; after `LoadPhase.slowAfter` seconds it says it is
/// still working, what it is waiting for, and offers a retry that gives up on the read in flight. A screen that waits
/// never looks frozen, and never waits without a way out.
public struct LoadingStatus: View {
    let since: Date?
    let waitingFor: LocalizedStringKey
    let retry: () -> Void

    public init(since: Date?, waitingFor: LocalizedStringKey, retry: @escaping () -> Void) {
        self.since = since; self.waitingFor = waitingFor; self.retry = retry
    }

    public var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { ctx in
            switch LoadPhase(since: since, now: ctx.date) {
            case .working:
                ProgressView("Loading").frame(maxWidth: .infinity, maxHeight: .infinity)
            case .slow(let seconds):
                VStack(spacing: Space.md) {
                    ProgressView()
                    Text("Still working... \(String(seconds)) seconds").font(.sectionTitle)
                    Text(waitingFor).hint().multilineTextAlignment(.center)
                    Button("Try again", action: retry)
                }
                .padding(Space.xl)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .accessibilityElement(children: .combine)
            }
        }
    }
}
