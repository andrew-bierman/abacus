#!/usr/bin/env bash
# Install and verify one Linux package pair and write its release checksums.
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=package-linux-release.sh
source "$script_dir/package-linux-release.sh"

linux_package_inputs "$@"
package_dir="$(realpath -e -- "$4")"
manifest_name="SHA256SUMS.linux-$goarch"
manifest="$package_dir/$manifest_name"
[[ -d "$package_dir" && ! -e "$manifest" && ! -L "$manifest" ]] ||
  package_error "expected a fresh package directory without $manifest_name"
for package in "$deb_name" "$rpm_name"; do
  [[ -f "$package_dir/$package" && -s "$package_dir/$package" && ! -L "$package_dir/$package" ]] ||
    package_error "expected a nonempty package named $package"
done

scratch="$(package_scratch)"
pending=''
trap 'rm -rf -- "$scratch"; if [[ -n "$pending" ]]; then rm -f -- "$pending"; fi' EXIT
mkdir "$scratch/inputs"
cp -- "$package_dir/$deb_name" "$package_dir/$rpm_name" "$scratch/inputs/"
cp -- "$archive" "$scratch/$archive_name"
stage_linux_archive "$scratch/$archive_name" "$scratch/payload"
mv -- "$scratch/payload/abacus" "$scratch/abacus"
exe_digest="$(sha256sum <"$scratch/abacus")"
exe_digest="${exe_digest%% *}"

license_inventory() (
  cd -- "$1"
  export LC_ALL=C
  # Record entry types as well as file bytes, including empty directories.
  find . ! -path './copyright' -printf '%y %p\0' | sort -z | sha256sum &&
  find . ! -path './copyright' -type f -print0 | sort -z | xargs -0 -r sha256sum | sha256sum
)

verify_install() {
  local package="/inputs/$1" arch="$2" native_version="$3" expected_exe="$4" expected_licenses="$5"
  local metadata expected_metadata docs
  case "$package" in
    *.deb)
      [[ "$(dpkg --print-architecture)" == "$arch" ]] || package_error "Debian architecture mismatch"
      metadata="$(dpkg-deb -f "$package" Package Version Architecture)"
      expected_metadata="$(printf 'Package: abacus\nVersion: %s-1\nArchitecture: %s' "$native_version" "$arch")"
      printf '%s\n' "$metadata" >&2
      [[ "$metadata" == "$expected_metadata" ]] || package_error "unexpected package metadata"
      # Debian slim excludes documentation by default. Include Abacus's license tree.
      dpkg --path-include='/usr/share/doc/abacus/*' -i "$package" >&2
      docs=/usr/share/doc/abacus
      [[ -f "$docs/copyright" && -s "$docs/copyright" && ! -L "$docs/copyright" ]]
      ;;
    *.rpm)
      [[ "$(rpm --eval '%{_arch}')" == "$arch" ]] || package_error "RPM architecture mismatch"
      metadata="$(rpm -qp --queryformat '%{NAME} %{VERSION} %{RELEASE} %{ARCH} %{LICENSE}' "$package")"
      expected_metadata="abacus $native_version 1 $arch GPL-3.0-or-later"
      printf '%s\n' "$metadata" >&2
      [[ "$metadata" == "$expected_metadata" ]] || package_error "unexpected package metadata"
      rpm -i "$package" >&2
      docs=/usr/share/licenses/abacus
      [[ ! -e "$docs/copyright" && ! -L "$docs/copyright" ]]
      ;;
  esac

  local executable digest licenses
  executable="$(command -v abacus)"
  [[ "$executable" == /usr/bin/abacus && -f "$executable" && ! -L "$executable" ]] ||
    package_error "expected /usr/bin/abacus on the default PATH"
  [[ "$(stat -c '%a %u %g' "$executable")" == '755 0 0' ]] ||
    package_error "expected a root-owned executable with mode 0755"
  digest="$(sha256sum <"$executable")"
  [[ "${digest%% *}" == "$expected_exe" ]] || package_error "executable SHA-256 differs from the archive"
  [[ -d "$docs" && ! -L "$docs" ]]
  licenses="$(license_inventory "$docs")"
  [[ "$licenses" == "$expected_licenses" ]] || package_error "license tree differs from the archive"

  export HOME
  HOME="$(mktemp -d)"
  cd "$HOME"
  abacus version >&2
  abacus version --json
}

expected_licenses="$(license_inventory "$scratch/payload")"
proof_container() {
  local image="$1" package="$2" arch="$3" image_ref report
  docker pull --platform "linux/$goarch" "$image"
  image_ref="$(docker image inspect --format '{{index .RepoDigests 0}}' "$image")"
  printf 'Verifying %s in %s (linux/%s)\n' "$package" "$image_ref" "$goarch"
  report="$(
    {
      declare -f package_error license_inventory verify_install
      printf '%s\n' 'verify_install "$@"'
    } | docker run --rm -i --network none --platform "linux/$goarch" \
      --mount "type=bind,src=$scratch/inputs,target=/inputs,readonly" \
      "$image_ref" bash -euo pipefail -s -- "$package" "$arch" "$package_version" "$exe_digest" "$expected_licenses"
  )" || package_error "container checks failed for $package"
  jq -e --arg version "$version" '.version == $version' >/dev/null <<<"$report" ||
    package_error "expected abacus version $version for $package"
  printf 'Verified %s (release %s), executable SHA-256 %s and license parity\n' "$package" "$version" "$exe_digest"
}

proof_container debian:bookworm-slim "$deb_name" "$goarch"
proof_container almalinux:9 "$rpm_name" "$rpm_arch"

# Verify the originals still match the snapshots installed in the containers.
pending="$(mktemp -- "$package_dir/.$manifest_name.XXXXXXXX")"
(
  cd "$scratch/inputs"
  sha256sum -- "$deb_name" "$rpm_name"
) >"$pending"
(
  cd "$scratch"
  sha256sum -- "$archive_name"
) >>"$pending"
(cd "$package_dir" && head -n 2 -- "$pending" | sha256sum --strict -c -)
(cd "$(dirname -- "$archive")" && tail -n 1 -- "$pending" | sha256sum --strict -c -)
chmod 0644 "$pending"
ln -T -- "$pending" "$manifest"
printf 'Wrote %s\n' "$manifest"
