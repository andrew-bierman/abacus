@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

/// Previews are compiled with the app (`xcodebuild` and `swift build` both build `Previews.swift`), so a preview that
/// stops compiling fails the build. What a build cannot see is a screen that has none.
@MainActor @Suite struct PreviewTests {
    static var source: String { (try? String(contentsOf: ViewSource.root.appendingPathComponent("Sources/AbacusUI/Previews.swift"), encoding: .utf8)) ?? "" }

    @Test func everyScreenHasALightAndADarkPreview() {
        let s = Self.source
        #expect(s.hasPrefix("#if DEBUG") && s.hasSuffix("#endif\n"))          // never part of a release build
        for section in AppSection.allCases {
            for scheme in ["light", "dark"] {
                #expect(s.contains("#Preview(\"\(section.title) \(scheme)\")"), "no \(scheme) preview for \(section.title)")
                #expect(s.contains("RootView(model: PreviewModels.model(.\(section.rawValue)))"), "\(section.title) previews the wrong screen")
            }
        }
        for extra in ["Confirm sheet", "Expired plan", "App settings", "Update available", "Update up to date", "Update error", "Update install error", "Update relaunch", "Update deferred"] {
            for scheme in ["light", "dark"] { #expect(s.contains("#Preview(\"\(extra) \(scheme)\")"), "\(extra) \(scheme)") }
        }
        #expect(s.components(separatedBy: "preferredColorScheme(.dark)").count - 1 == s.components(separatedBy: "preferredColorScheme(.light)").count - 1)
    }

    @Test func previewDataComesFromTheRecordedDemoTranscript() async throws {
        let m = PreviewModels.model(.tasks)
        await m.refresh(.tasks)
        #expect(m.tasks.value?.rows.isEmpty == false && m.isDemo)
        let flow = PreviewModels.review()
        await flow.start(.close(id: "ac-12", reason: nil))
        guard case .review(let p) = flow.phase else { Issue.record("\(flow.phase)"); return }
        #expect(p.demo && (PlanExpiry.remaining(p.expiresAt, now: .now) ?? 0) > 500)
        let expired = PreviewModels.review(expiresIn: -5)
        await expired.start(.close(id: "ac-12", reason: nil))
        expired.tick(now: .now)
        guard case .finished(.replan) = expired.phase else { Issue.record("\(expired.phase)"); return }
    }
}
