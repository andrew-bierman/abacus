import AbacusKit
import Combine
import SwiftUI

public extension EnvironmentValues {
    /// Brings the first-run screen back (from a tab that has nothing to show yet).
    @Entry var openSetup: () -> Void = {}
    /// Switches the app to invented demo data, and back. Nil where the host cannot (previews, tests).
    @Entry var tryDemo: (() -> Void)?
    @Entry var leaveDemo: (() -> Void)?
}

/// Shown instead of the tabs until Abacus has a workspace: 3-tier onboarding (Explore Demo,
/// Open Local Folder via security-scoped bookmark, Add Host over Tailscale/HTTPS with iCloud sync)
/// plus engine setup checklist and detected project suggestions.
struct WelcomeView: View {
    let model: AppModel
    let syncStore: HostConfigSyncStore
    @Environment(\.tryDemo) private var tryDemo
    @Environment(\.openURL) private var openURL
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    #endif
    private enum Picking { case none, localFolder, projectsFolder, oneProject }
    @State private var picking = false
    @State private var pickingKind = Picking.none
    @State private var addingHost = false
    @State private var bookmarkError: String?
    @State private var syncedConfig: SyncedConfigPayload
    @State private var savedFolders: [LocalFolderBookmark]

    private var isCompactWidth: Bool {
        #if os(iOS)
        horizontalSizeClass == .compact
        #else
        false
        #endif
    }

    static let docs = URL(string: "https://github.com/andrew-bierman/abacus#readme")!
    static let listed = 6

    init(model: AppModel, syncStore: HostConfigSyncStore = .shared) {
        self.model = model
        self.syncStore = syncStore
        _syncedConfig = State(initialValue: syncStore.currentConfig())
        _savedFolders = State(initialValue: syncStore.savedFolderBookmarks())
    }

    var body: some View {
        if let o = model.onboarding {
            ScrollView {
                VStack(alignment: .leading, spacing: Space.xl) {
                    VStack(alignment: .leading, spacing: Space.xs) {
                        Text(LocalizedStringKey(o.headline)).font(.hero).accessibilityAddTraits(.isHeader)
                        Text("Abacus shows your tasks, your coding agents and your team board in one place.").font(.title3).foregroundStyle(.secondary)
                    }
                    if let p = o.problem {
                        CopyableMessage(report: ErrorReport.text(message: p, app: model.versions.app, engine: model.versions.engine)) {
                            Label { Text(verbatim: p) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
                        }
                        .panel()
                    }
                    if let bErr = bookmarkError {
                        CopyableMessage(report: ErrorReport.text(message: bErr, app: model.versions.app, engine: model.versions.engine)) {
                            Label { Text(verbatim: bErr) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
                        }
                        .panel()
                    }
                    onboardingTiers
                    if o.needsProjects, !(model.suggestions.value?.workspaces ?? []).isEmpty { projects }
                    actions(o)
                    GroupBox("Setup") {
                        VStack(alignment: .leading, spacing: Space.md) {
                            ForEach(o.rows) { r in
                                Label {
                                    RowContainer {
                                        Text(LocalizedStringKey(r.title)).font(.sectionTitle)
                                        Text(verbatim: r.detail).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                                    }
                                } icon: { Image(systemName: Self.symbol(r.status)).foregroundStyle(r.status.tone.color) }
                                .accessibilityElement(children: .combine)
                                .accessibilityLabel("\(r.title): \(Self.spoken(r.status)). \(r.detail)")
                            }
                        }.frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .padding(isCompactWidth ? Space.lg : Space.xxl).frame(maxWidth: Layout.readableWidth, alignment: .leading).frame(maxWidth: .infinity)
            }
            .fileImporter(isPresented: $picking, allowedContentTypes: [.folder]) { result in
                handlePickedFolder(result)
            }
            .sheet(isPresented: $addingHost) {
                AddHostSheet(syncStore: syncStore, versions: model.versions) {
                    reloadSyncState()
                }
                #if os(iOS)
                .presentationDetents([.medium, .large])
                .presentationDragIndicator(.visible)
                #endif
            }
            .onReceive(NotificationCenter.default.publisher(for: NSUbiquitousKeyValueStore.didChangeExternallyNotification).receive(on: DispatchQueue.main)) { _ in
                syncedConfig = syncStore.mergeRemotePayload()
            }
        }
    }

    private func reloadSyncState() {
        syncedConfig = syncStore.currentConfig()
        savedFolders = syncStore.savedFolderBookmarks()
    }

    private func choose(_ kind: Picking) {
        bookmarkError = nil
        pickingKind = kind
        picking = true
    }

    /// Sandboxed builds (iOS/iPadOS and Mac App Store, whether using `AppStoreBackend` or a sandbox
    /// fleet backend) do not spawn a local CLI helper to persist `roots`, so saving the security-scoped
    /// folder bookmark dismisses onboarding directly.
    static func shouldDismissWelcomeOnLocalFolder(
        api: any AbacusAPI,
        supportsSubprocesses: Bool = PlatformCapabilities.supportsSubprocesses
    ) -> Bool {
        !supportsSubprocesses || api is AppStoreBackend
    }

    private func handlePickedFolder(_ result: Result<URL, any Error>) {
        guard case .success(let url) = result else { return }
        bookmarkError = nil
        let accessed = url.startAccessingSecurityScopedResource()
        defer { if accessed { url.stopAccessingSecurityScopedResource() } }
        do {
            try syncStore.saveFolderBookmark(for: url)
            savedFolders = syncStore.savedFolderBookmarks()
            PlatformHaptics.success()
        } catch let err as HostConfigSyncError {
            bookmarkError = err.userMessage
            PlatformHaptics.warning()
        } catch {
            bookmarkError = HostConfigSyncError.bookmarkUnavailable(url.path).userMessage
            PlatformHaptics.warning()
        }

        if Self.shouldDismissWelcomeOnLocalFolder(api: model.api) {
            model.welcomeDismissed = true
        } else if model.onboarding?.problem == nil {
            let key = pickingKind == .oneProject ? "tracker_dir" : "roots"
            Task { await model.write.start(.configSet(key: key, value: url.path)) }
        }
    }

    /// 3-tier onboarding: Explore Demo (in-process zero binary), Open Local Folder (sandbox bookmark),
    /// and Add Host (Tailscale / HTTPS URL synced via iCloud KVS + Keychain tokens).
    @ViewBuilder var onboardingTiers: some View {
        VStack(alignment: .leading, spacing: Space.md) {
            if let tryDemo {
                tierRow(systemImage: "sparkles") {
                    Text("Explore Demo").font(.sectionTitle)
                    Text("Tour live Factory lanes, agent heartbeats, and quota pace bars with zero setup.")
                        .font(.rowDetail).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                } action: {
                    Button("Explore Demo") {
                        PlatformHaptics.selection()
                        tryDemo()
                    }
                        .buttonStyle(.borderedProminent)
                        .controlSize(.large)
                        .keyboardShortcut(.defaultAction)
                        .help("Explore Abacus with simulated Factory lanes and quota pace bars. Nothing on your Mac is read.")
                }
            }

            tierRow(systemImage: "folder.badge.plus") {
                Text("Open Local Folder").font(.sectionTitle)
                Text("Pick a folder with .tickets, tasks.json, or Markdown tasks. Saved with a sandbox bookmark.")
                    .font(.rowDetail).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            } action: {
                Button("Open Local Folder...") { choose(.localFolder) }
                    .buttonStyle(.bordered)
                    .controlSize(.large)
                    .accessibilityHint("Choose a local folder. Abacus reads its tasks and changes nothing until you confirm.")
            }

            if !savedFolders.isEmpty {
                VStack(alignment: .leading, spacing: Space.xs) {
                    ForEach(savedFolders.prefix(Self.listed)) { folder in
                        HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                            Image(systemName: "folder.fill").foregroundStyle(Tone.neutral.color)
                            Text(verbatim: Sanitize.line(folder.displayName)).font(.rowTitle)
                            Text(verbatim: Sanitize.line((folder.path as NSString).abbreviatingWithTildeInPath))
                                .font(.rowDetail)
                                .foregroundStyle(.secondary)
                            Spacer()
                        }
                    }
                }
            }

            tierRow(systemImage: "network") {
                Text("Add Host").font(.sectionTitle)
                Text("Connect a remote host over Tailscale or HTTPS. Hosts and repos sync via iCloud; tokens stay in Keychain.")
                    .font(.rowDetail).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            } action: {
                Button("Add Host...") { addingHost = true }
                    .buttonStyle(.bordered)
                    .controlSize(.large)
                    .accessibilityHint("Add a remote Tailscale or HTTPS host and optional GitHub repository.")
            }

            if !syncedConfig.hosts.isEmpty || !syncedConfig.githubRepos.isEmpty {
                SyncedHostsListView(
                    hosts: syncedConfig.hosts,
                    repos: syncedConfig.githubRepos,
                    onRemoveHost: { id in
                        syncStore.removeHost(id: id)
                        reloadSyncState()
                    },
                    onRemoveRepo: { id in
                        syncStore.removeGitHubRepo(id: id)
                        reloadSyncState()
                    }
                )
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .panel()
    }

    @ViewBuilder
    private func tierRow<Content: View, Action: View>(
        systemImage: String,
        @ViewBuilder content: () -> Content,
        @ViewBuilder action: () -> Action
    ) -> some View {
        if isCompactWidth {
            VStack(alignment: .leading, spacing: Space.sm) {
                HStack(alignment: .top, spacing: Space.md) {
                    Image(systemName: systemImage)
                        .font(.sectionTitle)
                        .foregroundStyle(Tone.neutral.color)
                        .frame(width: IconSize.slot)
                    VStack(alignment: .leading, spacing: Space.xxs) {
                        content()
                    }
                }
                action()
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        } else {
            HStack(alignment: .center, spacing: Space.md) {
                Image(systemName: systemImage)
                    .font(.sectionTitle)
                    .foregroundStyle(Tone.neutral.color)
                    .frame(width: IconSize.slot)
                VStack(alignment: .leading, spacing: Space.xxs) {
                    content()
                }
                Spacer()
                action()
            }
        }
    }

    /// What was found in the usual project folders. Nothing here writes: a button opens the review sheet.
    @ViewBuilder var projects: some View {
        let found = model.suggestions.value?.workspaces ?? []
        VStack(alignment: .leading, spacing: Space.md) {
            if model.suggestions.isLoading && model.suggestions.value == nil {
                Label { Text("Looking for your projects") } icon: { ProgressView().controlSize(.small) }
            } else if !found.isEmpty {
                Text("Projects found: \(found.count)").font(.sectionTitle)
                VStack(alignment: .leading, spacing: Space.sm) {
                    ForEach(found.prefix(Self.listed)) { w in
                        HStack(alignment: .firstTextBaseline, spacing: Space.md) {
                            RowContainer {
                                Text(verbatim: Sanitize.line(w.name)).font(.rowTitle)
                                Text(verbatim: Sanitize.line((w.dir as NSString).abbreviatingWithTildeInPath)).font(.rowDetail).foregroundStyle(.secondary)
                            }
                            Spacer()
                            if w.state == "ready" { Text("\(w.open) open").font(.counter).foregroundStyle(.secondary) }
                        }
                        .accessibilityElement(children: .combine)
                    }
                    if found.count > Self.listed { Text("and \(found.count - Self.listed) more").foregroundStyle(.secondary) }
                }
                if let roots = model.suggestions.value?.roots, !roots.isEmpty {
                    Button("Show all of them") { Task { await model.write.start(.configSet(key: "roots", value: roots.joined(separator: ":"))) } }
                        .buttonStyle(.borderedProminent).controlSize(.large)
                        .accessibilityHint("Shows what Abacus will remember. Nothing is written until you confirm it.")
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading).panel()
    }

    @ViewBuilder func actions(_ o: Onboarding) -> some View {
        if !o.needsProjects {
            HStack(spacing: Space.md) {
                Button {
                    switch o.next {
                    case .retry: Task { await model.reconnect(); await model.refreshSetup() }
                    case .setup(let s): Task { await model.write.start(.setup(step: s)) }
                    case .open, .projects: model.welcomeDismissed = true
                    }
                } label: { Text(LocalizedStringKey(o.nextTitle)) }
                    .buttonStyle(.borderedProminent).controlSize(.large)
                    .accessibilityHint("Nothing is written until you review and confirm it.")
            }
        }
        if isCompactWidth {
            VStack(alignment: .leading, spacing: Space.sm) {
                secondaryActionLinks(o)
            }
        } else {
            HStack(spacing: Space.lg) {
                secondaryActionLinks(o)
            }
        }
    }

    @ViewBuilder private func secondaryActionLinks(_ o: Onboarding) -> some View {
        if o.problem == nil {
            if o.needsProjects, !(model.suggestions.value?.workspaces ?? []).isEmpty {
                Button("Choose another folder...") { choose(.projectsFolder) }.linkButtonStyle()
            }
            Button("Open just one project...") { choose(.oneProject) }.linkButtonStyle()
                .help("Use a single project's tasks instead of all of them")
        }
        if o.problem != nil { Button("Check the details") { model.showDiagnostics() }.linkButtonStyle().help("Open Settings > Doctor") }
        Button("Read the guide") { openURL(Self.docs) }.linkButtonStyle()
        Button("Skip for now") { model.welcomeDismissed = true }.linkButtonStyle()
    }

    static func symbol(_ s: Onboarding.Status) -> String {
        switch s { case .done: "checkmark.circle.fill"; case .todo: "circle.dashed"; case .optional: "circle"; case .unavailable: "exclamationmark.triangle.fill" }
    }
    static func spoken(_ s: Onboarding.Status) -> String {
        switch s { case .done: "done"; case .todo: "to do"; case .optional: "optional"; case .unavailable: "not available" }
    }
}
