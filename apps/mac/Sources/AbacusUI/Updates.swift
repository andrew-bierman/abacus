import Foundation
import Observation
import SwiftUI

/// What the update machinery has to say, kept apart from Sparkle so every state can be previewed and tested. The app
/// shell (`SparkleUpdater`) feeds it; the views only read it.
@MainActor @Observable
public final class UpdateModel {
    public enum Failure: Equatable, Sendable {
        case unreachable   // no network, or GitHub did not answer
        case unverified    // the download did not match its signature: never installed
        case installer     // the update was found but could not be started: nothing was changed
        case other

        /// Sparkle's error domain and codes (SUErrors.h), plus our own pre-flight error. Nil: not a failure (no update, or the
        /// person cancelled).
        public init?(domain: String, code: Int) {
            if domain == NSURLErrorDomain { self = .unreachable; return }
            if domain == Self.ourDomain { self = .installer; return }
            guard domain == "SUSparkleErrorDomain" else { self = .other; return }
            switch code {
            case 1001, 4007: return nil
            case 1002, 2001: self = .unreachable
            case 3000, 3001, 3002: self = .unverified
            case 4004, 4005, 4008, 4012: self = .installer
            default: self = .other
            }
        }
        public static let ourDomain = "local.abacus.mac.update"
    }
    /// Why a ready update waits before relaunching.
    public enum Wait: Equatable, Sendable {
        case applying      // a change is being written
        case reviewing     // the confirm sheet is open
    }
    public enum State: Equatable, Sendable {
        case idle
        case checking
        case available(version: String)
        case upToDate(version: String)
        case failed(Failure)
        case relaunchNeeded(version: String)   // the app on disk is newer than this running copy (a package manager replaced it)
        case deferred(version: String, wait: Wait)
    }

    public private(set) var state: State = .idle
    public private(set) var lastChecked: Date?
    public let appVersion: String
    /// False when the app runs without its updater (a development build): the controls say so and do nothing.
    public let enabled: Bool
    /// Written through to Sparkle by the shell.
    public var automaticChecks: Bool { didSet { if automaticChecks != oldValue { onAutomaticChecks(automaticChecks) } } }
    public var automaticInstall: Bool { didSet { if automaticInstall != oldValue { onAutomaticInstall(automaticInstall) } } }

    /// Why the last update failed, for "Copy Details". Never shown as is.
    public private(set) var detail: String?
    /// True when Homebrew installed this copy: the hint names its command.
    public var brewManaged = false
    /// The version of the bundle on disk, when it is not the running one.
    public private(set) var onDiskVersion: String?
    public var relaunch: () -> Void = {}
    public static let brewCommand = "brew upgrade --cask abacus-app"
    public static let downloadURL = URL(string: "https://github.com/andrew-bierman/abacus/releases/latest")!

    public var checkNow: () -> Void = {}
    /// Opens Sparkle's own sheet (release notes, Install and Relaunch, Skip This Version, Remind Me Later).
    public var showUpdate: () -> Void = {}
    /// Set by the window: why relaunching now would interrupt something, or nil.
    public var busy: () -> Wait? = { nil }
    var onAutomaticChecks: (Bool) -> Void = { _ in }
    var onAutomaticInstall: (Bool) -> Void = { _ in }
    private var held: (() -> Void)?
    private var watcher: Task<Void, Never>?
    private let poll: Duration

    public init(appVersion: String, enabled: Bool = true, automaticChecks: Bool = true, automaticInstall: Bool = false,
                lastChecked: Date? = nil, state: State = .idle, poll: Duration = .seconds(2)) {
        self.appVersion = appVersion
        self.enabled = enabled
        self.automaticChecks = automaticChecks
        self.automaticInstall = automaticInstall
        self.lastChecked = lastChecked
        self.state = state
        self.poll = poll
    }

    /// The shell wires the two toggles to Sparkle after init, so setting the initial values does not echo back.
    public func bind(automaticChecks: @escaping (Bool) -> Void, automaticInstall: @escaping (Bool) -> Void) {
        onAutomaticChecks = automaticChecks
        onAutomaticInstall = automaticInstall
    }

    /// An update waits to be looked at (the indicator shows).
    public var hasUpdate: Bool {
        switch state { case .available, .deferred: true; default: false }
    }

    // MARK: events from the updater

    public var needsRelaunch: Bool { if case .relaunchNeeded = state { true } else { false } }

    /// Dotted numbers compared one by one (0.20.10 is newer than 0.20.9); a part that is not a number counts as 0.
    public static func isNewer(_ a: String, than b: String) -> Bool {
        let aBytes = a.utf8
        let bBytes = b.utf8
        var ai = aBytes.startIndex
        var bi = bBytes.startIndex
        let aEnd = aBytes.endIndex
        let bEnd = bBytes.endIndex

        func nextSegment(_ s: String, _ bytes: String.UTF8View, _ idx: inout String.UTF8View.Index, end: String.UTF8View.Index) -> Int {
            while idx < end, bytes[idx] == 0x2E { // '.'
                bytes.formIndex(after: &idx)
            }
            guard idx < end else { return 0 }
            let segStart = idx
            while idx < end, bytes[idx] != 0x2E {
                bytes.formIndex(after: &idx)
            }
            return Int(s[segStart..<idx]) ?? 0
        }

        while ai < aEnd || bi < bEnd {
            let l = nextSegment(a, aBytes, &ai, end: aEnd)
            let r = nextSegment(b, bBytes, &bi, end: bEnd)
            if l != r { return l > r }
        }
        return false
    }
    /// The shell reports the version of the bundle on disk. A newer one than this process means the app was replaced under
    /// it: starting Sparkle's installer from here fails, so the only honest step is a relaunch.
    public func bundleChecked(onDisk: String?) {
        onDiskVersion = onDisk
        if let onDisk, Self.isNewer(onDisk, than: appVersion) {
            state = .relaunchNeeded(version: onDisk); held = nil; watcher?.cancel()
        } else if needsRelaunch { state = .idle }
    }

    public func checkStarted(userInitiated: Bool) {
        if needsRelaunch { return }
        // A background check never replaces what is on screen; only the person asking sees "Checking".
        if userInitiated, !hasUpdate { state = .checking }
    }
    public func foundUpdate(version: String) {
        if needsRelaunch { return }
        if case .deferred = state { return }
        state = .available(version: version)
    }
    public func noUpdate(userInitiated: Bool) {
        guard !hasUpdate, !needsRelaunch else { return }
        state = userInitiated ? .upToDate(version: appVersion) : .idle
    }
    /// Background checks fail silently; a manual one says what happened, in plain words.
    /// An update that was found but could not be started is always said, whoever asked.
    public func failed(_ failure: Failure, userInitiated: Bool, detail: String? = nil) {
        if needsRelaunch { return }
        if failure == .installer { state = .failed(failure); self.detail = detail; return }
        if hasUpdate { return }
        state = userInitiated ? .failed(failure) : .idle
        if userInitiated { self.detail = detail }
    }

    /// What "Copy Details" puts on the clipboard: for the maintainer, so it is plain text with the technical part.
    public func detailsText(macOS: String = ProcessInfo.processInfo.operatingSystemVersionString, bundlePath: String = Bundle.main.bundlePath) -> String {
        var lines = ["Abacus \(appVersion) (running)", "On disk: \(onDiskVersion ?? appVersion)", "macOS \(macOS)", "Path: \(bundlePath)",
                     "Homebrew: \(brewManaged ? "yes" : "no")"]
        if case .failed(let f) = state { lines.append("Problem: \(f)") }
        if let detail { lines.append("Detail: \(detail)") }
        return lines.joined(separator: "\n")
    }
    public func checked(at date: Date?) { if let date { lastChecked = date } }
    /// The person chose Skip This Version.
    public func skipped() { state = .idle }
    public func installed() { state = .idle; held = nil; watcher?.cancel() }

    /// Sparkle asks before it relaunches. Returns true to wait: the install block runs once nothing is open.
    public func postponeRelaunch(version: String, install: @escaping () -> Void) -> Bool {
        guard let wait = busy() else { return false }
        held = install
        state = .deferred(version: version, wait: wait)
        watcher?.cancel()
        watcher = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: self?.poll ?? .seconds(2))
                guard let self, !Task.isCancelled else { return }
                if let w = self.busy() { if case .deferred(let v, _) = self.state { self.state = .deferred(version: v, wait: w) } }
                else { self.releaseHeld(); return }
            }
        }
        return true
    }
    private func releaseHeld() {
        let go = held
        held = nil
        go?()
    }
}

// MARK: - wording

public extension UpdateModel.State {
    /// The one-line status for Settings and the indicator's help text. Plain words, no jargon.
    var message: LocalizedStringKey? {
        switch self {
        case .idle: nil
        case .checking: "Checking for updates"
        case .available(let v): "Abacus \(v) is available"
        case .upToDate(let v): "You're up to date (\(v))"
        case .failed(.unreachable): "Couldn't reach GitHub. Try again later."
        case .failed(.unverified): "This update could not be verified, so it was not installed. Nothing on your Mac changed. Try again later."
        case .failed(.installer): "The update could not be started, so nothing on your Mac changed. Try again, or download Abacus from GitHub."
        case .relaunchNeeded(let v): "Abacus was updated to \(v). Relaunch to finish."
        case .failed(.other): "Couldn't check for updates. Try again later."
        case .deferred(let v, .applying): "Abacus \(v) is ready. It will restart as soon as the change being applied is done."
        case .deferred(let v, .reviewing): "Abacus \(v) is ready. It will restart once you close the change review."
        }
    }
}

// MARK: - views

/// The sidebar footer's "Update available". A button, never a modal: it opens Sparkle's sheet.
struct UpdateIndicator: View {
    let updates: UpdateModel

    var body: some View {
        if updates.needsRelaunch {
            Button { updates.relaunch() } label: {
                row(symbol: "arrow.clockwise.circle.fill", version: { if case .relaunchNeeded(let v) = updates.state { v } else { nil } }()) {
                    Text("Relaunch to finish")
                }
            }
            .buttonStyle(.plain)
            .disabled(updates.busy() != nil)
            .help(updates.state.message ?? "")
            .accessibilityValue(updates.state.message ?? "")
        } else if updates.hasUpdate {
            Button { updates.showUpdate() } label: {
                row(symbol: "arrow.down.circle.fill", version: version) {
                    if waiting { Text("Update ready") } else { Text("Update available") }
                }
            }
            .buttonStyle(.plain)
            .help(updates.state.message ?? "")
            .accessibilityLabel(waiting ? Text("Update ready") : Text("Update available"))
            .accessibilityValue(updates.state.message ?? "")
            .accessibilityHint("Opens the update window with what is new")
        }
    }
    private var waiting: Bool { if case .deferred = updates.state { true } else { false } }
    private var version: String? {
        switch updates.state { case .available(let v), .deferred(let v, _): v; default: nil }
    }

    /// Icon, one line of title, and the version when it fits: a narrow sidebar drops the version before it wraps the title.
    private func row<Title: View>(symbol: String, version: String?, @ViewBuilder title: () -> Title) -> some View {
        let title = title()
        return HStack(spacing: Space.sm) {
            Image(systemName: symbol).foregroundStyle(.tint).frame(width: IconSize.slot)
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Space.sm) {
                    title.fixedSize()
                    Spacer(minLength: Space.sm)
                    if let version { Text(verbatim: version).foregroundStyle(.secondary).fixedSize() }
                }
                title.lineLimit(1)
            }
        }
        .font(.callout)
        .sidebarFooterRow()
    }
}

/// Settings > Updates: versions, last checked, Check Now and the two toggles.
struct UpdatesSection: View {
    @Bindable var updates: UpdateModel
    let engineIsBuiltIn: Bool
    @Environment(\.openURL) private var openURL

    var body: some View {
        Section("Updates") {
            LabeledContent("Abacus") { Text(verbatim: updates.appVersion) }
            LabeledContent("Engine") {
                if engineIsBuiltIn { Text("\(updates.appVersion) (built in, updates with the app)") } else { Text("Custom location") }
            }
            LabeledContent("Last checked") {
                if let d = updates.lastChecked { Text(d, format: .relative(presentation: .named)) } else { Text("Never") }
            }
            HStack {
                Button("Check Now") { updates.checkNow() }.disabled(!updates.enabled || updates.state == .checking)
                if let m: LocalizedStringKey = updates.state.message { Text(m).font(.footnote).foregroundStyle(.secondary).textSelection(.enabled) }
                if updates.hasUpdate { Button("Show Update") { updates.showUpdate() } }
                if updates.needsRelaunch { Button("Relaunch Abacus") { updates.relaunch() }.disabled(updates.busy() != nil) }
            }
            if case .failed(let f) = updates.state, f != .other {
                HStack {
                    Button("Try Again") { updates.checkNow() }
                    Button("Download from GitHub") { openURL(UpdateModel.downloadURL) }
                    Button("Copy Details") {
                        PlatformClipboard.copy(updates.detailsText())
                    }
                }
                if f == .installer, updates.brewManaged {
                    Text("This copy was installed with Homebrew. You can also update it in Terminal with:").font(.footnote).foregroundStyle(.secondary)
                    Text(verbatim: UpdateModel.brewCommand).font(.footnote.monospaced()).textSelection(.enabled)
                }
            }
            Toggle("Check for updates automatically", isOn: $updates.automaticChecks).disabled(!updates.enabled)
            Toggle("Download and install updates automatically", isOn: $updates.automaticInstall).disabled(!updates.enabled || !updates.automaticChecks)
            Text("Abacus checks GitHub for new versions; nothing else is sent. An update never stops running agents or changes leases: they run on their own. Automatic installs are off unless you turn them on, and an update never restarts the app while a change is open.")
                .font(.footnote).foregroundStyle(.secondary)
            if !updates.enabled {
                Text("This build has no updater (a development build).").font(.footnote).foregroundStyle(.secondary)
            }
        }
    }
}
