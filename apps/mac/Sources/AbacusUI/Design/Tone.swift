import AbacusKit
import SwiftUI

/// The meaning of a color. Views ask for a tone; this is the one place that says which color a tone is. The
/// colors are the system's semantic colors, so light, dark and Increase Contrast adapt without an override.
/// Color is never the only signal: a tone always travels with a symbol or a word.
public enum Tone: Sendable, Equatable {
    case neutral, accent, success, warning, danger, demo

    public var color: Color {
        switch self {
        case .neutral: .secondary
        case .accent: .accentColor
        case .success: .green
        case .warning: .orange
        case .danger: .red
        case .demo: .purple
        }
    }

    /// For a gauge that fills as a limit is used up.
    public static func usage(_ pct: Double?) -> Tone {
        guard let pct else { return .neutral }
        return pct >= 85 ? .danger : (pct >= 60 ? .warning : .success)
    }
}

extension TaskStatus {
    var tone: Tone {
        switch self {
        case .open, .deferred, .unknown: .neutral
        case .inProgress: .accent
        case .blocked: .danger
        case .closed: .success
        }
    }
}

extension CheckStatus {
    var tone: Tone {
        switch self {
        case .ok: .success
        case .warn: .warning
        case .fail: .danger
        default: .neutral
        }
    }
}

extension HealthLevel {
    var tone: Tone {
        switch self {
        case .ok: .success
        case .attention: .warning
        case .blocked: .danger
        case .preparing, .setup: .neutral
        }
    }
}

extension Onboarding.Status {
    var tone: Tone {
        switch self {
        case .done: .success
        case .todo: .accent
        case .optional: .neutral
        case .unavailable: .warning
        }
    }
}

public extension ShapeStyle where Self == Color {
    /// The `.tint`-style shorthand for a tone: `.foregroundStyle(.tone(.danger))`.
    static func tone(_ t: Tone) -> Color { t.color }
}
