import SwiftUI

/// Toolbar rules, in one place so every screen reads the same: the order is filter fields, then view controls (what is
/// shown, how), then the screen's own actions; the actions sit together at the trailing edge, and every control has a label for VoiceOver.
/// Space between the view controls and the actions: flexible, so the actions sit at the trailing edge together (macOS 26 and
/// later; before it the bar has no gap to manage).
struct ToolbarGap: ToolbarContent {
    var body: some ToolbarContent {
        if #available(macOS 26, *) { ToolbarSpacer(.flexible) }
    }
}
