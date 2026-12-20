---
title: Thin Abacus - core engine, tracker layer, Developer ID app, and a sandboxed Viewer
type: plan
date: 2026-12-20
execution: none
status: proposal (docs and a throwaway spike; nothing in the product changes)
---

# Thin Abacus

Owner's ask: keep the simple install, put the tracker behind [taskstore](https://github.com/andrew-bierman/taskstore), and find
out whether an App Sandbox compliant app for the Mac App Store is feasible. Evidence labels are the roadmap's: **[code]**,
**[doc]**, **[spike]** (run for this note, section 5), **[proposal]**, **[unverified]**.

## 1. Decisions this note keeps, and the one it adjusts

Kept, not reopened:

- The Mac app is a notarized Developer ID app, hardened runtime, **no App Sandbox, no entitlements**, updated by Sparkle, shipped as
  dmg and Homebrew cask ([ROADMAP D5, L7](../ROADMAP.md), [native clients plan, section 8 point 7](2026-11-24-plan-native-clients.md),
  [Mac updates](2026-12-07-mac-updates.md), [apps/mac README](../../apps/mac/README.md), #337) [doc].
- No daemon, no database: the engine is `abacus serve --stdio`, one child per client
  ([core service](2026-12-16-core-service.md)) [doc].
- Runtime download and exec of tools (`abacus tools fetch`) is a Developer ID-only feature
  ([optional tool fetch, "Mac App Store"](2026-12-10-optional-tool-fetch.md)) [doc].

Adjusted: the native clients plan and ROADMAP L7 say the sandbox "forbids running the extracted helper tools and arbitrary
file access". The spike (section 5) confirms the first half and shows the second half is narrower than written: a user-granted
folder, **including a real Beads tracker read and written by a bundled `bd`**, works inside the sandbox. So "Developer ID only" is
still right for the **current** app, but it is not a law of nature for a **different, smaller** app. L7's own exit test ("a plan
proves the helper can run sandboxed without Sparkle") is met for the engine and `bd`; what is not proven is in section 7.

## 2. Proposed split

| Piece | What it is | Distribution | Notes |
| --- | --- | --- | --- |
| **Core engine** | The Go module behind `abacus serve --stdio` and every report, plan and audit gate | inside every product below | One contract (`docs/schema/v1`, serve protocol 1). Owns the write gate. Stays the only thing clients talk to [doc] |
| **CLI / TUI** | `abacus` on a terminal, in-process | archive, install script, Homebrew [doc] | Unchanged. "Simple install" stays this |
| **Tracker layer** | `taskstore` (Go `TaskStore` over `br`, `bd`, `tk`, or any `command` executable) behind `internal/bd` | a Go dependency of the engine | Section 3 |
| **Mac app (Developer ID)** | Today's app: Lambe queues, agents, board, terminals, Sparkle | dmg, cask | Unchanged, full feature set |
| **Abacus Viewer (Mac App Store)** | A second, smaller target: browse and search trackers, Doctor read-outs; no agents, no terminals, no board | App Store | Section 4. Optional, after a gate in section 7 |

Thin means fewer things in the default path, not fewer features for existing users: the extracted tools (bd, beads-lease, lambe,
board, abtop; 254.8 MB unpacked [doc, [built-in tools](../built-in-tools.md)]) stay Developer ID and CLI features, and the
[slim build](2026-12-09-smaller-mac-downloads.md) and [optional tool fetch](2026-12-10-optional-tool-fetch.md) already point the
same way.

## 3. taskstore as the tracker layer

[taskstore](https://github.com/andrew-bierman/taskstore) is, as of this note, a **public** repository (`gh repo view`), pre-1.0
("pin a version and expect breaking changes"). Its README states what matters here: a `TaskStore` interface
(`List`, `Ready`, `Get`, `Create`, `Update`, `Claim`, `Close`, dependencies, labels, comments, metadata), adapters for `br`
(default), `bd`/Dolt, `tk`, and a `command` adapter speaking a JSON protocol over stdio; capability discovery at run time; and
the invariant that it **always shells out to the tracker's own CLI and never opens database files directly**.

Proposal [proposal]:

- `internal/bd` (today: `bd --readonly export`, fingerprinting, allowlisted write argv) becomes a consumer of a `TaskStore`
  with the `bd-dolt` adapter first. Abacus keeps what is its own: the plan/confirm/apply gate, the audit log, the 25-task bulk
  cap, fingerprints and the client cache. taskstore supplies the verbs and capability flags; Abacus supplies the safety.
- Whether the interface is wide enough for the export-based read path and the exact-argv write allowlists is **[unverified]**: this
  note did not read taskstore's code or Abacus's `internal/bd` against it. The first task is a mapping table, not a rewrite.
- Consequence for the sandbox: taskstore does not remove the subprocess. A sandboxed product still needs the tracker CLI (or
  a `command` adapter executable) **inside its bundle**, signed with the inherit entitlement (spike: this works).
- Beads (ROADMAP L5) and other trackers become adapters, which is the seam L5 asks for. That does not widen what the Viewer ships.

## 4. What an "Abacus Viewer" could be

A read-first Mac app for the App Store. Not the current app minus features: a second target in the same project sharing the
SwiftUI views and the generated Codable types, with its own entitlements [proposal].

- **Engine:** the same engine as `Contents/Helpers/abacus`, built as a "sandbox edition": no embedded tool blobs, tools looked up
  in `Contents/Helpers` instead of unpacked to `$ABACUS_HOME/tools`, `ABACUS_HOME` inside the container. Today's dev build found
  `bd` through `PATH` pointed at `Helpers`; a shipped edition needs an explicit, tested lookup order [spike, proposal].
- **Tracker CLI:** `Helpers/bd` (MIT, already pinned in `bundled-tools.json`) signed with sandbox + inherit. The spike ran
  the real `bd` 1.3.2 this way [spike].
- **Folders:** the user picks a project root (or a single tracker) in an open panel; the app stores an app-scoped bookmark and
  starts access before every engine call. No scan of `~/Code` by default; "Add folder" instead of `roots`.
- **Writes:** off in the first release. The spike shows `bd create` works under a granted folder, but the plan/confirm gate, the audit
  log (container, not `~/.abacus`) and review risk argue for read-only first [proposal].
- **No Sparkle** (updates come from the store), **no Lambe, no agents monitor, no terminal or `open` handoffs, no board, no
  network entitlement** (the spike's embedded `bd` needed none).
- **State is separate.** The engine's HOME is the container (spike: `abacus where` reported a path under
  `~/Library/Containers/<id>/Data`), so the Viewer does not share `~/.abacus` with the CLI and the Developer ID app. Say so in its
  settings text [spike].

## 5. Spike: what was run

Throwaway app `dev.abacus.sandboxprobe`, not the product. Code: [`spikes/sandbox-helper/`](spikes/sandbox-helper/) (one Swift file,
three entitlement plists, `run.sh`). Run on the Mac mini (macOS 27.3, arm64, Swift 6.4.4, Go 1.27.5), session `abacus-sandbox`, via
`rex -S macmini` in the background; the owner's MacBook and running Abacus were not touched, nothing was focused (`open -g -n`,
accessory app), and the session, container and all files were removed afterwards.

- **Engine:** `go build` of this repository's `./cmd/abacus` for darwin/arm64, `CGO_ENABLED=0`, a development build (no embedded
  tools), copied to `Contents/Helpers/abacus`. `bd` (the owner's 1.3.2 copy) went to `Contents/Helpers/bd`; a copy of `/usr/bin/true`
  to `Helpers/tool2`.
- **Signing, inside out, ad-hoc (`-s -`), hardened runtime, no `--deep`, no Developer ID or store identity:** each helper with
  `app-sandbox` + `inherit`; then the app with `app-sandbox`, `files.user-selected.read-only` (also run with `read-write`) and
  `files.bookmarks.app-scope` (also with `network.client`). `codesign --verify --strict` passed.
- **Probe:** the app runs a battery and logs `ALLOWED`/`DENIED` lines. Phases: no grant (direct exec); a folder handed over by
  LaunchServices (`open -g -n -a App.app folder`, the app declares `public.folder`); a fresh process resolving the saved
  security-scoped bookmark.

### Results

| Check | Result | Evidence |
| --- | --- | --- |
| Run bundled `Helpers/abacus version` as a child | works | exit 0 |
| `abacus serve --stdio --demo`: `initialize` and `tasks.list` over the child's stdin/stdout | works | two JSON-RPC lines back, `"id":2` present |
| Exec a 2nd bundled tool from a `/bin/zsh` child | works | exit 0 |
| Exec `/usr/bin/true`, `/bin/zsh -c` | works | exit 0 |
| Exec `/usr/bin/git` | **denied** | `xcrun: error: cannot be used within an App Sandbox` (the shim, not a profile line) |
| Write a Mach-O into the container and chmod it | works | file present |
| **Exec that file** (the engine's own copy, same signature) | **denied** | `posix_spawn` returns `EPERM`, "Operation not permitted" |
| Exec a copied `/bin/echo` from the container | **denied** | same |
| App and child read `~/Code`, `~/Documents`, `~/Library/Application Support` with no grant | **denied** | `NSFileReadNoPermission`; `ls: Operation not permitted` |
| Folder via `open -a` (LaunchServices grant): app and child read it | works | listing returned |
| Same grant: the **parent** folder | **denied** | grant is that folder, not its parent |
| Bookmark: resolve in a fresh process, list **without** `startAccessing` | **denied** | needs `startAccessingSecurityScopedResource` |
| Bookmark with `startAccessing`: app and child read it | works | including the engine process spawned while access is held |
| Child access after `stopAccessing` | **denied** | scope is a lifetime, not a path |
| Helper `abacus workspaces --json` scanning the granted tracker folder | works | `roots` listed |
| Bundled `bd --readonly export` in the granted real tracker (`bd init` made by an unsandboxed bd) | works | exported the seeded issue; embedded mode, no `network.client` |
| `abacus tasks list --json` through the helper with `ABACUS_BD_DIR` and `PATH=Helpers` | works | `matched` counts 2, 3, 7 across runs, new rows visible |
| `bd create` (a write) in the granted folder | works, **also under `files.user-selected.read-only`** | see below |
| App and `touch` child create files in the granted folder under `read-only` | works | same |
| Outbound HTTPS, app (`URLSession`) and child (`curl`), no `network.client` | **denied** | DNS fails; `curl` exit 6 |
| Same with `com.apple.security.network.client` (re-signed) | works | HTTP 200 |
| Unix socket bind in the container's tmp | works | |
| Unix socket bind in `/tmp` | **denied** | |
| `HOME` for the helper | the container | `abacus where --json` paths under `~/Library/Containers/dev.abacus.sandboxprobe/Data` |
| AppleScript to Finder / `osascript` child | **inconclusive** | the error was "Application isn't running"; the target was not running, so this proves no sandbox rule either way |

What the spike did **not** show: the sandbox log. A `log show` query for denials returned nothing usable, so the denials above are
errno and tool messages, not profile lines. Do not quote them as "sandbox denied X by rule Y".

**Surprises to carry forward.**

1. Writes succeeded under `files.user-selected.read-only` for both the open-document grant and a bookmark made without the
   read-only option. The cause is not established [unverified]: either the grant carries write, or the entitlement is not what
   limits it. Do not rely on the read-only entitlement to make a read-only product; make the engine edition read-only in code.
2. The grant came from `open -a`, not an `NSOpenPanel` click. It is the same LaunchServices path as Open With, but a panel grant
   was not exercised (no GUI interaction on the mini) [unverified].
3. The engine used was a development build. The path that is denied (unpack to `tools/` then exec) was modeled with a copy, not
   run end to end through `internal/embedtools` [spike limit].

## 6. Table: each piece against the App Sandbox rules

"Rule" is the sandbox behavior; the Spike column says what section 5 saw. Anything with no spike line is **[unverified]**.

| Piece | Sandbox rule it hits | Dev ID app (today) | Viewer plan | Entitlements / what it needs | Spike |
| --- | --- | --- | --- | --- | --- |
| Engine as bundled helper (`Contents/Helpers/abacus`) | Helpers must be signed with the app's identity and carry `app-sandbox` + `inherit`; they inherit the app's sandbox, no entitlements of their own | runs, no sandbox | same binary role | helper: `app-sandbox`, `inherit` | works, ad-hoc |
| App to engine channel: stdio pipes (`serve --stdio`) | pipes between parent and child are not sandboxed objects | in use | in use | none | works |
| App to engine: unix socket | allowed only in the container (or an app group container) | not used (and no flag for one, [serve protocol](../serve-protocol.md)) | do not add | none in-container; `application-groups` to share with another app [unverified] | container works, `/tmp` denied |
| App to engine: XPC service | the Apple-blessed way to split privileges in a sandboxed app | not used | not needed while stdio works | none extra for an in-bundle XPC service [unverified] | not tried |
| Executing bundled third-party tools (`bd`, optional `beads-lease`) | allowed when inside the bundle and signed with inherit | extracted instead | `Helpers/bd` | helper entitlements as above | works (bd 1.3.2) |
| Executing **extracted or unpacked** tools (`$ABACUS_HOME/tools/<hash>/<name>`, `tools fetch`) | exec of code written at run time is refused; the store also forbids downloading code that changes features and requires every executable to be in the signed bundle [doc: optional tool fetch note; Apple text not re-fetched] | the design, and why it is Developer ID only | **not offered**; the edition looks tools up in `Helpers` | none can fix this | **denied (EPERM)** for both our binary and an Apple-signed one |
| Tools that shell out to `/usr/bin/git`, `xcrun` shims | Xcode shims refuse to run in the sandbox | works | avoid; no git features | none | **denied** (`xcrun` message) |
| Reading arbitrary folders (`roots` scan of `~/Code`, other tools' state) | no read outside the container without a user grant | works | not offered; user adds folders | `files.user-selected.read-only` (or `read-write`), `files.bookmarks.app-scope` | denied without grant; works with one |
| Security-scoped bookmarks | persist a grant across launches; must call `startAccessing`/`stop`; one folder per bookmark, not its parent | n/a | one bookmark per added root | `files.bookmarks.app-scope` | works; `startAccessing` required; children use the grant while it is held |
| Tracker writes (`bd create`, plan apply) | need write access to the granted folder | works | off in v1 | `files.user-selected.read-write` for a real write path | wrote under both entitlements (surprise 1) |
| `~/.abacus`, `XDG_*`, saved filters, audit log | `HOME` is the container; paths outside are denied | shared with CLI/TUI | separate state in the container | none | helper `where` shows container paths |
| Launching terminals, `open` handoffs, Lambe-managed agents, agents monitor reading other tools' session files | Apple Events need an entitlement and a per-target exception; reading other apps' files is denied; launching long-running arbitrary commands is outside what review accepts [unverified] | works | **not in the Viewer** | `automation.apple-events` plus a temporary exception for any target [unverified] | home dirs denied; terminal launch **inconclusive** |
| Network (board over HTTPS, `abacus update`, `tools fetch`) | outbound needs `network.client` | works | none; no board | `network.client` | denied without, works with |
| Embedded Dolt in `bd` | embedded mode needs no listener | works | works | none seen | worked with no network entitlement; server mode (`network.server`/localhost) not tried [unverified] |
| Sparkle (in-app updater) | the store updates the app; a self-updater is refused and Sparkle's sandbox mode needs extra XPC and `mach-lookup` exceptions [unverified: Apple guideline and Sparkle docs not re-read] | in use, no entitlements ([Mac updates](2026-12-07-mac-updates.md)) | **not linked** | none | not run |
| Hardened runtime on the Go helper | needed for notarization, also fine for the store | on | on | no JIT or library-validation exceptions were needed | `--options runtime` ad-hoc ran fine |
| App Store signing and review (store certificate, provisioning, team ID, review notes for bundled third-party tools) | store certificate signs every executable; review decides | Developer ID | needs the account setup (D1) | Apple Distribution identity | **not done**: ad-hoc only, the CI Developer ID was not used |
| Licence | GPL-3.0 code in a store with its own terms, plus contributors' copyright | n/a | needs a legal read before any submission | none | [unverified] |

## 7. What is still unproven, and the gate

Not tested: a real `NSOpenPanel` grant; the store certificate and provisioning; App Review's view of a bundled `bd` and a bundled Go
engine; `bd` in Dolt **server** mode; the real embedded-tools engine build in a sandbox edition; Apple Events and terminal launch
(the probe's check was invalid); GPL-3.0 against the store's terms; a reproducible-build story for a store binary
([reproducible builds](../reproducible-builds.md)).

Gate [proposal]: do the two cheap checks first (open panel grant on the mini with the panel driven by `cua-driver` or by the owner
in a window he chooses; `bd` server mode), then decide whether to open the Viewer as roadmap item L7' with its own plan. Until then L7
stays "Developer ID only for the current app".

## 8. Recommendation

1. **Proceed with the thin-out on the Developer ID side now, independent of the store.** Slim default build, optional tool fetch,
   taskstore behind `internal/bd` (start with the mapping table in section 3).
2. **A sandboxed Viewer is technically feasible** for a read-first product: the engine runs as a bundled helper over stdio, a bundled
   `bd` reads a user-granted tracker, and bookmarks persist the grant. The things that make today's app impossible (unpacking and
   executing tools, `~/.abacus`, Sparkle, terminals, network) are exactly the things a Viewer drops.
3. **Do not promise the store yet.** Items in section 7 are unproven and two (review and licence) are not engineering questions.
   Treat the Viewer as an experiment behind the gate, not a roadmap commitment, and keep #337 open as a pointer to this note.
4. Whatever is built, make the engine's sandbox edition read-only **in code**, not by entitlement (surprise 1).
