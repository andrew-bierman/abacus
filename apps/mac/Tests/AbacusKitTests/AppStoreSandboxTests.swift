import Foundation
import Testing
@testable import AbacusKit

@Suite struct AppStoreSandboxTests {
    private static func macRoot() -> URL {
        // #filePath is apps/mac/Tests/AbacusKitTests/AppStoreSandboxTests.swift
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
    }

    @Test func appStoreBackendDecodesAllReadEndpointsWithoutSubprocesses() async throws {
        let backend = AppStoreBackend(appVersion: "0.25.0", demo: false)
        #expect(await backend.mode == .spawn)
        await backend.start()

        let version = try await backend.version()
        #expect(version.schemaVersion == 1)
        #expect(version.version == "0.25.0")
        #expect(version.modules.isEmpty)

        let doctor = try await backend.doctor()
        #expect(doctor.schemaVersion == 1)
        #expect(doctor.demo == false)

        let status = try await backend.status()
        #expect(status.schemaVersion == 1)

        let board = try await backend.board()
        #expect(board.state == .notConnected)
        #expect(board.howToConnect != nil)

        let leases = try await backend.leases()
        #expect(leases.state == .notConnected)
        #expect(leases.leases.isEmpty)

        let queues = try await backend.queues()
        #expect(queues.state == .notConnected)

        let agents = try await backend.agents()
        #expect(agents.state == .notConnected)
        #expect(agents.agents.isEmpty)

        let summary = try await backend.tasksSummary()
        #expect(summary.state == .notConnected)
        #expect(summary.counts.total == 0)

        let list = try await backend.taskList(TaskQuery(preset: "open"))
        #expect(list.state == .notConnected)
        #expect(list.rows.isEmpty)
        #expect(list.preset == "open")

        let tree = try await backend.taskTree(TaskQuery(preset: "all"))
        #expect(tree.state == .notConnected)
        #expect(tree.preset == "all")

        let kanban = try await backend.taskBoard(KanbanQuery(group: "status"))
        #expect(kanban.state == .notConnected)
        #expect(kanban.group == "status")

        let graph = try await backend.taskGraph(GraphRequest())
        #expect(graph.state == .notConnected)
        #expect(graph.mode == "whole")

        let history = try await backend.taskHistory(id: "ac-1", limit: 10)
        #expect(history.id == "ac-1")

        let search = try await backend.search(SearchInput(parsing: "demo"), limit: 10)
        #expect(search.query == "demo")
        #expect(search.total == 0)

        let setup = try await backend.setupState()
        #expect(setup.schemaVersion == 1)

        let config = try await backend.configShow()
        #expect(config.schemaVersion == 1)

        let ws = try await backend.workspaces()
        #expect(ws.workspaces.isEmpty)
        #expect(ws.totals.total == 0)

        let suggested = try await backend.suggestedWorkspaces()
        #expect(suggested.workspaces.isEmpty)

        await #expect(throws: AbacusError.self) {
            _ = try await backend.taskDetail(id: "ac-1")
        }

        await #expect(throws: AbacusError.self) {
            _ = try await backend.plan(.close(id: "ac-1", reason: nil))
        }

        let plan = WritePlan(
            change: .close(id: "ac-1", reason: nil),
            digest: String(repeating: "0", count: 64),
            lines: ["close ac-1"]
        )
        let outcome = await backend.apply(plan)
        if case .notApplied(let err) = outcome {
            #expect(err == .tool(code: .unsupported, message: "Local write commands are disabled in the sandboxed App Store build.", retryable: false))
        } else {
            Issue.record("expected .notApplied, got \(outcome)")
        }

        await backend.discard(plan)
        await backend.shutdown()
    }

    @Test func appStoreEntitlementsContainRequiredSandboxKeysAndNoExceptions() throws {
        let url = Self.macRoot().appendingPathComponent("Config/AbacusAppStore.entitlements")
        let data = try Data(contentsOf: url)
        let raw = try PropertyListSerialization.propertyList(from: data, format: nil)
        let dict = try #require(raw as? [String: Any])

        let required = [
            "com.apple.security.app-sandbox",
            "com.apple.security.network.client",
            "com.apple.security.files.user-selected.read-only",
            "com.apple.security.files.bookmarks.app-scope",
        ]
        for key in required {
            #expect(dict[key] as? Bool == true, "Missing or false entitlement: \(key)")
        }
        #expect(dict.keys.allSatisfy { !$0.contains("temporary-exception") && !$0.contains("disable-library-validation") })
    }

    @Test func appStoreInfoPlistHasZeroSparkleKeys() throws {
        let url = Self.macRoot().appendingPathComponent("Config/Info-AppStore.plist")
        let data = try Data(contentsOf: url)
        let raw = try PropertyListSerialization.propertyList(from: data, format: nil)
        let dict = try #require(raw as? [String: Any])

        #expect(dict["ITSAppUsesNonExemptEncryption"] as? Bool == false)
        #expect(dict["LSApplicationCategoryType"] as? String == "public.app-category.developer-tools")
        for key in dict.keys {
            #expect(!key.hasPrefix("SU"), "App Store Info.plist must not contain Sparkle key \(key)")
        }
    }

    @Test func projectYmlDefinesNonSparkleSandboxedAppStoreTarget() throws {
        let url = Self.macRoot().appendingPathComponent("project.yml")
        let text = try String(contentsOf: url, encoding: .utf8)
        let marker = "AbacusMacAppStore:"
        let range = try #require(text.range(of: marker))
        let tail = String(text[range.lowerBound...])
        let masSection = tail.components(separatedBy: "\nschemes:").first ?? tail

        #expect(masSection.contains("Config/AbacusAppStore.entitlements"))
        #expect(masSection.contains("Config/Info-AppStore.plist"))
        #expect(masSection.contains("ENABLE_APP_SANDBOX: YES"))
        #expect(masSection.contains("APP_STORE"))
        #expect(!masSection.contains("Sparkle"))
        #expect(!masSection.contains("Helpers/abacus"))
    }

    @Test func appIconCatalogHasOpaque1024LightDarkAndTintedSlots() throws {
        let iconset = Self.macRoot().appendingPathComponent("Resources/Assets.xcassets/AppIcon.appiconset")
        let contentsData = try Data(contentsOf: iconset.appendingPathComponent("Contents.json"))
        let json = try #require(try JSONSerialization.jsonObject(with: contentsData) as? [String: Any])
        let images = try #require(json["images"] as? [[String: Any]])

        let expectedFiles = [
            "AppIcon-ios-1024.png",
            "AppIcon-ios-dark-1024.png",
            "AppIcon-ios-tinted-1024.png",
        ]
        let filenames = Set(images.compactMap { $0["filename"] as? String })
        for name in expectedFiles {
            #expect(filenames.contains(name), "Contents.json missing \(name)")
            let png = try Data(contentsOf: iconset.appendingPathComponent(name))
            #expect(png.count >= 26)
            // Verify PNG IHDR width == 1024, height == 1024, color_type == 2 (opaque RGB, no alpha)
            let width = png[16..<20].reduce(UInt32(0)) { ($0 << 8) | UInt32($1) }
            let height = png[20..<24].reduce(UInt32(0)) { ($0 << 8) | UInt32($1) }
            let colorType = png[25]
            #expect(width == 1024 && height == 1024, "\(name) dimensions \(width)x\(height) != 1024x1024")
            #expect(colorType == 2, "\(name) must be opaque RGB (color_type=2), got \(colorType)")
        }
    }
}
