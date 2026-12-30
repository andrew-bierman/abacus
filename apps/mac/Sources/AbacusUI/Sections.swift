import AbacusKit
import Foundation

/// The product name lives here and nowhere else in the app.
public enum AppBrand {
    public static let name = "Abacus"
}

public enum AppSection: String, CaseIterable, Identifiable, Sendable {
    case tasks, kanban, graph, history, insights, search
    case factory, board, agents, leases, queues, settings
    public var id: String { rawValue }
    public var title: String {
        switch self {
        case .tasks: "Tasks"
        case .kanban: "Kanban"
        case .graph: "Graph"
        case .history: "History"
        case .insights: "Insights"
        case .search: "Search"
        case .factory: "Factory"
        case .board: "Board"
        case .agents: "Agents"
        case .leases: "Leases"
        case .queues: "Queues"
        case .settings: "Settings"
        }
    }
    /// Sections fed by the tracker: a `tasks.changed` notification refreshes them.
    public static let taskDomain: Set<AppSection> = [.tasks, .kanban, .graph, .history, .insights]
    public static let workspaceDomain: Set<AppSection> = [.factory, .agents, .settings]
    public static let work: [AppSection] = [.tasks, .kanban, .graph, .history, .insights, .search]
    public static let fleet: [AppSection] = [.factory, .board, .agents, .leases, .queues]
    public static let system: [AppSection] = [.settings]
    /// What a name from a launch argument or saved window state opens. `doctor` (and `diagnostics`) is the old name of
    /// Settings > Diagnostics, so existing scripts and saved windows keep working.
    public static func destination(_ name: String) -> (section: AppSection, page: SettingsPage?)? {
        let n = name.lowercased()
        if n == "doctor" || n == "diagnostics" { return (.settings, .diagnostics) }
        return AppSection(rawValue: n).map { ($0, nil) }
    }
    public var symbol: String {
        switch self {
        case .factory: "gearshape.2"
        case .board: "text.bubble"
        case .kanban: "rectangle.split.3x1"
        case .graph: "point.3.connected.trianglepath.dotted"
        case .history: "clock.arrow.circlepath"
        case .insights: "chart.bar.xaxis"
        case .search: "magnifyingglass"
        case .tasks: "checklist"
        case .leases: "key"
        case .queues: "tray.full"
        case .agents: "terminal"
        case .settings: "gearshape"
        }
    }
}

/// The pages of Settings. Diagnostics is the health check that used to be its own screen (Doctor).
public enum SettingsPage: String, CaseIterable, Identifiable, Sendable {
    case general, diagnostics
    public var id: String { rawValue }
    public var title: String { self == .general ? "General" : "Doctor" }
    public var symbol: String { self == .general ? "gearshape" : "stethoscope" }
}

/// The sidebar's health item: a dot and how many things need attention, from the engine's overview.
public enum HealthLevel: Sendable, Equatable {
    case ok, attention, blocked
    /// First start: a built-in tool is still starting. Neutral, no count, never "blocked".
    case preparing
    /// Before onboarding is done and nothing is broken: neutral, no count.
    case setup

    /// `nil` until Doctor has been read (and in demo data, which has no overview).
    public init?(_ overview: Overview?) {
        guard let o = overview else { return nil }
        if o.onboarding == true, !o.tools.contains(where: { $0.state == "preparing" }) { self = .setup; return }
        if !o.ready, o.tools.contains(where: { $0.state == "preparing" }) { self = .preparing; return }
        if !o.ready { self = .blocked } else if !(o.attention ?? []).isEmpty { self = .attention } else { self = .ok }
    }

    public var symbol: String {
        switch self {
        case .ok: "checkmark.circle.fill"
        case .preparing, .setup: "ellipsis.circle"
        case .attention, .blocked: "exclamationmark.circle.fill"
        }
    }

    /// `--health-state=attention` (or `ok`, `blocked`, `preparing`, `setup`; `attention:3` sets the count) shows that state in the
    /// sidebar footer, for screenshots on a Mac where nothing can break the engine on demand.
    static let launchPreview: (level: HealthLevel, count: Int, items: [String])? = {
        guard let a = CommandLine.arguments.first(where: { $0.hasPrefix("--health-state=") }) else { return nil }
        let v = a.dropFirst("--health-state=".count).split(separator: ":")
        let level: HealthLevel
        switch v.first {
        case "ok": level = .ok
        case "attention": level = .attention
        case "blocked": level = .blocked
        case "preparing": level = .preparing
        case "setup": level = .setup
        default: return nil
        }
        // `--health-items="Queues: no supervisor config;Board: no address"` gives the footer the lines to name.
        let items = CommandLine.arguments.first(where: { $0.hasPrefix("--health-items=") }).map { $0.dropFirst("--health-items=".count).split(separator: ";").map(String.init) } ?? []
        return (level, v.count > 1 ? Int(v[1]) ?? 1 : max(items.count, 1), items)
    }()

    /// The count behind the footer's words: never zero when not ok, nothing when ok.
    public static func count(_ level: HealthLevel, attention: Int) -> Int { (level == .ok || level == .preparing || level == .setup) ? 0 : max(attention, 1) }

    /// The part of Abacus an attention line is about: "Queues: no supervisor config" names Queues. A line that does not start
    /// with a short name and a colon names nothing.
    static func area(of item: String) -> String? {
        let line = Sanitize.line(item)
        guard let i = line.firstIndex(of: ":") else { return nil }
        let name = line[..<i].trimmingCharacters(in: .whitespaces)
        return name.isEmpty || name.count > 24 ? nil : name
    }

    /// What the sidebar footer says beside "Health": which part needs a look and what to do, never a bare count (a bare
    /// "1 needs attention" read like the project line in Tasks). A required part is fixed, an optional one is set up.
    /// `attention` is the engine's overview list ("Queues: ..." lines); `count` stands in when it is not known.
    public static func footerText(_ level: HealthLevel, attention: [String], count: Int) -> String {
        let verb = level == .blocked ? "Fix" : "Set up"
        guard !attention.isEmpty else {
            let n = HealthLevel.count(level, attention: count)
            return level == .blocked ? "\(n) to fix" : "\(n) to set up"
        }
        var seenAreas: Set<String> = Set(minimumCapacity: attention.count)
        var firstArea: String?
        var unmapped: [String] = []
        for item in attention {
            if let areaName = area(of: item) {
                if seenAreas.insert(areaName).inserted, firstArea == nil {
                    firstArea = areaName
                }
            } else {
                unmapped.append(item)
            }
        }
        guard let first = firstArea, unmapped.allSatisfy({ seenAreas.contains($0) }) else {
            let n = HealthLevel.count(level, attention: count)
            return level == .blocked ? "\(n) to fix" : "\(n) to set up"
        }
        return seenAreas.count == 1 ? "\(verb) \(first)" : "\(verb) \(first) +\(seenAreas.count - 1)"
    }
}

public extension TaskStatus {
    var label: String {
        switch self {
        case .open: "Open"
        case .inProgress: "In progress"
        case .blocked: "Blocked"
        case .deferred: "Deferred"
        case .closed: "Closed"
        case .unknown(let s): Sanitize.line(s)
        }
    }
    var symbol: String {
        switch self {
        case .open: "circle"
        case .inProgress: "circle.lefthalf.filled"
        case .blocked: "nosign"
        case .deferred: "clock"
        case .closed: "checkmark.circle.fill"
        case .unknown: "questionmark.circle"
        }
    }
}

public extension CheckStatus {
    var symbol: String {
        switch self {
        case .ok: "checkmark.circle.fill"
        case .warn: "exclamationmark.triangle.fill"
        case .fail: "xmark.octagon.fill"
        case .skip: "minus.circle"
        case .unknown: "questionmark.circle"
        }
    }
    var label: String {
        switch self {
        case .ok: "Ok"
        case .warn: "Warn"
        case .fail: "Fail"
        case .skip: "Skip"
        case .unknown(let s): s.capitalized
        }
    }
}

public extension LeaseState {
    var symbol: String {
        switch self {
        case .held: "lock.fill"
        case .stale: "exclamationmark.triangle.fill"
        case .free: "lock.open"
        case .unknown: "questionmark.circle"
        }
    }
    var label: String {
        switch self {
        case .held: "Held"
        case .stale: "Stale"
        case .free: "Free"
        case .unknown(let s): s.capitalized
        }
    }
}

extension AgentState {
    var tone: Tone {
        switch self {
        case .running: .success
        case .waiting: .warning
        case .error: .danger
        case .idle, .stopped, .unknown: .neutral
        }
    }
}

public extension AgentState {
    var symbol: String {
        switch self {
        case .running: "play.circle.fill"
        case .idle: "pause.circle"
        case .waiting: "hand.raised.fill"
        case .error: "xmark.octagon.fill"
        case .stopped: "stop.circle"
        case .unknown: "questionmark.circle"
        }
    }
    var label: String {
        switch self {
        case .running: "Running"
        case .idle: "Idle"
        case .waiting: "Waiting"
        case .error: "Error"
        case .stopped: "Stopped"
        case .unknown(let s): s.capitalized
        }
    }
}

/// What a non-connected domain shows instead of an error: its reason and how to connect. Never raw text.
public struct DomainNotice: Equatable, Sendable {
    public var headline: String
    public var detail: String?
    public var howToConnect: String?

    public init?(state: DomainState, reason: String?, howToConnect: String?, setup: SetupGuide?) {
        switch state {
        case .connected: return nil
        case .notConnected: headline = "Not connected"
        case .degraded: headline = "Partly available"
        case .needsSetup: headline = "Needs setup"
        case .unknown(let s): headline = Sanitize.line(s).capitalized
        }
        if let reason {
            let cleaned = Sanitize.line(reason)
            if !cleaned.isEmpty {
                detail = cleaned
            } else if let msg = setup?.message {
                let fallback = Sanitize.line(msg)
                detail = fallback.isEmpty ? nil : fallback
            } else {
                detail = nil
            }
        } else if let msg = setup?.message {
            let fallback = Sanitize.line(msg)
            detail = fallback.isEmpty ? nil : fallback
        } else {
            detail = nil
        }
        self.howToConnect = (howToConnect ?? setup?.detail).map(Sanitize.line).flatMap { $0.isEmpty ? nil : $0 }
    }
}

/// Top-level tabs used on compact iOS/iPadOS widths, keeping primary views one tap away and grouping the rest in More.
public enum CompactTab: String, CaseIterable, Identifiable, Hashable, Sendable {
    case factory, tasks, board, agents, more

    public var id: String { rawValue }

    /// Primary `AppSection` represented directly by a tab, or `nil` for `.more`.
    public var section: AppSection? {
        switch self {
        case .factory: .factory
        case .tasks: .tasks
        case .board: .board
        case .agents: .agents
        case .more: nil
        }
    }

    public var title: String { section?.title ?? "More" }
    public var symbol: String { section?.symbol ?? "ellipsis.circle" }

    /// Primary sections shown as dedicated tabs on compact widths.
    public static let primarySections: [AppSection] = [.factory, .tasks, .board, .agents]
    private static let primarySet: Set<AppSection> = Set(primarySections)

    /// Maps any `AppSection` to its owning `CompactTab`.
    public static func tab(for section: AppSection) -> CompactTab {
        switch section {
        case .factory: .factory
        case .tasks: .tasks
        case .board: .board
        case .agents: .agents
        default: .more
        }
    }

    /// Returns visible sections that belong under the `More` tab, preserving group order.
    public static func moreSections(from sections: [AppSection], hides: (AppSection) -> Bool = { _ in false }) -> [AppSection] {
        sections.filter { !primarySet.contains($0) && !hides($0) }
    }
}
