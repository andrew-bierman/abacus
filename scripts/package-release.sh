#!/usr/bin/env bash
# Build release archives and optional Linux packages from one self-contained binary per platform.
#
#   scripts/package-release.sh VERSION [--platforms "darwin-arm64 linux-amd64"] [--out DIR] [--linux-packages]
#
# --linux-packages uses nFPM v2.48.0 from PATH for the selected Linux targets.
#
# For each platform it runs scripts/embed-tools.sh (fetch and verify bd, lambe and beads-lease, build
# the Board CLI from its pinned npm package, compress them, write the notices) and then builds abacus
# with -tags embedtools so the tools are inside the binary. Each archive is laid out as
#   abacus_VERSION_OS_ARCH/{abacus, LICENSE, THIRD_PARTY_NOTICES.md, third_party/<tool>/LICENSE,
#                           third_party/<name>/LICENSE}
# with one third_party directory per built-in tool and per linked Go library whose license ships verbatim, and nothing else: no sidecar folder, no scripts. The notices and every license text are also inside
# the binary (`abacus licenses`). A Go library linked into abacus has its license shipped verbatim from
# the pinned Go module (manifest "linked_licenses"; sha256 pinned, the build fails closed on any
# mismatch). Archives are built in a work directory and moved into DIR only after every platform
# succeeded, so DIR never holds a partial release. DIR also gets EMBEDDED_TOOLS.md: the sha256 of every
# executable built in, per platform, for the release notes (the Board CLI is compiled by bun, whose
# output need not be reproducible, so its hash is recorded rather than pinned). DIR also gets tool-deps.json,
# the modules and packages compiled into the tools whose manifest entry sets "sbom_deps" (for the SBOM). Nothing is published,
# tagged or uploaded; the maintainer does that with the files left in DIR.
#
# Environment: SOURCE_DATE_EPOCH (default: the commit time of the source; see docs/reproducible-builds.md),
# ABACUS_BUNDLE_CACHE (downloads and Board builds, default .cache/bundle),
# ABACUS_BUNDLE_MANIFEST (manifest path, default bundled-tools.json), ABACUS_EMBED_BLOBS_DIR (where the
# generated blobs go, default internal/embedtools/blobs) and, for tests, ABACUS_EMBED_SCRIPT (a stand-in for
# embed-tools.sh) and ABACUS_PACKAGE_PREBUILT_BIN
# (an existing binary to use instead of running go build).
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck disable=SC2034  # read by scripts/lib/bundle.sh
BUNDLE_SCRIPT=package-release
manifest="${ABACUS_BUNDLE_MANIFEST:-$root/bundled-tools.json}"
cache="${ABACUS_BUNDLE_CACHE:-$root/.cache/bundle}"
out="$root/dist"
platforms="darwin-amd64 darwin-arm64 linux-amd64 linux-arm64"
linux_packages=false
# shellcheck source=lib/bundle.sh
source "$root/scripts/lib/bundle.sh"

[ $# -ge 1 ] || die "usage: $0 VERSION [--platforms \"darwin-arm64 ...\"] [--out DIR] [--linux-packages]"
version="${1#v}"; shift
while [ $# -gt 0 ]; do
  case "$1" in
    --platforms) platforms="${2:?}"; shift 2 ;;
    --out) out="${2:?}"; shift 2 ;;
    --linux-packages) linux_packages=true; shift ;;
    *) die "unknown argument $1" ;;
  esac
done
[[ "$version" =~ ^[0-9A-Za-z][0-9A-Za-z._-]*$ ]] || die "bad version '$version'"
need jq
need go
# Reproducible builds (docs/reproducible-builds.md): every timestamp is SOURCE_DATE_EPOCH, by default the
# commit time of the checked-out source (the tag commit in a release).
if [ -z "${SOURCE_DATE_EPOCH:-}" ]; then
  SOURCE_DATE_EPOCH="$(git -C "$root" log -1 --format=%ct 2>/dev/null)" \
    || die "SOURCE_DATE_EPOCH is not set and the source has no git commit to take it from"
fi
[[ "$SOURCE_DATE_EPOCH" =~ ^[0-9]+$ ]] || die "SOURCE_DATE_EPOCH must be seconds since 1970, not '$SOURCE_DATE_EPOCH'"

mkdir -p "$out"
rm -f "$out/SHA256SUMS" "$out/EMBEDDED_TOOLS.md" "$out/tool-deps.json" # stale files must never describe a different build
package_version=
if "$linux_packages"; then
  for p in $platforms; do
    [[ "$p" == linux-* ]] || continue
    need nfpm
    [[ "$version" =~ ^([0-9]+\.[0-9]+\.[0-9]+)([-.]([0-9A-Za-z.]+))?$ ]] \
      || die "bad Linux package version '$version'"
    package_version="${BASH_REMATCH[1]}"
    suffix="${BASH_REMATCH[3]}"
    [ -z "$suffix" ] || package_version+="~$suffix"
    break
  done
fi

work="$(mktemp -d "${TMPDIR:-/tmp}/abacus-package.XXXXXX")"
trap 'rm -rf "$work"' EXIT
mkdir "$work/out"
tools=()
while IFS= read -r t; do tools+=("$t"); done < <(jq -r '.tools[].name' "$manifest")
check_tool_names "${tools[@]}"
blobs_base="${ABACUS_EMBED_BLOBS_DIR:-$root/internal/embedtools/blobs}"
# go:embed only reads the package's own blobs/ directory, so a real build cannot use another one.
[ -z "${ABACUS_EMBED_BLOBS_DIR:-}" ] || [ -n "${ABACUS_PACKAGE_PREBUILT_BIN:-}" ] \
  || die "ABACUS_EMBED_BLOBS_DIR is only for tests with ABACUS_PACKAGE_PREBUILT_BIN"
{
  echo "# Embedded tools, abacus $version"
  echo
  echo "sha256 of each executable built into the binary. bd, lambe and beads-lease are the upstream"
  echo "release files (pinned in bundled-tools.json). The Board CLI is compiled by bun from the npm"
  echo "package at the pinned integrity; its output may differ between builds, so record this hash."
  echo
  echo "| platform | tool | version | sha256 of the executable | compressed in the binary |"
  echo "| --- | --- | --- | --- | --- |"
} >"$work/EMBEDDED_TOOLS.md"

assets=()
for p in $platforms; do
  os="${p%-*}"; arch="${p#*-}"
  name="abacus_${version}_${os}_${arch}"
  archive="$name.tar.gz"
  [ ! -f "$work/out/$archive" ] || continue # A repeated platform still produces one asset set.
  stage="$work/$name"
  blobs="$blobs_base/$p"
  mkdir -p "$stage"
  echo "== $name"

  bash "${ABACUS_EMBED_SCRIPT:-$root/scripts/embed-tools.sh}" --platform "$p" --out "$work/tools-$p" --blobs "$blobs" \
    || die "embed-tools.sh failed for $p"
  # Every manifest tool must be in the blob set as a non-empty compressed file; a release never ships a gap.
  for tool in "${tools[@]}"; do
    [ -s "$blobs/$tool.zst" ] || die "$tool is missing from the embedded set for $p"
  done

  if [ -n "${ABACUS_PACKAGE_PREBUILT_BIN:-}" ]; then
    cp "$ABACUS_PACKAGE_PREBUILT_BIN" "$stage/abacus"
  else
    # -trimpath and -buildvcs=false keep the checkout path and VCS state out of the binary; -s -w drops the
    # symbol and DWARF tables; cgo is off. The one input that varies is the version, which is the tag.
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -C "$root" -trimpath -buildvcs=false -tags embedtools \
      -ldflags "-s -w -X main.version=$version" -o "$stage/abacus" ./cmd/abacus
  fi

  # Notices and licenses are the very files embedded in the binary.
  cp "$blobs/THIRD_PARTY_NOTICES.md" "$stage/THIRD_PARTY_NOTICES.md"
  mkdir -p "$stage/third_party"
  if [ -d "$blobs/licenses" ]; then
    for d in "$blobs"/licenses/*/; do
      [ -d "$d" ] || continue
      mkdir -p "$stage/third_party/$(basename "$d")"
      cp "$d"* "$stage/third_party/$(basename "$d")/"
    done
  fi
  for tool in "${tools[@]}"; do
    [ -s "$stage/third_party/$tool/LICENSE" ] || die "no license text for $tool in $name"
  done
  [ -s "$stage/third_party/gopsutil/LICENSE" ] || die "no license text for gopsutil in $name"

  while IFS= read -r tool; do
    read -r _ _ exe_sha <"$work/tools-$p/.pins/$tool"
    echo "| $p | $tool | $(tool_field "$tool" .version) | \`$exe_sha\` | $(wc -c <"$blobs/$tool.zst" | tr -d ' ') bytes |" >>"$work/EMBEDDED_TOOLS.md"
  done < <(printf '%s\n' "${tools[@]}")
  for tool in "${tools[@]}"; do
    is_npm "$tool" || continue
    echo "| $p | bun runtime inside $tool | $(tool_field "$tool" .bun_version) | \`$(tool_field "$tool" ".bun_runtime[\"$p\"].sha256")\` (verified release archive $(tool_field "$tool" ".bun_runtime[\"$p\"].asset")) | - |" >>"$work/EMBEDDED_TOOLS.md"
  done

  # What is compiled into each bundled tool (Go build info, or the npm lockfile), for the SBOM.
  for tool in "${tools[@]}"; do
    kind="$(tool_field "$tool" '.sbom_deps // empty')"
    [ -n "$kind" ] || continue
    case "$kind" in
      go-buildinfo) list="$("$root/scripts/tool-deps.sh" go "$work/tools-$p/$tool")" || die "cannot list the Go modules in $tool for $p" ;;
      npm-lockfile) list="$("$root/scripts/tool-deps.sh" npm "$root/$(tool_field "$tool" .lockfile)")" || die "cannot list the npm packages of $tool" ;;
      *) die "bad sbom_deps '$kind' for $tool" ;;
    esac
    jq -n --arg t "$tool" --argjson l "$list" '{($t): $l}' >>"$work/deps-$p.jsonl"
  done

  cp "$root/LICENSE" "$stage/"
  chmod 0644 "$stage/LICENSE" "$stage/THIRD_PARTY_NOTICES.md"
  chmod 0755 "$stage/abacus"
  find "$stage/third_party" -type f -exec chmod 0644 {} +
  find "$stage" -type d -exec chmod 0755 {} +
  echo "   abacus binary: $(wc -c <"$stage/abacus" | tr -d ' ') bytes"

  # Sorted entries, every mtime SOURCE_DATE_EPOCH, no owner, no gzip name or time (bsdtar and GNU tar differ).
  go run -C "$root" ./internal/release/cmd/reprotar -epoch "$SOURCE_DATE_EPOCH" -o "$work/out/$archive" -C "$work" "$name"
  assets+=("$archive")

  if [ "$os" = linux ] && [ -n "$package_version" ]; then
    for format in deb rpm; do
      asset="$name.$format"
      ABACUS_PACKAGE_STAGE="$stage" ABACUS_PACKAGE_VERSION="$package_version" \
        ABACUS_PACKAGE_ARCH="$arch" SOURCE_DATE_EPOCH="$SOURCE_DATE_EPOCH" \
        nfpm package --config "$root/scripts/nfpm.yaml" --packager "$format" --target "$work/out/$asset" \
        || die "nFPM failed to build $asset"
      [ -s "$work/out/$asset" ] || die "nFPM did not produce a nonempty $asset"
      assets+=("$asset")
    done
  fi

  rm -rf "$stage" "$work/tools-$p"
done

(
  cd "$work/out"
  for f in ${assets[@]+"${assets[@]}"}; do
    digest="$(sha "$f")"
    printf '%s  %s\n' "$digest" "$f"
  done >SHA256SUMS
)
cp "$work/EMBEDDED_TOOLS.md" "$work/out/"
# tool-deps.json: {"<tool>": [{ecosystem,name,version}]}, the union over the platforms (not a release asset;
# the release workflow merges it into the SBOM with scripts/sbom-add-tools.sh).
{ echo '{}'; cat "$work"/deps-*.jsonl 2>/dev/null || true; } | jq -s 'reduce .[] as $o ({}; reduce ($o | to_entries[]) as $e (.; .[$e.key] = ((.[$e.key] // []) + $e.value | unique)))' >"$work/out/tool-deps.json"
# Every platform succeeded. Promote the checksum manifest last.
for f in ${assets[@]+"${assets[@]}"}; do
  mv -f "$work/out/$f" "$out/"
  echo "   $(du -h "$out/$f" | cut -f1)  $out/$f"
done
mv -f "$work/out/EMBEDDED_TOOLS.md" "$work/out/tool-deps.json" "$out/"
mv -f "$work/out/SHA256SUMS" "$out/"
echo "wrote $out/SHA256SUMS and $out/EMBEDDED_TOOLS.md"
