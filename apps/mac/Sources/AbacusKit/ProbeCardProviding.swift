import Foundation

/// Capability protocol for backends that serve live `abacus.card.v1` probe cards
/// (such as `DemoBackend` in Demo Mode and sandboxed remote-probe backends).
public protocol ProbeCardProviding: Sendable {
    func probeCards() async -> [ProbeCardPayload]
}

extension DemoBackend: ProbeCardProviding {}

extension SandboxFleetBackend: ProbeCardProviding {
    public func probeCards() async -> [ProbeCardPayload] {
        await probeCards(force: false)
    }
}
