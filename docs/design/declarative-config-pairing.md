---
title: Declarative config pairing and semantic validation
type: spec
date: 2026-12-30
status: implemented (internal/cli/pairing_uri.go, internal/cli/config_validate.go)
---

# `abacus://pair` and declarative `config.toml` validation

## 1. Pairing URI codec

`abacus up` prints a canonical pairing URI and renders it as a QR code:

```
abacus://pair?v=1&host=<host>&url=<endpoint>[&token=<token>][&probes=<a,b,c>]
```

- Fixed key order, `url.QueryEscape` encoding, 271-byte cap (QR version 10,
  ECC L, byte mode). `Encode` validates first; `ParsePairingURI` is strict:
  scheme and host are case-insensitive (`ABACUS://PAIR` parses), but the
  version must be the raw value `1` (`01`, `%2B1` are rejected), empty
  parameters (`probes=`) are rejected, and duplicate/unknown keys, paths,
  fragments, userinfo, and control/invisible characters are rejected.
- The endpoint URL must be `http(s)`, have a real host and a valid port, and
  must not be SSRF-risky: no userinfo, no unspecified address, no loopback
  (including shorthand forms `127.1`, `2130706433`, `0x7f000001`), no
  `localhost` (including `localhost.`), and no link-local `169.254.0.0/16`
  (the cloud metadata address). A scanner resolves the endpoint on its own
  device, so loopback names would point at the wrong machine.
- The token is a secret: `RedactedString()` (and `String()`) always render
  `token=***`. Only the QR payload itself carries the real token. `up`
  falls back to the plain endpoint URL when the endpoint is loopback-only
  and cannot be a pairing URI.

Flow: `abacus up` builds the URI from the bound address (wildcard binds
resolve to the Tailscale/LAN address first), prints the redacted form, and
QR-encodes the full form. `abacus init --join <pairing URI>` parses it with
`ParsePairingURI` (Go); iOS/iPadOS camera scan and macOS Add Host parse the
same canonical form in Swift and re-encode to confirm it before use. Any
`Encode` failure — loopback-only bind, bad probe name, or a URI over the
271-byte cap — falls back to the plain endpoint URL with a warning on
stderr, not silently.

## 2. Semantic `config.toml` validation

`ValidateDeclarativeConfigSemantic` (internal/cli/config_validate.go) runs
after structural `core.DeclarativeConfig.Validate` and reports structured
`ValidationIssue`s — severity (`error`/`warning`/`hint`), rule code, field
path, message, and remediation suggestion. `abacus config validate` fails
on the first error and prints warnings/hints on stderr (JSON mode adds an
`issues` array).

Rules:

- `schema-version`: unset version hints at the legacy `config.json` /
  `rex-probes` era; anything other than `version = 1` is an error.
- `duplicate-name`: probe, `[[hub.hosts]]`, and task-source names collide
  case-insensitively after trimming whitespace.
- `ttl-bounds`: probe `ttl` over 1h warns, over 24h errors.
- `probe-url` / `host-url`: `http(s)` only, no embedded credentials, valid
  port, and no SSRF-risky host: loopback (including shorthand forms
  `127.1`, `2130706433`, `0x7f000001`), unspecified (`0.0.0.0`, `::`),
  `localhost`, or link-local `169.254.0.0/16` (the cloud metadata address).
- `host-overlap`: `[[hub.hosts]]` endpoints are canonicalized
  (lowercase scheme/host, trailing dot stripped, default port filled in)
  before comparison; duplicates and a peer pointing at the hub's own
  `hub.listen` are errors. A wildcard listen (`:8443`, `0.0.0.0:8443`,
  `[::]:8443`) matches a loopback/unspecified/localhost peer on the same
  port, since it binds every interface.
- `inline-secret`: a literal `ghp_`/`github_pat_` token in a probe command
  warns — secrets belong in environment variables.
- `hub-mode`: `client` with `hub.listen`, `local` with hosts, and hosts with
  no mode are flagged.
- `unset-env`: a `*_env` reference whose variable is unset at validate
  time warns (the hub/probe would run unauthenticated).

## 3. Migration

1. Add `version = 1` to `config.toml`.
2. Move inline tokens to `*_env` names; set the variables in the shell.
3. Rename duplicate names (case-insensitively) and drop self-referencing
   `[[hub.hosts]]` entries.
4. Run `abacus config validate` until it exits 0, then `abacus up --once`
   to confirm the pairing QR scans.
