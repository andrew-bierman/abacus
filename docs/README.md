# Abacus documentation

## Use Abacus

- [Install and try the demo](../README.md) walks through your first run.
- [Install, update, and verify](install.md) covers updates, attestation verification, SBOMs, and Linux packages.
- [Factory](FACTORY.md) explains how Abacus, Lambe and Rex run agents across machines: setup, what was verified, and the gaps.
- [Rex integration](rex.md) covers `abacus rex layout`, tab status headers, and the Rex/Amber plugin.
- [Settings](config.md) lists every setting, where the files are, and how to change them (for people and scripts).
- [Terminal interface](tui.md) explains the layout, tabs, and keyboard shortcuts.
- [Platforms](platforms.md) says which systems are supported (macOS, Linux, Windows through WSL2).
- [Agents](agents.md) explains what the dashboard shows, where it gets its data, and what it reads.
- [Scale](scale.md) says how the all-workspaces view behaves with hundreds of project trackers, with measured numbers.

## Build an integration

- [Native macOS app](../apps/mac/README.md) is the SwiftUI client in this repository (`apps/mac`).
- [Tool contract](tool-contract.md) covers provider commands, typed reports, and how writes are confirmed.
- [Host telemetry probes (`rex-probes`)](rex-probes.md) covers the versioned `abacus.quota.v1` and `abacus.spend.v1` probe contracts and host adapter recipes.
- [Stdio protocol](serve-protocol.md) describes the JSON-RPC interface for native clients.
- [Stability and release policy](stability-policy.md) says what clients can rely on and how often releases ship.
- [Threat model](threat-model.md) says what Abacus protects, from whom, and what is out of scope.
- [Built-in tools](built-in-tools.md) explains which tools ship in the binary and how they are verified.

## Contribute

- [Contributing](../CONTRIBUTING.md) covers setup, isolated tests, and pull requests.
- [Dependency policy](dependency-policy.md) covers Go modules, Actions and bundled tools.
- [Development reference](development.md) covers packaging and updating contract fixtures.
- [Listings](listings.md) tracks where Abacus is published and listed, with ready-to-submit directory entries.
- [Reproducible builds](reproducible-builds.md) says how to rebuild a release archive and get the same sha256.
- [Support](../SUPPORT.md), [good-first-issue drafts](good-first-issues.md), [Security](../SECURITY.md), [Code of Conduct](../CODE_OF_CONDUCT.md), and [Changelog](../CHANGELOG.md).

[Roadmap](ROADMAP.md) lists what is shipped, what is proposed next, and what is deliberately not planned.

[Design notes](design/) record past decisions and proposals. Use the guides above for current behavior.
