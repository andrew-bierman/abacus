import Foundation
import Testing
@testable import AbacusKit

/// Guardrails keeping `AbacusKit` and `AbacusUI` portable to iOS / iPadOS targets (Refs #403).
/// Any macOS-only API (`AppKit`, `NSPasteboard`, `NSWorkspace`, `Process`, `Pipe`) must stay
/// isolated inside `#if canImport(AppKit)` or `#if os(macOS)` guards with cross-platform shims.
@Suite struct PortabilityTests {
    private static func sourcesDir(_ target: String) -> URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Sources/\(target)")
    }

    private static func swiftFiles(in target: String) throws -> [(path: String, text: String)] {
        let root = sourcesDir(target)
        let names = (FileManager.default.enumerator(atPath: root.path)?.allObjects as? [String] ?? [])
            .filter { $0.hasSuffix(".swift") }
            .sorted()
        return try names.map { ($0, try String(contentsOf: root.appendingPathComponent($0), encoding: .utf8)) }
    }

    @Test func abacusKitNeverImportsUIFrameworksAndGuardsSubprocessAPIs() throws {
        let files = try Self.swiftFiles(in: "AbacusKit")
        #expect(files.count >= 15)

        let allowedProcessFiles: Set<String> = ["Runner.swift", "Serve/ServeTransport.swift"]
        for (path, text) in files {
            #expect(!text.contains("import AppKit"), "AbacusKit/\(path) must not import AppKit")
            #expect(!text.contains("import UIKit"), "AbacusKit/\(path) must not import UIKit")
            #expect(!text.contains("import SwiftUI"), "AbacusKit/\(path) must not import SwiftUI")

            if text.contains("Process()") || text.contains("Pipe()") {
                #expect(
                    allowedProcessFiles.contains(path),
                    "AbacusKit/\(path) uses Process/Pipe outside approved guarded files"
                )
                #expect(
                    text.contains("#if os(macOS)"),
                    "AbacusKit/\(path) must guard Process/Pipe under #if os(macOS)"
                )
            }
        }
    }

    @Test func abacusUIGuardsEveryAppKitImportAndCentralizesClipboardAndWorkspace() throws {
        let files = try Self.swiftFiles(in: "AbacusUI")
        #expect(files.count >= 15)

        let allowedAppKitFiles: Set<String> = ["Platform.swift", "Relauncher.swift", "TasksTable.swift"]
        for (path, text) in files {
            let lines = text.components(separatedBy: .newlines)
            for (idx, line) in lines.enumerated() {
                let trimmed = line.trimmingCharacters(in: .whitespaces)
                if trimmed == "import AppKit" {
                    #expect(
                        allowedAppKitFiles.contains(path),
                        "AbacusUI/\(path):\(idx + 1) imports AppKit outside guarded platform files"
                    )
                    let prev = idx > 0 ? lines[idx - 1].trimmingCharacters(in: .whitespaces) : ""
                    #expect(
                        prev == "#if canImport(AppKit)",
                        "AbacusUI/\(path):\(idx + 1) must guard `import AppKit` with `#if canImport(AppKit)`"
                    )
                }
            }

            if text.contains("NSPasteboard") {
                #expect(path == "Platform.swift", "AbacusUI/\(path) must use PlatformClipboard instead of NSPasteboard")
            }
            if text.contains("NSWorkspace") || text.contains("NSApp.") {
                #expect(path == "Relauncher.swift", "AbacusUI/\(path) must keep NSWorkspace/NSApp inside Relauncher.swift")
            }
            if text.contains(".buttonStyle(.link)") {
                #expect(path == "Platform.swift", "AbacusUI/\(path) must use linkButtonStyle() instead of macOS-only .buttonStyle(.link)")
            }
            if text.contains(".alternatingRowBackgrounds(") {
                #expect(path == "Platform.swift", "AbacusUI/\(path) must use platformNoAlternatingRowBackgrounds()")
            }
        }
    }

    @Test func packageManifestDeclaresIOS18Platform() throws {
        let packageSwift = try String(
            contentsOf: Self.sourcesDir("AbacusKit")
                .deletingLastPathComponent()
                .deletingLastPathComponent()
                .appendingPathComponent("Package.swift"),
            encoding: .utf8
        )
        #expect(packageSwift.contains(".iOS(.v18)"), "Package.swift must declare .iOS(.v18) platform support")
    }

    @Test func crossPlatformAbacusKitTypesWorkWithoutSubprocesses() throws {
        let env = CLIRunner.scrubbedEnvironment(
            from: ["HOME": "/Users/demo", "DYLD_INSERT_LIBRARIES": "evil", "XDG_CONFIG_HOME": "/Users/demo/.config"],
            trackerDir: "/Users/demo/project"
        )
        #expect(env["HOME"] == "/Users/demo")
        #expect(env["XDG_CONFIG_HOME"] == "/Users/demo/.config")
        #expect(env["ABACUS_BD_DIR"] == "/Users/demo/project")
        #expect(env["DYLD_INSERT_LIBRARIES"] == nil)

        let card = ProbeCardPayload(
            id: "ios-check",
            title: "iOS Ready",
            collectedAt: "2026-12-28T22:00:00Z",
            blocks: [ProbeCardBlock(type: .badge, label: "Portable", tone: "ok")]
        )
        #expect(throws: Never.self) {
            try card.validate()
        }
    }
}
