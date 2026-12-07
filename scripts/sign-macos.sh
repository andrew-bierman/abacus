#!/usr/bin/env bash
# Sign (and notarize) a macOS release: a staged archive directory, an .app bundle, or one file.
#
#   scripts/sign-macos.sh PATH [--skip-notarize] [--dmg-output FILE]
#
# PATH is one of: a directory (an extracted release archive: every Mach-O file in it is signed), an
# .app bundle (the bundle is signed as a whole, hardened runtime, nested code first), or a single file
# (a binary, .dmg or .pkg). Executables use the hardened runtime. Signatures are timestamped and checked
# before submission to the notary service. With --dmg-output, sign the Abacus helper and app explicitly,
# create and sign the disk image, then submit only the disk image.
# An .app, .pkg or .dmg is stapled afterwards; a bare binary or an archive directory cannot be stapled,
# so Gatekeeper looks the notarization up online the first time. Fails closed: any step that cannot be
# proven fails the script, and without notary credentials it refuses unless --skip-notarize (or
# ABACUS_SKIP_NOTARIZE=1) says so.
#
# Environment (secrets are only ever read from the environment or files, never printed; the Apple ID
# password is handed to notarytool as @env:APPLE_APP_PASSWORD so it is not on any command line):
#   CODESIGN_IDENTITY         certificate name or hash. Required in CI (CI=true); run locally it defaults to
#                             the maintainer's "Developer ID Application: Bierman Collective LLC (666HGMV2LU)".
#   CODESIGN_KEYCHAIN         optional keychain to search (the CI temporary keychain).
# Notary credentials, first complete mode wins; a half-set mode fails closed:
#   NOTARY_KEYCHAIN_PROFILE   a profile made with `xcrun notarytool store-credentials`, else
#   NOTARY_KEY_ID, NOTARY_ISSUER, NOTARY_KEY_PATH   an App Store Connect API key (the .p8 file), else
#   APPLE_ID, APPLE_APP_PASSWORD, APPLE_TEAM_ID     an Apple ID with an app-specific password.
#
# Hardened runtime needs no entitlements for abacus: a static Go binary with no JIT, whose bundled tools
# are separate processes that carry their own (ad-hoc) signatures. Other apps may need their own.
set -euo pipefail

die() { echo "sign-macos: $*" >&2; exit 1; }

stage="${1:-}"; [ -n "$stage" ] || die "usage: $0 PATH [--skip-notarize] [--dmg-output FILE]"
shift
skip_notarize="${ABACUS_SKIP_NOTARIZE:-}"
dmg_output=
while [ $# -gt 0 ]; do
  case "$1" in
    --skip-notarize) skip_notarize=1; shift ;;
    --dmg-output) dmg_output="${2:?missing DMG output path}"; shift 2 ;;
    *) die "unknown argument $1" ;;
  esac
done
[ "$(uname -s)" = Darwin ] || die "needs macOS (codesign, notarytool)"
[ -e "$stage" ] || die "$stage does not exist"
stage="${stage%/}"
stage="$(cd "$(dirname "$stage")" && pwd)/$(basename "$stage")"
case "$stage" in
  *.app) kind=app ;;
  *.dmg) kind=dmg ;;
  *.pkg) kind=pkg ;;
  *) if [ -d "$stage" ]; then kind=dir; else kind="file"; fi ;;
esac
[ "$kind" != app ] || [ -d "$stage" ] || die "$stage is not a bundle directory"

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
elif [ -n "${APPLE_ID:-}" ] || [ -n "${APPLE_APP_PASSWORD:-}" ] || [ -n "${APPLE_TEAM_ID:-}" ]; then
  [ -n "${APPLE_ID:-}" ] && [ -n "${APPLE_APP_PASSWORD:-}" ] && [ -n "${APPLE_TEAM_ID:-}" ] \
    || die "APPLE_ID, APPLE_APP_PASSWORD and APPLE_TEAM_ID must all be set"
  export APPLE_APP_PASSWORD
  notary=(--apple-id "$APPLE_ID" --password "@env:APPLE_APP_PASSWORD" --team-id "$APPLE_TEAM_ID")
fi
if [ ${#notary[@]} -eq 0 ] && [ -z "$skip_notarize" ]; then
  die "no notary credentials (NOTARY_KEYCHAIN_PROFILE, NOTARY_KEY_ID/NOTARY_ISSUER/NOTARY_KEY_PATH or APPLE_ID/APPLE_APP_PASSWORD/APPLE_TEAM_ID); pass --skip-notarize to sign only"
fi

# What gets signed: every Mach-O in a directory; the bundle or file itself otherwise.
files=()
if [ "$kind" = dir ]; then
  while IFS= read -r -d '' f; do
    case "$(file -b "$f")" in *Mach-O*) files+=("$f") ;; esac
  done < <(find "$stage" -type f -print0)
  [ ${#files[@]} -gt 0 ] || die "no Mach-O file in $stage"
else
  files=("$stage")
fi

sign_code() {
  local f="$1" info
  shift
  echo "signing $(basename "$f")"
  codesign --force "$@" --timestamp --sign "$identity" ${kc[@]+"${kc[@]}"} "$f"
  codesign --verify --strict --verbose=2 "$f"
  info="$(codesign -dvv "$f" 2>&1)"
  grep -q '^Authority=Developer ID Application' <<<"$info" || die "not signed by a Developer ID Application certificate"
  grep -q '^Timestamp=' <<<"$info" || die "no secure timestamp"
  if [[ "$f" != *.dmg ]]; then
    grep -q 'flags=.*runtime' <<<"$info" || die "hardened runtime flag missing"
  fi
}

if [ -n "$dmg_output" ]; then
  [ "$kind" = app ] || die "--dmg-output needs an .app"
  [[ "$dmg_output" == *.dmg && ! -e "$dmg_output" ]] || die "--dmg-output must name a new .dmg"
  [ "${#notary[@]}" -gt 0 ] || die "--dmg-output requires notarization"
  helper="$stage/Contents/Helpers/abacus"
  [ -x "$helper" ] || die "missing embedded Abacus helper"
  sign_code "$helper" --options runtime
  # Embedded frameworks (Sparkle) are signed inside out, as Sparkle documents: its XPC services, helper apps and
  # Autoupdate first, then each framework, then the app. A plain signature of the app would leave them as shipped.
  fw="$stage/Contents/Frameworks"
  if [ -d "$fw" ]; then
    while IFS= read -r -d '' f; do sign_code "$f" --options runtime --preserve-metadata=entitlements; done < <(find "$fw" -type d -name '*.xpc' -print0)
    while IFS= read -r -d '' f; do sign_code "$f" --options runtime; done < <(find "$fw" -type d -name '*.app' -print0)
    while IFS= read -r -d '' f; do sign_code "$f" --options runtime; done < <(find "$fw" -type f -name Autoupdate -print0)
    while IFS= read -r -d '' f; do sign_code "$f" --options runtime; done < <(find "$fw" -maxdepth 1 -type d -name '*.framework' -print0)
  fi
  sign_code "$stage" --options runtime
  codesign --verify --deep --strict "$stage"

  image_stage="$(mktemp -d "${TMPDIR:-/tmp}/abacus-dmg-stage.XXXXXX")"
  trap 'rm -rf "$image_stage"' EXIT
  mkdir "$image_stage/payload"
  ditto "$stage" "$image_stage/payload/Abacus.app" || die "could not stage Abacus.app"
  ln -s /Applications "$image_stage/payload/Applications" || die "could not stage the Applications link"
  bundle_id="$(plutil -extract CFBundleIdentifier raw -o - "$stage/Contents/Info.plist")" \
    || die "could not read the app bundle identifier"

  # Size from logical bytes so compressed input still fits after it is copied into the image.
  payload_kib="$(du -Aks "$image_stage/payload" | cut -f1)"
  [[ "$payload_kib" =~ ^[1-9][0-9]*$ ]] || die "could not measure the disk image payload"
  image_kib=$((payload_kib + payload_kib / 4 + 65536))
  echo "disk image capacity: ${image_kib} KiB for ${payload_kib} KiB of payload"

  # Disk arbitration and filesystem scanners can briefly hold the staging volume.
  # Retry only that transient condition, before signing or submitting anything.
  for attempt in 1 2 3; do
    echo "creating disk image (attempt $attempt)"
    if hdiutil create -volname Abacus -srcfolder "$image_stage/payload" -format UDZO \
      -size "${image_kib}k" -ov "$image_stage/Abacus.dmg" >"$image_stage/hdiutil.log" 2>&1; then
      break
    fi
    cat "$image_stage/hdiutil.log" >&2
    if [ "$attempt" = 3 ] || ! grep -qi 'resource busy' "$image_stage/hdiutil.log"; then
      die "hdiutil could not create the Abacus disk image"
    fi
    sleep "$attempt"
  done
  mv -n "$image_stage/Abacus.dmg" "$dmg_output"
  [ ! -e "$image_stage/Abacus.dmg" ] || die "disk image output already exists"
  sign_code "$dmg_output" --identifier "$bundle_id.dmg"
  stage="$dmg_output"
  kind=dmg
  files=("$stage")
else
  for f in "${files[@]}"; do
    case "$kind" in
      app) sign_code "$f" --deep --options runtime ;;
      dmg) sign_code "$f" ;;
      *) sign_code "$f" --options runtime ;;
    esac
  done
fi

case "$kind" in
  dmg) spctl_args=(-a -t open --context context:primary-signature -vv) ;;
  pkg) spctl_args=(-a -t install -vv) ;;
  *) spctl_args=(-a -t exec -vv) ;;
esac

if [ ${#notary[@]} -eq 0 ]; then
  echo "NOT NOTARIZED: skipped by request; Gatekeeper rejects this build until it is notarized." >&2
  for f in "${files[@]}"; do spctl "${spctl_args[@]}" "$f" 2>&1 || true; done
  exit 0
fi

work="$(mktemp -d "${TMPDIR:-/tmp}/abacus-notarize.XXXXXX")"
trap 'rm -rf "$work" ${image_stage:+"$image_stage"}' EXIT
# A .dmg or .pkg is submitted as is; everything else is zipped (a bare file is zipped too).
if [ "$kind" = dmg ] || [ "$kind" = pkg ]; then
  zip="$stage"
else
  zip="$work/$(basename "$stage").zip"
  ditto -c -k --keepParent "$stage" "$zip"
fi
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
  verdict="$(spctl "${spctl_args[@]}" "$f" 2>&1 || true)"
  echo "$verdict"
  if ! grep -q ': accepted' <<<"$verdict"; then
    # spctl never "accepts" a bare command-line binary: it reports a valid Developer ID signature that "does not
    # seem to be an app" even when notarized (checked against a real notarization). The notary verdict above is
    # the proof for those; an app, pkg or dmg must still be accepted outright.
    case "$kind" in
      app|pkg|dmg) die "${f#"$stage"/}: Gatekeeper does not accept it" ;;
      *) { grep -q 'does not seem to be an app' <<<"$verdict" && grep -q 'origin=Developer ID Application' <<<"$verdict"; } \
        || die "${f#"$stage"/}: Gatekeeper does not accept it" ;;
    esac
  fi
done
# Only an app, pkg or dmg can carry a ticket; stapling a bare binary or an archive directory is an error.
case "$kind" in
  app|pkg|dmg)
    xcrun stapler staple "$stage"
    xcrun stapler validate "$stage"
    ;;
esac
