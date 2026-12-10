import SwiftUI

/// Toolbar rules, in one place so every screen reads the same: the order is filter fields, then view controls (what is
/// shown, how), then the screen's own actions; the actions sit together at the trailing edge, and every control has a label for VoiceOver.
/// Space between the view controls and the actions: flexible, so the actions sit at the trailing edge together (macOS 26 and
/// later; before it the bar has no gap to manage). The compiler check keeps SDKs older than Xcode 26 building.
struct ToolbarGap: ToolbarContent {
    var body: some ToolbarContent {
        #if compiler(>=6.2)
        if #available(macOS 26, *) { ToolbarSpacer(.flexible) }
        #else
        ToolbarItem { EmptyView() } // SDK without ToolbarSpacer: nothing to space, the builder needs one item
        #endif
    }
}
