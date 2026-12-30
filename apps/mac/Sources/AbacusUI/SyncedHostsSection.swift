import AbacusKit
import Combine
import SwiftUI

/// Displays synced Tailscale / HTTPS hosts and GitHub repositories with one-tap removal.
/// Shared by `WelcomeView` onboarding and `EngineSettingsView` (`Settings > General`).
struct SyncedHostsListView: View {
    let hosts: [SyncedHost]
    let repos: [SyncedGitHubRepo]
    let onRemoveHost: (String) -> Void
    let onRemoveRepo: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            ForEach(hosts) { host in
                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    Image(systemName: host.tailscaleHost != nil ? "bolt.horizontal.circle.fill" : "server.rack")
                        .foregroundStyle(host.enabled ? Tone.success.color : Tone.neutral.color)
                    Text(verbatim: Sanitize.line(host.name)).font(.rowTitle)
                    Text(verbatim: Sanitize.line(host.url)).font(.rowDetail).foregroundStyle(.secondary)
                    Spacer()
                    Button("Remove") {
                        onRemoveHost(host.id)
                    }
                    .linkButtonStyle()
                }
            }
            ForEach(repos) { repo in
                HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                    Image(systemName: "tray.full.fill").foregroundStyle(Tone.neutral.color)
                    Text(verbatim: Sanitize.line(repo.id)).font(.rowDetail).foregroundStyle(.secondary)
                    Spacer()
                    Button("Remove") {
                        onRemoveRepo(repo.id)
                    }
                    .linkButtonStyle()
                }
            }
        }
    }
}

/// Settings section for managing iCloud-synced Tailscale/HTTPS hosts, GitHub repositories,
/// opt-in iCloud Keychain token synchronization, and local security-scoped folder bookmarks.
struct SyncedHostsSettingsSection: View {
    let syncStore: HostConfigSyncStore
    let versions: (app: String, engine: String?)

    @State private var syncedConfig: SyncedConfigPayload
    @State private var savedFolders: [LocalFolderBookmark]
    @State private var addingHost = false
    @State private var pickingFolder = false
    @State private var syncError: String?

    init(syncStore: HostConfigSyncStore = .shared, versions: (app: String, engine: String?)) {
        self.syncStore = syncStore
        self.versions = versions
        _syncedConfig = State(initialValue: syncStore.currentConfig())
        _savedFolders = State(initialValue: syncStore.savedFolderBookmarks())
    }

    private var iCloudKeychainBinding: Binding<Bool> {
        Binding(
            get: { syncedConfig.uiPrefs.syncSecretsViaICloudKeychain },
            set: { enabled in
                syncError = nil
                do {
                    try syncStore.setICloudKeychainSyncEnabled(enabled)
                    reload()
                } catch let err as HostConfigSyncError {
                    syncError = err.userMessage
                } catch {
                    syncError = error.localizedDescription
                }
            }
        )
    }

    var body: some View {
        GroupBox("Add Host") {
            VStack(alignment: .leading, spacing: Space.md) {
                Text("Hosts, GitHub repositories, and interface preferences sync via iCloud. Tokens are stored strictly in Keychain.")
                    .hint()

                if let err = syncError {
                    CopyableMessage(report: ErrorReport.text(message: err, app: versions.app, engine: versions.engine)) {
                        Label { Text(verbatim: err) } icon: {
                            Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Tone.warning.color)
                        }
                    }
                    .panel()
                }

                Toggle("Sync tokens via iCloud Keychain", isOn: iCloudKeychainBinding)

                if !syncedConfig.hosts.isEmpty || !syncedConfig.githubRepos.isEmpty {
                    SyncedHostsListView(
                        hosts: syncedConfig.hosts,
                        repos: syncedConfig.githubRepos,
                        onRemoveHost: { id in
                            syncStore.removeHost(id: id)
                            reload()
                        },
                        onRemoveRepo: { id in
                            syncStore.removeGitHubRepo(id: id)
                            reload()
                        }
                    )
                }

                if !savedFolders.isEmpty {
                    VStack(alignment: .leading, spacing: Space.xs) {
                        ForEach(savedFolders) { folder in
                            HStack(alignment: .firstTextBaseline, spacing: Space.sm) {
                                Image(systemName: "folder.fill").foregroundStyle(Tone.neutral.color)
                                Text(verbatim: Sanitize.line(folder.displayName)).font(.rowTitle)
                                Text(verbatim: Sanitize.line((folder.path as NSString).abbreviatingWithTildeInPath))
                                    .font(.rowDetail)
                                    .foregroundStyle(.secondary)
                                Spacer()
                                Button("Remove") {
                                    syncStore.removeFolderBookmark(path: folder.path)
                                    reload()
                                }
                                .linkButtonStyle()
                            }
                        }
                    }
                }

                HStack(spacing: Space.sm) {
                    Button("Add Host...") { addingHost = true }
                        .buttonStyle(.bordered)
                    Button("Open Local Folder...") { pickingFolder = true }
                        .buttonStyle(.bordered)
                    Spacer()
                }
            }
            .padding(Space.xs)
        }
        .sheet(isPresented: $addingHost) {
            AddHostSheet(syncStore: syncStore, versions: versions) {
                reload()
            }
        }
        .fileImporter(isPresented: $pickingFolder, allowedContentTypes: [.folder]) { result in
            handlePickedFolder(result)
        }
        // iCloud posts this off the main thread.
        .onReceive(NotificationCenter.default.publisher(for: NSUbiquitousKeyValueStore.didChangeExternallyNotification).receive(on: DispatchQueue.main)) { _ in
            syncedConfig = syncStore.mergeRemotePayload()
        }
        .onAppear { reload() } // hosts may have changed on the welcome screen since this was built
    }

    private func reload() {
        syncedConfig = syncStore.currentConfig()
        savedFolders = syncStore.savedFolderBookmarks()
    }

    private func handlePickedFolder(_ result: Result<URL, any Error>) {
        guard case .success(let url) = result else { return }
        syncError = nil
        let accessed = url.startAccessingSecurityScopedResource()
        defer { if accessed { url.stopAccessingSecurityScopedResource() } }
        do {
            try syncStore.saveFolderBookmark(for: url)
            savedFolders = syncStore.savedFolderBookmarks()
        } catch let err as HostConfigSyncError {
            syncError = err.userMessage
        } catch {
            syncError = HostConfigSyncError.bookmarkUnavailable(url.path).userMessage
        }
    }
}

/// Modal sheet for adding a Tailscale / HTTPS host, optional GitHub repository,
/// and opt-in iCloud Keychain synchronization for bearer tokens.
struct AddHostSheet: View {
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
        #if os(macOS)
        .frame(minWidth: Layout.sheetMinWidth, idealWidth: Layout.sheetIdealWidth)
        #endif
    }

    private func save() {
        validationError = nil
        do {
            // Check both addresses before writing anything, so a typo leaves nothing half saved.
            _ = try HostConfigSyncStore.normalizeHostURL(hostURL)
            let repoTrimmed = githubRepo.trimmingCharacters(in: .whitespacesAndNewlines)
            if !repoTrimmed.isEmpty {
                try syncStore.addGitHubRepo(repoTrimmed)
            }
            try syncStore.addHost(
                name: hostName,
                url: hostURL,
                bearerToken: bearerToken.isEmpty ? nil : bearerToken
            )
            // Last: it moves every stored token, including the one just saved.
            try syncStore.setICloudKeychainSyncEnabled(syncSecretsICloud)
            onSaved()
            dismiss()
        } catch let err as HostConfigSyncError {
            validationError = err.userMessage
        } catch {
            validationError = error.localizedDescription
        }
    }
}
