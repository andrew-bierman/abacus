import SwiftUI

/// Toolbar rules, in one place so every screen reads the same: the order is filter fields, then view controls (what is
/// shown, how), then the screen's own actions; the actions sit together at the trailing edge, and every control has a label for VoiceOver.
/// Space between the view controls and the actions: flexible, so the actions sit at the trailing edge together (macOS 26 and
/// later; before it the bar has no gap to manage). The compiler check keeps SDKs older than Xcode 26 building.
struct ToolbarGap: ToolbarContent {
    var body: some ToolbarContent {
        #if compiler(>=6.2)
        if #available(macOS 26, iOS 26, *) { ToolbarSpacer(.flexible) }
        #else
        ToolbarItem { EmptyView() } // SDK without ToolbarSpacer: nothing to space, the builder needs one item
        #endif
    }
}

/// Refresh, the last action of every screen's toolbar (just before the search field), so it never moves between screens. The
/// root view cannot place it: the system puts an outer toolbar's items before the screen's own, which pulled Refresh in
/// front of the filter field.
struct RefreshToolbarItem: ToolbarContent {
    let model: AppModel
    var body: some ToolbarContent {
        ToolbarItem {
            Button { Task { await model.refreshByHand() } } label: { Label("Refresh", systemImage: "arrow.clockwise") }
                .help("Refresh (Command-R)")
        }
    }
}

extension View {
    /// A screen's toolbar: its own items (filters and view controls, then actions), then Refresh. A screen with nothing of its
    /// own calls it with no content.
    func screenToolbar<Content: ToolbarContent>(_ model: AppModel, @ToolbarContentBuilder content: () -> Content) -> some View {
        toolbar { content(); RefreshToolbarItem(model: model) }
    }

    func screenToolbar(_ model: AppModel) -> some View {
        toolbar { RefreshToolbarItem(model: model) }
    }
}
