#if canImport(AppKit)
import AppKit
#endif
import Foundation

/// Starts a fresh copy of the app, then quits this one once the new copy is up. LaunchServices reports the launch on its own
/// queue, so the completion is `@Sendable` (never main-actor isolated: Swift 6 traps a main-actor closure that is entered
/// off the main thread) and hops to the main actor before it touches anything.
@MainActor
public final class Relauncher {
    public typealias Done = @Sendable (Error?) -> Void
    public typealias Opener = @Sendable (URL, @escaping Done) -> Void

    private let open: Opener
    private let terminate: @MainActor () -> Void
    private var launching = false

    public init(open: @escaping Opener = Relauncher.workspaceOpener, terminate: @escaping @MainActor () -> Void = Relauncher.defaultTerminate) {
        self.open = open
        self.terminate = terminate
    }

    /// A second call while the first copy is still starting does nothing (it would start a third copy).
    public func relaunch(at url: URL) {
        guard !launching else { return }
        launching = true
        open(url) { [weak self] error in
            Task { @MainActor in self?.opened(error) }
        }
    }

    private func opened(_ error: Error?) {
        launching = false
        if error == nil { terminate() } // quit only after the new copy exists; on a failure this copy stays and keeps its Relaunch button
    }

    public static let defaultTerminate: @MainActor () -> Void = {
        #if canImport(AppKit)
        NSApp.terminate(nil)
        #endif
    }

    /// The real opener. It and its completion are not isolated to any actor.
    public static let workspaceOpener: Opener = { url, done in
        #if canImport(AppKit)
        let c = NSWorkspace.OpenConfiguration()
        c.createsNewApplicationInstance = true
        NSWorkspace.shared.openApplication(at: url, configuration: c) { _, error in done(error) }
        #else
        done(NSError(
            domain: "local.abacus.relauncher",
            code: 1,
            userInfo: [NSLocalizedDescriptionKey: "App relaunch is unavailable on this platform."]
        ))
        #endif
    }
}
