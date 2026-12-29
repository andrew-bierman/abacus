import AbacusKit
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
    private enum Picking { case none, localFolder, projectsFolder, oneProject }
    @State private var picking = false
    @State private var pickingKind = Picking.none
    @State private var addingHost = false
    @State private var bookmarkError: String?
    @State private var syncedConfig: SyncedConfigPayload
    @State private var savedFolders: [LocalFolderBookmark]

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
                .padding(Space.xxl).frame(maxWidth: Layout.readableWidth, alignment: .leading).frame(maxWidth: .infinity)
            }
            .fileImporter(isPresented: $picking, allowedContentTypes: [.folder]) { result in
                handlePickedFolder(result)
            }
            .sheet(isPresented: $addingHost) {
                AddHostSheet(syncStore: syncStore, versions: model.versions) {
                    reloadSyncState()
                }
            }
            .onReceive(NotificationCenter.default.publisher(for: NSUbiquitousKeyValueStore.didChangeExternallyNotification)) { _ in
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

    private func handlePickedFolder(_ result: Result<URL, any Error>) {
        guard case .success(let url) = result else { return }
        bookmarkError = nil
        let accessed = url.startAccessingSecurityScopedResource()
        defer { if accessed { url.stopAccessingSecurityScopedResource() } }
        do {
            try syncStore.saveFolderBookmark(for: url)
            savedFolders = syncStore.savedFolderBookmarks()
        } catch let err as HostConfigSyncError {
            bookmarkError = err.userMessage
        } catch {
            bookmarkError = HostConfigSyncError.bookmarkUnavailable(url.path).userMessage
        }

        if model.api is AppStoreBackend {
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
                    Button("Explore Demo") { tryDemo() }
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
                VStack(alignment: .leading, spacing: Space.xs) {
                    ForEach(syncedConfig.hosts) { host in
                        HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                            Image(systemName: host.tailscaleHost != nil ? "bolt.horizontal.circle.fill" : "server.rack")
                                .foregroundStyle(Tone.success.color)
                            Text(verbatim: Sanitize.line(host.name)).font(.rowTitle)
                            Text(verbatim: Sanitize.line(host.url)).font(.rowDetail).foregroundStyle(.secondary)
                            Spacer()
                            Button("Remove") {
                                syncStore.removeHost(id: host.id)
                                reloadSyncState()
                            }
                            .buttonStyle(.link)
                        }
                    }
                    ForEach(syncedConfig.githubRepos) { repo in
                        HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                            Image(systemName: "tray.full.fill").foregroundStyle(Tone.neutral.color)
                            Text(verbatim: Sanitize.line(repo.id)).font(.rowDetail).foregroundStyle(.secondary)
                            Spacer()
                            Button("Remove") {
                                syncStore.removeGitHubRepo(id: repo.id)
                                reloadSyncState()
                            }
                            .buttonStyle(.link)
                        }
                    }
                }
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
        HStack(spacing: Space.lg) {
            if o.problem == nil {
                if o.needsProjects, !(model.suggestions.value?.workspaces ?? []).isEmpty {
                    Button("Choose another folder...") { choose(.projectsFolder) }.buttonStyle(.link)
                }
                Button("Open just one project...") { choose(.oneProject) }.buttonStyle(.link)
                    .help("Use a single project's tasks instead of all of them")
            }
            if o.problem != nil { Button("Check the details") { model.showDiagnostics() }.buttonStyle(.link).help("Open Settings > Doctor") }
            Button("Read the guide") { openURL(Self.docs) }.buttonStyle(.link)
            Button("Skip for now") { model.welcomeDismissed = true }.buttonStyle(.link)
        }
    }

    static func symbol(_ s: Onboarding.Status) -> String {
        switch s { case .done: "checkmark.circle.fill"; case .todo: "circle.dashed"; case .optional: "circle"; case .unavailable: "exclamationmark.triangle.fill" }
    }
    static func spoken(_ s: Onboarding.Status) -> String {
        switch s { case .done: "done"; case .todo: "to do"; case .optional: "optional"; case .unavailable: "not available" }
    }
}

/// Modal sheet for Tier 3 onboarding: add a Tailscale / HTTPS host, optional GitHub repo,
/// and opt-in iCloud Keychain synchronization for bearer tokens.
private struct AddHostSheet: View {
    let syncStore: HostConfigSyncStore
    let versions: (app: String, engine: String?)
    let onSaved: () -> Void
    @Environment(\.dismiss) private var dismiss

    @State private var hostName = ""
    @State private var hostURL = ""
    @State private var bearerToken = ""
    @State private var githubRepo = ""
    @State private var syncSecretsICloud: Bool
    @State private var validationError: String?

    init(syncStore: HostConfigSyncStore, versions: (app: String, engine: String?), onSaved: @escaping () -> Void) {
        self.syncStore = syncStore
        self.versions = versions
        self.onSaved = onSaved
        _syncSecretsICloud = State(initialValue: syncStore.currentConfig().uiPrefs.syncSecretsViaICloudKeychain)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.lg) {
            Text("Add Remote Host").font(.sectionTitle)
            Text("Hosts, GitHub repositories, and interface preferences sync via iCloud. Tokens are stored strictly in Keychain.")
                .font(.rowDetail)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)

            if let err = validationError {
                CopyableMessage(report: ErrorReport.text(message: err, app: versions.app, engine: versions.engine)) {
                    Label { Text(verbatim: err) } icon: { Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color) }
                }
                .panel()
            }

            Form {
                TextField("Host name", text: $hostName)
                TextField("Tailscale or HTTPS URL", text: $hostURL)
                LabeledContent("Bearer token (optional)") {
                    SecureField("", text: $bearerToken).labelsHidden()
                }
                TextField("GitHub repository (optional)", text: $githubRepo)
                Toggle("Sync tokens via iCloud Keychain", isOn: $syncSecretsICloud)
            }
            .formStyle(.grouped)

            HStack {
                Spacer()
                Button("Cancel") { dismiss() }
                Button("Save Host") { save() }
                    .buttonStyle(.borderedProminent)
                    .disabled(hostName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || hostURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .padding(Space.xl)
        .frame(minWidth: Layout.sheetMinWidth, idealWidth: Layout.sheetIdealWidth)
    }

    private func save() {
        validationError = nil
        do {
            try syncStore.setICloudKeychainSyncEnabled(syncSecretsICloud)
            try syncStore.addHost(
                name: hostName,
                url: hostURL,
                bearerToken: bearerToken.isEmpty ? nil : bearerToken
            )
            let repoTrimmed = githubRepo.trimmingCharacters(in: .whitespacesAndNewlines)
            if !repoTrimmed.isEmpty {
                try syncStore.addGitHubRepo(repoTrimmed)
            }
            onSaved()
            dismiss()
        } catch let err as HostConfigSyncError {
            validationError = err.userMessage
        } catch {
            validationError = error.localizedDescription
        }
    }
}
