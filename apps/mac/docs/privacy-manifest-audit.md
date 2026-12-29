# Privacy Manifest Audit & Build-Flavor Breakdown (`PrivacyInfo.xcprivacy`)

- **Scope audited:** `apps/mac/Sources/` (`AbacusKit`, `AbacusUI`, `AbacusMac`, `AbacusTestSupport`), `apps/mac/Config/`, `apps/mac/project.yml`, `apps/mac/Package.swift`, and `apps/mac/Package.resolved` (commit baseline `origin/main` `5f4e9e90`).
- **Template artifact:** [`PrivacyInfo.xcprivacy.template`](./PrivacyInfo.xcprivacy.template) (validated via `plutil -lint` and `apps/mac/scripts/validate_store_metadata.py`).
- **Related issue & design docs:** `#337` (Mac App Store / TestFlight blockers vs Developer ID distribution), `docs/platforms.md`, and `docs/design/2026-12-20-thin-abacus.md`.

---

## 1. Executive Summary

| Apple Privacy Manifest Key | Declared Value | Audit Finding |
|---|---|---|
| `NSPrivacyTracking` | `false` | Abacus has zero ad SDKs, zero analytics SDKs, zero cross-app identifiers, and no tracking domains. |
| `NSPrivacyTrackingDomains` | `[]` | No outbound tracking endpoints exist anywhere in `AbacusKit`, `AbacusUI`, or `AbacusMac`. |
| `NSPrivacyCollectedDataTypes` | `[]` | **Data Not Collected.** All task/agent data stays local or on user-configured private hosts. Synced hosts/repos stay in the user's private iCloud KVS container; tokens stay in Apple Keychain. |
| `NSPrivacyAccessedAPITypes` | `NSPrivacyAccessedAPICategoryUserDefaults` (`CA92.1`) | Only UserDefaults required-reason APIs are directly called by Abacus Swift sources. File timestamps, disk space, system boot time, and active keyboards have **0 direct required-reason calls** in `apps/mac/Sources/`. |

---

## 2. Exhaustive Required-Reason API Scan (`apps/mac/Sources/`)

Every file in `apps/mac/Sources/` was scanned against all five Apple Required-Reason API categories ([Apple TN3169 / Describing use of required reason API](https://developer.apple.com/documentation/bundleresources/privacy_manifest_files/describing_use_of_required_reason_api)).

### 2.1 User Defaults (`NSPrivacyAccessedAPICategoryUserDefaults`) — **REQUIRED (`CA92.1`)**

Abacus reads and writes only its own app-scoped preferences and window restoration state, matching Apple reason **`CA92.1`** (*"Access info from same app, per documentation"*). No foreign app or system-global `UserDefaults(suiteName:)` domain is read.

| File & Lines | Symbol / API | Keys & Purpose | Build Flavors |
|---|---|---|---|
| `apps/mac/Sources/AbacusMac/AbacusMacApp.swift:19-22` | `UserDefaults.standard` (`string(forKey:)`, `bool(forKey:)`) | Reads `binaryPath` (custom `abacus` helper override) and `demo` (demo mode toggle) at launch in `makeStore()`. | Both (`binaryPath` unused in `-DAPP_STORE`) |
| `apps/mac/Sources/AbacusMac/AbacusMacApp.swift:93-95` | `UserDefaults.standard` (`set(_:forKey:)`) | Persists `binaryPath` and `demo` when user updates Settings via `apply(_:)`. | Both |
| `apps/mac/Sources/AbacusKit/HostConfigSyncStore.swift:347-363, 400, 421` | `UserDefaultsBookmarkBacking` (`UserDefaults.standard` `data(forKey:)`, `set(_:forKey:)`, `removeObject(forKey:)`) | Persists machine-local security-scoped folder bookmarks under key `abacus.local.folderBookmarks.v1` (explicitly kept out of iCloud KVS because bookmarks are device-local). | Both |
| `apps/mac/Sources/AbacusUI/RootView.swift:17` | `@SceneStorage("abacus.restoration")` | Per-window SwiftUI scene restoration JSON (`Restoration`: active section, filters, project filter, scope, inspector visibility — never task text, never secrets). | Both |

> **WidgetKit / App Group note:** When the future WidgetKit / Control Center extension (see [`widget-control-center-spec.md`](./widget-control-center-spec.md)) introduces a shared `UserDefaults(suiteName:)` App Group suite (`group.com.andrewbierman.abacus`), add reason **`1C8F.1`** (*"Access info from apps, app extensions, and App Clips that are members of the same App Group"*) alongside `CA92.1` in both the app and widget extension manifests.

### 2.2 File Timestamp APIs (`NSPrivacyAccessedAPICategoryFileTimestamp`) — **NOT REQUIRED (0 calls)**

Scanned for `FileManager.attributesOfItem(atPath:)`, `URLResourceKey.contentModificationDateKey`, `creationDateKey`, `fileModificationDate`, `fileCreationDate`, `stat`, `fstat`, `fstatat`, `lstat`, `getattrlist`, `getattrlistbulk`, `fgetattrlist`, `getattrlistat`.

All `FileManager` and file-URL calls in `apps/mac/Sources/` were audited and confirmed **not** to access file timestamps:

| File & Lines | Symbol / API | Actual Usage | Timestamp API? |
|---|---|---|---|
| `apps/mac/Sources/AbacusKit/Runner.swift:61-62` | `FileManager.default.fileExists(atPath:isDirectory:)`, `isExecutableFile(atPath:)` | Verifies `Contents/Helpers/abacus` or configured binary exists and is executable before spawn. | No |
| `apps/mac/Sources/AbacusMac/SparkleUpdater.swift:59` | `NSDictionary(contentsOf:)` | Reads `Contents/Info.plist` key `CFBundleVersion` to detect out-of-band Homebrew Cask upgrades while running (`#if !APP_STORE` only). | No |
| `apps/mac/Sources/AbacusMac/SparkleUpdater.swift:70` | `FileManager.default.fileExists(atPath:)` | Checks whether `/opt/homebrew/Caskroom/abacus-app` or `/usr/local/Caskroom/abacus-app` exists to display the right Homebrew hint (`#if !APP_STORE` only). | No |
| `apps/mac/Sources/AbacusKit/HostConfigSyncStore.swift:716-720, 766-770` | `URL.bookmarkData(options:includingResourceValuesForKeys:nil)`, `URL(resolvingBookmarkData:...)` | Creates/resolves security-scoped folder bookmarks with `includingResourceValuesForKeys: nil` (no timestamp keys requested). | No |
| `apps/mac/Sources/AbacusMac/AbacusMacApp.swift:277, 281` | `String.write(toFile:)`, `Data.write(to:)` | Opt-in `--snapshot=PATH.png` debug screenshot writer. | No |
| `apps/mac/Sources/AbacusUI/PerfBench.swift:115` | `Data.write(to:options:.atomic)` | Opt-in `--perf-bench=PATH` JSON benchmark output writer. | No |

**Conclusion:** Do **not** declare `NSPrivacyAccessedAPICategoryFileTimestamp` in Abacus's app-level `PrivacyInfo.xcprivacy`. (Note: Sparkle 2.10.1 declares its own `FileTimestamp` reason inside `Sparkle.framework` for Developer ID builds; see Section 4.)

### 2.3 Disk Space APIs (`NSPrivacyAccessedAPICategoryDiskSpace`) — **NOT REQUIRED (0 calls)**

Scanned for `volumeAvailableCapacityKey`, `volumeAvailableCapacityForImportantUsageKey`, `volumeAvailableCapacityForOpportunisticUsageKey`, `volumeTotalCapacityKey`, `attributesOfFileSystem(forPath:)`, `systemFreeSize`, `systemSize`, `statfs`, `statvfs`, `fstatfs`, `fstatvfs`.

**Result:** **0 occurrences** across `apps/mac/Sources/`. Host memory/CPU/load metrics shown in `HostStrip` (`apps/mac/Sources/AbacusUI/DomainViews.swift:180-217`) come exclusively from JSON decoded from the engine's `agents` report (`HostVitals`), not from Swift filesystem/disk-space syscalls.

### 2.4 System Boot Time & `ProcessInfo` APIs (`NSPrivacyAccessedAPICategorySystemBootTime`) — **NOT REQUIRED (0 direct calls)**

Scanned for `ProcessInfo.processInfo.systemUptime`, `mach_absolute_time`, `mach_continuous_time`, `clock_gettime`, `sysctl`, and all `ProcessInfo` references:

| File & Lines | Symbol / API | Actual Usage | Required-Reason API? |
|---|---|---|---|
| `apps/mac/Sources/AbacusKit/Runner.swift:77` | `ProcessInfo.processInfo.environment` | Default base environment input to `CLIRunner.scrubbedEnvironment(from:trackerDir:)` allowlist (`HOME`, `TMPDIR`, `USER`, `LANG`, `SHELL`, `LC_*`, `XDG_*`). | No |
| `apps/mac/Sources/AbacusKit/Serve/ServeTransport.swift:43` | `ProcessInfo.processInfo.environment` | Default base environment input to `ProcessTransport` allowlist for `abacus serve --stdio`. | No |
| `apps/mac/Sources/AbacusMac/AbacusMacApp.swift:21` | `ProcessInfo.processInfo.environment["ABACUS_MAC_DEMO"]` | Checks launch environment variable to activate Demo Mode for automated tests/screenshots. | No |
| `apps/mac/Sources/AbacusUI/Updates.swift:145` | `ProcessInfo.processInfo.operatingSystemVersionString` | Formats macOS version string only when user explicitly clicks **Copy Details** after an update failure. | No |
| `apps/mac/Sources/AbacusMac/AbacusMacApp.swift:272` | `ContinuousClock()` | Measures 60-second settle timeout inside `--snapshot` CLI capture mode. | No direct symbol (Swift stdlib) |
| `apps/mac/Sources/AbacusUI/PerfBench.swift:39, 60, 66` | `ContinuousClock()` | Measures step durations and 5 ms main-actor heartbeat stalls inside `--perf-bench` CLI benchmark mode. | No direct symbol (Swift stdlib) |

> **Contingency note on `ContinuousClock`:** Apple's required-reason list covers direct calls to `systemUptime`, `mach_absolute_time()`, and `mach_continuous_time()`. Swift's `ContinuousClock` lives in `libswift_Concurrency.dylib` and does not emit direct boot-time symbol imports in the app binary. If a future Xcode Privacy Report flags `ContinuousClock`, either declare `NSPrivacyAccessedAPICategorySystemBootTime` with reason **`35F9.1`** (*"Measure time elapsed between events within the app"*) or gate `PerfBench` / `Snapshot` behind `#if !APP_STORE`.

### 2.5 Active Keyboards (`NSPrivacyAccessedAPICategoryActiveKeyboards`) — **NOT REQUIRED (0 calls)**

Scanned for `UITextInputMode.activeInputModes` and `activeInputModes`: **0 occurrences** across `apps/mac/Sources/`.

---

## 3. Adjacent Security & Privacy-Relevant APIs (App Review Reference)

These APIs are **not** Apple Required-Reason APIs, but are audited here for App Store privacy nutrition labels, export compliance, and security review:

| API Surface | Exact Citations | Data Handled & Guardrails |
|---|---|---|
| **Apple Keychain** (`SecItemAdd`, `SecItemCopyMatching`, `SecItemDelete`) | `AbacusKit/HostConfigSyncStore.swift:256, 277, 295` (`service: "com.andrewbierman.abacus.sync"`) | Stores optional remote host bearer tokens (`abacus.host.<id>.bearer`) and GitHub PAT (`abacus.github.pat`). Uses `kSecAttrAccessibleAfterFirstUnlock`; `kSecAttrSynchronizable` (iCloud Keychain) defaults to **`false`** (opt-in only, `HostConfigSyncStore.swift:74`). Secrets never touch `UserDefaults` or `NSUbiquitousKeyValueStore`. |
| **iCloud Key-Value Storage** (`NSUbiquitousKeyValueStore`) | `AbacusKit/HostConfigSyncStore.swift:161-177, 399`, `AbacusUI/WelcomeView.swift:86` | Stores non-secret `SyncedConfigPayload` (`abacus.sync.config.v1`: host display names, normalized `http(s)` URLs, Tailscale hostnames, `owner/repo` GitHub slugs, UI preferences). Embedded URL credentials (`user:pass@host`) are rejected by `normalizeHostURL` (`HostConfigSyncStore.swift:508-510`). |
| **Security-Scoped Bookmarks** | `AbacusKit/HostConfigSyncStore.swift:716-720, 766-770`, `AbacusUI/WelcomeView.swift:106-107` | Created exclusively from user-selected `.fileImporter` folders with `.withSecurityScope` on macOS, paired with `startAccessingSecurityScopedResource()` / `stopAccessingSecurityScopedResource()`. Stored only in local `UserDefaults`, never synced via iCloud. |
| **System Clipboard** (`NSPasteboard` / `UIPasteboard`) | `AbacusUI/Platform.swift:14-26` | Write-only copy triggered by explicit user action (Copy error, Copy report in Doctor, Copy command in Unreadable Projects, Probe Card `copy` action). No silent background clipboard reads. |
| **Subprocess Execution & Authorization** (Developer ID only) | `AbacusKit/Runner.swift:101`, `AbacusKit/Serve/ServeTransport.swift:58`, `AbacusMac/SparkleUpdater.swift:85` (`AuthorizationCreate`), `AbacusUI/Relauncher.swift:48` (`NSWorkspace.shared.openApplication`) | Excluded from `AbacusMacAppStore` via `#if APP_STORE` (`AbacusMacApp.swift:52-55`, `SparkleUpdater.swift:1, 134-150`, `Platform.swift:36-41`). |

---

## 4. Sparkle 2.10.1 Privacy Manifest Alignment

- **Pinned dependency:** `Sparkle` `2.10.1` (`revision ab7d71291238df6e0492143b120c9b696a35f603` in `apps/mac/Package.resolved`).
- **Target linkage:**
  - `AbacusMacApp` (Developer ID): links `Sparkle` (`apps/mac/project.yml:22-24`) and configures `SUFeedURL`, `SUPublicEDKey`, `SUEnableAutomaticChecks`, `SUScheduledCheckInterval = 86400`, `SUAllowsAutomaticUpdates`, `SUVerifyUpdateBeforeExtraction = true` (`apps/mac/Config/Info.plist:19-32`).
  - `AbacusMacAppStore` (MAS): **does not link `Sparkle`** (`apps/mac/project.yml:69-108`) and compiles the no-op stub in `SparkleUpdater.swift:134-150`; `Config/Info-AppStore.plist` omits all `SU*` keys.
- **Manifest ownership & merging rules:**
  - Since Sparkle 2.6.0 (including 2.10.1), `Sparkle.framework` ships its own embedded `Resources/PrivacyInfo.xcprivacy` declaring `NSPrivacyTracking = false`, `NSPrivacyCollectedDataTypes = []`, and Sparkle's own internal required-reason API usage (`NSPrivacyAccessedAPICategoryUserDefaults` `CA92.1` for `SU*` keys, `NSPrivacyAccessedAPICategoryFileTimestamp` `C617.1` for bundle update staging, and `NSPrivacyAccessedAPICategoryDiskSpace` `E174.1` for pre-extraction disk checks).
  - Per Apple's privacy manifest aggregation rules, **Abacus's app-level `PrivacyInfo.xcprivacy` MUST NOT duplicate Sparkle's `FileTimestamp` or `DiskSpace` declarations**. Each binary declares only the APIs it directly calls; Xcode's **Generate Privacy Report** aggregates the host app and embedded frameworks into one combined report for Developer ID archives, while `AbacusMacAppStore` archives omit Sparkle entirely and report only Abacus's own `UserDefaults` (`CA92.1`) declaration.

---

## 5. Architectural Breakdown for `#337`: Developer ID + Sparkle vs Sandboxed MAS Build Flavor

Issue `#337` tracked the four blockers preventing Mac App Store / TestFlight distribution (`local.abacus.mac` placeholder bundle ID, missing export compliance & privacy manifest, unsandboxed subprocesses + Sparkle, and missing MAS assets). The repository now defines two distinct XcodeGen targets in `apps/mac/project.yml` reflecting a dual-flavor architecture:

| Dimension | Developer ID Flavor (`AbacusMacApp`) | Sandboxed MAS Flavor (`AbacusMacAppStore`) |
|---|---|---|
| **Distribution Channel** | Signed, notarized universal `.dmg`, GitHub Releases, Homebrew Cask (`abacus-app`), Sparkle delta updates | Mac App Store / TestFlight (`Config/ExportOptions-AppStore.plist`, team `666HGMV2LU`) |
| **Bundle Identifier** | `local.abacus.mac` | `com.andrewbierman.abacus` |
| **Info.plist** | `apps/mac/Config/Info.plist` (`SUFeedURL`, `SUPublicEDKey`, etc.) | `apps/mac/Config/Info-AppStore.plist` (`ITSAppUsesNonExemptEncryption = false`, `LSApplicationCategoryType = public.app-category.developer-tools`) |
| **Entitlements / Sandbox** | Hardened Runtime only; **no App Sandbox** (required to spawn extracted tools & read arbitrary project roots) | App Sandbox + Hardened Runtime (`apps/mac/Config/AbacusAppStore.entitlements`: `app-sandbox`, `network.client`, `files.user-selected.read-only`, `files.bookmarks.app-scope`) |
| **Compile Flag** | *(none)* | `-DAPP_STORE` (`SWIFT_ACTIVE_COMPILATION_CONDITIONS`) |
| **Engine Backend** | `AdaptiveBackend` → `ServeBackend` (`abacus serve --stdio` via `ProcessTransport`) with `AbacusClient` (`CLIRunner`) spawn fallback; embeds `Contents/Helpers/abacus` | `AbacusMacApp.makeAppStoreEngine`: `DemoBackend` (in-process 1-click Demo Mode) or `AppStoreBackend` (zero-subprocess schema-v1 shell guiding users to connect HTTPS/Tailscale hosts, GitHub repos, or bookmarked local folders) |
| **Auto-Updates** | Sparkle 2.10.1 (`SparkleUpdater.swift:1-132`), EdDSA-verified `appcast.xml` + delta updates, Homebrew Caskroom detection | Mac App Store updates only (`SparkleUpdater.swift:134-150` stub; Sparkle framework not linked) |
| **Filesystem Access** | User-configured `roots` / `tracker_dir`, `~/.abacus` shared with CLI/TUI, `$ABACUS_HOME/tools` unpacked sidecars | Containerized `HOME` (`~/Library/Containers/com.andrewbierman.abacus/Data`) + user-selected `.fileImporter` security-scoped bookmarks |
| **Write Gate Behavior** | Full plan-confirm-apply over `abacus serve --stdio` (`plan.*` → `WriteSheet` scroll-to-end → `apply` with digest & 10-min TTL) | Local subprocess writes disabled (`AppStoreBackend.plan`/`apply` return `.unsupported`); Demo Mode previews plans honestly and refuses apply |
| **Privacy Manifest** | App `PrivacyInfo.xcprivacy` (`UserDefaults CA92.1`) + aggregated `Sparkle.framework/Resources/PrivacyInfo.xcprivacy` | App `PrivacyInfo.xcprivacy` (`UserDefaults CA92.1`) only |

### Remaining Gates Before Any Live MAS / TestFlight Submission (`#337`)

Per `docs/design/2026-12-20-thin-abacus.md` (Section 7) and this audit, the following gates remain before `AbacusMacAppStore` should ever be submitted to App Review:

1. **Bundle the manifest into the app target:** Copy [`PrivacyInfo.xcprivacy.template`](./PrivacyInfo.xcprivacy.template) to `apps/mac/Resources/PrivacyInfo.xcprivacy` (so `project.yml`'s `Resources` copy phase bundles it into both `AbacusMacApp` and `AbacusMacAppStore`), then run Xcode's **Product > Archive > Generate Privacy Report** on both schemes to verify zero undeclared required-reason API warnings.
2. **Real-world remote / bookmark data path:** `AppStoreBackend` currently returns `not-connected` schema-v1 reports unless Demo Mode is active. Before shipping a production MAS release (as opposed to internal catalog evaluation), wire either:
   - Remote HTTPS/Tailscale probe client + GitHub API task reader (zero subprocesses, using `HostConfigSyncStore` + Keychain tokens), **or**
   - The thin sandboxed Viewer edition analyzed in `docs/design/2026-12-20-thin-abacus.md` (bundled `Helpers/abacus` + `Helpers/bd` signed with `com.apple.security.app-sandbox` + `com.apple.security.inherit`, read-only enforced in engine code, zero runtime tool unpacking).
3. **Interactive `NSOpenPanel` / `.fileImporter` verification:** Verify security-scoped bookmark creation and persistence across relaunches in a signed sandboxed archive (the earlier spike exercised LaunchServices `open -a` grants only).
4. **Export compliance on Developer ID:** Optionally add `ITSAppUsesNonExemptEncryption = false` to `Config/Info.plist` for parity with `Config/Info-AppStore.plist` (already present on the MAS target).
5. **License compatibility review:** Abacus is licensed under **GPL-3.0** (`LICENSE`). Verify GPL-3.0 / App Store Terms of Service licensing compatibility (dual-licensing or copyright-holder exception as sole copyright owner) before any public App Store distribution.
6. **App Store Connect provisioning & screenshots:** Register `com.andrewbierman.abacus` under team `666HGMV2LU`, verify iCloud KVS container entitlements if iCloud sync is enabled in the MAS entitlements file (`com.apple.developer.ubiquity-kvstore-identifier`), and capture 1280×800 / 2560×1600 macOS App Store screenshots in light and dark appearance.

---

## 6. App Store Privacy Nutrition Label Summary

Based on the code audit above, the App Store Connect **App Privacy** questionnaire for `com.andrewbierman.abacus` is:

- **Do you or your third-party partners collect data from this app?** → **No, we do not collect data from this app.**
- **Justification:**
  - All local folder reads stay on-device inside the macOS App Sandbox.
  - Remote host connections (Tailscale / HTTPS) and GitHub repository queries communicate directly between the user's Mac and endpoints explicitly entered by the user; Bierman Collective operates no relay, analytics, or telemetry server.
  - Optional iCloud Key-Value Storage (`NSUbiquitousKeyValueStore`) and opt-in iCloud Keychain (`kSecAttrSynchronizable`) store user configuration strictly in the user's private Apple iCloud account, which is inaccessible to the developer and exempt from App Store data-collection disclosure under Apple's App Privacy guidelines.
