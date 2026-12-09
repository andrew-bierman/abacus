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
    /// Asks again (offered for an answer that could not be read, where a second try often works).
    var retry: (() -> Void)?
    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            Label { Text(verbatim: error.userMessage) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
            if let retry, error.isUnreadable { Button("Try again") { retry() }.buttonStyle(.link) }
        }
        .panel()
    }
}

/// Common frame for a domain screen: notice, error, loading, content, empty-first-load placeholder.
struct DomainScreen<Value: Sendable, Content: View>: View {
    let loader: Loader<Value>
    /// What a slow first read is waiting for, said in the "still working" state.
    var waitingFor: LocalizedStringKey = "Waiting for the answer from the engine."
    let notice: (Value) -> DomainNotice?
    /// How far a read of many projects has got, when what is shown is only what was read so far.
    var progress: (Value) -> ReadingProgress? = { _ in nil }
    @ViewBuilder var content: (Value) -> Content

    var body: some View {
        VStack(spacing: Space.sm) {
            if let e = loader.error { ErrorBanner(error: e, retry: { Task { await loader.restart() } }).screenInset() }
            if let v = loader.value {
                if let n = notice(v) { NoticeView(notice: n).screenInset() }
                content(v)
            } else if loader.isLoading || (loader.refreshedAt == nil && loader.error == nil) { // before its first read starts it is waiting too
                LoadingStatus(since: loader.loadingSince, waitingFor: waitingFor) { Task { await loader.restart() } }
            } else if loader.error == nil {
                EmptyState("Nothing loaded yet", symbol: "arrow.clockwise", detail: "Press Command-R to refresh.")
            } else {
                Spacer()
            }
        }
        .padding(.top, Space.sm)
        .overlay(alignment: .topTrailing) {
            if loader.isLoading && loader.value != nil {
                HStack(spacing: Space.sm) {
                    if let p = loader.value.flatMap(progress), p.total > 0 {
                        Text("Reading \(p.done) of \(p.total) projects").hint().monospacedDigit()
                        ProgressView(value: Double(min(p.done, p.total)), total: Double(p.total)).progressViewStyle(.linear).frame(width: Layout.readProgressWidth)
                    } else {
                        if loader.isPartial { Text("Still reading. Showing what has been read so far.").hint() }
                        ProgressView().controlSize(.small)
                    }
                }
                .padding(Space.sm)
            }
        }
    }
}

struct StatusLabel: View {
    let status: TaskStatus
    var body: some View { StatusBadge(LocalizedStringKey(status.label), symbol: status.symbol, tone: status.tone) }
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
