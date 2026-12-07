import AbacusKit
import SwiftUI

/// Tool text is untrusted: every string passes through `Sanitize` and is shown verbatim (no markdown,
/// no links, no attributed text).
struct Safe: View {
    let text: String
    var multiline = false
    init(_ text: String?, multiline: Bool = false) {
        self.text = Sanitize.text(text ?? "", multiline: multiline)
        self.multiline = multiline
    }
    var body: some View { Text(verbatim: text).textSelection(.enabled) }
}

/// Shown above a domain's content when it is not plainly connected.
struct NoticeView: View {
    let notice: DomainNotice
    @Environment(\.openSetup) private var openSetup
    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            Label(LocalizedStringKey(notice.headline), systemImage: "info.circle").font(.sectionTitle)
            if let d = notice.detail { Safe(d).foregroundStyle(.secondary) }
            if let h = notice.howToConnect { Safe(h).foregroundStyle(.secondary) }
            Button("Finish setup...") { openSetup() }.buttonStyle(.link).accessibilityHint("Opens the setup guide")
        }
        .panel()
        .accessibilityElement(children: .combine)
    }
}

struct ErrorBanner: View {
    let error: AbacusError
    var body: some View {
        Label { Text(verbatim: error.userMessage) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
            .panel()
    }
}

/// Common frame for a domain screen: notice, error, loading, content, empty-first-load placeholder.
struct DomainScreen<Value: Sendable, Content: View>: View {
    let loader: Loader<Value>
    let notice: (Value) -> DomainNotice?
    @ViewBuilder var content: (Value) -> Content

    var body: some View {
        VStack(spacing: Space.sm) {
            if let e = loader.error { ErrorBanner(error: e).screenInset() }
            if let v = loader.value {
                if let n = notice(v) { NoticeView(notice: n).screenInset() }
                content(v)
            } else if loader.isLoading {
                LoadingState("Loading")
            } else if loader.error == nil {
                EmptyState("Nothing loaded yet", symbol: "arrow.clockwise", detail: "Press Command-R to refresh.")
            } else {
                Spacer()
            }
        }
        .padding(.top, Space.sm)
        .overlay(alignment: .topTrailing) { if loader.isLoading && loader.value != nil { ProgressView().controlSize(.small).padding(Space.sm) } }
    }
}

struct StatusLabel: View {
    let status: TaskStatus
    var body: some View { StatusBadge(LocalizedStringKey(status.label), symbol: status.symbol, tone: status.tone) }
}

extension TaskStatus {
    /// Until the graph and tree views move to `tone`.
    var tint: Color { tone.color }
}

func notice(_ r: some DomainHeaderLike) -> DomainNotice? {
    DomainNotice(state: r.state, reason: r.reason, howToConnect: r.howToConnect, setup: r.setup)
}

protocol DomainHeaderLike {
    var state: DomainState { get }
    var reason: String? { get }
    var howToConnect: String? { get }
    var setup: SetupGuide? { get }
}
extension BoardReport: DomainHeaderLike {}
extension LeasesReport: DomainHeaderLike {}
extension QueuesReport: DomainHeaderLike {}
extension AgentsReport: DomainHeaderLike {}
extension TaskListReport: DomainHeaderLike {}
extension TaskTreeReport: DomainHeaderLike {}
extension KanbanReport: DomainHeaderLike {}
extension GraphReport: DomainHeaderLike {}
extension TasksReport: DomainHeaderLike {}
