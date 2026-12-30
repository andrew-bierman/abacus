import AbacusKit
import Foundation

/// What the first-run screen shows: the engine's own setup report (and Doctor's overview) turned into a plain
/// checklist and one next step. Pure, so every state is testable without a window. The wording of the steps
/// themselves stays the engine's (`setup.state`); this adds only titles and the guidance for failures.
public struct Onboarding: Equatable, Sendable {
    public enum Status: Equatable, Sendable { case done, todo, optional, unavailable }
    public struct Row: Identifiable, Equatable, Sendable {
        public var id: String
        public var title: String
        public var detail: String
        public var status: Status
    }
    public enum Next: Equatable, Sendable {
        /// The engine did not answer: ask again.
        case retry
        /// Open the review sheet of this engine setup step.
        case setup(step: String)
        /// No project folder is chosen yet: the Welcome screen shows what was found, or asks for the folder.
        case projects
        /// Nothing left that blocks: go to the app.
        case open
    }

    public var rows: [Row]
    public var next: Next
    /// A plain-language problem with the engine itself, with what to do about it.
    public var problem: String?
    /// True while the welcome screen replaces the tabs: the engine is not answering or has no workspace.
    public var blocksApp: Bool
    /// True while no project folder is chosen and the engine has no tracker: the Welcome screen asks for one.
    public var needsProjects: Bool

    public var headline: String {
        if problem != nil { return "Abacus could not start" }
        return blocksApp ? "Welcome to Abacus" : "You are set up"
    }

    public var nextTitle: String {
        switch next {
        case .retry: "Try again"
        case .projects: "Show all of them"
        case .setup(let s): s == "repair" ? "Fix the workspace" : s == "queues" ? "Set up Queues" : "Choose your name"
        case .open: "Open Abacus"
        }
    }

    /// `roots` are the project folders already saved in the settings: with one, the projects are known even when no
    /// single tracker is selected (the all-workspaces view reads them).
    public init(setup: SetupReport?, setupError: AbacusError?, overview: Overview?, roots: [String] = []) {
        let rawSteps = setup?.steps ?? []
        var steps: [String: SetupStep] = Dictionary(minimumCapacity: rawSteps.count)
        for s in rawSteps where steps[s.step] == nil {
            steps[s.step] = s
        }
        var rows: [Row] = []
        rows.reserveCapacity(6)
        if setup == nil, let e = setupError, !Self.isUnsupported(e) {
            problem = Self.explain(e)
            rows.append(Row(id: "engine", title: "Engine", detail: "Not running.", status: .todo))
        } else {
            rows.append(Row(id: "engine", title: "Engine", detail: "Running.", status: .done))
        }

        let ws = steps["repair"].flatMap { $0.state == "repair" ? $0 : nil } ?? steps["workspace"]
        let known = !roots.isEmpty && ws?.state != "repair"
        let wsNeedsWork = ws.map { $0.state != "done" && !known } ?? false
        let wantsProjects = wsNeedsWork && ws.map { $0.state != "repair" && $0.state != "unavailable" } == true
        if let ws {
            let detail: String
            if known && ws.state != "done" {
                let where_ = roots.count == 1 ? Sanitize.line(roots[0]) : roots.map(Sanitize.line).joined(separator: ", ")
                detail = "Your projects are found in \(where_)."
            } else if wantsProjects {
                detail = Self.projectsNeeded
            } else {
                detail = Self.detail(
                    ws,
                    done: ws.message.contains("found") ? Sanitize.line(ws.message) : "Your project trackers are found.",
                    needed: Self.projectsNeeded
                )
            }
            rows.append(Row(id: "workspace", title: "Projects",
                detail: detail,
                status: known ? .done : (ws.state == "blocked" ? .todo : Self.status(ws))))
        }
        if let a = steps["actor"] {
            rows.append(Row(id: "actor", title: "Your name", detail: Self.detail(a, done: "Claims are held under your name.",
                needed: "The name others see when you claim a task."), status: a.state == "done" ? .done : (a.state == "unavailable" ? .unavailable : .optional)))
        }
        if let q = steps["queues"] {
            rows.append(Row(id: "queues", title: "Queues", detail: Self.detail(q, done: "Queues can run work.", needed: "Optional. Lets Abacus run queued work."),
                status: q.state == "done" ? .done : .optional))
        }
        var boardLine: DomainLine?
        var agentsLine: DomainLine?
        if let lines = overview?.domainLines {
            for line in lines {
                if boardLine == nil, line.domain == "board" { boardLine = line }
                else if agentsLine == nil, line.domain == "agents" { agentsLine = line }
                if boardLine != nil, agentsLine != nil { break }
            }
        }
        if let b = boardLine {
            let ok: Bool = { if case .connected = b.state { true } else { false } }()
            rows.append(Row(id: "board", title: "Board", detail: ok ? "Connected." : "Optional. Add your team board's address under Settings.", status: ok ? .done : .optional))
        }
        if let a = agentsLine {
            let ok: Bool = { if case .connected = a.state { true } else { false } }()
            rows.append(Row(id: "agents", title: "Agents", detail: ok ? Sanitize.line(a.line) : "None found yet. They show up here once a coding agent is running.", status: ok ? .done : .optional))
        }
        self.rows = rows

        needsProjects = problem == nil && wantsProjects
        if problem != nil { next = .retry }
        else if wantsProjects { next = .projects }
        else if wsNeedsWork, let ws, Self.offered(ws) { next = .setup(step: ws.step) }
        else if let a = steps["actor"], Self.offered(a), !wsNeedsWork { next = .setup(step: "actor") }
        else { next = .open }
        blocksApp = problem != nil || wsNeedsWork
    }

    static let projectsNeeded = "Abacus shows the tasks of the projects you already track, together. Choose the folder that holds them."

    /// An older engine with no setup report is not a first-run problem; the tabs say what they need.
    static func isUnsupported(_ e: AbacusError) -> Bool { if case .tool(.unsupported, _, _) = e { true } else { false } }

    static func offered(_ s: SetupStep) -> Bool { (s.state == "needed" || s.state == "repair") && TaskChange.setupSteps.contains(s.step) }

    static func status(_ s: SetupStep) -> Status {
        switch s.state { case "done": .done; case "unavailable": .unavailable; default: .todo }
    }

    static func detail(_ s: SetupStep, done: String, needed: String) -> String {
        switch s.state {
        case "done": done
        case "repair": "A workspace was only partly created. Abacus sets it aside and creates it again."
        case "unavailable": "This copy of Abacus cannot do this step. Reinstall the app, or choose an existing folder."
        case "blocked": "Waiting for the steps above."
        default: needed
        }
    }

    /// Why the engine did not answer, with what to do. Never a raw error or a tool name.
    static func explain(_ e: AbacusError) -> String {
        switch e {
        case .binaryNotFound: "The engine that comes with Abacus was not found. Reinstall Abacus, or choose its location in Settings."
        case .unsupportedSchema: "This app is older than its engine. Update Abacus."
        default: "The engine did not start. Try again. If it keeps happening, reinstall Abacus."
        }
    }
}
