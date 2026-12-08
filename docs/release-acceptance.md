# Local release demo acceptance

On Linux amd64, point this opt-in test at an existing trusted Abacus release
archive and its `SHA256SUMS`. It verifies the checksum entry for that archive
before extracting the binary, checks `status --demo --json` for `demo: true`,
and waits for the Board fixture to render in a private PTY before sending `q`
and checking for exit status 0. Both commands use an isolated home and XDG
directories. The TUI has a ten-second deadline.

From the repository root, set the paths to your local artifacts. The test uses
`sha256sum`, `tar`, `stty`, `timeout`, and util-linux `script`.

```sh
mkdir -p "$HOME/.cache/abacus-release-acceptance/tmp"
TMPDIR="$HOME/.cache/abacus-release-acceptance/tmp" \
  ABACUS_RELEASE_ARCHIVE=/path/to/out/abacus_VERSION_linux_amd64.tar.gz \
  ABACUS_RELEASE_SHA256SUMS=/path/to/out/SHA256SUMS \
  go test ./internal/release -run '^TestPackagedDemo$' -count=1 -v
```

The default Go suite skips this test when both environment variables are unset.
The check uses demo fixtures and reads an existing archive from disk.

## linux/arm64 archive

The release workflow checks `abacus_VERSION_linux_arm64.tar.gz` on a native arm
runner (`ubuntu-24.04-arm`) before publishing: it runs `version` and
`doctor --json` from an isolated HOME and requires every built-in tool to be
verified. A failed check blocks the release. To reproduce on an arm64 Linux box,
from a directory holding the archive:

```sh
VERSION=0.11.0
work="$(mktemp -d)"; mkdir -p "$work/home"
tar -xzf "abacus_${VERSION}_linux_arm64.tar.gz" -C "$work"
bin="$(find "$work" -type f -name abacus -perm -u+x | head -n1)"
export HOME="$work/home" XDG_STATE_HOME="$work/state" XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data"
"$bin" version | grep -qF "$VERSION" && uname -m
"$bin" doctor --json > "$work/doctor.json" || true
jq -e '[.. | objects | select(has("verified") and has("total") and has("embedded"))][0]
       | .embedded == true and .total >= 5 and .verified == .total and ((.unusable // []) | length == 0)' \
  "$work/doctor.json"
```

The amd64 opt-in test above is unchanged.

## darwin/arm64 archive

On an Apple silicon Mac, `scripts/release-acceptance-macos.sh` checks the archive headlessly (no window is opened):
it verifies the checksum, extracts into a fresh temp dir, and with an isolated HOME and XDG dirs requires `version`
to print the release, `status --demo --json` to say `demo: true`, and `doctor --json` to report every built-in tool
verified. `--signed` also runs `codesign --verify --strict` (`spctl --assess` is printed for information only: a bare
command-line binary is reported as "does not seem to be an app"). The temp dir is removed on exit.

```sh
gh release download v0.15.0 -R andrew-bierman/abacus -p '*darwin_arm64*' -p SHA256SUMS -D "$(mktemp -d)"
scripts/release-acceptance-macos.sh /path/to/abacus_0.15.0_darwin_arm64.tar.gz /path/to/SHA256SUMS --signed
```

It needs `shasum`, `tar`, `jq` and, for `--signed`, `codesign`. It passed against the published 0.15.0 archive.

The release workflow runs it on the signed `darwin/arm64` archive in the `sign-macos` job, after the archives are signed
and verified and before they are uploaded, with `--signed` and on the runner that job already uses (no extra runner and
no extra minutes beyond the few seconds the script takes). `SHA256SUMS` is written later, by `publish`, so the step gives
the script a one-line sums file for that archive. If the script fails, `sign-macos` fails and `publish` does not run, so
nothing is released. A release without macOS signing secrets has no macOS runner, so the script does not run for it.
`internal/release/workflow_test.go` checks the order and that nothing in the step ignores a failure.
