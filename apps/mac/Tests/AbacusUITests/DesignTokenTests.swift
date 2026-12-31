import SwiftUI
import Testing
@testable import AbacusKit
@testable import AbacusUI

struct DesignTokenTests {
    @Test func spacingIsAFourPointGrid() {
        let steps = [Space.xs, Space.sm, Space.md, Space.lg, Space.xl, Space.xxl]
        for s in steps { #expect(s.truncatingRemainder(dividingBy: 4) == 0, "\(s) is off the 4 pt grid") }
        #expect(steps == steps.sorted() && Space.xxs < Space.xs)
    }

    @Test func radiiNestOutward() {
        #expect(Radius.sm < Radius.card && Radius.card < Radius.panel)
    }

    @Test func everyStatusHasATone() {
        #expect(TaskStatus.blocked.tone == .danger && TaskStatus.closed.tone == .success && TaskStatus.open.tone == .neutral)
        #expect(CheckStatus.warn.tone == .warning && CheckStatus.fail.tone == .danger)
        #expect(HealthLevel.attention.tone == .warning && HealthLevel.preparing.tone == .neutral)
        #expect(Onboarding.Status.unavailable.tone == .warning)
    }

    @Test func usageToneGrowsWithUse() {
        #expect(Tone.usage(nil) == .neutral && Tone.usage(10) == .success && Tone.usage(60) == .warning && Tone.usage(85) == .danger)
    }

    @Test func windowMinimumFitsOnePaneAndTwoPanesStartWhereTheyFit() {
        // A narrow window holds the sidebar or the inspector beside the content, never both.
        #expect(Layout.windowMinWidth <= 700)
        #expect(Layout.windowMinWidth >= Layout.sidebar.ideal + Layout.contentMinWidth)
        #expect(Layout.windowMinWidth >= Layout.inspector.ideal + TaskColumns.core + TaskColumns.slack)
        #expect(Layout.twoPaneMinWidth == Layout.sidebar.ideal + Layout.inspector.ideal + Layout.contentMinWidth)
        #expect(Layout.sheetMinWidth < Layout.windowMinWidth && Layout.settingsWidth < Layout.windowMinWidth)
    }

    @Test func glassAndCompactProbeCardTokensStayWithinBounds() {
        #expect(Fade.glassTint > 0 && Fade.glassTint < Fade.border)
        #expect(Fade.rimHighlight > Fade.faint && Fade.rimHighlight <= Fade.border)
        // Must fit compact iPhone widths without horizontal overflow while expanding on iPad/Mac.
        #expect(Layout.probeCard.min <= 320 && Layout.probeCard.min < Layout.probeCard.max)
    }
}
