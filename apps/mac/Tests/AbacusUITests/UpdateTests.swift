import Foundation
import Testing
@testable import AbacusUI

@MainActor private final class RunCount { var n = 0 }

@MainActor @Suite struct UpdateModelTests {
    func model(_ state: UpdateModel.State = .idle) -> UpdateModel { UpdateModel(appVersion: "0.17.0", state: state, poll: .milliseconds(10)) }

    @Test func aScheduledCheckNeverShowsCheckingOrAFailure() {
        let m = model()
        m.checkStarted(userInitiated: false); #expect(m.state == .idle)
        m.failed(.unreachable, userInitiated: false); #expect(m.state == .idle)
        m.noUpdate(userInitiated: false); #expect(m.state == .idle)
    }

    @Test func aManualCheckSaysWhatHappened() {
        let m = model()
        m.checkStarted(userInitiated: true); #expect(m.state == .checking)
        m.noUpdate(userInitiated: true); #expect(m.state == .upToDate(version: "0.17.0"))
        m.checkStarted(userInitiated: true)
        m.failed(.unreachable, userInitiated: true); #expect(m.state == .failed(.unreachable))
        m.failed(.unverified, userInitiated: true); #expect(m.state == .failed(.unverified))
    }

    @Test func anAvailableUpdateSurvivesLaterQuietChecksAndSkipClearsIt() {
        let m = model()
        m.foundUpdate(version: "0.18.0")
        #expect(m.hasUpdate)
        m.noUpdate(userInitiated: false); m.failed(.other, userInitiated: true)
        #expect(m.state == .available(version: "0.18.0"))
        m.skipped(); #expect(m.state == .idle && !m.hasUpdate)
    }

    @Test func theWordsAreThePlainOnes() {
        #expect(UpdateModel.State.idle.message == nil)
        for s in [UpdateModel.State.checking, .available(version: "1"), .upToDate(version: "1"), .failed(.unreachable), .failed(.unverified), .failed(.installer), .relaunchNeeded(version: "1"), .failed(.other),
                  .deferred(version: "1", wait: .applying), .deferred(version: "1", wait: .reviewing)] { #expect(s.message != nil) }
    }

    @Test func sparkleErrorsMapToPlainFailures() {
        typealias F = UpdateModel.Failure
        #expect(F(domain: NSURLErrorDomain, code: -1009) == .unreachable)
        #expect(F(domain: "SUSparkleErrorDomain", code: 2001) == .unreachable)
        #expect(F(domain: "SUSparkleErrorDomain", code: 3001) == .unverified)
        #expect(F(domain: "SUSparkleErrorDomain", code: 4005) == .installer)   // "An error occurred while launching the installer"
        #expect(F(domain: "SUSparkleErrorDomain", code: 4012) == .installer)
        #expect(F(domain: F.ourDomain, code: 1) == .installer)
        #expect(F(domain: "SUSparkleErrorDomain", code: 1001) == nil && F(domain: "SUSparkleErrorDomain", code: 4007) == nil)
        #expect(F(domain: "SUSparkleErrorDomain", code: 1000) == .other && F(domain: "Other", code: 1) == .other)
    }

    @Test func versionsCompareNumberByNumber() {
        #expect(UpdateModel.isNewer("0.20.2", than: "0.20.1") && UpdateModel.isNewer("0.20.10", than: "0.20.9"))
        #expect(!UpdateModel.isNewer("0.20.1", than: "0.20.1") && !UpdateModel.isNewer("0.20", than: "0.20.0") && !UpdateModel.isNewer("0.19.9", than: "0.20.1"))
    }

    @Test func aBundleNewerThanTheRunningAppSaysRelaunchInsteadOfOfferingAnUpdate() {
        let m = model()   // running 0.17.0
        m.bundleChecked(onDisk: "0.17.1")
        #expect(m.state == .relaunchNeeded(version: "0.17.1") && m.needsRelaunch && !m.hasUpdate)
        m.foundUpdate(version: "0.18.0"); m.checkStarted(userInitiated: true); m.failed(.installer, userInitiated: true); m.noUpdate(userInitiated: true)
        #expect(m.state == .relaunchNeeded(version: "0.17.1"))
        m.bundleChecked(onDisk: "0.17.0"); #expect(m.state == .idle)
    }

    @Test func anInstallerFailureIsAlwaysSaidAndKeepsItsDetailsForCopying() {
        let m = model(.available(version: "0.18.0"))
        m.brewManaged = true
        m.failed(.installer, userInitiated: false, detail: "SUSparkleErrorDomain 4005: raw words")
        #expect(m.state == .failed(.installer) && m.state.message != nil)
        let text = m.detailsText(macOS: "15.5", bundlePath: "/Applications/Abacus.app")
        #expect(text.contains("Abacus 0.17.0 (running)") && text.contains("Homebrew: yes") && text.contains("4005") && text.contains("installer"))
    }

    @Test func relaunchGoesAheadWhenNothingIsOpen() {
        let m = model()
        var ran = 0
        #expect(m.postponeRelaunch(version: "0.18.0") { ran += 1 } == false)
        #expect(ran == 0)  // Sparkle relaunches itself when told not to wait
    }

    @Test func relaunchWaitsForAChangeThenRuns() async {
        let m = model()
        var wait: UpdateModel.Wait? = .applying
        m.busy = { wait }
        let ran = RunCount()
        #expect(m.postponeRelaunch(version: "0.18.0") { ran.n += 1 })
        #expect(m.state == .deferred(version: "0.18.0", wait: .applying))
        wait = .reviewing
        // Wait for the watcher's next look, not for a fixed time: a loaded CI machine can hold its task far longer than 60 ms.
        #expect(await eventually { m.state == .deferred(version: "0.18.0", wait: .reviewing) })
        #expect(ran.n == 0)
        wait = nil
        #expect(await eventually { ran.n == 1 })
    }

    @Test func togglesReachTheUpdater() {
        let m = model()
        var seen: [String] = []
        m.bind(automaticChecks: { seen.append("checks=\($0)") }, automaticInstall: { seen.append("install=\($0)") })
        m.automaticInstall = true; m.automaticChecks = false; m.automaticChecks = false
        #expect(seen == ["install=true", "checks=false"])
    }

    @Test func updatesAreCheckedAutomaticallyAndInstalledOnlyByChoice() {
        let m = UpdateModel(appVersion: "0.17.0")
        #expect(m.automaticChecks && !m.automaticInstall)
    }
}

@Suite struct UpdateConfigTests {
    static var plist: [String: Any] {
        let url = ViewSource.root.appendingPathComponent("Config/Info.plist")
        let data = (try? Data(contentsOf: url)) ?? Data()
        return (try? PropertyListSerialization.propertyList(from: data, format: nil)) as? [String: Any] ?? [:]
    }

    @Test func theFeedAndPublicKeyAreInTheInfoPlist() throws {
        #expect(Self.plist["SUFeedURL"] as? String == "https://github.com/andrew-bierman/abacus/releases/latest/download/appcast.xml")
        let key = try #require(Self.plist["SUPublicEDKey"] as? String)
        #expect(Data(base64Encoded: key)?.count == 32) // an Ed25519 public key
        #expect(Self.plist["SUEnableAutomaticChecks"] as? Bool == true)
        #expect(Self.plist["SUAutomaticallyUpdate"] == nil) // automatic install stays the person's choice
    }

    @Test func theBundleVersionIsTheReleaseVersion() {
        // Sparkle compares CFBundleVersion; the release workflow stamps both keys with the release's X.Y.Z.
        #expect(Self.plist["CFBundleVersion"] as? String == "$(CURRENT_PROJECT_VERSION)")
        #expect(Self.plist["CFBundleShortVersionString"] as? String == "$(MARKETING_VERSION)")
    }
}
