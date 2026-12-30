import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

@MainActor @Suite struct CompactDomainViewsTests {
    @Test func locationLineSanitizesAndJoinsRepoAndBranch() {
        #expect(CompactDomainFormatting.locationLine(repo: "abacus", branch: "main") == "abacus · main")
        #expect(CompactDomainFormatting.locationLine(repo: "abacus", branch: nil) == "abacus")
        #expect(CompactDomainFormatting.locationLine(repo: "   ", branch: "feat/ios\n") == "feat/ios")
        #expect(CompactDomainFormatting.locationLine(repo: nil, branch: nil) == nil)
    }

    @Test func leaseSubtitleAndSemanticTones() {
        #expect(CompactDomainFormatting.leaseSubtitle(holder: "claude@nucbox", expiresAt: "in 12m") == "claude@nucbox · in 12m")
        #expect(CompactDomainFormatting.leaseSubtitle(holder: "codex", expiresAt: nil) == "codex")
        #expect(CompactDomainFormatting.leaseSubtitle(holder: nil, expiresAt: nil) == nil)

        #expect(CompactDomainFormatting.leaseTone(.held) == .success)
        #expect(CompactDomainFormatting.leaseTone(.stale) == .warning)
        #expect(CompactDomainFormatting.leaseTone(.free) == .neutral)
        #expect(CompactDomainFormatting.leaseTone(.unknown("custom")) == .neutral)
    }

    @Test func rateLimitWindowTitlesFormatDaysAndHours() {
        #expect(RateLimitStrip.windowTitle(nil) == "7 days")
        #expect(RateLimitStrip.windowTitle(1440) == "1 day")
        #expect(RateLimitStrip.windowTitle(10080) == "7 days")
        #expect(RateLimitStrip.windowTitle(60) == "1 hour")
        #expect(RateLimitStrip.windowTitle(300) == "5 hours")
    }
}
