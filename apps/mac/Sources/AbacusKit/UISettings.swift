import Foundation

/// The `ui` object of `config show`: what the user chose to leave out (settings ui.hidden_tabs, ui.hidden_views, ...).
/// Every field is optional; a section is hidden by name, the way the terminal cockpit names it.
public struct UISettings: Codable, Sendable, Equatable {
    public var hiddenTabs: [String]?
    public var hiddenViews: [String]?
    public var hideFooterHints: Bool?
    public var hideDoctorDetails: Bool?
    public var columns: [String: [String]]?

    public init(hiddenTabs: [String]? = nil, hiddenViews: [String]? = nil) {
        self.hiddenTabs = hiddenTabs
        self.hiddenViews = hiddenViews
    }

    /// Whether the sidebar item named `section` (a sidebar section's raw value: tasks, kanban, graph, history, insights,
    /// search, board, agents, leases, queues) is left out. The Tasks tab owns the task views; at least one tab always
    /// stays (the engine refuses to hide them all, and `normalized` ignores a list that does).
    public func hides(_ section: String) -> Bool {
        let tabs = Set((hiddenTabs ?? []).map { $0.lowercased() })
        let views = Set((hiddenViews ?? []).map { $0.lowercased() })
        let taskItems: Set<String> = ["tasks", "kanban", "graph", "history", "insights", "search"]
        if taskItems.contains(section), tabs.contains("tasks") { return true }
        if ["kanban", "graph", "history", "insights", "search"].contains(section), views.contains(section) { return true }
        return tabs.contains(section) && !taskItems.contains(section)
    }
}
