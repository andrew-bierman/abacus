import AppKit
import SwiftUI
import Testing
@testable import AbacusKit
@testable import AbacusUI

/// The whole window, sidebar, toolbar and inspector, over the demo data at the widths a window can be, drawn off screen (no
/// window is ever shown). Pictures are written only when `WINDOW_PICTURES=DIR` is set.
@MainActor @Suite(.serialized) struct WindowPicturesTests {
    private static let height: CGFloat = 640

    private func window(_ model: AppModel, width: CGFloat) async throws -> NSWindow {
        let host = NSHostingController(rootView: RootView(model: model).frame(minWidth: Layout.windowMinWidth, minHeight: Layout.windowMinHeight))
        // Factory has no toolbar items of its own, and a title bridged into its empty toolbar breaks under the test runner.
        host.sceneBridgingOptions = model.selection == .factory ? [] : [.toolbars, .title]
        host.sizingOptions = []
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: width, height: Self.height), styleMask: [.titled, .closable, .resizable, .fullSizeContentView],
                         backing: .buffered, defer: false)
        w.contentViewController = host
        w.setContentSize(NSSize(width: width, height: Self.height))
        try await settle(w)
        return w
    }

    private func settle(_ w: NSWindow) async throws {
        for _ in 0..<8 {
            try await Task.sleep(for: .milliseconds(150))
            w.contentView?.superview?.layoutSubtreeIfNeeded()
            w.contentView?.superview?.display() // lists fill their rows when drawn
        }
    }

    private func views<V: NSView>(_ type: V.Type, in root: NSView) -> [V] {
        ((root as? V).map { [$0] } ?? []) + root.subviews.flatMap { views(type, in: $0) }
    }

    private func picture(_ w: NSWindow, _ name: String) throws {
        guard let dir = ProcessInfo.processInfo.environment["WINDOW_PICTURES"] else { return }
        let v = try #require(w.contentView?.superview)
        let rep = try #require(v.bitmapImageRepForCachingDisplay(in: v.bounds))
        v.cacheDisplay(in: v.bounds, to: rep)
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: "\(dir)/\(name).png"))
    }

    /// The window stays the width it was given (nothing inside forces it wider) and no table runs past its right edge.
    private func expectFits(_ w: NSWindow, width: CGFloat, _ name: String) {
        #expect(w.frame.width <= width + 0.5, "\(name): the window grew to \(w.frame.width)")
        guard let root = w.contentView else { return }
        // The sidebar holds its rows (they are not always drawn into a picture of a window that was never shown).
        #expect(views(NSTableView.self, in: root).contains { $0.numberOfRows >= AppSection.allCases.count }, "\(name): the sidebar is empty")
        for split in views(NSSplitView.self, in: root) where split.isVertical {
            for pane in split.arrangedSubviews where !pane.isHidden && pane.frame.width > 0 {
                let frame = pane.convert(pane.bounds, to: nil)
                #expect(frame.maxX <= width + 0.5, "\(name): a pane ends at \(frame.maxX)")
            }
        }
        for table in views(NSTableView.self, in: root) {
            guard let clip = table.enclosingScrollView?.contentView else { continue }
            #expect(table.frame.width <= clip.bounds.width + 0.5, "\(name): a table is \(table.frame.width) wide in \(clip.bounds.width)")
        }
    }

    @Test(arguments: AppSection.allCases) func everyScreenFitsEveryWidth(section: AppSection) async throws {
        for width in [Layout.windowMinWidth, 900, 1240] {
            let name = "\(section.rawValue)-\(Int(width))"
            let w = try await window(PreviewModels.model(section), width: width)
            expectFits(w, width: width, name)
            try picture(w, name)
            w.contentViewController = nil
        }
    }

    /// The two Settings pages at the width the detail column has in the narrowest, a middling and a wide window.
    @Test(arguments: SettingsPage.allCases) func settingsPagesFit(page: SettingsPage) async throws {
        for width in [Layout.windowMinWidth - Layout.sidebar.ideal, 680, 1020] {
            let model = PreviewModels.model(.settings)
            model.settingsPage = page
            await model.refreshCurrent()
            await model.setup.refresh()
            await model.config.refresh()
            await model.doctor.refresh()
            let view = NSHostingView(rootView: SettingsScreen(model: model).frame(width: width, height: Self.height))
            view.sizingOptions = []
            let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: width, height: Self.height), styleMask: [.titled], backing: .buffered, defer: false)
            w.contentView = view
            try await settle(w)
            #expect(w.frame.width <= width + 0.5)
            try picture(w, "settings-\(page.rawValue)-\(Int(width))")
            w.contentView = nil
        }
    }

    /// Wide: the inspector is open beside the sidebar. Narrowed: it closes by itself. Opened there: the sidebar makes way.
    /// Widened again: the user's choice is back.
    @Test func thePanesFollowTheWindowWidth() async throws {
        let model = PreviewModels.model(.tasks)
        model.selectedTaskIDs = ["ac-12"]
        let w = try await window(model, width: 1240)
        #expect(!model.narrowWindow && model.taskInspectorOpen)
        let sidebar = views(NSSplitView.self, in: try #require(w.contentView))
            .compactMap { $0.delegate as? NSSplitViewController }.flatMap(\.splitViewItems).first { $0.behavior == .sidebar }
        #expect(sidebar?.collapseBehavior == .preferResizingSiblingsWithFixedSplitView) // or its return widens the window
        w.setContentSize(NSSize(width: Layout.windowMinWidth, height: Self.height))
        try await settle(w)
        #expect(model.narrowWindow && !model.taskInspectorOpen && model.inspectorShown)
        expectFits(w, width: Layout.windowMinWidth, "shrunk")
        model.taskInspectorOpen = true
        try await settle(w)
        expectFits(w, width: Layout.windowMinWidth, "inspector-700")
        try picture(w, "tasks-700-inspector")
        model.taskInspectorOpen = false
        try await settle(w)
        expectFits(w, width: Layout.windowMinWidth, "inspector-closed-again") // the sidebar's return must not widen the window
        w.setContentSize(NSSize(width: 1240, height: Self.height))
        try await settle(w)
        #expect(!model.narrowWindow && model.taskInspectorOpen)
        try picture(w, "tasks-1240-widened-again")
        w.contentViewController = nil
    }
}
