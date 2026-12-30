@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct UnreadableAndDesignEquatableTests {
    @Test func projectAttentionExcludeDeduplicatesExistingPaths() {
        #expect(ProjectAttention.exclude(adding: "/a/b", to: []) == "/a/b")
        #expect(ProjectAttention.exclude(adding: "/a/b", to: ["/a/b"]) == "/a/b")
        #expect(ProjectAttention.exclude(adding: "/c/d", to: ["/a/b"]) == "/a/b:/c/d")
    }

    @Test func unreadableProjectsSheetGuardsMacMinWidthAndUsesIOSDetents() throws {
        let source = try String(
            contentsOf: ViewSource.root.appendingPathComponent("Sources/AbacusUI/UnreadableProjects.swift"),
            encoding: .utf8
        )
        #expect(source.contains("#if os(macOS)"))
        #expect(source.contains(".frame(minWidth: Layout.sheetMinWidth, minHeight: Layout.sheetMinHeight)"))
        #expect(source.contains(".presentationDetents([.medium, .large])"))
        #expect(source.contains(".presentationDragIndicator(.visible)"))
    }
}
