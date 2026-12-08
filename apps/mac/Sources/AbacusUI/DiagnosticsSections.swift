import AbacusKit
import Foundation
import Observation

/// One titled part of Diagnostics. Several engine modules can be one part of the product (the process scan and the live
/// session monitor are both "Agents"), so the screen and the copied report group modules by title, as the engine's
/// own front ends do (`core.Sections`). The JSON report keeps them apart.
public struct DiagnosticsSection: Identifiable, Equatable {
    public var title: String
    public var modules: [Module]
    public var checks: [Check]
    public var id: String { title }

    /// The one status word, only when something is not fine: a failed check is "needs attention"; otherwise a tool that
    /// is not ready names its state. Ok, warned and skipped checks carry their own badge, so the section has no word.
    public var word: String? {
        if checks.contains(where: { if case .fail = $0.status { true } else { false } }) { return "needs attention" }
        for m in modules {
            let s = Sanitize.line(m.detection.state)
            if !s.isEmpty, s != "ready" { return s }
        }
        return nil
    }

    public static func group(_ modules: [Module]) -> [DiagnosticsSection] {
        var out: [DiagnosticsSection] = []
        for m in modules {
            let t = DiagnosticsText.title(m)
            if let i = out.firstIndex(where: { $0.title == t }) {
                out[i].modules.append(m)
                out[i].checks += m.checks ?? []
            } else {
                out.append(DiagnosticsSection(title: t, modules: [m], checks: m.checks ?? []))
            }
        }
        return out
    }
}

/// "Reload background service": the one fix Diagnostics can apply for the Queues service warning. It runs the engine's
/// tool bridge (`abacus tool lambe service install --force`), so the unit is written for the config the engine uses.
/// Never automatic: the screen asks first, with `summary`.
@MainActor @Observable
public final class ServiceReloader {
    public enum State: Equatable { case idle, running, done(String), failed(String) }
    public private(set) var state = State.idle

    nonisolated public static let summary = "Reinstalls the Queues background service: it rewrites the unit that launchd uses to keep the Queues supervisor running, keeping the Queues config the service already runs (Abacus's own when there is none) and refreshing its PATH, and restarts it. Runs in progress keep going; the supervisor restarts."
    nonisolated public static let arguments = ["tool", "lambe", "service", "install", "--force"]

    public init() {}

    /// The Queues service check warns and its fix is to reinstall the unit.
    nonisolated public static func offered(_ modules: [Module]) -> Bool {
        modules.contains { m in
            m.id == "lambe" && (m.checks ?? []).contains { $0.name == "background service" && !$0.status.isOK && ($0.fix ?? "").contains("service install --force") && !($0.fix ?? "").contains("--config") }
        }
    }

    public func run(_ runner: (@Sendable ([String]) async throws -> CommandResult)?) async {
        guard state != .running else { return }
        guard let runner else { state = .failed("This build cannot run it."); return }
        state = .running
        do {
            let r = try await runner(Self.arguments)
            let text = String(decoding: r.stdout, as: UTF8.self) + "\n" + r.stderr
            let last = Sanitize.line(text.split(whereSeparator: \.isNewline).last.map(String.init) ?? "")
            state = r.exitCode == 0 ? .done(last) : .failed(last.isEmpty ? "It exited with status \(r.exitCode)." : last)
        } catch {
            state = .failed(Sanitize.line(String(describing: error)))
        }
    }
}

extension CheckStatus {
    var isOK: Bool { if case .ok = self { true } else { false } }
}
