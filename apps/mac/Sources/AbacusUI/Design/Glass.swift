import SwiftUI

/// Visual depth tier for Liquid Glass and frosted material surfaces.
public enum GlassProminence: Sendable {
    case subtle
    case regular
    case prominent
}

/// Groups interactive Liquid Glass controls so adjacent pills and cards morph smoothly on macOS 26 / iOS 26,
/// while passing content straight through on macOS 15 / iOS 18.
public struct AbacusGlassContainer<Content: View>: View {
    private let spacing: CGFloat
    @ViewBuilder private let content: () -> Content

    public init(spacing: CGFloat = Space.sm, @ViewBuilder content: @escaping () -> Content) {
        self.spacing = spacing
        self.content = content
    }

    public var body: some View {
        #if compiler(>=6.2)
        if #available(macOS 26, iOS 26, *) {
            GlassEffectContainer(spacing: spacing) {
                content()
            }
        } else {
            content()
        }
        #else
        content()
        #endif
    }
}

private struct LiquidGlassModifier<S: InsettableShape>: ViewModifier {
    let shape: S
    let tone: Tone?
    let interactive: Bool
    let prominence: GlassProminence

    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast

    func body(content: Content) -> some View {
        if reduceTransparency {
            opaqueFallback(content)
        } else {
            #if compiler(>=6.2)
            if #available(macOS 26, iOS 26, *) {
                let base: Glass = .regular
                let toned = tone.map { base.tint($0.color.opacity(Fade.glassTint)) } ?? base
                let styled = interactive ? toned.interactive() : toned
                content.glassEffect(styled, in: shape)
            } else {
                frostedFallback(content)
            }
            #else
            frostedFallback(content)
            #endif
        }
    }

    private func frostedFallback(_ content: Content) -> some View {
        let material: AnyShapeStyle = switch prominence {
        case .subtle: AnyShapeStyle(.ultraThinMaterial)
        case .regular: AnyShapeStyle(.thinMaterial)
        case .prominent: AnyShapeStyle(.regularMaterial)
        }
        let rimOpacity = colorSchemeContrast == .increased ? Fade.border : Fade.rimHighlight
        let rimColor: Color = tone?.color.opacity(Fade.border) ?? Color.secondary.opacity(rimOpacity)

        return content
            .background {
                ZStack {
                    shape.fill(material)
                    if let tone {
                        shape.fill(tone.color.opacity(Fade.glassTint))
                    }
                }
            }
            .overlay {
                shape.strokeBorder(rimColor, lineWidth: Stroke.hairline)
            }
    }

    private func opaqueFallback(_ content: Content) -> some View {
        let fill: AnyShapeStyle = if let tone {
            AnyShapeStyle(tone.color.opacity(Fade.wash))
        } else {
            prominence == .subtle ? AnyShapeStyle(.quaternary) : AnyShapeStyle(.background)
        }
        let borderColor: Color = tone?.color.opacity(Fade.border) ?? Color.secondary.opacity(Fade.border)

        return content
            .background(fill, in: shape)
            .overlay {
                shape.strokeBorder(borderColor, lineWidth: Stroke.hairline)
            }
    }
}

public extension View {
    /// Applies Apple Liquid Glass on macOS 26 / iOS 26, a token-backed frosted material with specular rim
    /// on macOS 15 / iOS 18, and a high-contrast opaque surface when Reduce Transparency is enabled.
    func liquidGlass<S: InsettableShape>(
        in shape: S,
        tone: Tone? = nil,
        interactive: Bool = false,
        prominence: GlassProminence = .regular
    ) -> some View {
        modifier(LiquidGlassModifier(shape: shape, tone: tone, interactive: interactive, prominence: prominence))
    }

    /// Rounded-card Liquid Glass surface matching `Radius.card`.
    func liquidGlassCard(
        tone: Tone? = nil,
        interactive: Bool = false,
        prominence: GlassProminence = .regular
    ) -> some View {
        liquidGlass(
            in: RoundedRectangle(cornerRadius: Radius.card, style: .continuous),
            tone: tone,
            interactive: interactive,
            prominence: prominence
        )
    }

    /// Capsule Liquid Glass surface for interactive filter chips and status pills.
    func liquidGlassCapsule(
        tone: Tone? = nil,
        interactive: Bool = false,
        prominence: GlassProminence = .subtle
    ) -> some View {
        liquidGlass(
            in: Capsule(style: .continuous),
            tone: tone,
            interactive: interactive,
            prominence: prominence
        )
    }
}
