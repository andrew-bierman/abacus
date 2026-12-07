import AbacusUI
import Foundation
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
        model.checkNow = { [weak self] in self?.manual = true; self?.controller.checkForUpdates(nil) }
        model.showUpdate = { [weak self] in self?.manual = true; self?.controller.checkForUpdates(nil) }
        controller.startUpdater()
        // A quiet look at launch, unless one ran in the last six hours (Sparkle then repeats about daily).
        if u.automaticallyChecksForUpdates, Date().timeIntervalSince(u.lastUpdateCheckDate ?? .distantPast) > 6 * 3600 {
            u.checkForUpdatesInBackground()
        }
    }

    // MARK: SPUUpdaterDelegate (Sparkle calls these on the main actor)

    func updater(_ updater: SPUUpdater, didFindValidUpdate item: SUAppcastItem) {
        model.foundUpdate(version: item.displayVersionString)
    }

    func updaterDidNotFindUpdate(_ updater: SPUUpdater, error: Error) {
        model.noUpdate(userInitiated: manual)
    }

    func updater(_ updater: SPUUpdater, didAbortWithError error: Error) {
        let ns = error as NSError
        if ns.domain == SUSparkleErrorDomain, ns.code == Int(SUError.noUpdateError.rawValue) { return } // not a failure
        model.failed(Self.failure(domain: ns.domain, code: ns.code), userInitiated: manual)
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

    /// Network trouble is "couldn't reach GitHub"; a bad signature or archive is "could not be verified".
    nonisolated static func failure(domain: String, code: Int) -> UpdateModel.Failure {
        if domain == NSURLErrorDomain { return .unreachable }
        guard domain == SUSparkleErrorDomain else { return .other }
        switch SUError(rawValue: OSStatus(code)) {
        case .signatureError?, .validationError?, .unarchivingError?: return .unverified
        case .downloadError?, .appcastError?: return .unreachable
        default: return .other
        }
    }
}
