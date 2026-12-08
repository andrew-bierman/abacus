import Foundation

/// The settings screen's rules, pure: what a setting shows now, and what a draft becomes (a typed change, or
/// a plain-words problem). The engine validates again; this only keeps an obviously wrong draft off the wire.
public enum ConfigEdit {
    /// The value as the engine takes it back. `agent_command` is a JSON list of the program and its arguments.
    public static func current(_ key: String, in c: ConfigShow?) -> String {
        guard let c else { return "" }
        switch key {
        case "actor": return c.actor ?? ""
        case "board_url": return c.boardUrl ?? ""
        case "tracker_dir": return c.trackerDir ?? ""
        case "roots": return (c.roots ?? []).joined(separator: ":")
        case "agent_command": return c.agentCommand.map(json) ?? ""
        default: return ""
        }
    }

    public static func json(_ argv: [String]) -> String {
        (try? String(decoding: JSONEncoder.compact.encode(argv), as: UTF8.self)) ?? "[]"
    }

    /// The program and arguments in `text` (a JSON list of strings, the first one the program), or nil.
    public static func agentArgv(_ text: String) -> [String]? {
        guard let a = try? JSONDecoder().decode([String].self, from: Data(text.utf8)),
              let program = a.first, !program.trimmingCharacters(in: .whitespaces).isEmpty,
              a.allSatisfy({ Sanitize.line($0) == $0 }) else { return nil }
        return a
    }

    public static func change(key: String, draft: String, current: ConfigShow?) -> (change: TaskChange?, problem: String?) {
        let d = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        if d == Self.current(key, in: current) { return (nil, nil) } // nothing to change
        if d.isEmpty { return (nil, "Enter a value.") }
        if key == "agent_command", agentArgv(d) == nil {
            return (nil, "Enter the command as a JSON list: the program first, then its arguments, for example [\"prog\", \"Work on {task_id}\"].")
        }
        if key == "board_url", URL(string: d)?.scheme?.hasPrefix("http") != true { return (nil, "Enter a web address that starts with https://.") }
        let c = TaskChange.configSet(key: key, value: d)
        do { try c.validate() } catch { return (nil, "That value cannot be used.") }
        return (c, nil)
    }
}
