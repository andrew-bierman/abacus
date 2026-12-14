#!/usr/bin/env bash
# Check producer digests before running Linux archives or publishing release assets.
set -euo pipefail
export LC_ALL=C
shopt -s dotglob nullglob

die() { printf '%s\n' "$*" >&2; exit 1; }

require_files() {
  local dir=$1 file
  shift
  for file in "$@"; do
    [[ -f "$dir/$file" && ! -L "$dir/$file" && -s "$dir/$file" ]] ||
      die "expected a nonempty regular file: $dir/$file"
  done
}

# Check the entire producer manifest before trusting any of its records. The
# verifier can select a subset when the other files are on another runner or
# when signed Darwin archives have replaced the original bytes.
verify_manifest() {
  local manifest=$1 dir=$2 selected=$3
  shift 3
  require_files "$(dirname -- "$manifest")" "$(basename -- "$manifest")"
  awk -v expected="$*" -v selected="$selected" '
    BEGIN {
      count = split(expected, names, " ")
      for (i = 1; i <= count; i++) allowed[names[i]] = 1
      n = split(selected, names, " ")
      for (i = 1; i <= n; i++) verify[names[i]] = 1
    }
    {
      digest = substr($0, 1, 64)
      separator = substr($0, 65, 2)
      name = substr($0, 67)
      if (length(digest) != 64 || digest ~ /[^[:xdigit:]]/ ||
          (separator != "  " && separator != " *") || !(name in allowed) || (name in seen)) {
        printf "line %d: malformed, unexpected, or duplicate checksum record\n", FNR > "/dev/stderr"
        invalid = 1
        exit 1
      }
      seen[name] = 1
      if (name in verify) records[++record_count] = $0
    }
    END {
      if (invalid) exit 1
      for (name in allowed) {
        if (!(name in seen)) {
          printf "missing checksum for %s\n", name > "/dev/stderr"
          exit 1
        }
      }
      for (i = 1; i <= record_count; i++) print records[i]
    }
  ' < "$manifest" | (cd -- "$dir" && sha256sum --strict -c -) ||
    die "checksum verification failed for $manifest"
}

usage() {
  die "usage: $0 VERSION DIST_DIR PROOF_DIR SIGNED
       $0 --linux-archive VERSION ARCHIVE_DIR GOARCH
       $0 --linux-packages VERSION PACKAGE_DIR GOARCH"
}

[[ $# == 4 ]] || usage
mode=publish
case "$1" in
  --linux-archive|--linux-packages) mode=$1; shift ;;
esac
version=$1
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-.][0-9A-Za-z.]+)?$ ]] || die "invalid release version: $version"

prefix="abacus_${version}"
darwin=("${prefix}_darwin_amd64.tar.gz" "${prefix}_darwin_arm64.tar.gz")
linux=("${prefix}_linux_amd64.tar.gz" "${prefix}_linux_arm64.tar.gz")
archives=("${darwin[@]}" "${linux[@]}")
amd64=("${prefix}_linux_amd64.deb" "${prefix}_linux_x86_64.rpm")
arm64=("${prefix}_linux_arm64.deb" "${prefix}_linux_aarch64.rpm")

if [[ "$mode" != publish ]]; then
  dir=$2
  arch=$3
  case "$arch" in
    amd64) archive=${linux[0]}; packages=("${amd64[@]}") ;;
    arm64) archive=${linux[1]}; packages=("${arm64[@]}") ;;
    *) die "invalid Linux architecture: $arch" ;;
  esac
  if [[ "$mode" == --linux-archive ]]; then
    require_files "$dir" "$archive"
    verify_manifest "$dir/SHA256SUMS" "$dir" "$archive" "${archives[@]}"
  else
    entries=("$dir"/*)
    manifest="SHA256SUMS.linux-$arch"
    [[ ${#entries[@]} -eq 3 ]] || die "expected exactly three files in $dir"
    require_files "$dir" "${packages[@]}"
    verify_manifest "$dir/$manifest" "$dir" "${packages[*]}" "${packages[@]}" "$archive"
  fi
  exit
fi

dist=$2
proof=$3
signed=$4
case "$signed" in true|false) ;; *) die "SIGNED must be true or false" ;; esac
require_files "$dist" "${archives[@]}" "${amd64[@]}" "${arm64[@]}"
archive_candidates=("$dist"/*.tar.gz)
package_candidates=("$dist"/*.deb "$dist"/*.rpm)
[[ ${#archive_candidates[@]} -eq ${#archives[@]} ]] || die "unexpected archive in $dist"
[[ ${#package_candidates[@]} -eq 4 ]] || die "unexpected package in $dist"

original=("${archives[@]}")
if [[ "$signed" == true ]]; then
  original=("${linux[@]}")
  verify_manifest "$proof/SHA256SUMS.signed-darwin" "$dist" "${darwin[*]}" "${darwin[@]}"
fi
verify_manifest "$proof/SHA256SUMS" "$dist" "${original[*]}" "${archives[@]}"
verify_manifest "$proof/SHA256SUMS.linux-amd64" "$dist" "${amd64[*]} ${linux[0]}" "${amd64[@]}" "${linux[0]}"
verify_manifest "$proof/SHA256SUMS.linux-arm64" "$dist" "${arm64[*]} ${linux[1]}" "${arm64[@]}" "${linux[1]}"
