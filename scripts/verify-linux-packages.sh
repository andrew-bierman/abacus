#!/usr/bin/env bash
# Verify and install the release packages in disposable Debian and Fedora containers.
set -euo pipefail

die() { echo "$*" >&2; exit 1; }

[ "$#" = 3 ] || die "usage: $0 VERSION {amd64|arm64} ASSET_DIR"
version=${1#v}
arch=$2
[[ "$version" =~ ^([0-9]+\.[0-9]+\.[0-9]+)([-.]([0-9A-Za-z.]+))?$ ]] || die "invalid version: $version"
package_version=${BASH_REMATCH[1]}
suffix=${BASH_REMATCH[3]}
if [ -n "$suffix" ]; then
  package_version="$package_version~$suffix"
fi
case "$arch" in
  amd64) rpm_arch=x86_64 ;;
  arm64) rpm_arch=aarch64 ;;
  *) die "unsupported architecture: $arch" ;;
esac
assets=$(cd -- "$3" && pwd -P)
name="abacus_${version}_linux_${arch}"
for file in "$name.tar.gz" "$name.deb" "$name.rpm"; do
  [ -f "$assets/$file" ] && [ -s "$assets/$file" ] || die "missing or empty asset: $assets/$file"
done
for tool in docker jq; do
  command -v "$tool" >/dev/null || die "$tool is required"
done

for format in deb rpm; do
  case "$format" in
    deb) image=debian:13-slim; header_arch=$arch ;;
    rpm) image=fedora:44; header_arch=$rpm_arch ;;
  esac
  echo "Verifying $name.$format on $image (linux/$arch)"
  version_json=$(
    docker run --rm --interactive --platform "linux/$arch" --network none \
      --volume "$assets:/assets:ro" "$image" bash -s -- "$name" "$format" "$package_version" "$header_arch" <<'CONTAINER'
set -euo pipefail
die() { echo "$*" >&2; exit 1; }
name=$1
format=$2
version=$3
arch=$4
package="/assets/$name.$format"
mkdir -p /verify/{archive,package,home}
export HOME=/verify/home
export LC_ALL=C

if [ "$format" = deb ]; then
  expected=$(printf 'abacus\n%s-1\n%s' "$version" "$arch")
  header=$(dpkg-deb --show --showformat='${Package}\n${Version}\n${Architecture}' "$package")
  [ "$header" = "$expected" ] || die "unexpected Debian header: $header"
  dpkg-deb -x "$package" /verify/package
  license=/usr/share/doc/abacus/copyright
else
  expected=$(printf 'abacus\n%s\n1\n%s' "$version" "$arch")
  header=$(rpm -qp --queryformat '%{NAME}\n%{VERSION}\n%{RELEASE}\n%{ARCH}' "$package")
  [ "$header" = "$expected" ] || die "unexpected RPM header: $header"
  rpm2archive -n - < "$package" | tar -xf - -C /verify/package
  license=/usr/share/licenses/abacus/LICENSE
fi
printf 'Package header verified (%s)\n' "$arch" >&2

doc=/verify/package/usr/share/doc/abacus
[ -s "/verify/package$license" ] || die "missing package license: $license"
[ -s "$doc/THIRD_PARTY_NOTICES.md" ] || die "missing third-party notices"
tar -xzf "/assets/$name.tar.gz" -C /verify/archive
archive_root="/verify/archive/$name"
archive_licenses=$(cd "$archive_root" && find third_party -type f -exec sha256sum {} + | sort)
package_licenses=$(cd "$doc" && find third_party -type f -exec sha256sum {} + | sort)
[ -n "$archive_licenses" ] && [ "$package_licenses" = "$archive_licenses" ] ||
  die "packaged third-party licenses differ from the archive"

archive_sum=$(sha256sum "$archive_root/abacus")
package_sum=$(sha256sum /verify/package/usr/bin/abacus)
[ "${package_sum%% *}" = "${archive_sum%% *}" ] || die "packaged abacus differs from the archive"
printf 'Executable SHA-256 matches the archive (%s)\n' "${package_sum%% *}" >&2
if [ "$format" = deb ]; then
  dpkg -i "$package" >&2
else
  rpm -i "$package" >&2
fi
installed=$(command -v abacus) || die "installed abacus is missing from PATH"
resolved=$(readlink -f "$installed")
expected_bin=$(readlink -f /usr/bin/abacus)
[ "$resolved" = "$expected_bin" ] || die "abacus resolved to $resolved instead of $expected_bin"
abacus version --json
CONTAINER
  )
  jq -es --arg version "$version" 'length == 1 and .[0].version == $version' <<<"$version_json" >/dev/null ||
    die "$name.$format reported an unexpected version: $version_json"
  echo "Installed abacus version $version verified on $image"
done
