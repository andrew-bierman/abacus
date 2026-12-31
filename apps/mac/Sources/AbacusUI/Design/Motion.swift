import SwiftUI

/// Animation durations and the one rule that goes with them: with Reduce Motion on, state changes are instant.
public enum Motion {
    public static let quick: Animation = .easeInOut(duration: 0.15)
    public static let standard: Animation = .easeInOut(duration: 0.25)
    /// Long enough for a side pane to have slid away.
    public static let paneClose: Duration = .milliseconds(450)
}

private struct MotionModifier<V: Equatable>: ViewModifier {
    let animation: Animation
    let value: V
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    func body(content: Content) -> some View {
        content.animation(reduceMotion ? nil : animation, value: value)
    }
}

public extension View {
    /// `.animation(_:value:)` that honors Reduce Motion.
    func motion<V: Equatable>(_ animation: Animation = Motion.quick, value: V) -> some View {
        modifier(MotionModifier(animation: animation, value: value))
    }
}
