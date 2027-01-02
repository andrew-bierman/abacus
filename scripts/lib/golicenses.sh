# shellcheck shell=bash
# Notices for the Go code linked into the abacus binary. Sourced by scripts/package-release.sh;
# reads only go.mod, go.sum and the local module cache.
#
# The set comes from `go list -deps` of the binary for the target platform, so it is exactly the
# modules that are linked (build-tag and GOOS specific), not everything go.mod mentions. The output
# holds no paths or times, so archives stay reproducible.

# go_linked_packages ROOT OS ARCH -> lines "module<TAB>version<TAB>module dir<TAB>package dir",
# sorted, std and the main module excluded.
# shellcheck disable=SC2016 # the go list template is not for the shell to expand
go_linked_packages() {
  local root="$1" os="$2" arch="$3"
  # -buildvcs=false, as the build has: a list needs no VCS stamp.
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go list -C "$root" -buildvcs=false -deps \
    -f '{{$d := .Dir}}{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{.Dir}}{{"\t"}}{{$d}}{{end}}{{end}}' ./cmd/abacus \
    | LC_ALL=C sort -u
}

go_license_text() {
  echo "License file \`$2\`:"
  echo
  echo '```text'
  cat "$1"
  [ -z "$(tail -c1 "$1")" ] || echo
  echo '```'
  echo
}

# go_module_licenses MODULE_DIR PACKAGE_DIR... -> every license-like file at the module root and in
# each directory between it and a linked package (code copied into a module keeps its own license
# there). Fails when the module root has none.
go_module_licenses() (
  local root="$1" dir f found=0 LC_ALL=C
  shift
  while IFS= read -r dir; do
    for f in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/COPYRIGHT* "$dir"/NOTICE* "$dir"/PATENTS* "$dir"/UNLICENSE*; do
      [ -f "$f" ] && [[ "$f" != *.go ]] || continue
      [ "$dir" != "$root" ] || found=1
      go_license_text "$f" "${f#"$root"/}"
    done
  done < <(
    for dir in "$root" "$@"; do
      while [[ "$dir" == "$root"/* ]]; do printf '%s\n' "$dir"; dir="${dir%/*}"; done
      printf '%s\n' "$root"
    done | sort -u
  )
  [ "$found" = 1 ]
)

# go_notices ROOT OS ARCH -> the notices on stdout. Fails when the module list cannot be read or a
# linked module has no license file, so a release never ships incomplete notices.
go_notices() {
  local root="$1" os="$2" arch="$3" list path version dir goroot
  local -a dirs
  list="$(go_linked_packages "$root" "$os" "$arch")" || return 1
  [ -n "$list" ] || { echo "no linked Go modules found" >&2; return 1; }

  echo "# Third-party notices"
  echo
  echo "abacus is licensed under GPL-3.0-or-later (see LICENSE). The \`abacus\` binary for $os/$arch"
  echo "also contains the Go modules below and the Go standard library, under their own licenses."
  echo
  while IFS=$'\t' read -r path version dir; do
    mapfile -t dirs < <(awk -F '\t' -v m="$path" '$1 == m { print $4 }' <<<"$list")
    echo "## $path $version"
    echo
    go_module_licenses "$dir" "${dirs[@]}" ||
      { echo "$path $version has no license file in the module cache" >&2; return 1; }
  done < <(cut -f1-3 <<<"$list" | LC_ALL=C sort -u)

  # Every Go binary also contains the Go standard library and runtime.
  goroot="$(go env -C "$root" GOROOT)" && [ -f "$goroot/LICENSE" ] ||
    { echo "no Go LICENSE found" >&2; return 1; }
  echo "## Go standard library and runtime"
  echo
  go_license_text "$goroot/LICENSE" LICENSE
  [ ! -f "$goroot/PATENTS" ] || go_license_text "$goroot/PATENTS" PATENTS
}
