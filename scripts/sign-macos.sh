#!/usr/bin/env bash
# Sign (and notarize) every Mach-O in a staged macOS archive directory.
#
#   scripts/sign-macos.sh STAGE_DIR [--skip-notarize]
#
# STAGE_DIR is an extracted release archive (abacus_VERSION_darwin_ARCH/). Every Mach-O file in it
# (today only `abacus`; the built-in tools are compressed inside that binary, not in the archive) is
# signed with the hardened runtime and a secure timestamp, verified, and the directory is submitted to
# Apple's notary service as a zip. Fails closed: any step that cannot be proven fails the script, and
# without notary credentials it refuses unless --skip-notarize (or ABACUS_SKIP_NOTARIZE=1) says so.
#
# Environment (secrets are only ever read from the environment or files, never printed):
#   CODESIGN_IDENTITY         certificate name or hash. Required in CI (CI=true); run locally it defaults to
#                             the maintainer's "Developer ID Application: Bierman Collective LLC (666HGMV2LU)".
#   CODESIGN_KEYCHAIN         optional keychain to search (the CI temporary keychain).
#   NOTARY_KEYCHAIN_PROFILE   a profile made with `xcrun notarytool store-credentials`, or
#   NOTARY_KEY_ID, NOTARY_ISSUER, NOTARY_KEY_PATH   an App Store Connect API key (the .p8 file).
#
# Notes. A bare command-line binary cannot be stapled (stapling needs an app, pkg or dmg), so there is
# no ticket inside the archive: Gatekeeper looks the notarization up online the first time. That is
# also why a `curl | tar` install, which sets no quarantine flag, never reaches Gatekeeper at all.
# Hardened runtime needs no entitlements here: abacus is a static Go binary with no JIT, and the tools
# it extracts at run time are separate processes that carry their own (ad-hoc) signatures.
set -euo pipefail

die() { echo "sign-macos: $*" >&2; exit 1; }

stage="${1:-}"; [ -n "$stage" ] || die "usage: $0 STAGE_DIR [--skip-notarize]"
shift
skip_notarize="${ABACUS_SKIP_NOTARIZE:-}"
while [ $# -gt 0 ]; do
  case "$1" in
    --skip-notarize) skip_notarize=1; shift ;;
    *) die "unknown argument $1" ;;
  esac
done
[ "$(uname -s)" = Darwin ] || die "needs macOS (codesign, notarytool)"
[ -d "$stage" ] || die "$stage is not a directory"
stage="$(cd "$stage" && pwd)"

identity="${CODESIGN_IDENTITY:-}"
if [ -z "$identity" ]; then
  [ -z "${CI:-}" ] || die "CODESIGN_IDENTITY is not set"
  identity="Developer ID Application: Bierman Collective LLC (666HGMV2LU)"
fi
kc=()
[ -z "${CODESIGN_KEYCHAIN:-}" ] || kc=(--keychain "$CODESIGN_KEYCHAIN")

# Notary credentials: decide before signing so a misconfiguration fails early.
notary=()
if [ -n "${NOTARY_KEYCHAIN_PROFILE:-}" ]; then
  notary=(--keychain-profile "$NOTARY_KEYCHAIN_PROFILE")
elif [ -n "${NOTARY_KEY_ID:-}" ] || [ -n "${NOTARY_ISSUER:-}" ] || [ -n "${NOTARY_KEY_PATH:-}" ]; then
  [ -n "${NOTARY_KEY_ID:-}" ] && [ -n "${NOTARY_ISSUER:-}" ] && [ -n "${NOTARY_KEY_PATH:-}" ] \
    || die "NOTARY_KEY_ID, NOTARY_ISSUER and NOTARY_KEY_PATH must all be set"
  [ -s "$NOTARY_KEY_PATH" ] || die "NOTARY_KEY_PATH is not a readable file"
  notary=(--key "$NOTARY_KEY_PATH" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER")
fi
if [ ${#notary[@]} -eq 0 ] && [ -z "$skip_notarize" ]; then
  die "no notary credentials (NOTARY_KEYCHAIN_PROFILE or NOTARY_KEY_ID/NOTARY_ISSUER/NOTARY_KEY_PATH); pass --skip-notarize to sign only"
fi

files=()
while IFS= read -r -d '' f; do
  case "$(file -b "$f")" in *Mach-O*) files+=("$f") ;; esac
done < <(find "$stage" -type f -print0)
[ ${#files[@]} -gt 0 ] || die "no Mach-O file in $stage"

for f in "${files[@]}"; do
  echo "signing ${f#"$stage"/}"
  codesign --force --options runtime --timestamp --sign "$identity" ${kc[@]+"${kc[@]}"} "$f"
  codesign --verify --strict --verbose=2 "$f"
  info="$(codesign -dvv "$f" 2>&1)"
  grep -q 'flags=.*runtime' <<<"$info" || die "${f#"$stage"/}: hardened runtime flag missing"
  grep -q '^Authority=Developer ID Application' <<<"$info" || die "${f#"$stage"/}: not signed by a Developer ID Application certificate"
  grep -q '^Timestamp=' <<<"$info" || die "${f#"$stage"/}: no secure timestamp"
done

if [ ${#notary[@]} -eq 0 ]; then
  echo "NOT NOTARIZED: skipped by request; Gatekeeper rejects this build until it is notarized." >&2
  for f in "${files[@]}"; do spctl -a -t exec -vv "$f" 2>&1 || true; done
  exit 0
fi

work="$(mktemp -d "${TMPDIR:-/tmp}/abacus-notarize.XXXXXX")"
trap 'rm -rf "$work"' EXIT
zip="$work/$(basename "$stage").zip"
ditto -c -k --keepParent "$stage" "$zip"
echo "submitting $(basename "$zip") to the notary service (waits for the verdict)"
xcrun notarytool submit "$zip" "${notary[@]}" --wait --output-format json >"$work/result.json" || {
  cat "$work/result.json" 2>/dev/null || true
  die "notarytool submit failed"
}
status="$(plutil -extract status raw -o - "$work/result.json" 2>/dev/null || true)"
id="$(plutil -extract id raw -o - "$work/result.json" 2>/dev/null || true)"
if [ "$status" != Accepted ]; then
  [ -z "$id" ] || xcrun notarytool log "$id" "${notary[@]}" 2>&1 || true
  die "notarization was not accepted (status '${status:-unknown}')"
fi
echo "notarization accepted (submission $id)"
for f in "${files[@]}"; do
  verdict="$(spctl -a -t exec -vv "$f" 2>&1 || true)"
  echo "$verdict"
  grep -q ': accepted' <<<"$verdict" || die "${f#"$stage"/}: Gatekeeper does not accept it"
done
