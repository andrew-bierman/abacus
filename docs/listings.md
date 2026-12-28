# Listings

Where Abacus is published and listed, and what is still to submit. Install steps themselves are in [install.md](install.md).

Last checked: 2026-12-28, at release `v0.22.4`.

## Channels

| Channel | Where | State |
|---|---|---|
| GitHub Releases | <https://github.com/andrew-bierman/abacus/releases> | Published releases `v0.10.0` to `v0.22.4`. No drafts. |
| Homebrew | `andrew-bierman/homebrew-tap`: `Formula/abacus.rb`, `Casks/abacus-app.rb` | Kept in step with each release by that repository's sync workflows. |
| Rex plugin with Amber | `rex/lua/abacus` in this repository, installed with `amber install andrew-bierman/abacus` | See [rex.md](rex.md). Covered by `internal/rex/amber_plugin_test.go`. |
| Landing page (Roadmap W1) | <https://andrew-bierman.github.io/abacus/> | Built from `docs/site/` and `docs/images/` by `.github/workflows/pages.yml` on every push to `main` that touches them. |
| awesome-rex | [rawnly/awesome-rex](https://github.com/rawnly/awesome-rex) | Not listed. The entry is below, ready to submit. |
| Bierman Collective portfolio | `Bierman-Collective/bierman-collective-website` (private) | Not listed. The entry is below, ready to submit. |

## Repository settings

The repository's `homepage` field is set to <https://andrew-bierman.github.io/abacus/>, and GitHub Pages is live using GitHub Actions as its source (`build_type: workflow`, HTTPS enforced). To verify or restore the homepage setting:

```sh
gh repo edit andrew-bierman/abacus --homepage https://andrew-bierman.github.io/abacus/
```

## Directory entries

These are drafts. Opening a pull request on a repository outside this one needs the maintainer's approval.

### awesome-rex

Its [contributing guide](https://github.com/rawnly/awesome-rex/blob/main/CONTRIBUTING.md) asks for one line per project, added at the end of the right section, with a factual description. Abacus fits **Agent dashboards**. Its Rex parts (tab layout, tab status headers, the Amber plugin) are documented in [rex.md](rex.md), which covers the guide's "README explaining what they do and how to install them" requirement.

```markdown
- [Abacus](https://github.com/andrew-bierman/abacus) - Terminal and Mac cockpit for coding agents and Beads tasks. `abacus rex layout` opens Board, Tasks, Leases, Queues and Agents as Rex tabs, each tab header shows blocked, working or idle, and an Amber plugin adds palette actions to pick a ready task or jump to an item's pane. ([demo](https://andrew-bierman.github.io/abacus/))
```

Before submitting, check the line against the list's lint with `npx --yes awesome-lint`.

### Bierman Collective portfolio

`components/portfolio.tsx` takes items shaped `{ title, description, image, link }`. Replace one of the placeholder entries where the items array is defined, or add this one:

```ts
{
  title: "Abacus",
  description: "See every agent, every task, every repo. One window. A terminal and Mac cockpit for coding agents and the Beads tasks they share.",
  image: "https://andrew-bierman.github.io/abacus/images/abacus-tasks.png",
  link: "https://andrew-bierman.github.io/abacus/",
}
```

The image is a remote URL, so Next.js needs `andrew-bierman.github.io` in `images.remotePatterns`. The other option is to copy `docs/images/abacus-tasks.png` into the site's `public/` folder.

## Release audit

On 2026-12-18 there were eight leftover draft releases: `v0.1.0`, `v0.2.0`, `v0.4.0`, `v0.5.0`, `v0.6.0`, `v0.7.0`, `v0.8.0` and `v0.9.0`. They were re-verified on 2026-12-28:

- The GitHub API lists no draft releases, and `gh release view` reports "release not found" for each of the eight tags. The drafts have been removed.
- The eight git tags still exist and should stay. Their history is recorded in [CHANGELOG.md](../CHANGELOG.md), and the tags make it possible to rebuild old versions. There was never a `v0.3.0` tag.
- The first published release is `v0.10.0`.

To check again:

```sh
gh api 'repos/andrew-bierman/abacus/releases?per_page=100' --jq '[.[] | select(.draft) | .tag_name]'
```

An empty list (`[]`) means no drafts are left.
