import SwiftUI

// The design tokens: every number a view needs lives here, once. Views never write a raw spacing, radius,
// stroke, opacity or size; `scripts/check-design-tokens.sh` fails the build when one slips in.

/// A 4 pt grid. Pick the step by the relationship, not by the pixels: `xs` inside a row, `sm` between related
/// controls, `md` inside a card, `lg` the screen inset, `xl` between sections.
public enum Space {
    /// Nothing: bars that abut their content.
    public static let none: CGFloat = 0
    public static let xxs: CGFloat = 2
    public static let xs: CGFloat = 4
    public static let sm: CGFloat = 8
    public static let md: CGFloat = 12
    public static let lg: CGFloat = 16
    public static let xl: CGFloat = 24
    public static let xxl: CGFloat = 32
}

/// Corner radii. A card sits inside a panel, so the panel's radius is the larger one.
public enum Radius {
    /// Inline code blocks and chips.
    public static let sm: CGFloat = 6
    /// Cards, notices, banners, graph nodes.
    public static let card: CGFloat = 8
    /// Containers that hold cards (kanban columns).
    public static let panel: CGFloat = 12
}

/// Line widths.
public enum Stroke {
    public static let hairline: CGFloat = 1
    /// Selection and emphasis.
    public static let emphasis: CGFloat = 2
    /// Dash pattern for a link that is implied, not drawn by the tracker.
    public static let dash: [CGFloat] = [4, 3]
}

/// Opacities for tints and washes. Colors themselves come from `Tone`.
public enum Fade {
    /// A status tint behind content.
    public static let wash: Double = 0.12
    /// The weaker wash under a column or an idle surface.
    public static let faint: Double = 0.08
    /// A hairline border.
    public static let border: Double = 0.25
    /// An unselected marker.
    public static let quiet: Double = 0.5
    /// Content that may be out of date.
    public static let stale: Double = 0.55
    /// Subtle semantic tint layered onto Liquid Glass and frosted surfaces.
    public static let glassTint: Double = 0.14
    /// Specular rim hairline on translucent glass fallback surfaces.
    public static let rimHighlight: Double = 0.22
}

/// Sizes of symbols and fixed-width icon slots.
public enum IconSize {
    /// The slot an icon sits in at the head of a row, so titles line up down a column.
    public static let slot: CGFloat = 20
    /// The marked/unmarked column of a table.
    public static let tableMark: CGFloat = 24
}

/// Heights and widths shared by rows and bars.
public enum RowMetrics {
    /// The strip at the foot of the sidebar and of the detail pane share one height.
    public static let barMinHeight: CGFloat = 28
    /// A gauge or bar drawn inside a table cell.
    public static let cellGauge: CGFloat = 90
    /// A sparkline.
    public static let sparkline: CGFloat = 44
    /// One bar of a horizontal bar chart, with the gap that follows it.
    public static let chartBar: CGFloat = 26
    public static let chartPadding: CGFloat = 20
}

/// Window, column and control widths. One place, so the screens agree on their minimums.
public enum Layout {
    public static let windowMinWidth: CGFloat = 700
    public static let windowMinHeight: CGFloat = 600
    public static let windowDefaultWidth: CGFloat = 1300
    public static let windowDefaultHeight: CGFloat = 720
    public static let sidebar: (min: CGFloat, ideal: CGFloat, max: CGFloat) = (200, 220, 260)
    /// Task and agent details use the same inspector width.
    public static let inspector: (min: CGFloat, ideal: CGFloat, max: CGFloat) = (280, 320, 520)
    /// The least a screen needs between the panes to show its content whole.
    public static let contentMinWidth: CGFloat = 420
    /// Below this window width there is no room for the sidebar and the inspector at once: the inspector starts closed, and
    /// opening it puts the sidebar away.
    public static let twoPaneMinWidth: CGFloat = sidebar.ideal + inspector.ideal + contentMinWidth
    /// Filter and id fields in a toolbar or header row.
    public static let fieldWidth: CGFloat = 180
    /// A toolbar field shrinks to this before a button is pushed out of the toolbar, and grows no wider than the max.
    public static let fieldMinWidth: CGFloat = 110
    public static let fieldMaxWidth: CGFloat = 260
    /// Text that has to be read (onboarding) stops growing here.
    public static let readableWidth: CGFloat = 640
    public static let settingsWidth: CGFloat = 520
    public static let sheetMinWidth: CGFloat = 540
    public static let sheetIdealWidth: CGFloat = 600
    public static let sheetMinHeight: CGFloat = 340
    /// A gauge card in the rate-limit strip.
    public static let gaugeCard: CGFloat = 190
    /// The determinate bar beside "Reading N of M projects".
    public static let readProgressWidth: CGFloat = 120
    /// A tree row indents by one `Space.lg` per level, up to this many.
    public static let treeDepthMax = 8
    /// Kanban column bounds.
    public static let kanbanColumn: (min: CGFloat, max: CGFloat) = (190, 320)
    /// Adaptive `abacus.card.v1` deck column bounds (fits compact iPhone widths without overflow).
    public static let probeCard: (min: CGFloat, max: CGFloat) = (300, 560)
}

/// Table column bounds, so the same kind of column has the same width in every table.
public enum Column {
    public struct Bounds: Sendable { public let min: CGFloat; public let ideal: CGFloat }
    public static let id = Bounds(min: 92, ideal: 100)
    public static let title = Bounds(min: 160, ideal: 320)
    public static let state = Bounds(min: 100, ideal: 116)
    public static let short = Bounds(min: 44, ideal: 56)
    /// A short column whose header is clickable: room for the word and the sort arrow.
    public static let sortable = Bounds(min: 70, ideal: 80)
    public static let person = Bounds(min: 60, ideal: 90)
    public static let age = Bounds(min: 70, ideal: 90)
    public static let name = Bounds(min: 70, ideal: 100)
    /// An agent's harness ("claude-code" is the longest of the usual ones).
    public static let agent = Bounds(min: 96, ideal: 110)
    public static let branch = Bounds(min: 70, ideal: 120)
    public static let wide = Bounds(min: 90, ideal: 180)
}

/// The width a table needs before an optional column earns its place. Below it the column is left out (the inspector shows
/// the same value), so no column is ever cut off at the window's minimum width with the inspector open.
public enum ColumnFit {
    /// What one cell adds to its column's minimum (the table's own padding).
    public static let cellPadding: CGFloat = 17
    /// Room kept free for a table's scroller and edge.
    public static let slack: CGFloat = 24

    /// What a column of these bounds needs at its minimum, padding included.
    public static func need(_ b: Column.Bounds) -> CGFloat { b.min + cellPadding }

    /// Which optional columns fit a table `width` wide beside the `core` columns, taken in the order given. The first one that
    /// does not fit closes the door on the rest, so the table never shows a gap and never scrolls sideways.
    public static func plan(width: CGFloat, core: [CGFloat], optional: [Column.Bounds]) -> [Bool] {
        var left = width - slack - core.reduce(0, +)
        return optional.map { b in
            guard left >= need(b) else { left = -1; return false }
            left -= need(b)
            return true
        }
    }
}

public extension TableColumn {
    /// The column's width from a shared `Column` bound.
    func width(_ b: Column.Bounds) -> TableColumn<RowValue, Sort, Content, Label> { width(min: b.min, ideal: b.ideal) }
}

/// The dependency graph's canvas geometry.
public enum GraphMetrics {
    public static let nodeSize = CGSize(width: 190, height: 52)
    public static let gap = CGSize(width: 72, height: 20)
    public static let margin: CGFloat = 24
    public static let titleInset = EdgeInsets(top: 5, leading: 8, bottom: 0, trailing: 8)
    public static let titleHeight: CGFloat = 20
    public static let subtitleTop: CGFloat = 28
    public static let subtitleHeight: CGFloat = 16
    public static let arrow = CGSize(width: 8, height: 4)
    public static let minCurve: CGFloat = 30
    /// Edges that cannot run straight between two tasks use lanes in the top margin, one `laneSpacing` apart.
    public static let laneTop: CGFloat = 6
    public static let laneSpacing: CGFloat = 4
    public static let laneCount = 5
    /// Points in a lane route (out, up, across, down, in, plus both ends).
    public static let laneRoutePoints = 6
    public static let curveSteps = 24
    /// How close a line may pass a task it is not attached to.
    public static let edgeClearance: CGFloat = 2
}
