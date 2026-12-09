import AbacusKit
import Foundation

/// Spoken descriptions of the custom views (cards, graph nodes, gauges, sparklines). Tool text is sanitized
/// first; the strings are plain, with no tool names.
public enum A11y {
    /// "1 task", "2 tasks": for the plain strings that are not in the catalog (the catalog has plural rules for the rest).
    public static func plural(_ n: Int, _ word: String) -> String { n == 1 ? "1 \(word)" : "\(n) \(word)s" }
    static func priority(_ p: Int) -> String { "priority \(p)" }

    public static func card(_ c: KanbanCard) -> String {
        var parts = [Sanitize.line(c.title), Sanitize.line(c.id), c.status.label, priority(c.priority)]
        if let a = c.assignee, !a.isEmpty { parts.append("assigned to \(Sanitize.line(a))") }
        if c.blocked == true { parts.append("blocked") } else if c.ready == true { parts.append("ready") }
        return parts.joined(separator: ", ")
    }

    public static func node(_ n: GraphNode) -> String {
        var parts = [Sanitize.line(n.title), Sanitize.line(n.id), n.status.label, priority(n.priority)]
        if n.blocked == true { parts.append("blocked") } else if n.ready == true { parts.append("ready") }
        if n.onChain == true { parts.append("on the critical chain") }
        if n.inCycle == true { parts.append("in a dependency cycle") }
        if n.bottleneck == true { parts.append("a bottleneck") }
        return parts.joined(separator: ", ")
    }

    public static func graph(_ g: GraphReport) -> String {
        "Dependency graph, \(plural(g.nodes?.count ?? 0, "task")), \(plural((g.edges ?? []).count, "link"))" + ((g.cycles ?? []).isEmpty ? "" : ", with a cycle")
    }

    public static func gauge(_ name: String, pct: Double?, stale: Bool = false) -> String {
        guard let pct else { return "\(name), no data" }
        return "\(name), \(Int(pct.rounded())) percent used" + (stale ? ", figure may be out of date" : "")
    }

    public static func context(pct: Double?, tokens: Int?, window: Int?) -> String {
        guard let pct else { return "Context window, no data" }
        var s = "Context window, \(Int(pct.rounded())) percent full"
        if let tokens, let window { s += ", \(tokens) of \(window) tokens" }
        return s
    }

    public static func sparkline(_ turns: [Int]) -> String {
        guard let last = turns.last, let hi = turns.max() else { return "Tokens per turn, no data" }
        return "Tokens per turn, \(turns.count) turns, latest \(last), highest \(hi)"
    }

    public static func agent(_ a: Agent) -> String {
        var parts = [Sanitize.line(a.harness), a.state.label]
        if let r = a.repo { parts.append(Sanitize.line(r)) }
        if let t = a.task { parts.append(Sanitize.line(t)) }
        return parts.joined(separator: ", ")
    }

    public static func task(_ t: TaskRow, marked: Bool) -> String {
        var parts = [Sanitize.line(t.title), Sanitize.line(t.id), t.status.label, priority(t.priority)]
        if let a = t.assignee { parts.append("assigned to \(Sanitize.line(a))") }
        if marked { parts.append("marked") }
        return parts.joined(separator: ", ")
    }
}
