#!/usr/bin/env bash
# Set the macOS signing secrets on one or more GitHub repos from a local credentials file.
#
#   scripts/set-secrets.sh [--dry-run] OWNER/REPO [OWNER/REPO ...]
#
# Reads ~/.config/apple-release/credentials.env (override: APPLE_RELEASE_CREDENTIALS; refused unless the
# file is mode 0600). Format, KEY=VALUE per line, '#' comments, never sourced:
#   P12_PATH, P12_PASSWORD                      Developer ID Application certificate (.p12) and its password
#   APPLE_ID, APPLE_APP_PASSWORD, APPLE_TEAM_ID notarize with an Apple ID and app-specific password, or
#   NOTARY_KEY_ID, NOTARY_ISSUER, NOTARY_KEY_PATH   with an App Store Connect API key (.p8)
# Secrets set (names only are ever printed; values go to `gh secret set` on stdin):
#   DEVELOPER_ID_P12_BASE64, DEVELOPER_ID_P12_PASSWORD
#   APPLE_NOTARY_APPLE_ID, APPLE_NOTARY_PASSWORD, APPLE_TEAM_ID        (Apple ID group)
#   MACOS_NOTARY_KEY_ID, MACOS_NOTARY_ISSUER, MACOS_NOTARY_KEY_P8_BASE64  (API key group)
# --dry-run lists the names that would be set and changes nothing.
set -euo pipefail

die() { echo "set-secrets: $*" >&2; exit 1; }

dry=0; repos=()
for a in "$@"; do
  case "$a" in
    --dry-run) dry=1 ;;
    -*) die "unknown option $a" ;;
    */*) repos+=("$a") ;;
    *) die "expected OWNER/REPO, got $a" ;;
  esac
done
[ ${#repos[@]} -gt 0 ] || die "usage: $0 [--dry-run] OWNER/REPO [OWNER/REPO ...]"

file="${APPLE_RELEASE_CREDENTIALS:-$HOME/.config/apple-release/credentials.env}"
[ -f "$file" ] || die "$file not found"
if [ "$(uname -s)" = Darwin ]; then mode="$(stat -f %Lp "$file")"; else mode="$(stat -c %a "$file")"; fi # BSD and GNU stat differ; GNU "stat -f" is filesystem status and succeeds
[ "$mode" = 600 ] || die "$file must be mode 0600 (is $mode): chmod 600 it"

# Parse, do not source: only the known keys, optional surrounding quotes stripped.
P12_PATH='' P12_PASSWORD='' APPLE_ID='' APPLE_APP_PASSWORD='' APPLE_TEAM_ID='' NOTARY_KEY_ID='' NOTARY_ISSUER='' NOTARY_KEY_PATH=''
while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in ''|'#'*) continue ;; esac
  k="${line%%=*}"; v="${line#*=}"
  case "$v" in \"*\") v="${v#\"}"; v="${v%\"}" ;; \'*\') v="${v#\'}"; v="${v%\'}" ;; esac
  case "$k" in
    P12_PATH|P12_PASSWORD|APPLE_ID|APPLE_APP_PASSWORD|APPLE_TEAM_ID|NOTARY_KEY_ID|NOTARY_ISSUER|NOTARY_KEY_PATH) printf -v "$k" '%s' "$v" ;;
  esac
done <"$file"

# name -> how to read its value: v:VARIABLE, or f:VARIABLE (base64 of the file that variable points to).
plan=()
[ -n "$P12_PATH" ] && [ -n "$P12_PASSWORD" ] || die "P12_PATH and P12_PASSWORD are required"
[ -s "$P12_PATH" ] || die "P12_PATH is not a readable file"
plan+=("DEVELOPER_ID_P12_BASE64=f:P12_PATH" "DEVELOPER_ID_P12_PASSWORD=v:P12_PASSWORD")
n_id=0; n_key=0
for v in "$APPLE_ID" "$APPLE_APP_PASSWORD" "$APPLE_TEAM_ID"; do [ -z "$v" ] || n_id=$((n_id+1)); done
for v in "$NOTARY_KEY_ID" "$NOTARY_ISSUER" "$NOTARY_KEY_PATH"; do [ -z "$v" ] || n_key=$((n_key+1)); done
[ "$n_id" = 0 ] || [ "$n_id" = 3 ] || die "APPLE_ID, APPLE_APP_PASSWORD and APPLE_TEAM_ID must all be set ($n_id of 3)"
[ "$n_key" = 0 ] || [ "$n_key" = 3 ] || die "NOTARY_KEY_ID, NOTARY_ISSUER and NOTARY_KEY_PATH must all be set ($n_key of 3)"
[ "$n_id$n_key" != 00 ] || die "set the Apple ID group or the API key group"
if [ "$n_id" = 3 ]; then
  plan+=("APPLE_NOTARY_APPLE_ID=v:APPLE_ID" "APPLE_NOTARY_PASSWORD=v:APPLE_APP_PASSWORD" "APPLE_TEAM_ID=v:APPLE_TEAM_ID")
fi
if [ "$n_key" = 3 ]; then
  [ -s "$NOTARY_KEY_PATH" ] || die "NOTARY_KEY_PATH is not a readable file"
  plan+=("MACOS_NOTARY_KEY_ID=v:NOTARY_KEY_ID" "MACOS_NOTARY_ISSUER=v:NOTARY_ISSUER" "MACOS_NOTARY_KEY_P8_BASE64=f:NOTARY_KEY_PATH")
fi

for repo in "${repos[@]}"; do
  for item in "${plan[@]}"; do
    name="${item%%=*}"; src="${item#*=}"; var="${src#?:}"
    if [ "$dry" = 1 ]; then echo "$repo: would set $name"; continue; fi
    if [ "${src%%:*}" = f ]; then base64 <"${!var}" | tr -d '\n'; else printf '%s' "${!var}"; fi \
      | gh secret set "$name" --repo "$repo" >/dev/null
    echo "$repo: set $name"
  done
done
