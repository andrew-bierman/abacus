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
        VStack(alignment: .leading, spacing: 4) {
            Label(LocalizedStringKey(notice.headline), systemImage: "info.circle").font(.headline)
            if let d = notice.detail { Safe(d).foregroundStyle(.secondary) }
            if let h = notice.howToConnect { Safe(h).foregroundStyle(.secondary) }
            Button("Finish setup...") { openSetup() }.buttonStyle(.link).accessibilityHint("Opens the setup guide")
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.quaternary, in: RoundedRectangle(cornerRadius: 8))
        .accessibilityElement(children: .combine)
    }
}

struct ErrorBanner: View {
    let error: AbacusError
    var body: some View {
        Label { Text(verbatim: error.userMessage) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange) }
            .padding(8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(.quaternary, in: RoundedRectangle(cornerRadius: 8))
    }
}

/// Common frame for a domain screen: notice, error, loading, content, empty-first-load placeholder.
struct DomainScreen<Value: Sendable, Content: View>: View {
    let loader: Loader<Value>
    let notice: (Value) -> DomainNotice?
    @ViewBuilder var content: (Value) -> Content

    var body: some View {
        VStack(spacing: 8) {
            if let e = loader.error { ErrorBanner(error: e).padding(.horizontal) }
            if let v = loader.value {
                if let n = notice(v) { NoticeView(notice: n).padding(.horizontal) }
                content(v)
            } else if loader.isLoading {
                ProgressView("Loading").frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if loader.error == nil {
                ContentUnavailableView("Nothing loaded yet", systemImage: "arrow.clockwise", description: Text("Press Command-R to refresh."))
            } else {
                Spacer()
            }
        }
        .padding(.top, 8)
        .overlay(alignment: .topTrailing) { if loader.isLoading && loader.value != nil { ProgressView().controlSize(.small).padding(8) } }
    }
}

struct StatusLabel: View {
    let status: TaskStatus
    var body: some View { Label { Text(LocalizedStringKey(status.label)) } icon: { Image(systemName: status.symbol) } }
}

extension TaskStatus {
    var tint: Color {
        switch self {
        case .open: .secondary
        case .inProgress: .blue
        case .blocked: .red
        case .deferred: .gray
        case .closed: .green
        case .unknown: .secondary
        }
    }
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
