#if !APP_STORE
import AbacusUI
import AppKit
import Foundation
import Security
import Sparkle

/// Sparkle behind `UpdateModel`. Sparkle owns checking, downloading, signature verification, the update window
/// (release notes, Install and Relaunch, Skip This Version, Remind Me Later) and the install. This file only keeps
/// scheduled checks quiet (an indicator, never a window), tells the model what happened, and holds a relaunch while
/// a change is open.
@MainActor
final class SparkleUpdater: NSObject, SPUUpdaterDelegate, @preconcurrency SPUStandardUserDriverDelegate {
    let model: UpdateModel
    private var controller: SPUStandardUpdaterController!
    private var manual = false
    private let relauncher = Relauncher()

    /// A development build (`swift run`) has no feed in its bundle: the model is created disabled and Sparkle never starts.
    static var isConfigured: Bool { Bundle.main.object(forInfoDictionaryKey: "SUFeedURL") is String }

    init(appVersion: String) {
        let configured = Self.isConfigured
        model = UpdateModel(appVersion: appVersion, enabled: configured)
        super.init()
        guard configured else { return }
        controller = SPUStandardUpdaterController(startingUpdater: false, updaterDelegate: self, userDriverDelegate: self)
        let u = controller.updater
        model.automaticChecks = u.automaticallyChecksForUpdates
        model.automaticInstall = u.automaticallyDownloadsUpdates
        model.checked(at: u.lastUpdateCheckDate)
        model.bind(
            automaticChecks: { [weak u] in u?.automaticallyChecksForUpdates = $0 },
            automaticInstall: { [weak u] in u?.automaticallyDownloadsUpdates = $0 })
        model.brewManaged = Self.isBrewManaged
        model.relaunch = { [weak self] in self?.relaunch() }
        model.checkNow = { [weak self] in
            guard let self, !self.refreshBundle() else { return }
            self.manual = true; self.controller.checkForUpdates(nil)
        }
        model.showUpdate = model.checkNow
        refreshBundle()
        NotificationCenter.default.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { _ = self?.refreshBundle() }
        }
        controller.startUpdater()
        // A quiet look at launch, unless one ran in the last six hours (Sparkle then repeats about daily).
        if u.automaticallyChecksForUpdates, Date().timeIntervalSince(u.lastUpdateCheckDate ?? .distantPast) > 6 * 3600 {
            u.checkForUpdatesInBackground()
        }
    }

    // MARK: SPUUpdaterDelegate (Sparkle calls these on the main actor)

    /// Homebrew (or anything else) can replace the app on disk while this copy runs; Sparkle's installer then cannot start from
    /// here ("An error occurred while launching the installer"). Say so first and skip the check.
    @discardableResult
    private func refreshBundle() -> Bool {
        let plist = NSDictionary(contentsOf: Bundle.main.bundleURL.appendingPathComponent("Contents/Info.plist"))
        model.bundleChecked(onDisk: plist?["CFBundleVersion"] as? String)
        return model.needsRelaunch
    }

    private func relaunch() {
        guard model.busy() == nil else { return }
        relauncher.relaunch(at: Bundle.main.bundleURL)
    }

    static var isBrewManaged: Bool {
        ["/opt/homebrew/Caskroom/abacus-app", "/usr/local/Caskroom/abacus-app"].contains { FileManager.default.fileExists(atPath: $0) }
    }

    private static func calm(_ text: String) -> NSError {
        NSError(domain: UpdateModel.Failure.ourDomain, code: 1, userInfo: [NSLocalizedDescriptionKey: text])
    }

    func updater(_ updater: SPUUpdater, mayPerform updateCheck: SPUUpdateCheck) throws {
        if refreshBundle() { throw Self.calm("Abacus was updated on disk. Relaunch it to finish.") }
    }

    /// Sparkle's launcher needs an authorization reference first; a process that cannot get one (its app was replaced under it)
    /// would otherwise end in Sparkle's own "launching the installer" alert.
    func updater(_ updater: SPUUpdater, shouldProceedWithUpdate updateItem: SUAppcastItem, updateCheck: SPUUpdateCheck) throws {
        var ref: AuthorizationRef?
        let status = AuthorizationCreate(nil, nil, [], &ref)
        if let ref { AuthorizationFree(ref, []) }
        guard status == errAuthorizationSuccess else {
            model.failed(.installer, userInitiated: true, detail: "AuthorizationCreate \(status)")
            throw Self.calm("Abacus can't start the update from this window. Relaunch Abacus and try again, or download the latest version from GitHub.")
        }
    }

    func updater(_ updater: SPUUpdater, didFindValidUpdate item: SUAppcastItem) {
        model.foundUpdate(version: item.displayVersionString)
    }

    func updaterDidNotFindUpdate(_ updater: SPUUpdater, error: Error) {
        model.noUpdate(userInitiated: manual)
    }

    func updater(_ updater: SPUUpdater, didAbortWithError error: Error) {
        let ns = error as NSError
        guard let failure = UpdateModel.Failure(domain: ns.domain, code: ns.code) else { return } // no update, or cancelled
        var detail = "\(ns.domain) \(ns.code): \(ns.localizedDescription)"
        if let u = ns.userInfo[NSUnderlyingErrorKey] as? NSError { detail += " (\(u.domain) \(u.code))" }
        model.failed(failure, userInitiated: manual, detail: detail)
    }

    func updater(_ updater: SPUUpdater, didFinishUpdateCycleFor updateCheck: SPUUpdateCheck, error: Error?) {
        model.checked(at: updater.lastUpdateCheckDate)
        manual = false
    }

    func updater(_ updater: SPUUpdater, userDidMake choice: SPUUserUpdateChoice, forUpdate item: SUAppcastItem, state: SPUUserUpdateState) {
        if choice == .skip { model.skipped() }
    }

    func updater(_ updater: SPUUpdater, shouldPostponeRelaunchForUpdate item: SUAppcastItem, untilInvokingBlock installHandler: @escaping () -> Void) -> Bool {
        model.postponeRelaunch(version: item.displayVersionString) { installHandler() }
    }

    func updaterWillRelaunchApplication(_ updater: SPUUpdater) { model.installed() }

    // MARK: SPUStandardUserDriverDelegate: scheduled checks never open a window

    var supportsGentleScheduledUpdateReminders: Bool { true }

    func standardUserDriverShouldHandleShowingScheduledUpdate(_ update: SUAppcastItem, andInImmediateFocus immediateFocus: Bool) -> Bool { false }

    func standardUserDriverWillHandleShowingUpdate(_ handleShowingUpdate: Bool, forUpdate update: SUAppcastItem, state: SPUUserUpdateState) {
        if !state.userInitiated { model.foundUpdate(version: update.displayVersionString) }
    }
}
#else
import AbacusUI
import Foundation

/// App Store builds receive updates from the Mac App Store and never link Sparkle.
@MainActor
final class SparkleUpdater: NSObject {
    let model: UpdateModel
    static var isConfigured: Bool { false }
    static var isBrewManaged: Bool { false }

    init(appVersion: String) {
        model = UpdateModel(appVersion: appVersion, enabled: false)
        super.init()
    }
}
#endif
