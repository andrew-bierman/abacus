#!/usr/bin/env bash
# Build Debian and RPM packages from one bundled Linux release archive.

package_error() {
  printf '%s: %s\n' "${0##*/}" "$*" >&2
  exit 1
}

# The builder and verifier share the release asset and native metadata rules.
linux_package_inputs() {
  [[ $# == 4 && -n "$4" ]] || package_error "usage: $0 VERSION GOARCH ARCHIVE OUTPUT_DIR"
  version="${1#v}"
  goarch="$2"
  archive="$3"
  local LC_ALL=C
  if [[ "$version" =~ ^([0-9]+\.[0-9]+\.[0-9]+)([-.]([0-9A-Za-z.]+))?$ ]]; then
    package_version="${BASH_REMATCH[1]}"
    case "${BASH_REMATCH[2]}" in
      -*) package_version+="~dash.${BASH_REMATCH[3]}" ;;
      .*) package_version+="~dot.${BASH_REMATCH[3]}" ;;
    esac
  else
    package_error "bad release version '$version'"
  fi
  case "$goarch" in
    amd64) rpm_arch=x86_64 ;;
    arm64) rpm_arch=aarch64 ;;
    *) package_error "unsupported Linux architecture '$goarch'" ;;
  esac
  archive_root="abacus_${version}_linux_${goarch}"
  archive_name="$archive_root.tar.gz"
  deb_name="$archive_root.deb"
  rpm_name="abacus_${version}_linux_${rpm_arch}.rpm"
  [[ "${archive##*/}" == "$archive_name" && -f "$archive" && -s "$archive" ]] ||
    package_error "expected a nonempty archive named $archive_name"
}

package_scratch() {
  local scratch_root="${TMPDIR:-${RUNNER_TEMP:-$HOME/.cache}}"
  mkdir -p -- "$scratch_root" && mktemp -d -- "$scratch_root/abacus-linux.XXXXXXXX"
}

stage_linux_archive() {
  # Copy file contents only. Archive ownership, modes and link targets are never applied.
  python3 - "$1" "$2" "$archive_root" <<'PY'
import shutil
import sys
import tarfile
from pathlib import Path

archive, stage, root = sys.argv[1:]
stage = Path(stage)
required_files = {"abacus", "LICENSE", "THIRD_PARTY_NOTICES.md"}
seen = set()

with tarfile.open(archive, "r:gz") as bundle:
    for member in bundle:
        parts = member.name.split("/")
        if (parts[0] != root or any(part in {"", ".", ".."} for part in parts)
                or any(ord(char) < 32 or ord(char) == 127 for char in member.name)
                or member.name in seen):
            sys.exit(f"invalid archive path: {member.name!r}")
        seen.add(member.name)

        relative = parts[1:]
        target = stage.joinpath(*relative)
        if not relative or relative[0] == "third_party":
            if member.isdir():
                target.mkdir(parents=True, exist_ok=True)
                continue
            allowed_file = len(relative) > 1
        else:
            allowed_file = len(relative) == 1 and relative[0] in required_files

        if not allowed_file or member.type not in (tarfile.REGTYPE, tarfile.AREGTYPE) or member.size == 0:
            sys.exit(f"invalid archive payload: {member.name!r}")
        target.parent.mkdir(parents=True, exist_ok=True)
        with bundle.extractfile(member) as source, target.open("xb") as output:
            shutil.copyfileobj(source, output)

if any(not (stage / name).is_file() for name in required_files):
    sys.exit("archive is missing abacus, LICENSE or THIRD_PARTY_NOTICES.md")
if not any(path.is_file() for path in (stage / "third_party").rglob("*")):
    sys.exit("archive is missing third-party licenses")
PY
}

stage_package_payload() {
  local payload="$1" dest="$2" docs="$2/$3"
  install -Dm0755 "$payload/abacus" "$dest/usr/bin/abacus"
  install -d -m0755 "$docs"
  install -m0644 "$payload/LICENSE" "$payload/THIRD_PARTY_NOTICES.md" "$docs/"
  cp -R -- "$payload/third_party" "$docs/"
}

build_linux_packages() {
  linux_package_inputs "$@"
  (( EUID != 0 )) || package_error "run the package builders as an unprivileged user"
  local output out_parent script_dir
  publish=''
  output="$(realpath -ms -- "$4")"
  out_parent="$(dirname -- "$output")"
  script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
  scratch="$(package_scratch)"
  trap 'rm -rf -- "$scratch"; if [[ -n "$publish" ]]; then rm -rf -- "$publish"; fi' EXIT
  stage_linux_archive "$archive" "$scratch/payload"

  local deb="$scratch/deb" rpm="$scratch/rpm"
  stage_package_payload "$scratch/payload" "$deb" usr/share/doc/abacus
  cat >"$deb/usr/share/doc/abacus/copyright" <<'COPYRIGHT'
Upstream-Name: Abacus
Source: https://github.com/andrew-bierman/abacus

Abacus is copyright its contributors and licensed under GPL-3.0-or-later.
The license text, third-party notices, and accompanying licenses are shipped
as LICENSE, THIRD_PARTY_NOTICES.md, and third_party/ in this directory.
COPYRIGHT
  install -d -m0755 "$deb/DEBIAN"
  cat >"$deb/DEBIAN/control" <<CONTROL
Package: abacus
Version: $package_version-1
Section: utils
Priority: optional
Architecture: $goarch
Maintainer: Andrew Bierman <94939237+andrew-bierman@users.noreply.github.com>
Homepage: https://github.com/andrew-bierman/abacus
Description: Unified command-line interface for agent workspace tools
CONTROL
  dpkg-deb --root-owner-group --build "$deb" "$scratch/$deb_name"

  stage_package_payload "$scratch/payload" "$rpm/SOURCES/payload" usr/share/licenses/abacus
  rpmbuild -bb --target "$rpm_arch" --define "_topdir $rpm" --define "_tmppath $scratch" \
    --define "abacus_version $package_version" "$script_dir/packaging/abacus.spec"

  # Publish through one rename on the output filesystem, including across scratch filesystems.
  mkdir -p -- "$out_parent"
  [[ ! -L "$output" ]] || package_error "output directory is a symlink: $output"
  publish="$(mktemp -d -- "$out_parent/.abacus-packages.XXXXXXXX")"
  install -m0644 "$scratch/$deb_name" "$publish/$deb_name"
  install -m0644 "$rpm/RPMS/$rpm_arch/abacus-$package_version-1.$rpm_arch.rpm" "$publish/$rpm_name"
  chmod 0755 "$publish"
  mv -T -- "$publish" "$output"
  publish=''
  printf 'Built %s and %s in %s\n' "$deb_name" "$rpm_name" "$output"
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  set -euo pipefail
  umask 022
  build_linux_packages "$@"
fi
