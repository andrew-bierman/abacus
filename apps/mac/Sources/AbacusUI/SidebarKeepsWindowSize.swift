#if os(macOS)
import AppKit
import SwiftUI

/// AppKit widens a window to make room for a sidebar that comes back. In a narrow window the sidebar returns every
/// time the inspector closes, so the other panes give up the room instead.
struct SidebarKeepsWindowSize: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView { Probe() }
    func updateNSView(_ view: NSView, context: Context) { (view as? Probe)?.apply() }

    private final class Probe: NSView {
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            apply()
        }

        func apply() {
            let splits = sequence(first: self as NSView, next: \.superview).compactMap { $0 as? NSSplitView }
            for split in splits {
                guard let controller = split.delegate as? NSSplitViewController else { continue }
                for item in controller.splitViewItems where item.behavior == .sidebar {
                    item.collapseBehavior = .preferResizingSiblingsWithFixedSplitView
                }
            }
        }
    }
}
#endif
