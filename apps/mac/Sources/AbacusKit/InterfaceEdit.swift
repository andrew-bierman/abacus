import Foundation

/// The Interface settings' rules, pure: which things can be left out, what flipping one changes, and what "show
/// everything" is. Every change is an ordinary `configSet` that goes through the review sheet; the engine validates it
/// again (and refuses to hide every tab).
public enum InterfaceEdit {
    public static let tabs = ["board", "tasks", "leases", "queues", "agents"]
    public static let views = ["kanban", "graph", "insights", "history", "search"]
    public static let columns = ["dep", "type", "age", "who", "labels"]

    public static let hiddenTabs = "ui.hidden_tabs"
    public static let hiddenViews = "ui.hidden_views"
    public static let hideFooterHints = "ui.hide_footer_hints"
    public static let hideDoctorDetails = "ui.hide_doctor_details"
    public static let tasksColumns = "ui.columns.tasks"
    /// `ui` with an empty value resets every ui.* setting in the file.
    public static let keys = [hiddenTabs, hiddenViews, hideFooterHints, hideDoctorDetails, tasksColumns, "ui"]

    public static var showEverything: TaskChange { .configSet(key: "ui", value: "") }

    /// Whether `name` is shown, given the hidden list of a setting.
    public static func isShown(_ name: String, hidden: [String]?) -> Bool {
        !(hidden ?? []).contains { $0.lowercased() == name }
    }

    /// The change that makes `name` shown or hidden in the list setting `key`. `all` is every name the list may hold, in
    /// the order the engine writes it. Hiding the last visible tab is a plain-words problem, not a change.
    public static func setShown(_ shown: Bool, name: String, key: String, hidden: [String]?, all: [String]) -> (change: TaskChange?, problem: String?) {
        let now = Set((hidden ?? []).map { $0.lowercased() })
        var next = now
        if shown { next.remove(name) } else { next.insert(name) }
        if next == now { return (nil, nil) }
        if key == hiddenTabs, next.count >= all.count { return (nil, "At least one tab has to stay visible.") }
        return (.configSet(key: key, value: all.filter(next.contains).joined(separator: ",")), nil)
    }

    /// The change for a true/false setting (`ui.hide_footer_hints`, `ui.hide_doctor_details`).
    public static func setHidden(_ hidden: Bool, key: String) -> TaskChange {
        .configSet(key: key, value: hidden ? "true" : "false")
    }

    /// True when the project file sets `key`: a change made here (global) is then overridden in that project.
    public static func overriddenByProject(_ key: String, in c: ConfigShow?) -> Bool {
        c?.sources?[key] == "project"
    }
}
