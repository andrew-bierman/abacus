import Foundation
import Testing
@testable import AbacusUI

struct LayoutTextTests {
    /// A sidebar row's `.tag` must be its last modifier: after `.badge` or `.accessibilityLabel` the List on macOS 27 no longer
    /// sees it, rows ignore clicks and show no selection (`scripts/mac-sidebar-click-check.sh` checks it on a running build).
    @Test func eachSidebarRowIsTaggedAfterItsOtherModifiers() throws {
        let text = try String(contentsOf: ViewSource.root.appendingPathComponent("Sources/AbacusUI/RootView.swift"), encoding: .utf8)
        let body = try #require(text.components(separatedBy: "func sidebarSection").dropFirst().first?.components(separatedBy: "func badge").first)
        let tag = try #require(body.range(of: ".tag(")), badge = try #require(body.range(of: ".badge(")), label = try #require(body.range(of: ".accessibilityLabel("))
        #expect(tag.lowerBound > badge.lowerBound && tag.lowerBound > label.lowerBound)
    }

    /// The system's sidebar gives a symbol a column about 20 pt wide and ignores any frame set on it, so a wider symbol (Board's old
    /// `bubble.left.and.bubble.right`, 23 pt) nearly touched its title. These are the symbols measured on a running build (19 pt at
    /// most); measure a new one in the sidebar before adding it here.
    @Test func sidebarSymbolsFitTheSidebarIconColumn() {
        let measured: Set<String> = ["gearshape.2", "text.bubble", "rectangle.split.3x1", "point.3.connected.trianglepath.dotted", "clock.arrow.circlepath",
                                     "chart.bar.xaxis", "magnifyingglass", "checklist", "key", "tray.full", "terminal", "gearshape"]
        for s in AppSection.allCases { #expect(measured.contains(s.symbol), "\(s.symbol) is not a measured sidebar symbol") }
    }

    private func source(_ file: String) throws -> String {
        try String(contentsOf: ViewSource.root.appendingPathComponent("Sources/AbacusUI/\(file)"), encoding: .utf8)
    }

    /// The detail panel of Tasks and Agents hangs on the window's detail column in RootView, beside the screen and its status
    /// bar, so it runs to the window's bottom edge. Inside a screen it ended above the status bar and left a strip of another
    /// colour under it (light mode).
    @Test func inspectorsSpanTheWindowHeight() throws {
        #expect(try source("RootView.swift").contains(".inspector(isPresented: inspectorShown)"))
        for f in ["TasksView.swift", "DomainViews.swift", "WorkViews.swift"] { #expect(!(try source(f)).contains(".inspector("), "\(f) hangs an inspector inside its screen") }
    }

    /// No screen pads under the toolbar by a number of its own: the system's safe area does it.
    @Test func noScreenPadsForTheToolbarByHand() throws {
        for (name, text) in try ViewSource.files() {
            #expect(!text.contains("toolbarClearance"), "\(name) clears the toolbar by hand")
        }
    }

    /// Every GroupBox gets the one panel style (the system one inset its content by a few points beside 12 pt notices), and the
    /// window's footer strips stand off the bottom edge together.
    @Test func sharedStylesAreApplied() throws {
        let root = try source("RootView.swift")
        #expect(root.contains(".groupBoxStyle(PanelGroupBoxStyle())"))
        #expect(root.contains(".windowFooterBar()"))
    }

    private let now = ISO8601DateFormatter().date(from: "2026-12-07T12:00:00Z")!

    @Test func resetTimesAreRelativeNotRawISO() {
        #expect(TimeText.resets("2026-12-07T13:12:00Z", now: now) == "resets in 1h 12m")
        #expect(TimeText.resets("2026-12-10T12:00:00Z", now: now) == "resets in 3d")
        #expect(TimeText.resets("2026-12-07T11:00:00Z", now: now) == "reset")
        #expect(TimeText.resets("soon", now: now) == "resets soon")
    }

    @Test func lastActivityIsRelative() {
        #expect(TimeText.relative("2026-12-07T11:55:00Z", now: now) == "5m ago")
        #expect(TimeText.relative("2026-12-07T12:00:03Z", now: now) == "just now")
        #expect(TimeText.relative("2026-12-07T11:54:59.750Z", now: now) == "5m ago")
        #expect(TimeText.relative("not a date", now: now) == "not a date")
    }

    @Test func kanbanColumnsShareTheWidthWithinBounds() {
        #expect(abs(KanbanLayout.columnWidth(available: 1000, count: 3) - 952.0 / 3) < 0.001)
        #expect(KanbanLayout.columnWidth(available: 1500, count: 2) == KanbanLayout.maxColumn)
        #expect(KanbanLayout.columnWidth(available: 600, count: 4) == KanbanLayout.minColumn) // too narrow: scrolls sideways
    }

    @Test func doctorShowsARepeatedLineOnce() {
        let attention = ["Queues: demo data: fixtures, no live daemon"]
        #expect(DoctorLines.distinct(["demo data: fixtures, no live daemon", "Tasks need setup"], besides: attention) == ["Tasks need setup"])
    }
}
