import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

enum FirstRun {
    static func step(_ id: String, _ domain: String, _ state: String, _ msg: String = "m") -> String {
        #"{"step":"\#(id)","domain":"\#(domain)","state":"\#(state)","message":"\#(msg)"}"#
    }
    static func report(_ steps: [String]) -> String {
        #"{"schema_version":1,"plan_digest":"\#(J.digest)","steps":[\#(steps.joined(separator: ","))]}"#
    }
    static func decode(_ json: String) -> SetupReport { try! Contract.decoder.decode(SetupReport.self, from: Data(json.utf8)) }

    static let fresh = report([step("workspace", "tasks", "needed"), step("queues", "queues", "blocked"), step("actor", "leases", "needed")])
    static let halfBuilt = report([step("repair", "tasks", "repair"), step("workspace", "tasks", "needed"), step("actor", "leases", "needed")])
    static let noTools = report([step("workspace", "tasks", "unavailable"), step("queues", "queues", "unavailable"), step("actor", "leases", "unavailable")])
    static let ready = report([step("workspace", "tasks", "done"), step("queues", "queues", "done"), step("actor", "leases", "done")])
    static let nameOnly = report([step("workspace", "tasks", "done"), step("actor", "leases", "needed")])
}

@MainActor @Suite struct OnboardingTests {
    @Test func brandNewUserIsAskedForTheFolderOfProjectsNeverToCreateATracker() {
        let o = Onboarding(setup: FirstRun.decode(FirstRun.fresh), setupError: nil, overview: nil)
        #expect(o.blocksApp && o.problem == nil && o.needsProjects)
        #expect(o.next == .projects && o.nextTitle == "Show all of them")
        #expect(o.rows.map(\.id) == ["engine", "workspace", "actor", "queues"])
        #expect(o.rows.first { $0.id == "workspace" }?.status == .todo)
        #expect(o.rows.first { $0.id == "queues" }?.detail == "Waiting for the steps above.")
        #expect(!TaskChange.setupSteps.contains("workspace"))
        #expect(!o.rows.contains { $0.detail.localizedCaseInsensitiveContains("create") })
    }

    @Test func aSavedProjectFolderMeansTheProjectsAreKnown() {
        let o = Onboarding(setup: FirstRun.decode(FirstRun.fresh), setupError: nil, overview: nil, roots: ["/Users/x/Code"])
        #expect(!o.blocksApp && !o.needsProjects)
        #expect(o.rows.first { $0.id == "workspace" }?.status == .done)
        #expect(o.rows.first { $0.id == "workspace" }?.detail.contains("/Users/x/Code") == true)
    }

    @Test func halfCreatedWorkspaceIsRepairedNotRecreated() {
        let o = Onboarding(setup: FirstRun.decode(FirstRun.halfBuilt), setupError: nil, overview: nil)
        #expect(o.next == .setup(step: "repair") && o.nextTitle == "Fix the workspace" && o.blocksApp)
    }

    @Test func missingEngineToolsSayWhatToDoAndStillOfferAFolder() {
        let o = Onboarding(setup: FirstRun.decode(FirstRun.noTools), setupError: nil, overview: nil)
        #expect(o.blocksApp && o.next == .open) // nothing the engine can plan; the folder button and demo remain
        #expect(o.rows.first { $0.id == "workspace" }?.status == .unavailable)
        #expect(o.rows.first { $0.id == "workspace" }?.detail.contains("choose an existing folder") == true)
    }

    @Test func engineThatDoesNotAnswerIsAPlainProblemWithRetry() {
        let o = Onboarding(setup: nil, setupError: .binaryNotFound(searched: ["/x"]), overview: nil)
        #expect(o.problem?.contains("Reinstall Abacus") == true)
        #expect(o.next == .retry && o.blocksApp && o.headline == "Abacus could not start")
        let crashed = Onboarding(setup: nil, setupError: .crashed(signal: 9), overview: nil)
        #expect(crashed.problem?.contains("Try again") == true)
        #expect(!(o.problem ?? "").contains("/x"))
    }

    @Test func anOlderEngineWithoutASetupReportIsNotAFirstRunProblem() {
        let o = Onboarding(setup: nil, setupError: .tool(code: .unsupported, message: "x", retryable: false), overview: nil)
        #expect(!o.blocksApp && o.problem == nil)
    }

    @Test func aWorkspaceThatExistsOnlyAsksForANameAndNeverBlocks() {
        let o = Onboarding(setup: FirstRun.decode(FirstRun.nameOnly), setupError: nil, overview: nil)
        #expect(!o.blocksApp && o.next == .setup(step: "actor") && o.headline == "You are set up")
    }

    @Test func everythingDoneJustOpens() {
        let o = Onboarding(setup: FirstRun.decode(FirstRun.ready), setupError: nil, overview: nil)
        #expect(!o.blocksApp && o.next == .open && o.rows.allSatisfy { $0.status == .done })
    }

    @Test func noRowSpeaksToolNamesOrPaths() {
        for json in [FirstRun.fresh, FirstRun.halfBuilt, FirstRun.noTools, FirstRun.ready] {
            let o = Onboarding(setup: FirstRun.decode(json), setupError: nil, overview: nil)
            for r in o.rows { for w in ["Beads", "bd ", "Lambe", "beads-lease", "/"] { #expect(!(r.title + r.detail).contains(w), "\(r.id): \(w)") } }
        }
    }

    // MARK: the model

    func model(_ replies: [ScriptedRunner.Reply], demo: Bool = false) -> AppModel {
        AppModel(settings: .init(demo: demo), api: AbacusClient(runner: ScriptedRunner(replies)), pollInterval: nil)
    }

    @Test func welcomeReplacesTheTabsUntilSetupIsDoneOrSkipped() async {
        let m = model([.json(FirstRun.fresh, exit: 0)])
        #expect(m.checkingSetup && !m.showsWelcome)       // before the first answer: a short wait, not empty tabs
        await m.setup.refresh()
        #expect(!m.checkingSetup && m.showsWelcome)
        m.welcomeDismissed = true
        #expect(!m.showsWelcome)
    }

    @Test func aSetUpMachineNeverSeesTheWelcome() async {
        let m = model([.json(FirstRun.ready, exit: 0)])
        await m.setup.refresh()
        #expect(!m.showsWelcome && !m.checkingSetup)
    }

    @Test func demoDataSkipsTheWelcomeEntirely() async {
        let m = model([.json(FirstRun.fresh, exit: 0)], demo: true)
        await m.setup.refresh()
        #expect(!m.showsWelcome && !m.checkingSetup && m.onboarding == nil)
    }

    @Test func aFailedEngineShowsTheProblemScreen() async {
        let m = model([.error(.binaryNotFound(searched: []))])
        await m.setup.refresh()
        #expect(m.showsWelcome && m.onboarding?.next == .retry)
    }
}
