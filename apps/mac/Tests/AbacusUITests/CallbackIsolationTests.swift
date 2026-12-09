import Foundation
import Testing

/// A closure written inside a `@MainActor` type is main-actor isolated, and Swift 6 traps when one is entered off the main
/// thread (the 0.21.0 relaunch crash: LaunchServices called its completion on its own queue). Code that hands a callback to an
/// API that runs it on another thread lives in a file with no `@MainActor` type, or is `@Sendable` and hops explicitly.
@Suite struct CallbackIsolationTests {
    /// Calls that run their closure on a queue or thread of their own.
    static let offThreadCalls = ["openApplication(", "terminationHandler", "readabilityHandler", "writeabilityHandler", "setEventHandler(",
                                 "URLSession", "DispatchQueue.global", "queue: nil", "Thread.detachNewThread"]
    /// Files that make such a call on purpose: their closures are `@Sendable` and reviewed.
    static let reviewed: Set<String> = ["Relauncher.swift"]

    @Test func noMainActorFileHandsACallbackToAnOffThreadAPI() throws {
        let sources = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Sources")
        var scanned = 0, offenders: [String] = []
        for dir in ["AbacusUI", "AbacusMac"] {
            let files = try FileManager.default.contentsOfDirectory(at: sources.appendingPathComponent(dir), includingPropertiesForKeys: nil)
            for f in files where f.pathExtension == "swift" && !Self.reviewed.contains(f.lastPathComponent) {
                let text = try String(contentsOf: f, encoding: .utf8)
                scanned += 1
                guard text.contains("@MainActor") else { continue }
                for call in Self.offThreadCalls where text.contains(call) { offenders.append("\(f.lastPathComponent): \(call)") }
            }
        }
        #expect(scanned > 10, "found no sources to scan")
        #expect(offenders.isEmpty, "move these into a non-@MainActor file or a @Sendable closure that hops: \(offenders)")
    }
}
