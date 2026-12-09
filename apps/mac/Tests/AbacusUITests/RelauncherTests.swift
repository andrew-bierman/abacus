import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct RelauncherTests {
    let url = URL(fileURLWithPath: "/Applications/Abacus.app")

    /// LaunchServices calls the completion on its own queue; the old main-actor closure trapped right there.
    @Test func aCompletionOnABackgroundQueueQuitsOnTheMainActor() async {
        var r: Relauncher?
        let quit: Bool = await withCheckedContinuation { c in
            r = Relauncher(open: { _, done in DispatchQueue.global().async { done(nil) } },
                           terminate: { MainActor.preconditionIsolated(); c.resume(returning: true) })
            r?.relaunch(at: url)
        }
        #expect(quit && r != nil)
    }

    @Test func aFailedLaunchKeepsThisCopyAndAllowsAnotherTry() async {
        var quits = 0
        let box = Box()
        let r = Relauncher(open: { _, done in box.set(done) }, terminate: { quits += 1 })
        r.relaunch(at: url)
        r.relaunch(at: url)   // still starting: ignored
        box.finish(NSError(domain: "x", code: 1))
        await Task { @MainActor in }.value   // the hop was queued first on the serial main actor
        #expect(quits == 0 && box.opened == 1)
        r.relaunch(at: url)
        box.finish(nil)
        await Task { @MainActor in }.value
        #expect(quits == 1 && box.opened == 2)
    }
}

private final class Box: @unchecked Sendable {
    private let lock = NSLock()
    private var done: Relauncher.Done?
    private var count = 0
    var opened: Int { lock.lock(); defer { lock.unlock() }; return count }
    func set(_ d: @escaping Relauncher.Done) { lock.lock(); done = d; count += 1; lock.unlock() }
    /// Completes from a background queue, as LaunchServices does, and returns once the completion has run.
    func finish(_ e: Error?) {
        lock.lock(); let d = done; lock.unlock()
        DispatchQueue.global().sync { d?(e) }
    }
}
