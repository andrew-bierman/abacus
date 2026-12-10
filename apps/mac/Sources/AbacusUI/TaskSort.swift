import AbacusKit
import SwiftUI

/// A click on a column header of the Tasks table. The engine sorts (and pages) the list, so the comparator never orders
/// rows itself: it only names the column and the direction the header shows, and the model turns that into the
/// engine's `sort` and `reverse`.
struct ColumnSort: SortComparator, Hashable {
    /// The columns a header can sort: the ones that are one of the engine's keys.
    enum Column: String, Hashable { case title, status, priority, age }
    var column: Column
    var order: SortOrder = .forward
    func compare(_ lhs: TaskRow, _ rhs: TaskRow) -> ComparisonResult { .orderedSame }
}

extension AppModel {
    /// The keys that start newest first (or most first): their natural direction is descending.
    static let naturallyDescendingSorts: Set<String> = ["created", "updated", "deps"]
    /// Age is the time since the task was created, so the youngest first is the newest first.
    private static let columnKeys: [ColumnSort.Column: String] = [.title: "title", .status: "status", .priority: "priority", .age: "created"]

    /// The key the list is in, with the default (empty) meaning priority.
    var activeSortKey: String { sort.isEmpty ? "priority" : sort }
    /// Whether the list reads from the last value to the first: the key's natural direction, turned by Reverse.
    var sortDescending: Bool { Self.naturallyDescendingSorts.contains(activeSortKey) != reverse }

    /// What the table header shows: the column of the active key (if it has one) in the direction the list runs.
    /// Age counts up from the youngest, so a newest-first list is ascending there.
    var headerSort: [ColumnSort] {
        guard let c = ColumnSort.Column.allCases.first(where: { Self.columnKeys[$0] == activeSortKey }) else { return [] }
        let ascending = c == .age ? sortDescending : !sortDescending
        return [ColumnSort(column: c, order: ascending ? .forward : .reverse)]
    }

    /// A click on a header: the column's key, in the direction the header now shows.
    func sortFromHeader(_ s: ColumnSort?) {
        guard let s, let key = Self.columnKeys[s.column] else { return }
        let ascending = s.order == .forward
        let wantDescending = s.column == .age ? ascending : !ascending
        sort = key
        reverse = wantDescending != Self.naturallyDescendingSorts.contains(key)
    }
}

extension ColumnSort.Column: CaseIterable {}
