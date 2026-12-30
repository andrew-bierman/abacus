@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct WelcomeAndSectionsHotPathTests {
    @Test func welcomeFolderDismissalCoversSandboxedAndAppStoreBackends() {
        let appStore = AppStoreBackend(appVersion: "1.0.0", demo: false)
        let demo = DemoBackend()

        #expect(WelcomeView.shouldDismissWelcomeOnLocalFolder(api: appStore, supportsSubprocesses: true))
        #expect(WelcomeView.shouldDismissWelcomeOnLocalFolder(api: appStore, supportsSubprocesses: false))
        #expect(WelcomeView.shouldDismissWelcomeOnLocalFolder(api: demo, supportsSubprocesses: false))
        #expect(!WelcomeView.shouldDismissWelcomeOnLocalFolder(api: demo, supportsSubprocesses: true))
    }

    @Test func sectionAndEnumLabelsMatchCapitalizedRawValues() {
        for section in AppSection.allCases {
            #expect(section.title == section.rawValue.capitalized)
        }
        for check: CheckStatus in [.ok, .warn, .fail, .skip, .unknown("custom_state")] {
            #expect(check.label == check.raw.capitalized)
        }
        for lease: LeaseState in [.held, .stale, .free, .unknown("pending")] {
            #expect(lease.label == lease.raw.capitalized)
        }
        for agent: AgentState in [.running, .idle, .waiting, .error, .stopped, .unknown("booting")] {
            #expect(agent.label == agent.raw.capitalized)
        }
    }

    @Test func healthLevelFooterTextSinglePassMatchesEdgeCases() {
        #expect(HealthLevel.footerText(.attention, attention: ["Queues: no config", "Queues: paused"], count: 2) == "Set up Queues")
        #expect(HealthLevel.footerText(.blocked, attention: ["Board: offline", "Queues: stalled"], count: 2) == "Fix Board +1")
        #expect(HealthLevel.footerText(.attention, attention: ["Queues: no config", "unparsed item"], count: 2) == "2 to set up")
        #expect(HealthLevel.footerText(.blocked, attention: ["Queues: down", "Queues"], count: 2) == "Fix Queues")
        #expect(HealthLevel.footerText(.blocked, attention: [], count: 3) == "3 to fix")
    }

    @Test func domainNoticeDetailPrefersNonEmptyReasonOverSetupMessage() {
        let setup = SetupGuide(action: "connect", detail: "Run abacus init", domain: "board", message: "Setup fallback", step: "board")
        let fromReason = DomainNotice(state: .degraded, reason: "  Live issue\n", howToConnect: nil, setup: setup)
        #expect(fromReason?.detail == "  Live issue ")
        #expect(fromReason?.howToConnect == "Run abacus init")

        let fromSetup = DomainNotice(state: .needsSetup, reason: "", howToConnect: "Use Settings", setup: setup)
        #expect(fromSetup?.detail == "Setup fallback")
        #expect(fromSetup?.howToConnect == "Use Settings")

        #expect(DomainNotice(state: .connected, reason: "ignored", howToConnect: nil, setup: setup) == nil)
    }

    @Test func onboardingSinglePassBuildsExpectedRowsAndRootsSummary() throws {
        let setupJSON = """
        {
          "schema_version": 1,
          "plan_digest": "digest-1",
          "steps": [
            {"domain": "tasks", "step": "workspace", "state": "needed", "message": "none"},
            {"domain": "leases", "step": "actor", "state": "done", "message": "ok"},
            {"domain": "queues", "step": "queues", "state": "optional", "message": "opt"}
          ]
        }
        """
        let overviewJSON = """
        {
          "headline": "Ready",
          "ready": true,
          "bundled": {"embedded": true, "line": "ok", "total": 1, "verified": 1},
          "domain_lines": [
            {"domain": "board", "title": "Board", "state": "connected", "line": "ok"},
            {"domain": "agents", "title": "Agents", "state": "connected", "line": "2 active"}
          ],
          "tools": []
        }
        """
        let setup = try Contract.decoder.decode(SetupReport.self, from: Data(setupJSON.utf8))
        let overview = try Contract.decoder.decode(Overview.self, from: Data(overviewJSON.utf8))

        let onboarding = Onboarding(setup: setup, setupError: nil, overview: overview, roots: ["/Users/a/Code"])
        #expect(!onboarding.blocksApp)
        #expect(!onboarding.needsProjects)
        #expect(onboarding.rows.first(where: { $0.id == "workspace" })?.detail == "Your projects are found in /Users/a/Code.")
        #expect(onboarding.rows.first(where: { $0.id == "board" })?.status == .done)
        #expect(onboarding.rows.first(where: { $0.id == "agents" })?.detail == "2 active")
    }
}
