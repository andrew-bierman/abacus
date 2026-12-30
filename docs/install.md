# Install, update, and verify

Quick install options live in the [README](../README.md#install). This guide covers installer edge cases, updates, download verification, and Linux packages.

## Installer and archive notes

If Homebrew already manages `abacus`, the installer script (`scripts/install.sh`) stops and points you to `brew upgrade abacus`; add `-s -- --force` after `bash` to install anyway. Two copies on `PATH` drift apart in version, so the installer (and `abacus doctor`) warns when it sees one.

macOS archives from [Releases](https://github.com/andrew-bierman/abacus/releases/latest) are signed with a Developer ID certificate and notarized by Apple. If Gatekeeper ever flags a downloaded archive, run `xattr -dr com.apple.quarantine <folder>` once, or use Homebrew or the installer, which set no quarantine flag.

The native Mac app is distributed exclusively via Developer ID (`.dmg`, Homebrew Cask, and Sparkle) and is not shipped on the Mac App Store or TestFlight; see [Mac app distribution: Developer ID only](platforms.md#mac-app-distribution-developer-id-only).

## Update

`abacus update` downloads the latest release archive for your platform. Before replacing the executable, it checks the archive's SHA-256 against `SHA256SUMS` and verifies SLSA v1 build provenance for that archive from this repository's release workflow at the selected tag. If either check fails, including when provenance is missing or unavailable, the update stops and leaves the installed executable in place. For a legacy release without an attestation, such as one before v0.14.0, explicitly opt in with `abacus update --checksum-only --version vX.Y.Z`. This still requires a matching SHA-256 checksum.

`abacus update --check` only reports whether a newer release exists, and `abacus update --version vX.Y.Z` installs a specific release. Upgrade a Homebrew install with `brew upgrade abacus`. For Debian and RPM upgrades, see [Linux packages](#linux-packages). The terminal cockpit shows a one-line "Update available" hint on its footer when a newer release exists (it asks github.com for the release number at most once a day, and never in demo mode, in CI or without a terminal). Turn it off with `abacus config set update_check off` or `ABACUS_UPDATE_CHECK=0`.

## Shell completion

`abacus completion bash|zsh|fish` prints a script that completes the commands, their verbs and flags, and the values of flags such as `--format`, `--preset` and `--theme`. It is generated from the commands and flags of the version you run, and contacts nothing. Add the line for your shell to its startup file:

```sh
source <(abacus completion bash)    # bash: ~/.bashrc
source <(abacus completion zsh)     # zsh: ~/.zshrc, after compinit
abacus completion fish | source     # fish: ~/.config/fish/config.fish
```

The bash that ships with macOS (3.2) cannot read a script that way; use `eval "$(abacus completion bash)"` there.

## Verify a download

The release workflow attests the four final CLI archives for Linux and macOS on amd64 and arm64, including the signed macOS archives when available. It also attests the four Linux packages, `SHA256SUMS`, the SPDX SBOM, and the Mac app disk image, Sparkle deltas, and appcast when those assets are present. Set `tag` to the release you downloaded and pass the corresponding archive or package filename to the command below.

```sh
tag=vX.Y.Z
gh attestation verify "abacus_${tag#v}_linux_amd64.tar.gz" \
  --repo andrew-bierman/abacus \
  --cert-identity "https://github.com/andrew-bierman/abacus/.github/workflows/release.yml@refs/tags/${tag}" \
  --source-ref "refs/tags/${tag}" \
  --predicate-type https://slsa.dev/provenance/v1
```

See the [GitHub CLI attestation verification manual](https://cli.github.com/manual/gh_attestation_verify).

Find `abacus_<version>_sbom.spdx.json` in the Assets list for the published version on [GitHub Releases](https://github.com/andrew-bierman/abacus/releases). The SPDX software bill of materials lists the Abacus Go modules, bundled tools with their pinned versions, licenses, and SHA-256 digests, and the dependencies collected for those tools.

## Linux packages

Download the package for your distribution and CPU from the release's Assets list. Replace `<version>` with the release version without its leading `v`.

| CPU | Debian or Ubuntu | Fedora or other RPM-based systems |
| --- | --- | --- |
| x86-64 (amd64) | `abacus_<version>_linux_amd64.deb` | `abacus_<version>_linux_x86_64.rpm` |
| ARM64 | `abacus_<version>_linux_arm64.deb` | `abacus_<version>_linux_aarch64.rpm` |

Download `SHA256SUMS` from the same release into the same directory. Set `package` to the exact filename you downloaded, then verify its checksum.

```sh
package=abacus_X.Y.Z_linux_amd64.deb
awk -v file="$package" '$2 == file { line = $0; count++ }
  END { if (count != 1) exit 1; print line }' SHA256SUMS | sha256sum --strict -c -
```

After the checksum passes, run the install command for your package format.

- Debian or Ubuntu: `sudo dpkg -i "./$package"`
- Fedora or other RPM-based systems: `sudo rpm -i "./$package"`

Run `abacus version` to confirm the installed release. Both packages install `/usr/bin/abacus`. If an earlier install takes precedence on your PATH, use `command -v abacus` to find it and `/usr/bin/abacus version` to check the packaged copy.

To upgrade, download and verify the newer package, then run `sudo dpkg -i "./$package"` or `sudo rpm -U "./$package"`. Use the package manager so it tracks the installed version.
