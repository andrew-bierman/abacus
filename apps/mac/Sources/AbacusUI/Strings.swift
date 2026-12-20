import AbacusKit
import SwiftUI

/// Words that reach the screen through a `LocalizedStringKey` built at run time. A key that only exists as a value
/// cannot be found by reading the views, so every one of them is listed here and the String Catalog must hold each
/// (`LocalizationTests` checks it).
enum UIStrings {
    static let presets = ["open", "ready", "blocked", "closed", "all"]
    static let sorts = ["priority", "created", "updated", "title", "status", "type"]
    static let groups = ["status", "priority", "assignee", "type"]
    static let taskTypes = ["task", "bug", "feature", "chore", "epic"]

    /// `in_progress` -> "In progress"; the same words the catalog holds.
    static func display(_ raw: String) -> String {
        let s = raw.replacingOccurrences(of: "_", with: " ")
        return s.prefix(1).uppercased() + s.dropFirst()
    }
    static func key(_ raw: String) -> LocalizedStringKey { LocalizedStringKey(display(raw)) }

    /// Every run-time key, as the string the key resolves to.
    static var dynamicKeys: [String] {
        let words = presets + sorts + groups + taskTypes + TaskChange.editableStatuses + ["closed"]
        let sections = AppSection.allCases.map(\.title)
        let menu = (ChangeKind.forTask + [.create, .bulk, .boardPost, .boardReply]).map { $0.title + "..." }
        let bulk = BulkOp.allCases.map(\.title)
        let status = [TaskStatus.open, .inProgress, .blocked, .deferred, .closed].map(\.label)
        let bar = ["Starting", "Refreshes every 30 seconds", "Reconnecting", "Disconnected", "Live"]
        let notice = ["Not connected", "Partly available", "Needs setup"]
        let counts = ["Total", "Open", "In progress", "Blocked", "Deferred", "Closed", "Ready"]
        let updates = ["Checking for updates", "Abacus %@ is available", "You're up to date (%@)", "Couldn't reach GitHub. Try again later.",
                       "This update could not be verified, so it was not installed. Nothing on your Mac changed. Try again later.",
                       "Couldn't check for updates. Try again later.",
                       "The update could not be started, so nothing on your Mac changed. Try again, or download Abacus from GitHub.",
                       "Abacus was updated to %@. Relaunch to finish.",
                       "Abacus %@ is ready. It will restart as soon as the change being applied is done.",
                       "Abacus %@ is ready. It will restart once you close the change review."]
        // the native tasks table (TasksTable.swift) looks its words up at run time
        let table = ["ID", "Project", "Title", "Status", "Priority", "Assignee", "Age", "Tasks", "Marked", "Not marked", "Project %@",
                     "Mark", "Unmark", "Show History", "Open in New Window"]
        return Array(Set(words.map(display) + sections + menu + bulk + status + bar + notice + counts + updates + table)).sorted()
    }
}
