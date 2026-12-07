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
        case other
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

    public func checkStarted(userInitiated: Bool) {
        // A background check never replaces what is on screen; only the person asking sees "Checking".
        if userInitiated, !hasUpdate { state = .checking }
    }
    public func foundUpdate(version: String) {
        if case .deferred = state { return }
        state = .available(version: version)
    }
    public func noUpdate(userInitiated: Bool) {
        guard !hasUpdate else { return }
        state = userInitiated ? .upToDate(version: appVersion) : .idle
    }
    /// Background checks fail silently; a manual one says what happened, in plain words.
    public func failed(_ failure: Failure, userInitiated: Bool) {
        if hasUpdate { return }
        state = userInitiated ? .failed(failure) : .idle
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
        if updates.hasUpdate {
            Button { updates.showUpdate() } label: {
                HStack(spacing: 6) {
                    Image(systemName: "arrow.down.circle.fill").foregroundStyle(.tint)
                    if waiting { Text("Update ready") } else { Text("Update available") }
                    Spacer()
                    if case .available(let v) = updates.state { Text(verbatim: v).foregroundStyle(.secondary) }
                    if case .deferred(let v, _) = updates.state { Text(verbatim: v).foregroundStyle(.secondary) }
                }
                .padding(.horizontal, 12).padding(.vertical, 8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(updates.state.message ?? "")
            .accessibilityLabel(waiting ? Text("Update ready") : Text("Update available"))
            .accessibilityValue(updates.state.message ?? "")
            .accessibilityHint("Opens the update window with what is new")
        }
    }
    private var waiting: Bool { if case .deferred = updates.state { true } else { false } }
}

/// Settings > Updates: versions, last checked, Check Now and the two toggles.
struct UpdatesSection: View {
    @Bindable var updates: UpdateModel
    let engineIsBuiltIn: Bool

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
                if let m: LocalizedStringKey = updates.state.message { Text(m).font(.footnote).foregroundStyle(.secondary) }
                if updates.hasUpdate { Button("Show Update") { updates.showUpdate() } }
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
