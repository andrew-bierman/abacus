import AppKit
import SwiftUI
import Testing
@testable import AbacusKit
@testable import AbacusUI

/// A window's toolbar takes one search field. A screen that adds its own `.searchable` next to the window's makes AppKit
/// abort the app when the screen is opened.
@MainActor @Suite struct ToolbarSearchTests {
    /// Goes from screen to screen in one window, as the sidebar does, drawn off screen (no window is ever shown).
    @Test func everyScreenKeepsOneSearchField() async throws {
        let model = PreviewModels.model(.tasks)
        let host = NSHostingController(rootView: RootView(model: model))
        host.sceneBridgingOptions = [.toolbars, .title]
        host.sizingOptions = []
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1240, height: 640), styleMask: [.titled, .closable, .resizable, .fullSizeContentView],
                         backing: .buffered, defer: false)
        w.contentViewController = host
        w.setContentSize(NSSize(width: 1240, height: 640))
        for section in AppSection.allCases + [.tasks] {
            model.selection = section
            for _ in 0..<8 {
                try await Task.sleep(for: .milliseconds(150))
                w.contentView?.superview?.layoutSubtreeIfNeeded()
                w.contentView?.superview?.display()
            }
            let searches = w.toolbar?.items.filter { $0 is NSSearchToolbarItem }.count
            #expect(searches == 1, "\(section.rawValue): \(searches ?? -1) search fields")
        }
        w.contentViewController = nil
    }
}
