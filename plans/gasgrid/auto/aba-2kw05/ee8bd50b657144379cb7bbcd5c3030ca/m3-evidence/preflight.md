# Abacus v0.21.6 M3 Mac preflight

**Result** **blocked**

**UTC run ID** `20261213T155631Z` (2026-12-13 15:56:31 UTC)

**Acceptance operator** `abacus/gc.implementation-worker-1`

The acceptance assignment (`aba-f3lac`) supplied no authorized Mac host label, isolated macOS login, or approved connection. The workflow's optional `context_path` was empty. No connection or GUI session was opened. The timestamp identifies the blocked assignment check on the worker. [Assignment check](./assignment-20261213T155631Z.txt)

| Plan check | Result | Observation |
| --- | --- | --- |
| 1. Assigned host and isolated login | Blocked | Host, login, and connection were missing. macOS version, architecture, and matching shell and GUI targets remain unverified. Rex identity was skipped because no server was assigned. |
| 2. Disk-backed run state | Skipped | The isolated account, physical paths and volumes, native release worktree, Foundation temporary directory, app HOME, TMPDIR, XDG paths, and retained Mac evidence directory could not be checked. |
| 3. Pinned v0.21.6 toolchain | Skipped | The expected checkout is `eac963071424f5b6534c89f04d96c377e36a44d8`. The Mac checkout, Xcode, Swift, SDK, Go, gh, npm, Bun, release assets and licenses, lockfile, and Beads 1.3.4 executable were unverified. |
| 4. Disposable tracker and Abacus window | Skipped | The app copy and version, empty embedded fixture, visible Tasks scope, saved `tracker_dir`, resolved engine paths, reversible UI input, and same-login capture were unverified. |
| 5. Durable receipt | Pass | This receipt and the sanitized assignment check are retained in the workflow's `m3-evidence/` directory. |

M3 remains open. The native backend and published-app acceptance checks remain gated on a passing preflight.

## Retest condition

Assign one authorized Mac by host label, the isolated macOS login, and the approved connection method to the acceptance operator. Include the authorized app copy and a way to send input and capture its window from that login. Start a new UTC run after access is verified. For Rex, confirm `rex -S HOST whoami` before opening a session. Then rerun checks 1–4 in order and retain their evidence alongside the new receipt.
